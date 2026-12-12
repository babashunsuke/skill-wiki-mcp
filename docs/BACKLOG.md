# BACKLOG — 残件一覧

更新日: 2026-12-12 / 対象: `main` 84b21f8

各文書に散らばっている「未検証」「未実装」「既知の制限」と、実装中に気づいた改善点をまとめたものです。詳細は各リンク先を参照してください。

優先度: **高** = 利用・安全性に影響する / **中** = 運用・品質の改善 / **低** = 将来の拡張

## 1. 検証（実環境がないため未実施）

| # | 内容 | 優先度 | 参照 |
|---|---|---|---|
| V1 | Hermes / Pi / Kiro / Claude Code / Codex からの実機接続（MCP 接続方法、Skill の配置場所、起動時の初期化、ツール使用前フック） | 高 | [AGENT_INTEGRATION.md](AGENT_INTEGRATION.md) |
| V2 | 実クライアントからの Skills Extension（`skills/list` / `skills/get`）の利用 | 高 | [SKILLS_EXTENSION.md](SKILLS_EXTENSION.md) |
| V3 | 小規模ローカル LLM（7B〜14B クラス）での Skill 検索・ツール選択・`context_resolve` の精度評価 | 高 | [TEST_REPORT.md](TEST_REPORT.md) |
| V4 | 小規模ローカル LLM でのグラフ系ツール（`graph_*`、`ontology_*`）の使いこなし | 中 | [TEST_REPORT.md](TEST_REPORT.md) |
| V5 | Skills Extension 仕様の Beta → Final 変更点への追従確認 | 中 | [SKILLS_EXTENSION.md](SKILLS_EXTENSION.md) |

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
| K1 | Wiki 記事の slug が全 Workspace で一意（別 Workspace で同じ slug を使えない）。解消にはテーブルの作り直しが必要 | 中 | [DATABASE_SCHEMA.md](DATABASE_SCHEMA.md) |
| K2 | サーバー側 LLM による自動 Wiki 化はない（抽出は接続した Agent が行う設計） | 低 | [IMPLEMENTATION_PLAN.md](IMPLEMENTATION_PLAN.md) §7 |
| K3 | ダウンマイグレーションがない（戻すときはバックアップから復元） | 低 | [DATABASE_SCHEMA.md](DATABASE_SCHEMA.md) |
| K4 | Skills Extension の変更通知（`notifications/...`）は仕様に定義がないため未実装 | 低 | [SKILLS_EXTENSION.md](SKILLS_EXTENSION.md) |

### Ontology / Knowledge Graph

| # | 内容 | 優先度 | 参照 |
|---|---|---|---|
| G1 | システムグラフの同期は起動時・10 分ごと・`graph_sync`・オントロジー公開時のみ。Skill / Wiki / 経験を更新した直後は最大 10 分古い。更新系ツールの成功後に該当 Workspace を同期すると解消できる | 中 | [KNOWLEDGE_GRAPH_DESIGN.md](KNOWLEDGE_GRAPH_DESIGN.md) §1 |
| G2 | `graph_review_facts` の権限は Workspace 単位で確認している。プロジェクト限定の reviewer でも、見える範囲の事実なら Workspace 全体の事実をレビューできる。事実の主語・目的語のプロジェクトまで確認するとより厳密 | 中 | `internal/mcpserver/tools_graph.go` |
| G3 | エンティティのラベル・説明・クラスを直接編集するツールがない（同義語の追加と統合のみ）。事実のないエンティティだけを登録する手段もない | 中 | [MCP_TOOLS.md](MCP_TOOLS.md) |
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

## 推奨する着手順

1. **V1・V2**（実機接続）: 利用開始の前提になるため最優先
2. **G1**（同期遅延）と **G2**（レビュー権限の厳密化）: 小さな変更で効果が大きい
3. **V3**（小規模 LLM の評価）と **T1・T2**
4. **G3**（エンティティ編集）と **K1**（slug の Workspace 単位化）
5. その他の低優先度項目
