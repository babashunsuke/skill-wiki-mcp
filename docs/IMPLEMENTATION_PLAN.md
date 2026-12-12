# IMPLEMENTATION_PLAN.md — 要件との差分と実装計画

調査日: 2026-12-12 / 対象: v0.5.0 (`main` a437a9a)

## 1. 現状の機能一覧（Phase 0 調査結果）

| 領域 | 実装済み | 主なファイル |
|---|---|---|
| Raw Sources | SKILL.md + 関連ファイルを MCP 経由で受け取り、不変バージョンとして Git 管理リポジトリに保存。SHA-256、秘密情報スキャン、パストラバーサル対策、サイズ制限 | `tools_skill.go`, `storage/`, `security/` |
| Skills 管理 | `skill_register/list/search/get/read_file/update/history/publish/rollback`。楽観ロック (revision) | `tools_skill*.go`, `store/` |
| LLM Wiki | `wiki_search/read/create/update/related/lint`。出典必須、相互リンク、stale 検出、矛盾レコード、index.md / changelog.md 自動生成 | `tools_wiki.go`, `wiki/` |
| Wiki 化支援 | `ingest_begin/context/commit/abort`。ステージングしてから一括確定 | `tools_ingest.go`, `ingest/` |
| 検索 | FTS5 trigram（3文字未満は LIKE）。OpenAI 互換 Embedding による意味検索（任意） | `store/`, `search/` |
| 認証 | Bearer Token (SHA-256)、`readonly/editor/admin`、プロジェクト単位 ACL、監査ログ | `auth/` |
| SEP-2640 | `skills/list`, `skills/get` を HTTP ミドルウェアで処理、`skill://` リソーステンプレート | `sep2640.go`, `resources.go` |
| Web UI | ログイン、Skills/Wiki 一覧、公開切替、矛盾、監査、DB メンテナンス、Wiki 手動統合 | `web/` |
| CLI | `push`（ローカル SKILL.md の一括登録） | `cli/` |
| 運用 | systemd unit、install.sh、Caddy/Docker、バックアップ文書、.deb | `deploy/`, `scripts/` |

## 2. 既存設計の問題点

1. **Wiki にアクセス制御がない。** `wiki_search/read/related` は権限チェックが read のみで、制限付きプロジェクトのスキルから作られた記事も全員に見える。
2. **SEP-2640 実装が Final 仕様と不一致。** エントリ形式（`frontmatter`, `resources[{uri,digest,size}]`）、`sha256:` 形式の digest、必須の `ttlMs` / `cacheScope` / `resultType` がない。公開前のスキルも配信している。ページネーションもない。
3. **分類が単一の `category` 文字列のみ。** 階層、複数所属、別名、統合ができない。
4. **Workspace の概念がない。** 情報分離の単位がプロジェクトだけ。
5. **ポリシー、事前準備、経験、Context Resolver が存在しない。**
6. **検索が自然文に弱い。** クエリ全体を1フレーズとして FTS に渡すため、「Yocto上でGStreamerを使用したRTSP録画」のような作業目的の文は0件になる。
7. **ロールが3種類のみ。** Contributor / Reviewer / Publisher の分離がない。
8. `ingest_status`、`wiki_history`、`skill_dependencies`、`skill_related`、`server_capabilities` がない。
9. Wiki 記事の slug がグローバルに一意（Workspace 間で衝突する）。テーブル再作成が必要なため今回は維持し、既知の制限として記録する。

## 3. 設計方針

### 3.1 Workspace とプロジェクト
- `workspaces` テーブルと `projects(name PK, workspace)` テーブルを追加する。**プロジェクトは必ず1つの Workspace に属する。** これにより既存の `skill://{project}/{slug}/...` URI を変えずに Workspace を導出できる。
- 既存データはすべて `default` Workspace に移行する。
- `skills.workspace` と `wiki_articles.workspace` を追加する（非正規化。Skill のプロジェクトは不変なので整合が崩れない）。
- 別 Workspace の情報は、検索結果、件数、候補、関連情報のいずれにも含めない。存在の有無も漏らさない（権限がない場合は「not found」と同じ応答にする）。

### 3.2 権限（後方互換）
- トークン設定に `workspaces`（既定 `["default"]`）と任意の `grants: [{workspace, role, projects}]` を追加する。
- ロール: `reader`(=`readonly`) < `contributor` < `editor` < `reviewer` < `publisher` < `admin`。
  - contributor: Skill・経験の登録 / editor: Wiki 編集・分類 / reviewer: 承認 / publisher: 公開・ロールバック / admin: Workspace 管理
- 既存の `readonly / editor / admin` はそのまま動く。`workspaces` 未指定のトークンは `default` のみ見えるので、既存データの見え方は変わらない。
- **MCP Tools をロール別に出し分ける。** reader には読み取り系 Tools だけを `tools/list` で返す（コンテキスト消費の削減と誤操作の防止）。

### 3.3 Knowledge Domain
- `domains(id, name, parent_id, description)`、`domain_aliases`、`domain_relations`、`skill_domains`、`wiki_domains` を追加する。
- ドメインは検索・分類用で、**アクセス権限とは無関係**（グローバル）。件数は呼び出し元の権限で絞って返す。
- ファイルは重複保存しない（関連テーブルで多対多）。
- 既存の `category` はそのまま残し、移行時に同名ドメインを作って `skill_domains` に登録する。

### 3.4 Skill 種別とメタデータ
- `skills` に `skill_type`、`priority`、`required`、`applies_to_json`、`expires_at`、`effective_at`、`approval_status`、`approved_by`、`approved_at`、`required_env_json` を追加する。
- 依存・関連 Skill は `skill_relations(skill_id, target_skill_id, relation)`（`depends_on` / `related` / `conflicts_with` / `supersedes`）で管理する。
- MCP ツールとの関連付けは `tool_bindings(skill_id, server, tool, operation)`。ワイルドカード（`*`, `prefix*`）、操作種別（`read/write/delete/*`）に対応する。
- SKILL.md 自体は変更しない。独自メタデータはすべて DB 側で持つ（Agent Skills 互換を維持）。

### 3.5 ポリシー
- **ポリシーは `skill_type = policy` の Skill として扱う。** バージョン管理、履歴、出典、ファイル管理を再利用できる。
- `approval_status = approved` かつ発効日〜有効期限内のものだけを「適用ポリシー」とする。
- 承認済みポリシーの `skill_update` には reviewer 以上が必要。新バージョン登録時は承認が `pending` に戻る。
- `required` のポリシーが承認待ち・期限切れの場合は `blocked: true` と理由を返す。
- `conflicts_with` 関係にある2つのポリシーが同時に適用される場合は `conflicts` として報告し、`blocked: true` にする（自動解釈しない）。

### 3.6 Context Resolver
- `context_resolve`: 作業目的、Workspace、プロジェクト、ドメイン、ツールを受け取り、Progressive Disclosure 形式（名前、説明、関連度、理由、URI）で返す。
- **必須ポリシーと必須の事前準備は `max_results` の対象外**（必ず含める）。
- 状態はサーバーのグローバル状態にしない。`contexts` テーブルに `context_id` 単位で保存し、作業途中のドメイン追加は `context_id` を渡して行う。
- 自然文はスクリプト境界（英数字 / カタカナ / 漢字 / ひらがな）で分割し、ひらがな（助詞など）を除いた語の重み付き OR で採点する。日本語・英語混在の作業目的に対応する。

### 3.7 事前準備
- `skill_resolve_for_tool(server, tool, operation)`: 該当する prerequisite / policy を返す。
- `prerequisite_ack`: 「取得しただけ (`retrieved`)」と「完了した (`completed`)」を区別して記録する（`context_id` 単位）。
- 本サービスは他の MCP サーバーへの呼び出しを強制制御しない。強制が必要な場合はエージェントのフックや MCP Gateway と連携する前提を文書化する。

### 3.8 経験
- `experiences` テーブル + FTS。状態 `unverified → verified / rejected → incorporated`。
- 未検証の経験は Context Resolver の通常結果に含めない（件数のみ返す）。正式な Wiki への反映は既存の ingest / wiki_update で行う。

### 3.9 SEP-2640
- Final 仕様（ext-skills Beta spec、基本プロトコル `2026-07-28`）に合わせてエントリ形式を修正し、`ttlMs` / `cacheScope` / `resultType`、カーソルページネーション、`resources/directory/read`（`directoryRead: true`）を実装する。
- 配信対象は **アクセス権限のある公開済み (`published`) Skill のみ**。
- カテゴリーや Context ID は仕様を改変せず、独自 Tools（`context_resolve` など）で補完する。

### 3.10 正本の定義
- **Raw / Published Skills のファイル: Git リポジトリが正本**（DB は SHA-256 とメタデータを持つ）。
- **Wiki 本文: Git リポジトリの Markdown が正本**。DB は検索インデックス、関連、リビジョンを持つ。
- **管理メタデータ（Workspace、ドメイン、種別、承認、関係、経験）: SQLite が正本**。
- 不整合は `wiki_lint` と Web UI の再インデックスで検出・修復する。

## 4. マイグレーション

`migrations/003_knowledge.sql`（追加のみ。既存テーブルは `ALTER TABLE ADD COLUMN` で拡張し、既存データは `default` Workspace に移す）。詳細は `DATABASE_SCHEMA.md`。

## 5. 段階的な実装計画と優先順位

| Phase | 内容 | 優先度 | 今回 |
|---|---|---|---|
| 1 | Workspace、プロジェクト、権限、Wiki の ACL、ドメイン、種別、メタデータ、日本語検索の改善 | 最優先（情報漏えい対策を含む） | 実装 |
| 2 | Context Resolver、ポリシー、事前準備、依存関係（循環検出）、承認 | 高 | 実装 |
| 3 | SEP-2640 準拠修正、`server_capabilities` | 高 | 実装 |
| 4 | 経験、`wiki_history`、`ingest_status`、公開前の Agent Skills 形式検証 | 中 | 実装 |
| 5 | Bootstrap Skills、エージェント連携文書 | 中 | 実装（エージェント固有機能は未検証と明記） |
| 6 | Web UI 拡張（Workspace、ドメイン、種別、ポリシー、事前準備、経験） | 中 | 実装 |

## 6. 実施結果（2026-12-12）

Phase 1〜6 をすべて実装しました。テスト結果は [TEST_REPORT.md](TEST_REPORT.md) を参照してください。成果物:

- 設計・仕様: [ARCHITECTURE.md](ARCHITECTURE.md)、[MCP_TOOLS.md](MCP_TOOLS.md)、[DATABASE_SCHEMA.md](DATABASE_SCHEMA.md)、[SECURITY.md](SECURITY.md)、[SKILLS_EXTENSION.md](SKILLS_EXTENSION.md)、[WIKI_SCHEMA.md](WIKI_SCHEMA.md)、[AGENT_INTEGRATION.md](AGENT_INTEGRATION.md)
- Bootstrap Skills: `bootstrap-skills/`（6件。既存の `skills/skill-wiki-ingest` は移動、`skills/skill-wiki-search` は `skill-wiki-discovery` に改名）
- サンプル設定: `deploy/config.example.yaml`（workspaces、grants、trusted_environment、disable_bootstrap_skills）

計画からの変更・追加:
- `skill_resolve`（軽量版。コンテキストを保存しない）、`domain_suggest`、`domain_delete`、`skill_classify`、`skill_review` を追加しました。
- `skills.published_version` を追加しました。更新しても再公開するまで、標準クライアントには公開済みのバージョンを配信します。
- ingest セッションを Workspace と開始トークンに結び付けました。
- Skills Extension の `cacheScope` は `private` にしました（結果が権限で変わるため）。

## 7. 今回対象外（既知の制限）
- ~~Wiki slug のグローバル一意性（§2-9）~~ → migration 006 で Workspace ごとの一意性に変更済み。
- サーバー側 LLM による自動 Wiki 化（オプション扱い）。
- Hermes / Pi / Kiro との実機接続テスト。実環境がないため **未検証** として扱う。
- 小規模ローカル LLM でのツール選択精度の検証（未検証）。

---

# Ontology / Knowledge Graph 拡張（2026-12-12）

## 8. 既存実装の調査結果

| 既存の仕組み | Ontology / Graph との対応 | 方針 |
|---|---|---|
| `domains`（親子、別名、関連） | SKOS の Concept / ConceptScheme（`broader`、`altLabel`、`related`） | ID を維持したまま SKOS として出力。`label_en` / `label_ja` を追加 |
| `skills.skill_type` | クラス（Skill / Policy / Prerequisite / Workflow） | システムグラフでクラスに写す |
| `skill_relations` | `swo:dependsOn` / `relatedTo` / `conflictsWith` / `supersedes` | 既存の循環検査は維持し、グラフ側にも写す |
| `tool_bindings` | MCPServer / MCPTool と `governedBy` / `requiresBefore` | 具体的なサーバー・ツールだけを写す |
| `wiki_sources` / `wiki_links` | `prov:wasDerivedFrom` / `swo:relatedTo` | 写す |
| `experiences` | `swo:Experience`、`swo:about` | 写す |
| ACL（`store.ACL`、`access.ACL`） | グラフの可視範囲 | すべての読み取りを ACL 済みの `GraphView` 上で計算 |
| `resolveGoverned` | ポリシーの明示評価 | 変更しない。グラフは参考情報としてだけ加える |
| 検索（`ExtractTerms`） | エンティティ検索 | 同じ語分割を使う |

既存の問題点（グラフ化で考慮したもの）:
- 関係は Skill 同士しか表せず、技術・ハードウェア・障害などを主語にできない。
- 来歴は Wiki → Skill の出典だけで、条件（版・ハードウェア）や有効期間を持てない。
- 分類（ドメイン）と「種類」を区別する仕組みがない。

## 9. 段階的な実装計画

| Phase | 内容 | 今回 |
|---|---|---|
| 1 | 調査、オントロジー表（クラス・プロパティ・階層）、初期語彙、SKOS ラベル | 実装 |
| 2 | Knowledge Graph（エンティティ・事実・来歴）、提案とレビュー、既存データのグラフ化、同義語・重複 | 実装 |
| 3 | Semantic Context Resolver（`context_resolve` の `graph`、`skill_search` / `wiki_search` の `expand_graph`） | 実装 |
| 4 | Turtle 入出力、SHACL 風の検証、PROV-O による来歴出力 | 実装 |
| 5 | 推論（OWL 2 RL 規則のサブセット）、BGP クエリ、`GraphBackend` / `Reasoner` の抽象化 | 実装（完全な OWL 推論・SPARQL・外部ストア接続は対象外） |
| 6 | Web UI（オントロジー、グラフ検索、エンティティ、来歴・推論の説明、レビュー、重複・矛盾）、ガバナンス（版管理、廃止、移行、ロールバック、影響分析）、Bootstrap Skills 5件 | 実装 |

各 Phase で `go vet ./...` と `go test -race -count=1 ./...` を実行し、既存テストが変更なしで通ることを確認した。

## 10. 成果物

- 設計: [ONTOLOGY_DESIGN.md](ONTOLOGY_DESIGN.md)、[KNOWLEDGE_GRAPH_DESIGN.md](KNOWLEDGE_GRAPH_DESIGN.md)
- マイグレーション: `migrations/004_ontology.sql`（追加のみ）
- パッケージ: `internal/rdf`（Turtle 読み書き）、`internal/ontology`（スキーマ、推論、検証。ストレージ非依存）、`internal/store/ontology_store.go`・`graph_*.go`
- MCP ツール 19 件（[MCP_TOOLS.md](MCP_TOOLS.md)）
- Web UI: `/ui/ontology`、`/ui/ontology.ttl`、`/ui/graph`、`/ui/graph/entity`、`/ui/graph/fact`、`/ui/graph/review`
- Bootstrap Skills: `ontology-discovery`、`ontology-ingest`、`ontology-maintenance`、`knowledge-graph-query`、`semantic-context-resolution`

## 11. 既知の制限

- 推論は対称・推移・逆プロパティのみ。クラス推論（`rdfs:domain` からの型推論など）は行わない（検証で不一致を報告する方針）。
- `graph_query` は BGP のみで SPARQL ではない。SPARQL エンドポイントは提供しない。
- 検証は SHACL 風であり、SHACL の Shapes グラフは読まない。
- SKOS は出力のみ。Turtle からのドメイン取り込みは未実装。
- Turtle の無名空白ノード `[ ]` とコレクション `( )` は読めない。
- グラフは Workspace 単位でメモリに読み込む。数十万件規模では外部ストアが必要。
- ~~システムグラフの同期が最大 10 分遅れる~~ → 解消済み。変更のあった Workspace を次の読み取りの前に作り直す（migration 005）。
- Hermes / Pi / Kiro、小規模ローカル LLM での利用は **未検証**。
