# TEST_REPORT

- 実施日: 2026-12-12
- 対象: v0.5.0 + 知識モデル拡張（Workspace、ドメイン、Context Resolver ほか）
- 環境: Linux amd64、Go 1.26.0
- コマンド: `go vet ./...`、`go test -race -count=1 ./...`
- 結果: **全テスト成功**（22 のトップレベルテスト、`TestDesignKnowledgeModel` 内の 14 のサブテストを含む）。`-race` でデータ競合の検出なし

実際のエージェントや小規模 LLM を使った検証は行っていません。該当する項目は**未検証**と明記し、テスト済みとして扱いません。

## テスト要件との対応

| 要件 | 結果 | テスト |
|---|---|---|
| 既存機能の回帰テスト | 成功 | `TestPhase1EndToEnd`、`TestPhase2WikiAndIngestWorkflow`、`TestPhase3SkillLifecycleAndPublish`、`TestPhase4WebUIAndSEP2640`、`TestSemanticAndHybridSearch`、`TestWebMaintenanceImportExportAndMerge` |
| 複数 Skills の一括登録 | 成功 | `TestPhase1EndToEnd`（1）、`TestBootstrapSkillsSyncAndServe`（6件の登録・公開） |
| 重複登録の防止 | 成功 | `TestPhase1EndToEnd`（3）、`…/duplicate_registration_is_idempotent` |
| 複数カテゴリー（ドメイン）への所属 | 成功 | `…/multiple_domains_and_cross-domain_search` |
| カテゴリー横断検索（子ドメイン・別名を含む） | 成功 | 同上、Web UI のドメイン複数選択（`…/web_UI_pages`） |
| Workspace 間の情報分離 | 成功 | `…/workspace_isolation`（Skill、検索、Wiki、index.md、信頼環境）、`…/per-workspace_grants`、Skills Extension と Web UI の各テスト |
| コンテキストの同時利用 | 成功 | `…/tool_prerequisites_and_context_acknowledgements`（2つのコンテキストを並行して使い、互いに影響しないこと、他トークンから使えないこと） |
| ポリシーの優先適用 | 成功 | `…/policy_priority_and_conflicts`（priority、同順位なら blocked、承認済み方針の変更拒否） |
| 必須ポリシーが取得できない場合 | 成功 | `…/required_policy_that_is_not_approved_blocks_the_context` |
| MCP Tool と prerequisite の関連付け | 成功 | `…/tool_prerequisites_and_context_acknowledgements`（ワイルドカード、操作種別、retrieved と completed の区別） |
| 依存関係の解決 | 成功 | `…/dependencies_and_cycle_detection` |
| 循環依存の検出 | 成功 | 同上（登録時に拒否） |
| 日本語・英語の検索 | 成功 | `TestPhase1EndToEnd`（5）、`…/Japanese_and_English_natural-language_search`（自然文）、`TestExtractTerms` |
| LLM Wiki への知識統合 | 成功 | `TestPhase2WikiAndIngestWorkflow`（2） |
| 矛盾情報の検出 | 成功 | `TestPhase2WikiAndIngestWorkflow`（5） |
| 原典更新時の再取り込み | 一部 | `wiki_lint` による stale の検出は既存テストの範囲。更新後の再 ingest を通しで行うテストはない |
| Wiki 記事の同時更新 | 成功 | `TestPhase2WikiAndIngestWorkflow`（3、楽観ロック） |
| Wiki 化中断時の復旧 | 成功 | `TestPhase2WikiAndIngestWorkflow`（4、abort）。`ingest_status` の専用テストはない |
| Draft と Published の分離 | 成功 | `…/draft_and_published_separation_and_Skills_Extension_conformance`（ドラフトは出ない、更新しても再公開まで公開版を配信） |
| Skills Extension 標準仕様への準拠 | 成功（自前の検査） | 同上（`resultType` / `ttlMs` / `cacheScope`、URI と name の一致、`sha256:` digest、`-32602`、`resources/directory/read`）、`TestPhase4WebUIAndSEP2640` |
| 公開時の Agent Skills 形式の検証 | 成功 | `…/publish_validates_the_Agent_Skills_format`、`TestValidate` |
| 既存 MCP Tools との互換性 | 成功 | 既存テストは入力を変えずに成功。変更点は MCP_TOOLS.md の「互換性について」を参照 |
| 既存 DB からの移行 | 成功 | `TestMigrationUpgradesExistingDatabase`（データ保持、2回適用しても変化なし） |
| Hermes、Pi、Kiro との接続 | **未検証** | 実機がないため未実施（AGENT_INTEGRATION.md） |
| 不正なファイルアクセスの防止 | 成功 | `TestValidateRelativePath`、`TestEnsureNoSymlink`、`TestPhase1EndToEnd`（4） |
| 認証・認可 | 成功 | `TestAuthenticatorMiddleware`、`TestPhase1EndToEnd`（7）、`…/tools_are_filtered_by_role`、承認の分離（自分のバージョンを承認できない） |
| 秘密情報の拒否 | 成功 | `TestScanSecrets`、`TestPhase1EndToEnd`（4）、`…/experiences_start_unverified_and_refuse_secrets` |
| バックアップ・リストア | 一部 | `TestWebMaintenanceImportExportAndMerge`（DB / リポジトリのエクスポート）。復元の通しテストはない |
| 小規模ローカル LLM での精度 | **未検証** | Skill 検索、ツール選択、Context Resolver の精度評価は未実施 |

## 手動確認

- 実バイナリを空のデータディレクトリで起動 → Bootstrap Skills 6件が登録・公開される → `skills/list` が `resultType: complete`、`ttlMs: 60000`、`cacheScope: private` と6件を返すことを確認しました。
- `skill-wiki-mcp bootstrap-skills -list` / `-dir` で展開できること、既存ファイルを `-force` なしでは上書きしないことを確認しました。
- 例示設定 `deploy/config.example.yaml` が読み込めることを確認しました（プレースホルダのハッシュのため起動は意図どおり失敗）。

## 未実施・今後の課題

1. Hermes、Pi、Kiro、Claude Code、Codex での実機接続と Skills Extension の利用
2. 小規模ローカル LLM（例: 7B〜14B クラス）での検索・ツール選択・Context Resolver の精度評価
3. 原典更新 → stale 検出 → 再 ingest の通しテスト
4. バックアップからの復元の通しテスト
5. 大量データ（数千 Skill）での検索性能

---

# Ontology / Knowledge Graph 拡張のテスト

- 実施日: 2026-12-12
- 対象: `feat/ontology-graph`（migration 004、MCP ツール 19 件追加、Web UI 6 ページ追加）
- コマンド: `go vet ./...`、`go test -race -count=1 ./...`
- 結果: **全テスト成功**。既存テストは変更なしで成功（Bootstrap Skills の件数の期待値 6 → 11 のみ更新）

| 要件 | 結果 | テスト |
|---|---|---|
| 既存 Skill のグラフ化 | 成功 | `TestSystemGraphSyncAndVisibility`（Skill・種別→クラス・依存・ツール関連付け・プロジェクト、削除の反映、冪等）、実バイナリ起動時に Bootstrap Skills がグラフに入ることを確認 |
| 同義語・重複の扱い | 成功 | `TestProposeReviewAndInfer`（別名で同一エンティティに解決）、`TestMergeAndTurtleRoundTrip`（統合、事実の付け替え、統合元は統合先へ転送）、`TestOntologyAndKnowledgeGraph/ontology_governance`（同義語提案の承認後に検索可能） |
| カテゴリー（クラス）横断検索 | 成功 | `…/traversal,_path,_inference_explanation`（日本語の別名、サブクラスを含むクラス絞り込み） |
| 依存関係の探索 | 成功 | 同上（近傍、経路、推移的 `dependsOn`）、`TestReasoner` |
| 条件付きの事実 | 成功 | `TestProposeReviewAndInfer`（ソフトウェア版）、`…/traversal…`（条件付きの前提が説明に出る）、有効期間外の事実は前提・既定表示から除外（`LoadGraph`） |
| ポリシー・事前準備 | 成功 | `…/semantic_context_resolution`（グラフから Policy を追加しない）。明示評価は既存テスト（`TestDesignKnowledgeModel`）が引き続き成功 |
| 来歴 | 成功 | `TestProposeReviewAndInfer`（出典・根拠・版・レビュー者が保存される）、Turtle 出力の `rdf:Statement` / `prov:*` |
| RDF 入出力 | 成功 | `TestTurtleRoundTrip`、`TestTurtleErrors`、`TestMergeAndTurtleRoundTrip`（出力→別 Workspace へ取り込み→再取り込みは重複）、`…/turtle_export_and_import`（未知プロパティの報告） |
| オントロジー変更の整合性 | 成功 | `TestOntologyGovernance`（承認は下書き、公開で反映、廃止と移行、影響分析、ロールバック）、`TestValidateSchema`、`…/ontology_governance`（`*` 権限の要求、`dry_run`） |
| 不正な関係の検出 | 成功 | `TestValidateFacts`（range、未知プロパティ、リテラル、非反射、循環、矛盾、廃止、参照切れ）、`TestProposeReviewAndInfer`（提案時の拒否） |
| 推論の説明 | 成功 | `TestReasoner`（規則と根拠）、`…/traversal…`（`graph_explain` の導出木） |
| Workspace 分離 | 成功 | `TestSystemGraphSyncAndVisibility`（プロジェクト単位の非表示、隠れたエンティティ経由の推論を出さない、件数）、`…/workspace_isolation`（検索・取得・出力・クエリ・書き込み・Workspace 横断の事実）、`…/web_UI_pages`、影響分析の件数 |
| 既存機能との互換性 | 成功 | 既存の全テスト。既存ツールへの追加入力はすべて省略可能 |
| Semantic Context Resolver | 成功 | `…/semantic_context_resolution`（一致エンティティ、経路と理由、環境との競合を警告、`expand_graph`） |
| Hermes、Pi、Kiro | **未検証** | 実機がないため未実施 |
| 小規模ローカル LLM でのグラフ系ツールの使いこなし | **未検証** | 未実施 |

### 追加修正（グラフの反映遅れ・レビュー権限）

| 要件 | 結果 | テスト |
|---|---|---|
| 書き込みが次の読み取りでグラフに出る | 成功 | `TestGraphFreshnessAndReviewScopes/writes_are_in_the_graph_at_the_next_read`（`skill_register` / `skill_classify` 直後に `graph_sync` なしで反映）、`TestSystemGraphRefreshOnRead`（Workspace ごとの印、同期で消える、関係・削除（カスケード含む）・別 Workspace の Wiki） |
| プロジェクト限定 reviewer の範囲 | 成功 | `TestGraphFreshnessAndReviewScopes`（他プロジェクトにかかわる事実・エンティティの却下・同義語提案は拒否、範囲内は成功、拒否理由にプロジェクト名を出さない）、`TestReviewScopes` |
| エンティティの登録・編集 | 成功 | `TestCreateAndUpdateEntity`（重複回避、改名で ID 維持・旧ラベルを同義語に、同義語の削除、事実を壊すクラス変更の拒否、未知クラス、楽観ロック、システム由来は同義語のみ・同期後も残る、見えないエンティティは not found）、`TestGraphEntityEditing`（contributor は編集不可、プロジェクト限定 editor の範囲、Web UI のフォーム表示と POST） |
| ビルドのバージョン表示 | 成功 | `TestStringUsesLinkTimeValue`。`-ldflags -X` で埋めた値が `-version` に出ること、`go build` だけのときは Go が記録したモジュールのバージョン、`go run` では `dev` になることを手動で確認 |
| トークン設定の簡略化 | 成功 | `TestTokenCommandPrintsWorkingEntry`（`skill-wiki-mcp token` の出力を設定に貼ると読み込め、ハッシュがトークンと一致）、`TestTokenCommandRejectsBadInput`。postinst を一時ディレクトリで実行し、admin トークンの作成・ハッシュの書き込み・権限 0600・2回目は作り直さないこと、そのトークンで MCP の initialize が 200、違うトークンは 401 になることを手動で確認 |
| 設定不備の案内 | 成功 | `TestSetupMistakesPrintSteps`（実バイナリを起動: token_hash が初期値・ポート使用中・設定ファイルなしで終了コード 78 と `setup:` の手順を出す）、`TestSetupHintOnlyForSetupErrors`、`TestTokenHashMustBeSHA256`（64桁の16進数以外を拒否） |
| Wiki slug の Workspace 単位化 | 成功 | `TestWikiSlugPerWorkspaceMigration`（作り直しで子テーブルの行が残る、外部キーが有効に戻る、同じ slug を別 Workspace で使える・同じ Workspace では不可、ファイルの共有不可、トリガーが動く）、`TestWikiSlugPerWorkspace`（別ファイル、Workspace 指定なしでの解決・曖昧なときのエラー、見えない Workspace は not found、更新・履歴は指定 Workspace だけ、2種類のリソース URI、検索とグラフで区別、Web UI の選択画面） |
| エンティティ編集のレビュー指摘への対応 | 成功 | `TestEntityEditReviewFixes`（以前からの違反はクラス変更を妨げない・新たな違反は拒否、CRLF の説明は変更扱いにしない、同期は値が変わったときだけ `updated_at` を進める・楽観ロック）、`TestGraphEntityEditing`（カンマを含む同義語が Web 保存で壊れない、同じフォームの再保存で変更が記録されない、廃止済みクラスが保存で変わらない） |
| プロジェクト付きエンティティの提案でハングしない | 成功 | `TestGraphEntityEditing`（`project` 付きの登録。トランザクション中に別接続で問い合わせて停止していた既存の不具合を修正） |
| Turtle 再取り込みで具象化した文の来歴を事実にしない | 成功 | `TestMergeAndTurtleRoundTrip`（システムの事実を含む出力を取り込み、`prov:wasDerivedFrom` 付きの `rdf:Statement` が事実にならない） |

## 手動確認

- 実バイナリを空のデータディレクトリで起動し、起動時の同期で Bootstrap Skills がグラフに入ること（`graph_search`）、初期オントロジー（クラス 22、プロパティ 18、版 0）が返ることを確認しました。

## 未実施

- 数万件規模のグラフでの性能
- 外部トリプルストア・外部推論器との接続（インターフェースのみ）
- OWL / SHACL / SPARQL の適合性テスト（準拠を主張していないため対象外）
