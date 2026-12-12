# セットアップ手順（Ubuntu / .deb）

`systemctl status skill-wiki-mcp` の `Docs:` 行はこのファイルを指します。設定の不備で起動に失敗したときは、`systemctl status` と `journalctl -u skill-wiki-mcp` に、次に何をすればよいかを `setup:` で始まる行で出します。

## 1. トークンを作る

```bash
TOKEN=$(openssl rand -hex 32); echo "$TOKEN"   # クライアントに設定する値。控えておく
printf '%s' "$TOKEN" | sha256sum               # 設定ファイルに書く値（64桁の16進数）
```

## 2. 設定ファイルを編集する

```bash
sudoedit /etc/skill-wiki-mcp/config.yaml
```

- `auth.tokens` の `token_hash` に手順1のハッシュを書きます。`REPLACE_WITH_SHA256_HEX` が残っていると起動しません。使わないトークンは項目ごと消してください。
- `server.listen_addr` の既定は `127.0.0.1:8080` です。ほかのプログラムがこのポートを使っているときは、`127.0.0.1:8090` などに変えます。使っているプログラムは `sudo ss -ltnp 'sport = :8080'` で分かります。
- Tailscale / Headscale から使うときは、`listen_addr` をその IP にします。インターネットに直接公開しないでください。

## 3. 起動する

```bash
sudo systemctl enable --now skill-wiki-mcp
systemctl status skill-wiki-mcp
curl -s http://127.0.0.1:8080/healthz    # ポートを変えたときはその番号
```

設定の不備で失敗したサービスは再起動を繰り返しません。直したら `sudo systemctl restart skill-wiki-mcp` を実行してください。

## 4. MCP クライアントに追加する

Claude Code の例:

```bash
claude mcp add --transport http skill-wiki http://127.0.0.1:8080/mcp \
  --header "Authorization: Bearer $TOKEN"
```

そのほかのクライアントは `/usr/share/skill-wiki-mcp/mcp-clients/README.md` を参照してください。エージェントに Skill を入れるには `skill-wiki-mcp bootstrap-skills -dir <skills ディレクトリ>` を使います。接続を確かめるには、エージェントから `server_capabilities` を呼びます。

## アップグレード

`sudo apt install ./skill-wiki-mcp_<version>_amd64.deb` で上書きします。動いていたサービスは再起動され、起動時にデータベースが移行されます。前もって `/var/lib/skill-wiki-mcp` をバックアップしてください（[backup-restore.md](backup-restore.md)）。
