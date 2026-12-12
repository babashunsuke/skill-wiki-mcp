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
