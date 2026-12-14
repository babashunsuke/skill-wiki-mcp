# Setup (Ubuntu / .deb)

The `Docs:` line of `systemctl status skill-wiki-mcp` points to this file. When the server fails to start because of a configuration mistake, `systemctl status` and `journalctl -u skill-wiki-mcp` show what to do next in lines starting with `setup:` (if lines are cut off, use `systemctl status skill-wiki-mcp -l --no-pager`).

## 1. Install

```bash
sudo apt install ./skill-wiki-mcp_<version>_amd64.deb
```

A fresh install creates an administrator (admin) token. Its hash is written into the configuration file, and the token itself is stored in a file only root can read.

```bash
sudo cat /etc/skill-wiki-mcp/admin-token     # the value to give your MCP client
```

You do not need to create a token by hand.

## 2. Check the port (only if needed)

The default address is `127.0.0.1:8080`. Change it if another program already uses that port.

```bash
sudo ss -ltnp 'sport = :8080'                # any output means the port is in use
sudoedit /etc/skill-wiki-mcp/config.yaml     # set server.listen_addr to e.g. "127.0.0.1:8090"
```

To use the server over Tailscale / Headscale, set `listen_addr` to that IP. Do not expose the server directly to the internet.

## 3. Start

```bash
sudo systemctl enable --now skill-wiki-mcp
systemctl status skill-wiki-mcp
curl -s http://127.0.0.1:8080/healthz    # use your port if you changed it
```

The running version is shown by `skill-wiki-mcp -version` and by the `"version"` field of the startup log.

A service that failed because of a configuration mistake is not restarted in a loop. After fixing the problem, run `sudo systemctl restart skill-wiki-mcp`.

## 4. Add the server to an MCP client

Claude Code example:

```bash
claude mcp add -s user --transport http skill-wiki http://127.0.0.1:8080/mcp \
  --header "Authorization: Bearer $(sudo cat /etc/skill-wiki-mcp/admin-token)"
```

With `-s user` the server is available whichever directory you open Claude Code in (without it, the server is registered in local scope, for that directory only). For other clients, see `/usr/share/skill-wiki-mcp/mcp-clients/README.md`. To install the Skills into an agent, use `skill-wiki-mcp bootstrap-skills -dir <skills directory>`. To check the connection, have the agent call `server_capabilities`. The Web UI is at `http://127.0.0.1:8080/ui`; log in with a token at `/ui/login`.

## Adding tokens

To give each agent its own permissions, add tokens.

```bash
skill-wiki-mcp token -id hermes -role editor -workspaces default,personal
```

This prints the token and the entry to paste under `auth.tokens` in the configuration file. After pasting it, run `sudo systemctl restart skill-wiki-mcp` and give the printed token to the client. The token is shown only once.

- Roles: `reader` < `contributor` < `editor` < `reviewer` < `publisher` < `admin`
- `-workspaces '*'` grants every workspace; `-projects alpha,beta` limits the token to those projects.

## Tokens and hashes

| | Where it goes |
|---|---|
| Token | The client (`Authorization: Bearer <token>`, Web UI login) |
| Hash (SHA-256 of the token) | `token_hash` in the server's configuration file |

A token cannot be recovered from its hash. If you lose a token, create a new one (`skill-wiki-mcp token`, replace `token_hash`, restart). To check that a token matches a hash, run `printf '%s' '<token>' | sha256sum`.

## Upgrading

Install the new package over the old one with `sudo apt install ./skill-wiki-mcp_<version>_amd64.deb`. A running service is restarted, and the database is migrated at startup. Back up `/var/lib/skill-wiki-mcp` first ([backup-restore.md](backup-restore.md)).

An edited configuration file is kept. When the packaged configuration file has changed, `apt` asks which one to use. Keep the default (N) to keep your current configuration.
