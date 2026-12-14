package mcpserver

// MCP Skills Extension (SEP-2640), implemented against the ext-skills Beta
// specification (specification/beta/skills.mdx, schema/beta/schema.ts),
// written for base protocol revision 2026-07-28. SEP status: Final.
//
// go-sdk v1.9.1 has no Skills Extension support and rejects unknown method
// names, so skills/list, skills/get, and resources/directory/read are served
// by an HTTP middleware in front of the Streamable HTTP handler. Skill files
// are read with the base resources/read via the skill:// resource template.
//
// Only published skills the caller may read are exposed. Categories,
// workspaces' context, and context IDs are not part of the extension; they
// are provided by this server's own tools (context_resolve etc.) instead of
// extending the specification.

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"sort"
	"strconv"
	"strings"

	"github.com/babashunsuke/skill-wiki-mcp/internal/auth"
	"github.com/babashunsuke/skill-wiki-mcp/internal/security"
	"github.com/babashunsuke/skill-wiki-mcp/internal/skillmd"
	"github.com/babashunsuke/skill-wiki-mcp/internal/store"
)

// SEP-2640 Skills Extension identifier.
const sep2640ExtensionID = "io.modelcontextprotocol/skills"

const (
	sepTTLMs = 60000
	// Results depend on the caller's credentials, so shared caches must not reuse them.
	sepCacheScope = "private"
	sepPageSize   = 50
	// Per-skill limits from the specification.
	sepMaxResources = 512
	sepMaxBytes     = 16 * 1024 * 1024
)

// SkillResource is one file of a skill (schema.ts SkillResource).
type SkillResource struct {
	URI    string `json:"uri"`
	Digest string `json:"digest"` // "sha256:" + 64 lowercase hex
	Size   int64  `json:"size"`
}

// SEP2640Skill is a skill entry returned by skills/list and skills/get (schema.ts Skill).
type SEP2640Skill struct {
	URI         string          `json:"uri"`
	Frontmatter map[string]any  `json:"frontmatter"`
	Resources   []SkillResource `json:"resources"`
}

// SkillsListResult is the result of skills/list.
type SkillsListResult struct {
	ResultType string         `json:"resultType"`
	Skills     []SEP2640Skill `json:"skills"`
	NextCursor string         `json:"nextCursor,omitempty"`
	TTLMs      int            `json:"ttlMs"`
	CacheScope string         `json:"cacheScope"`
}

// SkillsGetResult is the result of skills/get.
type SkillsGetResult struct {
	ResultType string       `json:"resultType"`
	Skill      SEP2640Skill `json:"skill"`
	TTLMs      int          `json:"ttlMs"`
	CacheScope string       `json:"cacheScope"`
}

// DirectoryResource is a base-protocol Resource returned by resources/directory/read.
type DirectoryResource struct {
	URI      string `json:"uri"`
	Name     string `json:"name"`
	MIMEType string `json:"mimeType,omitempty"`
	Size     int64  `json:"size,omitempty"`
}

// DirectoryReadResult is the result of resources/directory/read.
type DirectoryReadResult struct {
	ResultType string              `json:"resultType"`
	Resources  []DirectoryResource `json:"resources"`
	NextCursor string              `json:"nextCursor,omitempty"`
	TTLMs      int                 `json:"ttlMs"`
	CacheScope string              `json:"cacheScope"`
}

// rpcError is a JSON-RPC error with a code.
type rpcError struct {
	code int
	msg  string
}

func (e *rpcError) Error() string { return e.msg }

func invalidParams(format string, a ...any) error {
	return &rpcError{code: -32602, msg: fmt.Sprintf(format, a...)}
}

var sepMethods = map[string]bool{"skills/list": true, "skills/get": true, "resources/directory/read": true}

// sep2640HTTPMiddleware intercepts Skills Extension JSON-RPC requests before
// go-sdk's StreamableHTTPHandler rejects non-core method names.
func (s *Server) sep2640HTTPMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			next.ServeHTTP(w, r)
			return
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if err != nil {
			http.Error(w, "read request body", http.StatusBadRequest)
			return
		}
		_ = r.Body.Close()

		var rpc struct {
			JSONRPC string          `json:"jsonrpc"`
			ID      any             `json:"id"`
			Method  string          `json:"method"`
			Params  json.RawMessage `json:"params"`
		}
		if err := json.Unmarshal(body, &rpc); err != nil || !sepMethods[rpc.Method] {
			r.Body = io.NopCloser(bytes.NewReader(body))
			next.ServeHTTP(w, r)
			return
		}

		var params struct {
			URI    string `json:"uri"`
			Cursor string `json:"cursor"`
		}
		if len(rpc.Params) > 0 {
			_ = json.Unmarshal(rpc.Params, &params)
		}

		var result any
		var rpcErr error
		switch rpc.Method {
		case "skills/list":
			result, rpcErr = s.handleSEP2640SkillsList(r.Context(), params.Cursor)
		case "skills/get":
			result, rpcErr = s.handleSEP2640SkillsGet(r.Context(), params.URI)
		case "resources/directory/read":
			result, rpcErr = s.handleSEP2640DirectoryRead(r.Context(), params.URI, params.Cursor)
		}

		w.Header().Set("Content-Type", "application/json")
		resp := map[string]any{"jsonrpc": "2.0", "id": rpc.ID}
		if rpcErr != nil {
			code := -32603
			var re *rpcError
			if errors.As(rpcErr, &re) {
				code = re.code
			}
			resp["error"] = map[string]any{"code": code, "message": rpcErr.Error()}
		} else {
			resp["result"] = result
		}
		_ = json.NewEncoder(w).Encode(resp)
	})
}

func encodeCursor(offset int) string {
	return base64.RawURLEncoding.EncodeToString([]byte(strconv.Itoa(offset)))
}

func decodeCursor(c string) (int, error) {
	if c == "" {
		return 0, nil
	}
	b, err := base64.RawURLEncoding.DecodeString(c)
	if err != nil {
		return 0, invalidParams("invalid cursor")
	}
	n, err := strconv.Atoi(string(b))
	if err != nil || n < 0 {
		return 0, invalidParams("invalid cursor")
	}
	return n, nil
}

func skillURI(project, slug, rel string) string {
	return fmt.Sprintf("skill://%s/%s/%s", project, slug, rel)
}

// publishedFilter lists only published skills visible to the caller.
func (s *Server) publishedFilter(ctx context.Context, p *auth.Principal) store.SkillFilter {
	return store.SkillFilter{PublishStatus: "published", ACL: s.acl(ctx, p, auth.CapRead)}
}

func (s *Server) handleSEP2640SkillsList(ctx context.Context, cursor string) (*SkillsListResult, error) {
	principal, err := requireRead(ctx)
	if err != nil {
		return nil, err
	}
	offset, err := decodeCursor(cursor)
	if err != nil {
		return nil, err
	}
	f := s.publishedFilter(ctx, principal)
	f.Limit = sepPageSize + 1
	f.Offset = offset
	skills, err := s.store.ListSkills(ctx, f)
	if err != nil {
		return nil, err
	}
	res := &SkillsListResult{ResultType: "complete", Skills: []SEP2640Skill{}, TTLMs: sepTTLMs, CacheScope: sepCacheScope}
	if len(skills) > sepPageSize {
		skills = skills[:sepPageSize]
		res.NextCursor = encodeCursor(offset + sepPageSize)
	}
	for _, sk := range skills {
		// Entries that cannot be represented validly are skipped; an entry is atomic.
		if entry, err := s.buildSEP2640Entry(ctx, sk); err == nil {
			res.Skills = append(res.Skills, entry)
		}
	}
	return res, nil
}

// parseSkillURI splits skill://{project}/{slug}/{path...}.
func parseSkillURI(raw string) (project, slug, rel string, err error) {
	u, perr := url.Parse(raw)
	if perr != nil || u.Scheme != "skill" || u.Host == "" {
		return "", "", "", invalidParams("invalid skill:// URI")
	}
	parts := strings.SplitN(strings.TrimPrefix(u.Path, "/"), "/", 2)
	if parts[0] == "" {
		return "", "", "", invalidParams("invalid skill:// URI")
	}
	if len(parts) == 2 {
		rel = strings.TrimSuffix(parts[1], "/")
	}
	return u.Host, security.Slugify(parts[0]), rel, nil
}

// publishedSkill returns a published skill visible to the caller, or a -32602 error.
func (s *Server) publishedSkill(ctx context.Context, p *auth.Principal, project, slug, uri string) (*store.Skill, error) {
	sk, err := s.store.GetSkillByProjectAndSlug(ctx, project, slug)
	if err != nil || sk.PublishStatus != "published" || !s.allowed(ctx, p, auth.CapRead, sk.Workspace, sk.Project) {
		return nil, invalidParams("unknown skill: %s", uri)
	}
	return sk, nil
}

func (s *Server) handleSEP2640SkillsGet(ctx context.Context, rawURI string) (*SkillsGetResult, error) {
	principal, err := requireRead(ctx)
	if err != nil {
		return nil, err
	}
	if rawURI == "" {
		return nil, invalidParams("uri parameter is required")
	}
	project, slug, _, err := parseSkillURI(rawURI)
	if err != nil {
		return nil, err
	}
	sk, err := s.publishedSkill(ctx, principal, project, slug, rawURI)
	if err != nil {
		return nil, err
	}
	entry, err := s.buildSEP2640Entry(ctx, *sk)
	if err != nil {
		return nil, invalidParams("unknown skill: %s", rawURI)
	}
	return &SkillsGetResult{ResultType: "complete", Skill: entry, TTLMs: sepTTLMs, CacheScope: sepCacheScope}, nil
}

// servedVersion is the version exposed to standard clients.
func servedVersion(sk store.Skill) string {
	if sk.PublishedVersion != "" {
		return sk.PublishedVersion
	}
	return sk.ActiveVersion
}

func (s *Server) buildSEP2640Entry(ctx context.Context, sk store.Skill) (SEP2640Skill, error) {
	ver, files, err := s.store.GetSkillVersion(ctx, sk.ID, servedVersion(sk))
	if err != nil {
		return SEP2640Skill{}, err
	}
	fm, _, err := skillmd.Parse(ver.SkillMDContent)
	if err != nil {
		return SEP2640Skill{}, err
	}
	// The final skill-path segment must equal frontmatter.name.
	if skillmd.StringField(fm, "name") != sk.Slug || skillmd.StringField(fm, "description") == "" {
		return SEP2640Skill{}, errors.New("frontmatter name/description do not satisfy the specification")
	}
	if len(files) > sepMaxResources {
		return SEP2640Skill{}, errors.New("too many resources")
	}
	resources := make([]SkillResource, 0, len(files))
	var total int64
	for _, f := range files {
		total += f.SizeBytes
		resources = append(resources, SkillResource{
			URI:    skillURI(sk.Project, sk.Slug, f.RelPath),
			Digest: "sha256:" + strings.ToLower(f.SHA256),
			Size:   f.SizeBytes,
		})
	}
	if total > sepMaxBytes {
		return SEP2640Skill{}, errors.New("skill exceeds 16 MiB")
	}
	return SEP2640Skill{
		URI:         skillURI(sk.Project, sk.Slug, "SKILL.md"),
		Frontmatter: fm,
		Resources:   resources,
	}, nil
}

func (s *Server) handleSEP2640DirectoryRead(ctx context.Context, rawURI, cursor string) (*DirectoryReadResult, error) {
	principal, err := requireRead(ctx)
	if err != nil {
		return nil, err
	}
	project, slug, dir, err := parseSkillURI(rawURI)
	if err != nil {
		return nil, err
	}
	sk, err := s.publishedSkill(ctx, principal, project, slug, rawURI)
	if err != nil {
		return nil, err
	}
	_, files, err := s.store.GetSkillVersion(ctx, sk.ID, servedVersion(*sk))
	if err != nil {
		return nil, err
	}
	offset, err := decodeCursor(cursor)
	if err != nil {
		return nil, err
	}

	prefix := ""
	if dir != "" {
		prefix = dir + "/"
	}
	children := map[string]DirectoryResource{}
	isDir := dir == ""
	for _, f := range files {
		if f.RelPath == dir {
			return nil, invalidParams("not a directory: %s", rawURI)
		}
		if !strings.HasPrefix(f.RelPath, prefix) {
			continue
		}
		isDir = true
		rest := strings.TrimPrefix(f.RelPath, prefix)
		name, _, nested := strings.Cut(rest, "/")
		childRel := prefix + name
		if nested {
			children[childRel] = DirectoryResource{URI: skillURI(sk.Project, sk.Slug, childRel), Name: name, MIMEType: "inode/directory"}
		} else {
			children[childRel] = DirectoryResource{URI: skillURI(sk.Project, sk.Slug, childRel), Name: path.Base(childRel), MIMEType: f.MimeType, Size: f.SizeBytes}
		}
	}
	if !isDir {
		return nil, invalidParams("unknown directory: %s", rawURI)
	}
	keys := make([]string, 0, len(children))
	for k := range children {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	res := &DirectoryReadResult{ResultType: "complete", Resources: []DirectoryResource{}, TTLMs: sepTTLMs, CacheScope: sepCacheScope}
	for i := offset; i < len(keys) && i < offset+sepPageSize; i++ {
		res.Resources = append(res.Resources, children[keys[i]])
	}
	if offset+sepPageSize < len(keys) {
		res.NextCursor = encodeCursor(offset + sepPageSize)
	}
	return res, nil
}

// readServedSkillFile reads a skill file for resources/read: the published
// version for published skills, otherwise the active version.
func (s *Server) readServedSkillFile(ctx context.Context, sk store.Skill, rel string) ([]byte, error) {
	v := sk.ActiveVersion
	if sk.PublishStatus == "published" {
		v = servedVersion(sk)
	}
	ver, _, err := s.store.GetSkillVersion(ctx, sk.ID, v)
	if err != nil {
		return nil, err
	}
	return s.repo.ReadSkillFile(ver.StoragePath, rel)
}
