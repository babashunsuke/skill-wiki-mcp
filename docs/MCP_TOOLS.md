# MCP_TOOLS

全70ツール。**`tools/list` にはトークンの最大ロールで使えるツールだけが出ます。** reader は読み取り系の40ツールだけを見ます。各ツールは呼び出し時にも、対象の Workspace / Project に対する権限を検査します。

ロール: `reader`(=`readonly`) < `contributor` < `editor` < `reviewer` < `publisher` < `admin`

## 推奨フロー（小規模 LLM 向け）

1. `context_resolve` … 作業開始時に必ず呼ぶ。方針・事前準備・Skill・Wiki・経験を理由付きで返す
2. `skill_get` … 必要な Skill だけを読む
3. `skill_resolve_for_tool` → `prerequisite_ack` … 他の MCP ツールを使う前
4. `experience_register` … 作業後

ほかのツールは必要になってから使えば十分です。

## Workspace 管理

| ツール | ロール | 説明 |
|---|---|---|
| `workspace_list` | reader | 見える Workspace と件数 |
| `workspace_get` | reader | Workspace とプロジェクト一覧 |
| `workspace_create` | admin | 作成（`require_trusted_agent`、`projects`） |
| `workspace_update` | admin | 説明・信頼要件の変更、プロジェクト追加 |

## Knowledge Domain 管理

| ツール | ロール | 説明 |
|---|---|---|
| `domain_list` | reader | ドメインのツリー（`parent_id`）、別名、関連、見える Skill の件数 |
| `domain_get` | reader | ID または別名で取得、子ドメイン |
| `domain_suggest` | reader | 文章からドメインを推定（理由付き） |
| `domain_create` / `domain_update` | editor | 作成・名前変更・移動・別名・関連 |
| `domain_delete` | editor | 削除（子は親へ移動、Skill からはラベルだけが外れる） |
| `domain_merge` | editor | 重複ドメインの統合（旧 ID は別名として残る） |

## Skills 管理

| ツール | ロール | 説明 |
|---|---|---|
| `skill_register` | contributor | 登録。`workspace`、`type`、`domains`、`required`、`priority`、`applies_to`、`tool_bindings`。name / description は frontmatter から補完。同一内容は `already_registered` |
| `skill_list` | reader | 構造化フィルタ: `workspace`、`project`、`domains`（子と別名を含む・複数可）、`type`、`tags`、`required_tool`、`mcp_server`、`related_skill_id`、`related_wiki`、`publish_status`、`version` |
| `skill_search` | reader | 自然文検索（日本語・英語）+ 上記フィルタ。`matched_terms`、`score` 付き |
| `skill_get` | reader | 本文、ドメイン、関連（見えるもののみ）、ツール関連付け、関連 Wiki |
| `skill_read_file` | reader | 関連ファイル |
| `skill_update` | contributor | 新バージョン。承認済みの policy / prerequisite は reviewer 以上だけが更新でき、更新すると承認待ちに戻る |
| `skill_history` | reader | バージョン履歴 |
| `skill_publish` | publisher | 公開状態の変更。published にするときは Agent Skills 形式を検証し、policy / prerequisite は承認済みであることを確認 |
| `skill_rollback` | publisher | 有効バージョンを戻す |
| `skill_classify` | editor | 種別、ドメイン、条件、優先度、有効期間、ツール関連付け、`depends_on` / `related` / `conflicts_with` / `supersedes`（SKILL.md は変更しない） |
| `skill_review` | reviewer | 承認・却下。自分が登録したバージョンは承認できない（admin を除く） |
| `skill_dependencies` | reader | 依存の推移的解決、循環の報告。見えない依存は名前を伏せて件数だけ返す |
| `skill_related` | reader | 明示的な関連、同じドメイン、同じ Wiki での引用 |

## LLM Wiki 管理

| ツール | ロール | 説明 |
|---|---|---|
| `wiki_search` | reader | `workspace`、`domains` での絞り込みに対応 |
| `wiki_read` | reader | 記事。`index.md` / `changelog.md` は呼び出し元の権限で作り直して返す。slug は Workspace ごとに一意で、読める複数の Workspace に同じ slug があるときだけ `workspace` が必要（`wiki_update` / `wiki_related` / `wiki_history` も同じ） |
| `wiki_create` / `wiki_update` | editor | 出典は同じ Workspace の Skill に限る。`domains`、`note` |
| `wiki_related` | reader | 関連記事・関連 Skill（見えるもののみ） |
| `wiki_lint` | reader | 壊れたリンク、出典不足、未解決の矛盾、古い参照 |
| `wiki_history` | reader | リビジョン（作成者、メモ、出典、内容ハッシュ） |

## Wiki 化支援

| ツール | ロール | 説明 |
|---|---|---|
| `ingest_begin` | editor | 1つの Workspace の Skill に限る。セッションは開始したトークンのもの |
| `ingest_context` | editor | 対象 Skill と、同じ Workspace の関連記事・index |
| `ingest_commit` / `ingest_abort` | editor | 確定・中止（他人のセッションは admin のみ） |
| `ingest_status` | editor | 状態とステージ済みの記事（中断からの再開用） |

## コンテキスト解決

| ツール | ロール | 説明 |
|---|---|---|
| `context_resolve` | reader | 方針・事前準備（件数で切り捨てない）、Skill、Wiki、経験、`blocked`、`warnings`、`context_id` |
| `skill_resolve` | reader | 作業に合う Skill だけを理由付きで返す（軽量、コンテキストを保存しない） |
| `skill_resolve_for_tool` | reader | MCP サーバー / ツール / 操作に関連付けられた事前準備・方針・手順。`ready`、`missing` |
| `policy_resolve` | reader | 適用される方針（優先度順）、`overridden`、`blocked` |
| `prerequisite_ack` | reader | 事前準備を `retrieved` / `completed` として記録（コンテキスト単位、トークン単位） |

## 経験の蓄積

| ツール | ロール | 説明 |
|---|---|---|
| `experience_register` | contributor | unverified で保存。秘密情報を含むものは拒否 |
| `experience_search` | reader | 自然文検索。状態、種類、ドメイン、Skill で絞り込み |
| `experience_get` | reader | 1件取得（unverified なら注意文付き） |
| `experience_review` | reviewer | `verified` / `rejected` / `incorporated` |

## Ontology（スキーマ）

スキーマは全 Workspace 共通です。スキーマ変更のレビューと公開には `*` Workspace の権限が必要です。詳細は [ONTOLOGY_DESIGN.md](ONTOLOGY_DESIGN.md)。

| ツール | ロール | 説明 |
|---|---|---|
| `ontology_get_schema` | reader | クラス・プロパティ・版。`format: turtle`、`include_domains`（SKOS） |
| `ontology_list_classes` | reader | クラスと祖先・子。`parent`、`query`（日本語・英語） |
| `ontology_list_properties` | reader | domain / range、対称・推移など。`for_class` で主語に使えるものだけ |
| `ontology_list_proposals` | reader | 提案一覧（個体の提案は見える Workspace のものだけ） |
| `ontology_validate` | reader | スキーマ、提案の下書き、`term` の影響分析、`workspace` の事実の検証と重複候補 |
| `ontology_propose` | contributor | `add_class` / `update_class` / `deprecate_class` / `add_property` / `update_property` / `deprecate_property` / `merge_entities` / `add_synonym`。スキーマ変更は `rationale` 必須 |
| `ontology_review` | reviewer | 承認・却下。自分の提案は不可（admin を除く）。スキーマ承認は下書き |
| `ontology_publish` | publisher | 承認済みスキーマ変更を新しい版として公開（移行を含む）。`dry_run`、`rollback_to` |

## Knowledge Graph

読み取りはすべて呼び出し元に見える範囲だけで計算します。関係は参考情報で、認可には使いません。詳細は [KNOWLEDGE_GRAPH_DESIGN.md](KNOWLEDGE_GRAPH_DESIGN.md)。

| ツール | ロール | 説明 |
|---|---|---|
| `graph_search` | reader | 名前・同義語・説明でエンティティを検索。`classes`（サブクラスを含む） |
| `graph_get_entity` | reader | エンティティと入出力の事実（状態、検証、出典、条件） |
| `graph_get_neighbors` | reader | 近傍（深さ 1〜4、件数上限、循環に強い） |
| `graph_find_path` | reader | 2 エンティティ間の最短経路 |
| `graph_query` | reader | トリプルパターン（BGP）。SPARQL ではない |
| `graph_explain` | reader | 事実の来歴、推論結果なら規則と前提の導出木 |
| `graph_export` | reader | Workspace のグラフを Turtle で出力（来歴は PROV-O） |
| `graph_create_entity` | contributor | 事実なしでエンティティを登録（提案）。同名・同義語で互換クラスの既存エンティティがあればそれを返す |
| `graph_update_entity` | editor | ラベル・日本語ラベル・説明・クラス・同義語を編集。ID は変わらず、旧ラベルは同義語に残る。既存の事実を壊すクラス変更は理由付きで拒否。システム由来のエンティティは同義語のみ。`if_updated_at` で楽観ロック |
| `graph_propose_facts` | contributor | 事実を提案。エンティティを再利用、違反は理由付きで拒否、重複は既存を返す |
| `graph_import` | contributor | Turtle を提案として取り込み |
| `graph_review_facts` | reviewer | 事実・エンティティの承認・却下・撤回。推論を再計算。変更が及ぶすべてのプロジェクトで reviewer 権限が必要 |
| `graph_sync` | editor | 既存データからシステムグラフを再構築（通常は不要。変更は次の読み取りで自動的に反映される） |

既存ツールの拡張（すべて省略可能な入力の追加）:
- `context_resolve`: `graph`（既定 true）、`graph_depth`。出力に `graph`（一致エンティティ、関連と経路・理由・出典、互換性）
- `skill_search` / `wiki_search`: `expand_graph`。出力に `graph_related`
- `domain_create` / `domain_update`: `label_en`、`label_ja`（SKOS prefLabel）

## サーバー管理

| ツール | ロール | 説明 |
|---|---|---|
| `server_status` | reader | 稼働状況、件数（見える範囲） |
| `server_capabilities` | reader | サーバーのバージョン（ビルドしたときの `git describe`）、対応仕様、SDK、自分のロールと Workspace、Skill 種別 |
| `project_list` / `category_list` | reader | 互換用 |

## Resources

| URI | 内容 |
|---|---|
| `skill://{project}/{slug}/{path}` | Skill のファイル。公開済みの Skill は公開バージョン、それ以外は有効バージョンを返す |
| `wiki://schema` | SCHEMA.md |
| `wiki://index` | 呼び出し元の権限で作った index |
| `wiki://article/{slug}` | Wiki 記事。読める Workspace のうち1つにしかない slug ならそれを返す。複数にあればエラー |
| `wiki://workspace/{workspace}/article/{slug}` | Workspace を指定した Wiki 記事（slug は Workspace ごとに一意）。`default` 以外の記事の URI はこの形で返す |

## 互換性について

- 既存ツールの名前と入力はすべて維持しています。追加した入力はすべて省略可能です。
- 既存トークン（`workspaces` 未指定）は `default` Workspace だけを見ます。既存データはすべて `default` にあるので、見え方は変わりません。
- **変更点:** ロールより上のツールは `tools/list` に出なくなりました。呼び出すと「unknown tool」になります（以前は権限エラー）。
- **変更点:** `skill_publish` で published にするとき、SKILL.md に Agent Skills 形式の frontmatter（`name` = slug、`description`）が必要になりました。既に公開済みの Skill はそのままです。
- 公開・ロールバックは、以前は admin のみでした。現在は `publisher` 以上で実行できます（admin は引き続き可能）。
