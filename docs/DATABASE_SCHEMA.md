# DATABASE_SCHEMA

SQLite（modernc、CGO なし、WAL）を使います。マイグレーションは `migrations/` にあり、`schema_migrations` で適用済みかを管理します。**003 は追加のみ**です。既存の行は `default` Workspace に移り、既存の `category` は同名のドメインになります。

ファイル内容の正本は Git、管理メタデータの正本は SQLite です（[ARCHITECTURE.md](ARCHITECTURE.md) §2）。

## 001_init / 002_embeddings（既存）

| テーブル | 内容 |
|---|---|
| `skills` | Skill 本体。`UNIQUE(project, slug)` |
| `skill_versions` | 不変バージョン（SHA-256、保存パス、SKILL.md 本文、タグなど） |
| `skill_files` | バージョンごとのファイル（相対パス、SHA-256、サイズ、MIME） |
| `skills_fts` | Skill の全文検索（trigram） |
| `wiki_articles` | Wiki 記事（slug は全体で一意） |
| `wiki_sources` / `wiki_links` / `wiki_conflicts` | 出典、記事間リンク、矛盾 |
| `wiki_fts` | Wiki の全文検索 |
| `ingest_sessions` | Wiki 化セッション |
| `audit_logs` | 監査ログ |
| `embeddings` | 意味検索のベクトル（任意） |

## 003_knowledge（追加分）

### Workspace とプロジェクト

| テーブル / 列 | 内容 |
|---|---|
| `workspaces(name PK, description, require_trusted_agent, …)` | 情報分離の単位。`default` は初期データ |
| `projects(name PK, workspace FK, …)` | プロジェクトは1つの Workspace に属する |
| `skills.workspace` / `wiki_articles.workspace` / `ingest_sessions.workspace` | 非正規化列（Skill のプロジェクトは不変なので整合が崩れない） |
| `ingest_sessions.token_id` | セッションを開始したトークン |

### Knowledge Domain（分類専用。権限とは無関係）

| テーブル | 内容 |
|---|---|
| `domains(id PK, name, parent_id, description)` | 階層。親を削除すると子は親の親へ移る |
| `domain_aliases(alias PK, domain_id)` | 別名（日本語名など）。統合元の ID もここに残る |
| `domain_relations(from_domain, to_domain, relation)` | 関連ドメイン |
| `skill_domains(skill_id, domain_id)` / `wiki_domains(wiki_id, domain_id)` | 多対多。ファイルは重複保存しない |

### Skill のメタデータ（`skills` に追加）

| 列 | 内容 |
|---|---|
| `skill_type` | knowledge / procedure / best-practice / troubleshooting / workflow / policy / prerequisite / tool-usage / lesson-learned |
| `priority`, `required` | 方針の優先度、必須かどうか |
| `applies_to_json` | `{projects, domains, keywords, agents}`。空なら Workspace 全体に適用 |
| `required_env_json` | 必要な実行環境ラベル |
| `effective_at`, `expires_at` | 有効期間 |
| `approval_status`, `approved_by`, `approved_at` | none / pending / approved / rejected |
| `published_version` | Skills Extension で配信するバージョン。更新しても再公開するまで変わらない |

### 関連・ツール関連付け・コンテキスト

| テーブル | 内容 |
|---|---|
| `skill_relations(skill_id, target_skill_id, relation)` | depends_on / related / conflicts_with / supersedes。depends_on の循環は登録時に拒否 |
| `tool_bindings(id, skill_id, server, tool, operation)` | MCP サーバー / ツール（`*`、`prefix*`）/ 操作（read / write / delete / *）。本サービス独自のメタデータで、MCP 仕様の一部ではない |
| `contexts(id, token_id, agent, workspace, project, task, domains_json, expires_at)` | 作業コンテキスト。サーバー全体の状態にはしない |
| `prerequisite_acks(context_id, skill_id, skill_version, status, evidence, token_id)` | `retrieved`（読んだ）と `completed`（実施した）を区別。同じバージョンで completed から retrieved に戻ることはない |

### Wiki 履歴と経験

| テーブル | 内容 |
|---|---|
| `wiki_revisions(wiki_id, revision, title, summary, status, content_sha256, source_refs_json, author, note)` | 記事のリビジョン。作成・更新・統合のたびに追加 |
| `experiences(…, status)` | unverified / verified / rejected / incorporated |
| `experiences_fts` | 経験の全文検索（trigram） |

## 移行と互換

- 起動時に未適用のマイグレーションを順番に適用します。それぞれ1トランザクションです。
- テスト `internal/store/migrate_test.go` で、v0.5 の DB（001 と 002 のみ）に 003 を適用してデータが残ること、2回適用しても変化しないことを確認しています。
- 戻す場合は、移行前の DB とリポジトリのバックアップから復元してください（[backup-restore.md](backup-restore.md)）。003 を取り消すダウンマイグレーションはありません。

## 既知の制限

- Wiki 記事の slug は全 Workspace で一意です（テーブルの作り直しが必要なため維持しました）。同じ slug を別 Workspace で使おうとすると、どの Workspace で使われているかは示さずに失敗します。
