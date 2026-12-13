# セットアップ手順（Ubuntu / .deb）

`systemctl status skill-wiki-mcp` の `Docs:` 行はこのファイルを指します。設定の不備で起動に失敗したときは、`systemctl status` と `journalctl -u skill-wiki-mcp` に、次に何をすればよいかを `setup:` で始まる行で出します（行が切れるときは `systemctl status skill-wiki-mcp -l --no-pager`）。

## 1. インストールする

```bash
sudo apt install ./skill-wiki-mcp_<version>_amd64.deb
```

新規インストールでは、管理者（admin）のトークンが自動で作られます。設定ファイルにはそのハッシュが書き込まれ、トークン自体は root だけが読めるファイルに入ります。

```bash
sudo cat /etc/skill-wiki-mcp/admin-token     # MCP クライアントに設定する値
```

トークンを手で作る必要はありません。

## 2. ポートを確かめる（必要なときだけ）

既定のポートは `127.0.0.1:8080` です。ほかのプログラムが使っているときは変えてください。

```bash
sudo ss -ltnp 'sport = :8080'                # 何か表示されたら使用中
sudoedit /etc/skill-wiki-mcp/config.yaml     # server.listen_addr を "127.0.0.1:8090" などに
```

Tailscale / Headscale から使うときは、`listen_addr` をその IP にします。インターネットに直接公開しないでください。

## 3. 起動する

```bash
sudo systemctl enable --now skill-wiki-mcp
systemctl status skill-wiki-mcp
curl -s http://127.0.0.1:8080/healthz    # ポートを変えたときはその番号
```

動いているバージョンは `skill-wiki-mcp -version` か、起動ログの `"version"` で分かります。

設定の不備で失敗したサービスは再起動を繰り返しません。直したら `sudo systemctl restart skill-wiki-mcp` を実行してください。

## 4. MCP クライアントに追加する

Claude Code の例:

```bash
claude mcp add -s user --transport http skill-wiki http://127.0.0.1:8080/mcp \
  --header "Authorization: Bearer $(sudo cat /etc/skill-wiki-mcp/admin-token)"
```

`-s user` を付けると、どのディレクトリで Claude Code を開いても使えます（付けないと、そのディレクトリ専用の local scope になります）。そのほかのクライアントは `/usr/share/skill-wiki-mcp/mcp-clients/README.md` を参照してください。エージェントに Skill を入れるには `skill-wiki-mcp bootstrap-skills -dir <skills ディレクトリ>` を使います。接続を確かめるには、エージェントから `server_capabilities` を呼びます。Web UI は `http://127.0.0.1:8080/ui` で、`/ui/login` からトークンでログインします。

## トークンを増やす

エージェントごとに権限を分けたいときは、トークンを追加します。

```bash
skill-wiki-mcp token -id hermes -role editor -workspaces default,personal
```

トークンと、設定ファイルの `auth.tokens` に貼り付ける行がまとめて表示されます。貼り付けたら `sudo systemctl restart skill-wiki-mcp` を実行し、表示されたトークンをクライアントに設定します。トークンは一度しか表示されません。

- ロール: `reader` < `contributor` < `editor` < `reviewer` < `publisher` < `admin`
- `-workspaces '*'` ですべての Workspace、`-projects alpha,beta` でプロジェクトを絞ります。

## トークンとハッシュ

| | 置く場所 |
|---|---|
| トークン | クライアント側（`Authorization: Bearer <トークン>`、Web UI のログイン） |
| ハッシュ（トークンの SHA-256） | サーバーの設定ファイルの `token_hash` |

ハッシュからトークンは戻せません。トークンを失くしたら作り直してください（`skill-wiki-mcp token` で作り、`token_hash` を書き換えて再起動）。トークンとハッシュが合っているかは `printf '%s' '<トークン>' | sha256sum` で確かめられます。

## アップグレード

`sudo apt install ./skill-wiki-mcp_<version>_amd64.deb` で上書きします。動いていたサービスは再起動され、起動時にデータベースが移行されます。前もって `/var/lib/skill-wiki-mcp` をバックアップしてください（[backup-restore.md](backup-restore.md)）。

編集した設定ファイルはそのまま残ります。パッケージ側の設定ファイルが変わったときは、`apt` がどちらを使うか尋ねます。既定（N）で今の設定を残してください。
