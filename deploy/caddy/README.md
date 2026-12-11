# Caddy + `skill-wiki-mcp` デプロイセット

社内サーバーや Tailscale / Headscale 環境に、`skill-wiki-mcp` とリバースプロキシ **Caddy**（HTTPS・SSE ストリーム対応 `flush_interval -1` 設定済み）をまとめてデプロイするためのセットです。

---

## パターン A: Docker Compose で 1発起動（最速・おすすめ）

### 1. 設定ファイルを用意
```bash
cd deploy/caddy
cp ../config.example.yaml config.yaml
# /var/lib/skill-wiki-mcp を /data に変更し、auth.tokens の token_hash を設定してください
sed -i 's|/var/lib/skill-wiki-mcp|/data|g' config.yaml
```

トークンハッシュの生成例：
```bash
printf '%s' 'YOUR_SECRET_TOKEN' | sha256sum
```

### 2. 起動
* **HTTP（`:80` / Tailscale 内など）で起動する場合**:
  ```bash
  docker compose up -d --build
  ```
* **独自ドメイン（自動 HTTPS / Let's Encrypt）で起動する場合**:
  ```bash
  SKILL_WIKI_DOMAIN=skill-wiki.example.com docker compose up -d --build
  ```

### 3. 疎通確認
```bash
curl http://localhost/healthz
# => {"status":"ok"}
```

---

## パターン B: Ubuntu サーバーに直接インストール（systemd + Caddy）

Docker を使わず Ubuntu 上へ直接配置する場合：

```bash
# HTTP (:80) で動かす場合
sudo bash deploy/caddy/setup-ubuntu-caddy.sh

# 独自ドメイン（自動 HTTPS）で動かす場合
sudo bash deploy/caddy/setup-ubuntu-caddy.sh skill-wiki.example.com
```

実行後、`/etc/skill-wiki-mcp/config.yaml` にトークンハッシュを設定して再起動します：
```bash
sudo nano /etc/skill-wiki-mcp/config.yaml
sudo systemctl restart skill-wiki-mcp
```

---

## 社内自己署名 HTTPS (`tls internal`) を使いたい場合

社内 DNS 名（例: `skill-wiki.internal`）で HTTPS 化したい場合は、[Caddyfile](Caddyfile) に `tls internal` を 1 行追加してください：

```caddyfile
skill-wiki.internal {
	tls internal
	reverse_proxy skill-wiki-mcp:8080 {
		flush_interval -1
	}
}
```
