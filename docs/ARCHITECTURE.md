# ARCHITECTURE

skill-wiki-mcp は、AI エージェントの Agent Skills を集約・Wiki 化し、作業目的に合わせて必要な知識だけを MCP で返すサーバーです。単一の Go バイナリで動きます（CGO なし、SQLite 内蔵）。

## 1. 構成

```text
AI エージェント (Claude Code / Codex / Hermes / Pi / Kiro ...)
        │  Streamable HTTP + Bearer Token
        ▼
┌────────────────────────────────────────────────────────────────┐
│ /mcp  auth.Middleware → sep2640 middleware → go-sdk handler     │
│        │                    │ skills/list, skills/get,          │
│        │                    │ resources/directory/read          │
│        ▼                    ▼                                   │
│  ロール別 mcp.Server (reader … admin の6種類、tools/list が異なる) │
│        │                                                        │
│  tools_* ── access (ACL: Workspace × Project × Role × 信頼環境) │
│        │                                                        │
│  store (SQLite: メタデータ、FTS5)    storage (Git: 原典、Wiki)    │
│                                                                 │
│ /ui   html/template + HTMX Web UI（同じ ACL を使用）             │
└────────────────────────────────────────────────────────────────┘
```

## 2. 知識の層

| 層 | 保存先 | 変更方法 |
|---|---|---|
| Raw Sources（原典） | Git `raw/skills/{project}/{slug}/v{version}/`、`skill_versions`, `skill_files` | 変更不可。新バージョンを追加する |
| LLM Wiki | Git `wiki/{category}/{slug}.md`（default 以外は `workspaces/{workspace}/wiki/...`）、`wiki_articles`, `wiki_revisions` | `wiki_create/update` または ingest。すべて出典付き |
| Published Skills | Git `published/skills/...`、`skills.published_version` | `skill_publish`（publisher）。Agent Skills 形式を検証 |
| Policies / Prerequisites | `skill_type = policy / prerequisite` の Skill | `skill_review`（reviewer）で承認されたものだけが有効 |
| Experiences | `experiences`, `experiences_fts` | `experience_register` は unverified。reviewer が検証 |
| Ontology | `onto_classes`, `onto_properties`, `onto_versions` | `ontology_propose` → `ontology_review` → `ontology_publish` |
| Knowledge Graph | `graph_entities`, `graph_facts` | 既存データから自動生成（システムグラフ）＋ `graph_propose_facts` → `graph_review_facts`。推論結果は根拠付き |

**正本の方針:** ファイル内容（SKILL.md、関連ファイル、Wiki 本文）の正本は Git です。管理用メタデータ（Workspace、ドメイン、種別、承認、関連、コンテキスト、経験）の正本は SQLite です。SKILL.md は書き換えないので、標準 Agent Skills との互換が保たれます。

## 3. 情報分離

- **Workspace** が分離の単位です。プロジェクトは必ず1つの Workspace に属します（`projects` テーブル）。そのため `skill://{project}/{slug}/{path}` の URI は変わりません。
- すべての読み取りは `access.ACL()` が作る SQL 条件で絞ります。権限のない対象は「存在しない」と同じ応答にします（存在の有無を漏らさない）。
- `require_trusted_agent` の Workspace は、`trusted_environment: true` のトークンにしか見えません（業務情報を未承認の LLM 環境に渡さないため）。
- Wiki 記事は同じ Workspace の Skill しか出典にできません。ingest セッションも1つの Workspace に固定されます。
- `index.md` と `changelog.md` は全 Workspace を含むため、`wiki_read` や `wiki://index` では呼び出し元の権限で毎回作り直して返します。

## 4. ロールと Tools の出し分け

`reader < contributor < editor < reviewer < publisher < admin` の6段階です。サーバー内部ではロールごとに `mcp.Server` を持ち、トークンの最大ロールに応じて切り替えます。そのため reader の `tools/list` には読み取り系の Tools だけが出ます（コンテキスト消費とツール誤選択の削減）。さらに各ハンドラでも、対象の Workspace / Project に対する権限を検査します。

## 5. Context Resolver

```text
context_resolve(task, project, domains?, agent, environment)
  ├─ Workspace を決定（プロジェクト → Workspace、または既定）
  ├─ ドメイン: 指定がなければ task から推定（domain_suggest と同じ処理）
  ├─ policy / prerequisite: applies_to（projects/domains/keywords/agents）、有効期間で判定
  │    ├─ 未承認の required → blocked
  │    ├─ conflicts_with: priority の高い方を採用。同順位なら blocked
  │    └─ supersedes: 置き換えられた方を除外
  ├─ 参照 Skill: ドメイン内を検索 → 足りなければ Workspace 全体（max_results で制限）
  ├─ 依存 Skill（depends_on）を追加、循環を警告
  ├─ Wiki、Experience（unverified は trust で明示）
  └─ contexts テーブルに保存（2時間、トークン単位）→ context_id
```

- 方針と必須の事前準備は `max_results` で切り捨てません。
- コンテキストはサーバー全体の状態にせず、`context_id` ごとに保存します。同じトークンが複数のコンテキストを同時に使えます。
- `skill_resolve_for_tool` は `tool_bindings`（server/tool/operation、ワイルドカード可）で事前準備を探し、`prerequisite_acks` の `completed` で完了を判定します。`retrieved`（読んだだけ）は完了扱いにしません。
- この判定は**助言（advisory）**です。他の MCP サーバーへの呼び出しを本サーバーが止めることはできません。強制が必要なら、エージェントのフックや MCP ゲートウェイで行ってください。

## 6. 検索

- 1語のクエリ: FTS5 trigram のフレーズ検索（bm25）。3文字未満は LIKE。
- 複数語・自然文: `store.ExtractTerms` で語に分けます（英数字 / カタカナ / 漢字 / ひらがなで区切り、ひらがなとストップワードは除外、4文字以上の漢字列は2文字ずつにも分割）。項目ごとの重み（name 5、tags 3、description 3、domain 2、本文 1）に、語の網羅率を掛けて並べます。結果には `matched_terms` が付きます。
- 任意で OpenAI 互換 Embedding による意味検索（hybrid / semantic）を使えます。意味検索の結果も同じ ACL とフィルタで再検査します。

## 7. Skills Extension（SEP-2640）

go-sdk v1.9.1 は Skills Extension に対応していません。未知のメソッド名も拒否します。そのため `skills/list`、`skills/get`、`resources/directory/read` は HTTP ミドルウェアで処理し、ファイルは標準の `resources/read`（`skill://` テンプレート）で返します。詳細は [SKILLS_EXTENSION.md](SKILLS_EXTENSION.md) を参照してください。

## 8. Bootstrap Skills

`bootstrap-skills/` の11の SKILL.md はバイナリに埋め込まれています（オントロジー関連の5件を含む）。

- `skill-wiki-mcp bootstrap-skills -dir .claude/skills` でローカルに展開できます（MCP 接続前に使えるので循環依存がありません）。
- サーバー起動時に `default` Workspace の `skill-wiki` プロジェクトへ登録・公開されます。内容が変わったときだけ新バージョンになります（`server.disable_bootstrap_skills: true` で無効化）。

## 9. Ontology と Knowledge Graph

- オントロジー（RDFS クラス・プロパティ、SKOS ドメイン）とグラフ（S-P-O と来歴）を SQLite に持ちます。詳細は [ONTOLOGY_DESIGN.md](ONTOLOGY_DESIGN.md) と [KNOWLEDGE_GRAPH_DESIGN.md](KNOWLEDGE_GRAPH_DESIGN.md)。
- `context_resolve` はグラフで関連する Skill・記事・互換性を経路と理由付きで加えます。方針・事前準備の判定には使いません。
- ストレージは `store.GraphBackend`、推論は `ontology.Reasoner` で抽象化しています。

## 10. 主なパッケージ

| パッケージ | 役割 |
|---|---|
| `cmd/skill-wiki-mcp` | 起動、`push`、`bootstrap-skills` サブコマンド |
| `internal/auth` | トークン、ロール、Grant、Capability、Web セッション |
| `internal/access` | Principal → `store.ACL`（信頼環境の除外を含む） |
| `internal/store` | SQLite。Skill、Wiki、ドメイン、Workspace、関連、コンテキスト、経験、検索 |
| `internal/storage` | Git リポジトリへのファイル保存 |
| `internal/ingest` | Wiki 化セッション（ステージング → 一括確定） |
| `internal/skillmd` | SKILL.md の frontmatter 解析と Agent Skills 形式の検証 |
| `internal/rdf` | RDF の項とトリプル、Turtle の読み書き（サブセット） |
| `internal/ontology` | スキーマのモデル、推論（OWL 2 RL 規則のサブセット）、検証。ストレージ非依存 |
| `internal/mcpserver` | MCP Tools、Resources、Skills Extension、Bootstrap 同期、Semantic Context |
| `internal/web` | Web UI |
| `bootstrap-skills` | 埋め込み Bootstrap Skills |
| `migrations` | スキーマ（001 初期、002 Embedding、003 知識モデル、004 オントロジーとグラフ） |
