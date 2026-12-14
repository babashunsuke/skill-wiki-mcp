# Caddy + `skill-wiki-mcp` deployment kit

A kit for deploying `skill-wiki-mcp` together with the reverse proxy **Caddy** (HTTPS, with `flush_interval -1` set for SSE streams) on an internal server or in a Tailscale / Headscale environment.

---

## Option A: one command with Docker Compose (fastest, recommended)

### 1. Prepare the configuration file
```bash
cd deploy/caddy
cp ../config.example.yaml config.yaml
# Change /var/lib/skill-wiki-mcp to /data and set token_hash under auth.tokens
sed -i 's|/var/lib/skill-wiki-mcp|/data|g' config.yaml
```

To create a token and its hash:
```bash
go run ./cmd/skill-wiki-mcp token -id admin-1 -role admin -workspaces '*' -trusted
# or, for a token you already have:
printf '%s' 'YOUR_SECRET_TOKEN' | sha256sum
```

### 2. Start
* **Over HTTP (`:80`, e.g. inside Tailscale)**:
  ```bash
  docker compose up -d --build
  ```
* **With your own domain (automatic HTTPS / Let's Encrypt)**:
  ```bash
  SKILL_WIKI_DOMAIN=skill-wiki.example.com docker compose up -d --build
  ```

### 3. Check
```bash
curl http://localhost/healthz
# => {"status":"ok"}
```

---

## Option B: install directly on an Ubuntu server (systemd + Caddy)

To install directly on Ubuntu without Docker:

```bash
# Run over HTTP (:80)
sudo bash deploy/caddy/setup-ubuntu-caddy.sh

# Run with your own domain (automatic HTTPS)
sudo bash deploy/caddy/setup-ubuntu-caddy.sh skill-wiki.example.com
```

Afterwards, set the token hash in `/etc/skill-wiki-mcp/config.yaml` and restart:
```bash
sudoedit /etc/skill-wiki-mcp/config.yaml
sudo systemctl restart skill-wiki-mcp
```

---

## Internal self-signed HTTPS (`tls internal`)

To serve HTTPS on an internal DNS name (e.g. `skill-wiki.internal`), add one `tls internal` line to the [Caddyfile](Caddyfile):

```caddyfile
skill-wiki.internal {
	tls internal
	reverse_proxy skill-wiki-mcp:8080 {
		flush_interval -1
	}
}
```
