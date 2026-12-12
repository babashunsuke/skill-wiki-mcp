package skillmd

import (
	"strings"
	"testing"
)

func TestValidate(t *testing.T) {
	cases := []struct {
		name, md, dir string
		wantFields    []string
	}{
		{"valid", "---\nname: pdf-tools\ndescription: Work with PDFs.\nmetadata:\n  author: x\n---\n# body", "pdf-tools", nil},
		{"bom and CRLF", "\xef\xbb\xbf---\r\nname: pdf-tools\r\ndescription: d\r\n---\r\nbody", "pdf-tools", nil},
		{"no frontmatter", "# title", "x", []string{"frontmatter"}},
		{"name mismatch", "---\nname: other\ndescription: d\n---\n", "pdf-tools", []string{"name"}},
		{"bad name", "---\nname: PDF--Tools\ndescription: d\n---\n", "PDF--Tools", []string{"name"}},
		{"missing description", "---\nname: a\n---\n", "a", []string{"description"}},
		{"long description", "---\nname: a\ndescription: " + strings.Repeat("x", 1025) + "\n---\n", "a", []string{"description"}},
		{"metadata not strings", "---\nname: a\ndescription: d\nmetadata:\n  n: [1]\n---\n", "a", []string{"metadata.n"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			issues := Validate(c.md, c.dir)
			var got []string
			for _, is := range issues {
				got = append(got, is.Field)
			}
			if strings.Join(got, ",") != strings.Join(c.wantFields, ",") {
				t.Fatalf("issues = %+v, want fields %v", issues, c.wantFields)
			}
		})
	}
}

func TestParseKeepsFrontmatterVerbatim(t *testing.T) {
	fm, body, err := Parse("---\nname: a\ndescription: d\nallowed-tools: Bash(git:*)\nx-custom: 3\n---\nhello\n")
	if err != nil {
		t.Fatal(err)
	}
	if fm["allowed-tools"] != "Bash(git:*)" || fm["x-custom"] != float64(3) && fm["x-custom"] != 3 {
		t.Fatalf("unexpected frontmatter: %#v", fm)
	}
	if strings.TrimSpace(body) != "hello" {
		t.Fatalf("unexpected body %q", body)
	}
}
