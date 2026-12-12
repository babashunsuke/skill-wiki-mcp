// Package skillmd parses and validates SKILL.md files in the Agent Skills
// format (https://agentskills.io): YAML frontmatter followed by Markdown.
package skillmd

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

// Parse splits SKILL.md into its frontmatter (as a JSON-compatible map) and body.
// A file without frontmatter returns an empty map and the whole text as body.
func Parse(md string) (map[string]any, string, error) {
	text := strings.TrimPrefix(md, "\uFEFF")
	norm := strings.ReplaceAll(text, "\r\n", "\n")
	if !strings.HasPrefix(norm, "---\n") {
		return map[string]any{}, text, nil
	}
	rest := norm[4:]
	end := strings.Index(rest, "\n---")
	if end < 0 {
		return nil, text, errors.New("frontmatter is not closed with ---")
	}
	raw := rest[:end]
	body := strings.TrimPrefix(rest[end+4:], "\n")
	var fm map[string]any
	if err := yaml.Unmarshal([]byte(raw), &fm); err != nil {
		return nil, text, fmt.Errorf("invalid frontmatter YAML: %w", err)
	}
	if fm == nil {
		fm = map[string]any{}
	}
	return normalize(fm).(map[string]any), body, nil
}

// normalize converts YAML-decoded values into JSON-compatible ones.
func normalize(v any) any {
	switch t := v.(type) {
	case map[string]any:
		for k, val := range t {
			t[k] = normalize(val)
		}
		return t
	case map[any]any:
		m := make(map[string]any, len(t))
		for k, val := range t {
			m[fmt.Sprint(k)] = normalize(val)
		}
		return m
	case []any:
		for i := range t {
			t[i] = normalize(t[i])
		}
		return t
	}
	return v
}

// StringField returns a string frontmatter field ("" if missing or not a string).
func StringField(fm map[string]any, key string) string {
	if s, ok := fm[key].(string); ok {
		return strings.TrimSpace(s)
	}
	return ""
}

var nameRe = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// Issue is a single validation problem.
type Issue struct {
	Field   string `json:"field"`
	Message string `json:"message"`
}

// Validate checks SKILL.md against the Agent Skills format. dirName is the
// skill's directory name (the published slug), which the name must match.
func Validate(md, dirName string) []Issue {
	fm, _, err := Parse(md)
	if err != nil {
		return []Issue{{Field: "frontmatter", Message: err.Error()}}
	}
	var issues []Issue
	add := func(f, m string) { issues = append(issues, Issue{Field: f, Message: m}) }
	if len(fm) == 0 {
		add("frontmatter", "SKILL.md must start with YAML frontmatter (--- name/description ---)")
		return issues
	}
	name, ok := fm["name"].(string)
	switch {
	case !ok || strings.TrimSpace(name) == "":
		add("name", "required")
	case utf8.RuneCountInString(name) > 64:
		add("name", "must be at most 64 characters")
	case !nameRe.MatchString(name):
		add("name", "must use lowercase letters, digits, and single hyphens, without a leading or trailing hyphen")
	case dirName != "" && name != dirName:
		add("name", fmt.Sprintf("must match the skill directory name %q", dirName))
	}
	desc, ok := fm["description"].(string)
	switch {
	case !ok || strings.TrimSpace(desc) == "":
		add("description", "required")
	case utf8.RuneCountInString(desc) > 1024:
		add("description", "must be at most 1024 characters")
	}
	if v, ok := fm["compatibility"]; ok {
		if s, isStr := v.(string); !isStr || utf8.RuneCountInString(s) > 500 {
			add("compatibility", "must be a string of at most 500 characters")
		}
	}
	if v, ok := fm["metadata"]; ok {
		m, isMap := v.(map[string]any)
		if !isMap {
			add("metadata", "must be a map of string keys to string values")
		} else {
			for k, val := range m {
				if _, isStr := val.(string); !isStr {
					add("metadata."+k, "must be a string")
				}
			}
		}
	}
	if v, ok := fm["allowed-tools"]; ok {
		if _, isStr := v.(string); !isStr {
			add("allowed-tools", "must be a space-separated string")
		}
	}
	return issues
}

// Check returns nil when md is a valid Agent Skill for dirName, otherwise an
// error listing every problem.
func Check(md, dirName string) error {
	issues := Validate(md, dirName)
	if len(issues) == 0 {
		return nil
	}
	msgs := make([]string, 0, len(issues))
	for _, is := range issues {
		msgs = append(msgs, is.Field+": "+is.Message)
	}
	return fmt.Errorf("SKILL.md is not a valid Agent Skill (%s)", strings.Join(msgs, "; "))
}
