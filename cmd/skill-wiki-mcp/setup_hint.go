package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"strings"
	"syscall"

	"github.com/babashunsuke/skill-wiki-mcp/internal/config"
)

// exitConfig is the exit status for a setup mistake (EX_CONFIG). The systemd
// unit does not restart on it (RestartPreventExitStatus), so the hint stays
// at the end of `systemctl status` instead of repeating every few seconds.
const exitConfig = 78

// setupDoc is the setup guide shipped in the .deb.
const setupDoc = "/usr/share/skill-wiki-mcp/docs/SETUP.md"

// setupError is a startup failure the operator fixes in the config file.
type setupError struct {
	err        error
	configPath string
	listenAddr string
}

func (e *setupError) Error() string { return e.err.Error() }
func (e *setupError) Unwrap() error { return e.err }

// setupHint returns the steps to fix err, or nil when err is not a setup
// mistake. Each line starts with "setup:" so it is easy to find in the journal.
func setupHint(err error) []string {
	var se *setupError
	if !errors.As(err, &se) {
		return nil
	}
	cfg := se.configPath
	if cfg == "" {
		cfg = "<config file>"
	}
	var lines []string
	switch {
	case errors.Is(err, config.ErrTokenHash):
		lines = []string{
			"setup: a token entry has no usable token_hash; create one (prints the token and the line to paste):",
			"setup:   skill-wiki-mcp token -id admin-1 -role admin -workspaces '*' -trusted",
			"setup:   sudoedit " + cfg + "   (set token_hash, or delete entries you do not use)",
		}
	case errors.Is(err, syscall.EADDRINUSE):
		port := se.listenAddr
		if _, p, perr := net.SplitHostPort(se.listenAddr); perr == nil {
			port = p
		}
		lines = []string{
			"setup: another program already listens on " + se.listenAddr + " (see: sudo ss -ltnp 'sport = :" + port + "')",
			"setup: change server.listen_addr in " + cfg + `, for example "127.0.0.1:8090":`,
			"setup:   sudoedit " + cfg,
		}
	case errors.Is(err, syscall.EACCES) && se.listenAddr != "":
		lines = []string{
			"setup: no permission to listen on " + se.listenAddr + "; use a port above 1023 in server.listen_addr:",
			"setup:   sudoedit " + cfg,
		}
	case errors.Is(err, fs.ErrNotExist):
		lines = []string{
			"setup: the config file " + cfg + " does not exist; copy the example and edit it:",
			"setup:   sudo cp /usr/share/doc/skill-wiki-mcp/config.example.yaml " + cfg,
			"setup:   sudoedit " + cfg,
		}
	case errors.Is(err, fs.ErrPermission):
		lines = []string{
			"setup: the service user cannot read " + cfg + "; it must be owned by root:skillwiki with mode 0640:",
			"setup:   sudo chown root:skillwiki " + cfg + " && sudo chmod 0640 " + cfg,
		}
	default:
		lines = []string{"setup: fix " + cfg + ":", "setup:   sudoedit " + cfg}
	}
	return append(lines,
		"setup: then run: sudo systemctl restart skill-wiki-mcp",
		"setup: full steps: "+setupDoc)
}

// printSetupHint writes the hint for err, if any, as plain lines.
func printSetupHint(w io.Writer, err error) bool {
	lines := setupHint(err)
	if lines == nil {
		return false
	}
	fmt.Fprintln(w, strings.Join(lines, "\n"))
	return true
}
