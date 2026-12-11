package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"strings"
	"time"
)

const (
	// SessionCookieName is the cookie storing a signed Web UI session token.
	SessionCookieName = "skill_wiki_session"
	// CSRFCookieName stores the CSRF token for browser form submissions.
	CSRFCookieName = "skill_wiki_csrf"
)

// SessionManager signs and verifies Web UI session cookies using an ephemeral or configured HMAC key.
type SessionManager struct {
	secret []byte
	auth   *Authenticator
}

// NewSessionManager creates a SessionManager backed by Authenticator.
// If sessionSecret is non-empty, it derives a persistent HMAC key so browser sessions survive restarts.
func NewSessionManager(a *Authenticator, sessionSecret string) *SessionManager {
	key := make([]byte, 32)
	if sessionSecret != "" {
		sum := sha256.Sum256([]byte(sessionSecret))
		copy(key, sum[:])
	} else {
		_, _ = rand.Read(key)
	}
	return &SessionManager{
		secret: key,
		auth:   a,
	}
}

// CreateSessionCookie validates rawToken and returns a signed session cookie + CSRF cookie.
func (sm *SessionManager) CreateSessionCookies(rawToken string, secure bool) (*http.Cookie, *http.Cookie, bool) {
	p, ok := sm.auth.AuthenticateToken(rawToken)
	if !ok {
		return nil, nil, false
	}

	exp := time.Now().UTC().Add(12 * time.Hour).Unix()
	sum := sha256.Sum256([]byte(rawToken))
	payload := p.TokenID + "|" + hex.EncodeToString(sum[:]) + "|" + formatInt64(exp)
	sig := sm.sign(payload)
	val := base64.RawURLEncoding.EncodeToString([]byte(payload)) + "." + sig

	csrfBytes := make([]byte, 16)
	_, _ = rand.Read(csrfBytes)
	csrfVal := hex.EncodeToString(csrfBytes)

	sessCookie := &http.Cookie{
		Name:     SessionCookieName,
		Value:    val,
		Path:     "/ui",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   secure,
		MaxAge:   12 * 3600,
	}
	csrfCookie := &http.Cookie{
		Name:     CSRFCookieName,
		Value:    csrfVal,
		Path:     "/ui",
		HttpOnly: false,
		SameSite: http.SameSiteLaxMode,
		Secure:   secure,
		MaxAge:   12 * 3600,
	}
	return sessCookie, csrfCookie, true
}

// AuthenticateRequest checks Authorization Bearer header first, then the signed session cookie.
func (sm *SessionManager) AuthenticateRequest(r *http.Request) (*Principal, bool, bool) {
	if authHeader := r.Header.Get("Authorization"); strings.HasPrefix(authHeader, "Bearer ") {
		raw := strings.TrimSpace(strings.TrimPrefix(authHeader, "Bearer "))
		p, ok := sm.auth.AuthenticateToken(raw)
		return p, ok, false
	}

	c, err := r.Cookie(SessionCookieName)
	if err != nil || c.Value == "" {
		return nil, false, false
	}
	parts := strings.SplitN(c.Value, ".", 2)
	if len(parts) != 2 {
		return nil, false, false
	}
	rawPayload, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, false, false
	}
	payload := string(rawPayload)
	if !hmac.Equal([]byte(sm.sign(payload)), []byte(parts[1])) {
		return nil, false, false
	}

	fields := strings.Split(payload, "|")
	if len(fields) != 3 {
		return nil, false, false
	}
	expUnix := parseInt64(fields[2])
	if time.Now().UTC().Unix() > expUnix {
		return nil, false, false
	}

	hashBytes, err := hex.DecodeString(fields[1])
	if err != nil {
		return nil, false, false
	}
	for _, entry := range sm.auth.tokens {
		if entry.id == fields[0] && len(entry.hashBytes) == len(hashBytes) && hmac.Equal(entry.hashBytes, hashBytes) {
			return &Principal{
				TokenID:  entry.id,
				Name:     entry.name,
				Role:     entry.role,
				Projects: entry.projects,
			}, true, true
		}
	}
	return nil, false, false
}

// UIMiddleware protects /ui routes, supporting Bearer headers and signed session cookies.
func (sm *SessionManager) UIMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, ok, viaCookie := sm.AuthenticateRequest(r)
		if !ok {
			if sm.auth.allowAnonymousReadonly && r.Method == http.MethodGet {
				anon := &Principal{TokenID: "anonymous", Name: "anonymous", Role: RoleReadOnly, Projects: []string{"*"}}
				next.ServeHTTP(w, r.WithContext(WithPrincipal(r.Context(), anon)))
				return
			}
			if r.Method == http.MethodGet && strings.Contains(r.Header.Get("Accept"), "text/html") {
				http.Redirect(w, r, "/ui/login", http.StatusSeeOther)
				return
			}
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}

		// Verify CSRF token for state-changing requests authenticated via browser cookie.
		if viaCookie && r.Method != http.MethodGet && r.Method != http.MethodHead {
			csrfCookie, err := r.Cookie(CSRFCookieName)
			formToken := r.FormValue("csrf_token")
			if err != nil || csrfCookie.Value == "" || formToken == "" || !hmac.Equal([]byte(csrfCookie.Value), []byte(formToken)) {
				http.Error(w, "invalid CSRF token", http.StatusForbidden)
				return
			}
		}

		next.ServeHTTP(w, r.WithContext(WithPrincipal(r.Context(), p)))
	})
}

func (sm *SessionManager) sign(payload string) string {
	mac := hmac.New(sha256.New, sm.secret)
	_, _ = mac.Write([]byte(payload))
	return hex.EncodeToString(mac.Sum(nil))
}

func formatInt64(v int64) string {
	if v == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	return string(buf[i:])
}

func parseInt64(s string) int64 {
	var n int64
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0
		}
		n = n*10 + int64(c-'0')
	}
	return n
}
