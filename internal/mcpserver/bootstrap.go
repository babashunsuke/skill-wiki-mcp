package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strings"

	bootstrapskills "github.com/babashunsuke/skill-wiki-mcp/bootstrap-skills"
	"github.com/babashunsuke/skill-wiki-mcp/internal/auth"
	"github.com/babashunsuke/skill-wiki-mcp/internal/store"
)

// BootstrapProject is the project (in the default workspace) that holds the
// bootstrap skills, so that they are versioned and served like any skill.
const BootstrapProject = "skill-wiki"

// BootstrapFiles returns the embedded bootstrap skills as name -> files.
func BootstrapFiles() (map[string][]FileInput, error) {
	out := map[string][]FileInput{}
	err := fs.WalkDir(bootstrapskills.FS, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		name, rel, ok := strings.Cut(p, "/")
		if !ok {
			return nil
		}
		data, err := fs.ReadFile(bootstrapskills.FS, p)
		if err != nil {
			return err
		}
		out[name] = append(out[name], FileInput{Path: rel, Content: string(data)})
		return nil
	})
	return out, err
}

// SyncBootstrapSkills registers the embedded bootstrap skills (or a new
// version when they changed) and publishes them. It is idempotent.
func (s *Server) SyncBootstrapSkills(ctx context.Context) error {
	skills, err := BootstrapFiles()
	if err != nil {
		return err
	}
	sys := &auth.Principal{TokenID: "system", Name: "skill-wiki-mcp", Role: auth.RoleAdmin, Trusted: true,
		Grants: []auth.Grant{{Workspace: store.DefaultWorkspace, Role: auth.RoleAdmin, Projects: []string{"*"}}}}
	ctx = auth.WithPrincipal(ctx, sys)
	names := make([]string, 0, len(skills))
	for n := range skills {
		names = append(names, n)
	}
	sort.Strings(names)
	var errs []error
	for _, name := range names {
		if err := s.syncBootstrapSkill(ctx, name, skills[name]); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", name, err))
		}
	}
	return errors.Join(errs...)
}

func (s *Server) syncBootstrapSkill(ctx context.Context, name string, files []FileInput) error {
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	_, reg, err := s.handleSkillRegister(ctx, nil, SkillRegisterInput{
		Workspace: store.DefaultWorkspace, Project: BootstrapProject, Type: store.TypeToolUsage,
		Domains: []string{"skill-wiki"}, SourceAgent: "skill-wiki-mcp", SourcePath: path.Join("bootstrap-skills", name),
		Version: bootstrapskills.Version, Files: files,
	})
	skillID := reg.SkillID
	if err != nil {
		sk, gerr := s.store.GetSkillByProjectAndSlug(ctx, BootstrapProject, name)
		if gerr != nil {
			return err
		}
		skillID = sk.ID
		if sk.ActiveVersion != bootstrapskills.Version {
			if _, _, uerr := s.handleSkillUpdate(ctx, nil, SkillUpdateInput{
				SkillID: sk.ID, ExpectedRevision: sk.Revision, Version: bootstrapskills.Version,
				Changelog: "bootstrap skills " + bootstrapskills.Version, Files: files,
			}); uerr != nil {
				return uerr
			}
		}
	}
	sk, err := s.store.GetSkillByID(ctx, skillID)
	if err != nil {
		return err
	}
	if sk.PublishStatus == "published" && sk.PublishedVersion == sk.ActiveVersion {
		return nil
	}
	_, _, err = s.handleSkillPublish(ctx, nil, SkillPublishInput{SkillID: skillID, TargetStatus: "published", ReviewNote: "bootstrap"})
	return err
}
