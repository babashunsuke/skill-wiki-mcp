package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"flag"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/babashunsuke/skill-wiki-mcp/internal/config"
)

// runToken creates a random token and prints it with the config entry that
// accepts it, so that adding a client is one paste into config.yaml.
func runToken(w io.Writer, args []string) error {
	fs := flag.NewFlagSet("token", flag.ContinueOnError)
	fs.SetOutput(w)
	id := fs.String("id", "", "Token id, unique in auth.tokens (required), e.g. hermes")
	role := fs.String("role", "reader", "Role: "+strings.Join(config.ValidRoles, ", "))
	workspaces := fs.String("workspaces", "default", `Comma-separated workspaces, or "*" for all`)
	projects := fs.String("projects", "*", `Comma-separated projects, or "*" for all`)
	trusted := fs.Bool("trusted", false, "Mark the token as a trusted environment (trusted_environment: true)")
	configPath := fs.String("config", "/etc/skill-wiki-mcp/config.yaml", "Config file to mention in the instructions")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	if *id == "" {
		return fmt.Errorf("-id is required (for example: skill-wiki-mcp token -id hermes -role editor)")
	}
	if !slices.Contains(config.ValidRoles, *role) {
		return fmt.Errorf("invalid role %q; use one of: %s", *role, strings.Join(config.ValidRoles, ", "))
	}
	token, hash, err := newToken()
	if err != nil {
		return err
	}
	list := func(s string) string {
		var q []string
		for _, v := range strings.Split(s, ",") {
			if v = strings.TrimSpace(v); v != "" {
				q = append(q, fmt.Sprintf("%q", v))
			}
		}
		return "[" + strings.Join(q, ", ") + "]"
	}
	fmt.Fprintf(w, "Token for the MCP client (shown only once; keep it secret):\n  %s\n\n", token)
	fmt.Fprintf(w, "Add this entry under auth.tokens in %s:\n", *configPath)
	fmt.Fprintf(w, "    - id: %q\n      name: %q\n      token_hash: %q\n      role: %q\n      projects: %s\n      workspaces: %s\n",
		*id, *id, hash, *role, list(*projects), list(*workspaces))
	if *trusted {
		fmt.Fprintln(w, "      trusted_environment: true")
	}
	fmt.Fprintf(w, "\nThen run: sudo systemctl restart skill-wiki-mcp\n")
	fmt.Fprintf(w, "Client header: Authorization: Bearer %s\n", token)
	return nil
}

// newToken returns a random 256-bit token and its SHA-256 (the token_hash).
func newToken() (token, hash string, err error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", "", err
	}
	token = hex.EncodeToString(b)
	sum := sha256.Sum256([]byte(token))
	return token, hex.EncodeToString(sum[:]), nil
}
