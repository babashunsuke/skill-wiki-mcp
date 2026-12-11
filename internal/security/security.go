// Package security provides path validation, symlink prevention, secret scanning, and slugification.
package security

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	// ErrInvalidPath indicates a path traversal, absolute path, or malformed relative path.
	ErrInvalidPath = errors.New("invalid relative path")
	// ErrSymlinkForbidden indicates an attempt to access or traverse a symbolic link.
	ErrSymlinkForbidden = errors.New("symbolic links are forbidden")
	// ErrSecretDetected indicates potential credentials or private keys in uploaded content.
	ErrSecretDetected = errors.New("potential secret or credential detected")
)

var secretPatterns = []*regexp.Regexp{
	regexp.MustCompile(`-----BEGIN\s+(?:[A-Z0-9]+\s+)?PRIVATE KEY-----`),
	regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`),
	regexp.MustCompile(`\bASIA[0-9A-Z]{16}\b`),
	regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9_]{36,}\b`),
	regexp.MustCompile(`\bgithub_pat_[A-Za-z0-9_]{22,}\b`),
	regexp.MustCompile(`\bxox[baprs]-[0-9A-Za-z-]{10,}\b`),
	regexp.MustCompile(`\bsk-(?:proj-|live-|test-)?[A-Za-z0-9]{24,}\b`),
}

// ValidateRelativePath normalizes a slash-separated relative path and rejects traversal or absolute paths.
func ValidateRelativePath(relPath string) (string, error) {
	if relPath == "" || strings.ContainsRune(relPath, '\x00') {
		return "", ErrInvalidPath
	}
	if strings.ContainsRune(relPath, '\\') {
		return "", ErrInvalidPath
	}
	if strings.HasPrefix(relPath, "/") {
		return "", ErrInvalidPath
	}

	cleaned := path.Clean(relPath)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
		return "", ErrInvalidPath
	}

	for _, seg := range strings.Split(cleaned, "/") {
		if seg == "" || seg == "." || seg == ".." || seg == ".git" {
			return "", ErrInvalidPath
		}
	}
	return cleaned, nil
}

// EnsureNoSymlink verifies that neither baseDir nor any existing path component down to relPath is a symlink.
func EnsureNoSymlink(baseDir, relPath string) error {
	cleaned, err := ValidateRelativePath(relPath)
	if err != nil {
		return err
	}

	if info, err := os.Lstat(baseDir); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return ErrSymlinkForbidden
		}
	} else if !os.IsNotExist(err) {
		return err
	}

	cur := baseDir
	for _, seg := range strings.Split(cleaned, "/") {
		cur = filepath.Join(cur, seg)
		info, err := os.Lstat(cur)
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w: %s", ErrSymlinkForbidden, seg)
		}
	}
	return nil
}

// ScanSecrets inspects file content for common private keys and API token patterns.
func ScanSecrets(content []byte, filePath string) error {
	for _, pat := range secretPatterns {
		if pat.Match(content) {
			return fmt.Errorf("%w in %s", ErrSecretDetected, filePath)
		}
	}
	return nil
}

// Slugify converts an arbitrary name into a safe lowercase filesystem/URI slug.
func Slugify(input string) string {
	lower := strings.ToLower(strings.TrimSpace(input))
	var b strings.Builder
	prevDash := false
	for _, r := range lower {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			prevDash = false
		} else if !prevDash && b.Len() > 0 {
			b.WriteByte('-')
			prevDash = true
		}
	}
	slug := strings.Trim(b.String(), "-")
	if slug == "" {
		sum := sha256.Sum256([]byte(input))
		return "item-" + hex.EncodeToString(sum[:6])
	}
	return slug
}
