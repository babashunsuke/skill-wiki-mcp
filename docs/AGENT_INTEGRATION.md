# AGENT_INTEGRATION

> **検証状況:** この文書の内容は、どのエージェントについても**実機での接続テストを行っていません（未検証）**。各エージェントのバージョンと公式ドキュメントも、この文書を書いた時点（2026-12-12）では確認できていません。以下の「要確認」の項目は推測で埋めず、確認できたら追記してください。

## 1. どのエージェントにも共通の接続方法

本サーバーは標準の MCP（Streamable HTTP）サーバーです。Streamable HTTP とカスタムヘッダーに対応したクライアントなら接続できます。

- エンドポイント: `http://<host>:8080/mcp`
- ヘッダー: `Authorization: Bearer <token>`
- 接続できたかの確認: `server_capabilities` を呼び、`your_role` と `your_workspaces` を見る

```json
{
  "mcpServers": {
    "skill-wiki": {
      "type": "http",
      "url": "http://127.0.0.1:8080/mcp",
      "headers": { "Authorization": "Bearer ${SKILL_WIKI_TOKEN}" }
    }
  }
}
```

トークンは環境変数やシークレットストアに置き、Git にコミットしないでください。エージェントごとに別のトークンを発行すると、監査ログで区別でき、`trusted_environment` も環境ごとに管理できます。

## 2. Bootstrap Skills の配置（MCP 接続前）

「MCP から Skill を取る方法」を MCP から取る、という循環を避けるため、Bootstrap Skills はバイナリに入っています。

```sh
skill-wiki-mcp bootstrap-skills -list
skill-wiki-mcp bootstrap-skills -dir <エージェントの skills ディレクトリ>
skill-wiki-mcp bootstrap-skills -dir <dir> -only skill-wiki-context,skill-wiki-tool-preparation
```

通常の利用エージェントには `skill-wiki-context`、`skill-wiki-discovery`、`skill-wiki-tool-preparation`、`skill-wiki-experience` の4つで十分です。`skill-wiki-ingest` と `skill-wiki-maintenance` は管理担当のエージェントだけに置いてください。複数の技術にまたがる作業が多い場合は `semantic-context-resolution` と `knowledge-graph-query` を追加します。`ontology-discovery`、`ontology-ingest`、`ontology-maintenance` はグラフを整備する担当向けです（いずれの組み合わせも、実際のエージェントでの動作は**未検証**です）。同じ Skill はサーバーの `skill-wiki` プロジェクトにも登録されるので、更新は `skill_get` で取得できます。

## 3. Skills Extension に対応していないクライアント

`skills/list` に対応していないクライアントでも、独自ツールで同じことができます。

| Skills Extension | 代わりのツール |
|---|---|
| `skills/list` | `skill_list` / `skill_search`（`publish_status: "published"`） |
| `skills/get` | `skill_get` |
| `resources/directory/read` | `skill_get` のファイル一覧 |
| `resources/read` | `skill_read_file`（またはクライアントが対応していれば `resources/read`） |

## 4. ツール使用前の確認（フック）

本サーバーは他の MCP サーバーへの呼び出しを止められません。強制が必要なら、エージェントのツール使用前フックで `skill_resolve_for_tool` を呼び、`ready: false` なら止めてください。フックがないエージェントでは、Bootstrap Skill `skill-wiki-tool-preparation` による指示だけになります（強制力はありません）。

## 5. エージェント別

### Hermes

| 項目 | 状況 |
|---|---|
| MCP 接続方法 | 要確認（未検証） |
| ローカル Skill の配置場所 | 要確認（未検証） |
| Skills Extension への対応 | ext-skills の対応クライアント一覧に記載なし（2026-12-12 時点）。未検証 |
| 独自ツールによる代替 | §3 の方法で可能なはず。未検証 |
| 起動時の初期化方法 | 要確認（未検証） |
| ツール使用前フック | 要確認（未検証） |
| 関連ファイルの取得・配置 | `skill_read_file` で取得し、ローカルに保存。未検証 |

### Pi

| 項目 | 状況 |
|---|---|
| MCP 接続方法 | 要確認（未検証） |
| ローカル Skill の配置場所 | 既存文書では `.pi/skills/` と記載。要確認（未検証） |
| Skills Extension への対応 | ext-skills の対応クライアント一覧に記載なし（2026-12-12 時点）。未検証 |
| 独自ツールによる代替 | §3 の方法で可能なはず。未検証 |
| 起動時の初期化方法 | 要確認（未検証） |
| ツール使用前フック | 要確認（未検証） |
| 関連ファイルの取得・配置 | `skill_read_file` で取得し、ローカルに保存。未検証 |

### Kiro

| 項目 | 状況 |
|---|---|
| MCP 接続方法 | 要確認（未検証） |
| ローカル Skill の配置場所 | 既存文書では `.kiro/skills/` と記載。要確認（未検証） |
| Skills Extension への対応 | ext-skills の対応クライアント一覧で対応の記載なし（2026-12-12 時点）。未検証 |
| 独自ツールによる代替 | §3 の方法で可能なはず。未検証 |
| 起動時の初期化方法 | 要確認（未検証） |
| ツール使用前フック | 要確認（未検証） |
| 関連ファイルの取得・配置 | `skill_read_file` で取得し、ローカルに保存。未検証 |

### Claude Code / Codex

ext-skills の対応クライアント一覧では、Claude Code に Skills Extension 対応の記載はありません（2026-12-12 時点）。Skill の配置場所とフックの仕様は公式ドキュメントで確認してください。

- **Claude Code の MCP 接続は確認済み**（2026-12-13）。`claude mcp add -s user --transport http skill-wiki http://<host>:<port>/mcp --header "Authorization: Bearer <token>"` で登録し、ツールの呼び出し（一覧・登録・検索・公開）ができた。`-s user` を付けないと、そのディレクトリ専用（local scope）になる。
- Bootstrap Skill の配置、起動時の初期化、ツール使用前フックは未検証。
- Codex は未検証。

## 6. 小規模なローカル LLM

- reader には読み取り系の40ツールだけが見えます。それでも多い場合は、`context_resolve` → `skill_get` → `skill_resolve_for_tool` → `prerequisite_ack` → `experience_register` だけを使うよう Bootstrap Skill で指示してください。
- 結果には理由（`reasons`、`matched_terms`）と次の手順（`next`）が付いているので、判断しやすくなっています。
- **小規模なローカル LLM での Skill 検索・ツール選択・Context Resolver の精度は未検証です**（[TEST_REPORT.md](TEST_REPORT.md)）。

## 7. 検証の手順（未実施）

各エージェントで次を確認し、結果をこの文書と TEST_REPORT.md に記録してください。

1. エージェント名とバージョン、参照した公式ドキュメントの URL
2. `server_capabilities` が呼べること
3. `context_resolve` → `skill_get` の流れが自然に使われること
4. Skills Extension（対応していれば）で公開 Skill が見えること
5. ツール使用前フック（あれば）で `skill_resolve_for_tool` を呼べること
6. reader トークンで書き込み系ツールが見えないこと
