# BACKLOG — 残件一覧

更新日: 2026-12-13 / 対象: `main` cfaefd8

各文書に散らばっている「未検証」「未実装」「既知の制限」と、実装中に気づいた改善点をまとめたものです。詳細は各リンク先を参照してください。

優先度: **高** = 利用・安全性に影響する / **中** = 運用・品質の改善 / **低** = 将来の拡張

## 1. 検証（実環境がないため未実施）

| # | 内容 | 優先度 | 参照 |
|---|---|---|---|
| V1 | Hermes / Pi / Kiro / Codex からの実機接続（MCP 接続方法、Skill の配置場所、起動時の初期化、ツール使用前フック）。**Claude Code の MCP 接続は確認済み**（下記）。Claude Code でも、Bootstrap Skill の配置と、起動時・ツール使用前の動作は未確認 | 高 | [AGENT_INTEGRATION.md](AGENT_INTEGRATION.md) |
| V2 | 実クライアントからの Skills Extension（`skills/list` / `skills/get`）の利用 | 高 | [SKILLS_EXTENSION.md](SKILLS_EXTENSION.md) |
| V3 | 小規模ローカル LLM（7B〜14B クラス）での Skill 検索・ツール選択・`context_resolve` の精度評価 | 高 | [TEST_REPORT.md](TEST_REPORT.md) |
| V4 | 小規模ローカル LLM でのグラフ系ツール（`graph_*`、`ontology_*`）の使いこなし | 中 | [TEST_REPORT.md](TEST_REPORT.md) |
| V5 | Skills Extension 仕様の Beta → Final 変更点への追従確認 | 中 | [SKILLS_EXTENSION.md](SKILLS_EXTENSION.md) |

### 実機で確認済み（2026-12-13、Ubuntu、`.deb` 0.5.0+28.gcfaefd8）

- `.deb` の新規インストールと上書きインストール（設定ファイルを置き換えた場合も含む）、systemd での起動、インストール時に作られる admin トークン
- 設定の不備（`token_hash` が初期値、ポートが使用中）で、`systemctl status` に `setup:` の案内が出て、終了コード 78 で止まる
- Claude Code（Streamable HTTP、user scope）から、`server_capabilities`・`skill_list`・`skill_register`・`skill_search`（日本語）・`skill_publish`
- reader トークン: 読み取り用のツール 40 個だけが見え、書き込み用のツールは直接呼んでも `unknown tool` で拒否される
- `server_capabilities` と `-version` で、ビルドしたバージョン（`git describe`）が表示される

## 2. テストの不足

| # | 内容 | 優先度 | 参照 |
|---|---|---|---|
| T1 | 原典更新 → stale 検出 → 再 ingest の通しテスト | 中 | [TEST_REPORT.md](TEST_REPORT.md) |
| T2 | バックアップからの復元の通しテスト | 中 | [backup-restore.md](backup-restore.md) |
| T3 | `ingest_status` の専用テスト | 低 | [TEST_REPORT.md](TEST_REPORT.md) |
| T4 | 大量データでの性能（Skill 数千件、グラフ数万〜数十万件） | 中 | [TEST_REPORT.md](TEST_REPORT.md)、[KNOWLEDGE_GRAPH_DESIGN.md](KNOWLEDGE_GRAPH_DESIGN.md) §8 |

## 3. 既知の制限（機能）

### 知識モデル

| # | 内容 | 優先度 | 参照 |
|---|---|---|---|
| K1 | ~~Wiki 記事の slug が全 Workspace で一意~~ **解消済み**: Workspace ごとに一意（migration 006、ファイルの置き場所も Workspace ごと） | — | [DATABASE_SCHEMA.md](DATABASE_SCHEMA.md) |
| K2 | サーバー側 LLM による自動 Wiki 化はない（抽出は接続した Agent が行う設計） | 低 | [IMPLEMENTATION_PLAN.md](IMPLEMENTATION_PLAN.md) §7 |
| K3 | ダウンマイグレーションがない（戻すときはバックアップから復元） | 低 | [DATABASE_SCHEMA.md](DATABASE_SCHEMA.md) |
| K4 | Skills Extension の変更通知（`notifications/...`）は仕様に定義がないため未実装 | 低 | [SKILLS_EXTENSION.md](SKILLS_EXTENSION.md) |

### Ontology / Knowledge Graph

| # | 内容 | 優先度 | 参照 |
|---|---|---|---|
| G1 | ~~システムグラフの同期が最大 10 分遅れる~~ **解消済み**: 変更をトリガーで記録し、次の読み取りの前にその Workspace を作り直す（migration 005） | — | [KNOWLEDGE_GRAPH_DESIGN.md](KNOWLEDGE_GRAPH_DESIGN.md) §1 |
| G2 | ~~レビュー権限が Workspace 単位~~ **解消済み**: 変更が及ぶすべてのプロジェクトで reviewer 権限を確認（事実・エンティティ・統合・同義語、MCP と Web UI の両方） | — | [KNOWLEDGE_GRAPH_DESIGN.md](KNOWLEDGE_GRAPH_DESIGN.md) §3 |
| G3 | ~~エンティティを直接編集・単独で登録できない~~ **解消済み**: `graph_create_entity`、`graph_update_entity`、Web UI のエンティティページの編集フォーム | — | [KNOWLEDGE_GRAPH_DESIGN.md](KNOWLEDGE_GRAPH_DESIGN.md) §2 |
| G4 | 推論は対称・推移・逆プロパティのみ（OWL 2 RL 規則のサブセット）。クラス推論は行わない | 低 | [ONTOLOGY_DESIGN.md](ONTOLOGY_DESIGN.md) §7 |
| G5 | `graph_query` は BGP のみ。SPARQL（OPTIONAL / UNION / FILTER / プロパティパス）とエンドポイントは未提供 | 低 | [ONTOLOGY_DESIGN.md](ONTOLOGY_DESIGN.md) §1 |
| G6 | 検証は SHACL 風。SHACL の Shapes グラフは読まない | 低 | [ONTOLOGY_DESIGN.md](ONTOLOGY_DESIGN.md) §8 |
| G7 | SKOS は出力のみ。Turtle からドメインを取り込めない | 低 | [ONTOLOGY_DESIGN.md](ONTOLOGY_DESIGN.md) §1 |
| G8 | Turtle の無名空白ノード `[ ]` とコレクション `( )` を読めない | 低 | [KNOWLEDGE_GRAPH_DESIGN.md](KNOWLEDGE_GRAPH_DESIGN.md) §7 |
| G9 | グラフは Workspace 単位でメモリに読み込む。大規模では外部トリプルストアが必要（`GraphBackend` のインターフェースのみ用意） | 低 | [KNOWLEDGE_GRAPH_DESIGN.md](KNOWLEDGE_GRAPH_DESIGN.md) §8 |
| G10 | 外部推論器との接続は未実装（`ontology.Reasoner` のインターフェースのみ） | 低 | [ONTOLOGY_DESIGN.md](ONTOLOGY_DESIGN.md) §7 |
| G11 | ワイルドカード（`*`、`prefix*`）のツール関連付けはグラフに写さない | 低 | [KNOWLEDGE_GRAPH_DESIGN.md](KNOWLEDGE_GRAPH_DESIGN.md) §1 |

## 4. 運用・ビルド

| # | 内容 | 優先度 | 参照 |
|---|---|---|---|
| O1 | GitHub Actions に Node.js 20 の非推奨警告が出ている（`actions/checkout@v4` など）。新しいメジャー版が出たら更新する | 低 | `.github/workflows/` |
| O2 | Web UI が htmx を unpkg から読み込んでいる。閉じたネットワークでは同梱が必要 | 低 | `internal/web/web.go` |
| O3 | GitHub の最新リリースが v0.5.0 のままで、`.deb` が添付されていない（PR #6〜#13 が入っていない）。タグを打てば release ワークフローが `.deb` も添付する | 中 | `.github/workflows/release.yml` |
| O4 | `/ui/`（最後にスラッシュあり）が 404 になる。`/ui` は動く | 低 | `internal/web/web.go` |
| O5 | 1つのトークンの追加・削除にも、設定ファイルの編集と再起動が要る（`skill-wiki-mcp token` は貼り付ける行を出すだけ） | 低 | [SETUP.md](SETUP.md) |
| O6 | ~~初期設定が分かりにくい~~ **解消済み**: 起動に失敗したら `systemctl status` に `setup:` の案内（PR #10）、インストール時に admin トークンを作成、`skill-wiki-mcp token`（PR #11） | — | [SETUP.md](SETUP.md) |
| O7 | ~~バージョンが `0.5.0` 固定で表示される~~ **解消済み**: ビルドしたときの `git describe` を表示、`-version` を追加（PR #13） | — | — |

## 推奨する着手順

1. **V1・V2**（Hermes / Pi / Kiro からの実機接続）: 利用開始の前提になるため最優先
2. **O3**（リリースの作成）: 実機確認に使う `.deb` を配れるようにする
3. **V3**（小規模 LLM の評価）と **T1・T2**
4. その他の低優先度項目
