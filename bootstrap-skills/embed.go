// Package bootstrapskills embeds the bootstrap Agent Skills that teach an
// agent how to use skill-wiki-mcp. They are distributed inside the binary so
// that an agent can install them without first reaching the MCP server
// (avoiding the circular dependency of fetching "how to fetch skills" over MCP).
package bootstrapskills

import "embed"

// Version is bumped whenever a bootstrap skill changes.
const Version = "1.2.0"

// FS holds bootstrap-skills/<name>/SKILL.md (and any related files).
//
//go:embed skill-wiki-* ontology-* knowledge-graph-* semantic-context-*
var FS embed.FS
