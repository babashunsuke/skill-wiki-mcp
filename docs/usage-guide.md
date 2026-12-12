# `skill-wiki-mcp` 使い方ガイド

`skill-wiki-mcp` は、複数のプロジェクトや AI エージェント（Hermes、Pi、Kiro など）に散らばった **Agent Skills（`SKILL.md` と関連ファイル）** を一元管理し、Karpathy の **LLM Wiki 方式** に従って知識を体系化・再利用するための MCP サーバーです。

---

## 1. 全体イメージ（3層アーキテクチャ）

サーバー内のデータは Git リポジトリと SQLite で管理され、以下の 3 層に分かれています。

```mermaid
flowchart LR
    A["AIエージェント<br/>(Hermes / Pi / Kiro)"] -->|"1. skill_register<br/>(MCP Streamable HTTP)"| B["Raw Sources<br/>raw/skills/ (原本・不変)"]
    B -->|"2. ingest_begin -> wiki_create/update -> ingest_commit"| C["Wiki<br/>wiki/ + SCHEMA.md + index.md"]
    C -->|"3. 汎用Skillドラフト生成 & admin承認<br/>(skill_publish)"| D["Published Skills<br/>published/skills/ (公開用)"]
    D -->|"skill_search / skill_get / SEP-2640"| A
```

1. **Raw Sources (`raw/skills/`)**: 取り込んだ `SKILL.md` や `scripts/` を変更せずバージョン単位で保存します。
2. **Wiki (`wiki/`)**: AI エージェントが複数 Skills の知識を統合して作成する横断ナレッジベースです。すべての記事に出典（Skill ID・バージョン）が記録されます。
3. **Published Skills (`published/skills/`)**: Wiki から作られた汎用 Skill のうち、レビュー承認されたものだけが公開されます。

---

## 2. クイックスタート（ローカル起動）

### Step 1: ビルド

```bash
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o skill-wiki-mcp ./cmd/skill-wiki-mcp
```

### Step 2: 認証トークンと設定ファイルの準備

`skill-wiki-mcp` は Bearer Token の SHA-256 ハッシュを設定ファイルに保存します（平文トークンをサーバー設定に残さない設計です）。

```bash
# 1. トークンを決めて SHA-256 ハッシュを生成
export SKILL_WIKI_TOKEN="my-secret-token-change-me"
printf '%s' "$SKILL_WIKI_TOKEN" | sha256sum
```

`config.yaml` を作成します（[deploy/config.example.yaml](../deploy/config.example.yaml) をコピーして編集）：

```yaml
server:
  listen_addr: "127.0.0.1:8080"   # Tailscale利用時はTailscale IPを指定
  data_dir: "./data"
  git_enabled: true

auth:
  allow_anonymous_readonly: false
  tokens:
    - id: "admin-1"
      name: "my-admin"
      token_hash: "<上で生成した64文字のSHA-256ハッシュ>"
      role: "admin"               # readonly / editor / admin
      projects: ["*"]             # ["*"] または ["proj-a", "proj-b"]
```

### Step 3: サーバー起動と疎通確認

```bash
./skill-wiki-mcp -config config.yaml
```

別ターミナルからヘルスチェックを確認します：

```bash
curl http://127.0.0.1:8080/healthz
# => {"status":"ok"}
```

---

## 3. 本番環境（Ubuntu + systemd + Tailscale）への導入

Ubuntu サーバーに常駐サービスとして導入する場合は付属スクリプトを使用できます：

```bash
sudo ./deploy/install.sh
skill-wiki-mcp token -id admin-1 -role admin -workspaces '*' -trusted   # トークンと貼り付ける行を表示
sudo nano /etc/skill-wiki-mcp/config.yaml   # listen_addr や token_hash を設定
sudo systemctl enable --now skill-wiki-mcp
sudo systemctl status skill-wiki-mcp
```

`.deb` の場合は、インストール時に admin のトークンが自動で作られます（`/etc/skill-wiki-mcp/admin-token`）。手順は [SETUP.md](SETUP.md) にあります。`systemctl status` の `Docs:` 行にもこのファイルが表示されます。`token_hash` が初期値のまま、ポートが使用中、設定ファイルがない、といった設定の不備で起動に失敗すると、サービスは再起動を繰り返さずに終了コード 78 で止まり、`systemctl status` の最後に直し方を `setup:` で始まる行で表示します。

> [!TIP]
> セキュリティ上、インターネットへの直接公開は避け、Tailscale / Headscale 経由のプライベート IP にバインドすることを推奨します。

---

## 4. AI エージェント（Hermes / Pi / Kiro）からの接続

### MCP クライアント設定

クライアント側の MCP 設定に Streamable HTTP エンドポイントと Bearer Token を登録します。

```json
{
  "mcpServers": {
    "skill-wiki": {
      "type": "http",
      "url": "http://127.0.0.1:8080/mcp",
      "headers": {
        "Authorization": "Bearer ${SKILL_WIKI_TOKEN}"
      }
    }
  }
}
```

### エージェント用メタ Skill の導入（推奨）

Bootstrap Skills をエージェントのスキルディレクトリ（`.agents/skills/`、`.claude/skills/`、`.pi/skills/`、`.kiro/skills/` 等）に置いておくと、AI エージェントが手順を迷わず実行できます。バイナリに含まれているので、次のコマンドで展開できます。

```bash
./skill-wiki-mcp bootstrap-skills -dir .claude/skills
```

- [skill-wiki-context](../bootstrap-skills/skill-wiki-context/SKILL.md): 作業開始時に方針・事前準備・必要な知識を取得する
- [skill-wiki-discovery](../bootstrap-skills/skill-wiki-discovery/SKILL.md): 必要な Skill を段階的に検索・取得する
- [skill-wiki-tool-preparation](../bootstrap-skills/skill-wiki-tool-preparation/SKILL.md): 他の MCP ツールを使う前の確認
- [skill-wiki-experience](../bootstrap-skills/skill-wiki-experience/SKILL.md): 作業経験の登録
- [skill-wiki-ingest](../bootstrap-skills/skill-wiki-ingest/SKILL.md): ローカルの `SKILL.md` の登録と Wiki 化（管理担当向け）
- [skill-wiki-maintenance](../bootstrap-skills/skill-wiki-maintenance/SKILL.md): Wiki の整合性検査と改善（管理担当向け）
- [semantic-context-resolution](../bootstrap-skills/semantic-context-resolution/SKILL.md): グラフを使ったコンテキスト解決
- [knowledge-graph-query](../bootstrap-skills/knowledge-graph-query/SKILL.md): 技術・Skill・ツール・障害の関係を調べる
- [ontology-discovery](../bootstrap-skills/ontology-discovery/SKILL.md): 使うべきクラス・プロパティを探す
- [ontology-ingest](../bootstrap-skills/ontology-ingest/SKILL.md): 記事や Skill から事実を抽出して提案する（整備担当向け）
- [ontology-maintenance](../bootstrap-skills/ontology-maintenance/SKILL.md): オントロジーの提案・レビュー・公開と品質検査（整備担当向け）

同じ Skill はサーバー起動時に `default` Workspace の `skill-wiki` プロジェクトにも登録・公開されます。詳しくは [AGENT_INTEGRATION.md](AGENT_INTEGRATION.md) を参照してください。

---

## 5. 基本的な使い方（エージェントへの指示例）

### ① プロジェクト内の Skills を登録する
AI エージェントに次のように指示します：
> 「このリポジトリの `.agents/skills/` と `.claude/skills/` にある Skill を `skill-wiki` にプロジェクト名 `my-app` で登録して」

エージェントは内部で `skill_register` を呼び出し、`SKILL.md` と `scripts/`・`references/` などをサーバーへ転送します（秘密鍵や API キーが含まれている場合は自動でブロックされます）。

### ② 蓄積された知識を Wiki 化する
> 「登録した `my-app` の Skills を調査して、`skill-wiki` の Wiki に統合して」

エージェントは以下のトランザクション手順で安全に Wiki を更新します：
1. `ingest_begin` でセッション開始＆`SCHEMA.md` ルールを取得
2. `ingest_context` で対象 Skill と関連する既存 Wiki を取得
3. `wiki_create` / `wiki_update` で記事をステージング（この時点では本番未反映）
4. `ingest_commit` で一括反映＆Git コミット（途中中断時は `ingest_abort` でロールバック）

### ③ 別のプロジェクトから検索・再利用する
> 「`systemd` のデプロイ手順について `skill-wiki` から検索して教えて」

エージェントは `skill_search` / `wiki_search` で概要だけを先に確認し、必要なものだけ `skill_get` / `wiki_read` / `skill_read_file` で読み込みます（コンテキスト消費を抑える設計）。

### ④ バージョン更新・公開・ロールバック
- **新バージョン登録**: `editor` 権限で `skill_update`（旧バージョンは `raw/` に保持）
- **公開承認**: `admin` 権限で `skill_publish`（`target_status: "published"` にすると `published/skills/` へ公開）
- **切り戻し**: `admin` 権限で `skill_rollback`

---

## 6. Web 管理画面 (`/ui`)

ブラウザ（または `Authorization: Bearer <token>` ヘッダを付与できるツール）から以下の管理画面にアクセスできます：

| パス | 機能 |
| :--- | :--- |
| `/ui` | サーバー稼働状況、Git コミット、プロジェクト/カテゴリー別件数、レビュー待ちドラフト |
| `/ui/skills` | Skills 一覧・全文検索・プロジェクト/カテゴリー絞り込み |
| `/ui/skills/{id}` | `SKILL.md` 閲覧、登録元確認、バージョン履歴、公開/非公開切替（`admin`） |
| `/ui/wiki` | Wiki 記事検索・一覧 |
| `/ui/wiki/{slug}` | Wiki 記事閲覧、出典 Skill リンク、関連記事リンク。default 以外の Workspace は `?workspace=`。同じ slug が読める複数の Workspace にあれば選択画面を出す |
| `/ui/conflicts` | 矛盾（コンフリクト）やリンク切れ等の整合性チェック結果 |

---

## 7. 権限（RBAC）早見表

| ロール | 検索・閲覧 (`skill_search`, `wiki_read` 等) | 登録・Wiki化 (`skill_register`, `ingest_*` 等) | 公開・ロールバック (`skill_publish`, `skill_rollback`) |
| :--- | :---: | :---: | :---: |
| `readonly` | ○（許可プロジェクトのみ） | × | × |
| `editor` | ○（許可プロジェクトのみ） | ○（許可プロジェクトのみ） | × |
| `admin` | ○（許可プロジェクトのみ） | ○（許可プロジェクトのみ） | ○ |
