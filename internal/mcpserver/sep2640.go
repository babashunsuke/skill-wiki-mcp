package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/syun/skill-wiki-mcp/internal/security"
	"github.com/syun/skill-wiki-mcp/internal/store"
)

// SEP-2640 Skills Extension identifier.
const sep2640ExtensionID = "io.modelcontextprotocol/skills"

// SkillManifestFile describes a file in a SEP-2640 skill manifest.
type SkillManifestFile struct {
	Path     string `json:"path"`
	SHA256   string `json:"sha256"`
	Size     int64  `json:"size"`
	MimeType string `json:"mimeType,omitempty"`
}

// SEP2640SkillEntry represents a skill entry returned by skills/list and skills/get.
type SEP2640SkillEntry struct {
	URI         string              `json:"uri"`
	Name        string              `json:"name"`
	Description string              `json:"description"`
	Project     string              `json:"project"`
	Version     string              `json:"version"`
	Files       []SkillManifestFile `json:"files"`
}

// SkillsListResult is the response payload for SEP-2640 skills/list.
type SkillsListResult struct {
	mcp.Result
	Skills []SEP2640SkillEntry `json:"skills"`
}

// SkillsGetParams is the request payload for SEP-2640 skills/get.
type SkillsGetParams struct {
	URI string `json:"uri"`
}

// SkillsGetResult is the response payload for SEP-2640 skills/get.
type SkillsGetResult struct {
	mcp.Result
	Skill SEP2640SkillEntry `json:"skill"`
}

// sep2640HTTPMiddleware intercepts SEP-2640 JSON-RPC requests (skills/list, skills/get)
// before go-sdk's StreamableHTTPHandler rejects non-core method names.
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
		if err := json.Unmarshal(body, &rpc); err != nil || (rpc.Method != "skills/list" && rpc.Method != "skills/get") {
			r.Body = io.NopCloser(bytes.NewReader(body))
			next.ServeHTTP(w, r)
			return
		}

		var result any
		var rpcErr error
		switch rpc.Method {
		case "skills/list":
			result, rpcErr = s.handleSEP2640SkillsList(r.Context())
		case "skills/get":
			var params SkillsGetParams
			if len(rpc.Params) > 0 {
				_ = json.Unmarshal(rpc.Params, &params)
			}
			result, rpcErr = s.handleSEP2640SkillsGetByURI(r.Context(), params.URI)
		}

		w.Header().Set("Content-Type", "application/json")
		resp := map[string]any{
			"jsonrpc": "2.0",
			"id":      rpc.ID,
		}
		if rpcErr != nil {
			resp["error"] = map[string]any{
				"code":    -32602,
				"message": rpcErr.Error(),
			}
		} else {
			resp["result"] = result
		}
		_ = json.NewEncoder(w).Encode(resp)
	})
}

func (s *Server) handleSEP2640SkillsGetByURI(ctx context.Context, rawURI string) (*SkillsGetResult, error) {
	principal, err := requireRead(ctx)
	if err != nil {
		return nil, err
	}
	if rawURI == "" {
		return nil, errors.New("uri parameter is required")
	}
	u, err := url.Parse(rawURI)
	if err != nil || u.Scheme != "skill" || u.Host == "" {
		return nil, errors.New("invalid skill:// URI")
	}
	project := u.Host
	if !principal.CanAccessProject(project) {
		return nil, errors.New("permission denied: project access restricted")
	}
	slugPart := strings.TrimPrefix(u.Path, "/")
	slugPart = strings.SplitN(slugPart, "/", 2)[0]
	sk, err := s.store.GetSkillByProjectAndSlug(ctx, project, security.Slugify(slugPart))
	if err != nil {
		return nil, err
	}
	entry, err := s.buildSEP2640Entry(ctx, *sk)
	if err != nil {
		return nil, err
	}
	return &SkillsGetResult{Skill: entry}, nil
}

func (s *Server) handleSEP2640SkillsList(ctx context.Context) (*SkillsListResult, error) {
	principal, err := requireRead(ctx)
	if err != nil {
		return nil, err
	}
	skills, err := s.store.ListSkills(ctx, store.ListSkillsFilter{
		AllowedProjects: principal.Projects,
		Limit:           200,
	})
	if err != nil {
		return nil, err
	}

	entries := make([]SEP2640SkillEntry, 0, len(skills))
	for _, sk := range skills {
		entry, err := s.buildSEP2640Entry(ctx, sk)
		if err != nil {
			continue
		}
		entries = append(entries, entry)
	}
	return &SkillsListResult{Skills: entries}, nil
}

func (s *Server) handleSEP2640SkillsGet(ctx context.Context, req mcp.Request) (*SkillsGetResult, error) {
	principal, err := requireRead(ctx)
	if err != nil {
		return nil, err
	}
	if req == nil || req.GetParams() == nil {
		return nil, errors.New("missing params for skills/get")
	}
	raw, err := json.Marshal(req.GetParams())
	if err != nil {
		return nil, err
	}
	var params SkillsGetParams
	if err := json.Unmarshal(raw, &params); err != nil || params.URI == "" {
		return nil, errors.New("uri parameter is required")
	}

	u, err := url.Parse(params.URI)
	if err != nil || u.Scheme != "skill" || u.Host == "" {
		return nil, errors.New("invalid skill:// URI")
	}
	project := u.Host
	if !principal.CanAccessProject(project) {
		return nil, errors.New("permission denied: project access restricted")
	}
	slugPart := strings.TrimPrefix(u.Path, "/")
	slugPart = strings.SplitN(slugPart, "/", 2)[0]
	sk, err := s.store.GetSkillByProjectAndSlug(ctx, project, security.Slugify(slugPart))
	if err != nil {
		return nil, err
	}
	entry, err := s.buildSEP2640Entry(ctx, *sk)
	if err != nil {
		return nil, err
	}
	return &SkillsGetResult{Skill: entry}, nil
}

func (s *Server) buildSEP2640Entry(ctx context.Context, sk store.Skill) (SEP2640SkillEntry, error) {
	ver, files, err := s.store.GetSkillVersion(ctx, sk.ID, sk.ActiveVersion)
	if err != nil {
		return SEP2640SkillEntry{}, err
	}
	manifest := make([]SkillManifestFile, 0, len(files))
	for _, f := range files {
		manifest = append(manifest, SkillManifestFile{
			Path:     f.RelPath,
			SHA256:   f.SHA256,
			Size:     f.SizeBytes,
			MimeType: f.MimeType,
		})
	}
	return SEP2640SkillEntry{
		URI:         fmt.Sprintf("skill://%s/%s/SKILL.md", sk.Project, sk.Slug),
		Name:        sk.Name,
		Description: sk.Description,
		Project:     sk.Project,
		Version:     ver.Version,
		Files:       manifest,
	}, nil
}
