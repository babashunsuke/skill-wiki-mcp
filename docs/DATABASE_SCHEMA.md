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
| `wiki_articles` | Wiki 記事（slug は Workspace ごとに一意。006 で変更） |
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

## 004_ontology（追加分）

設計は [ONTOLOGY_DESIGN.md](ONTOLOGY_DESIGN.md) と [KNOWLEDGE_GRAPH_DESIGN.md](KNOWLEDGE_GRAPH_DESIGN.md)。

| テーブル / 列 | 内容 |
|---|---|
| `domains.label_en`, `domains.label_ja` | SKOS `prefLabel`（空なら `name` を使う）。ドメイン ID は変えない |
| `onto_classes(id, iri, label_en, label_ja, comment, status, replaced_by, external)` | クラス（全 Workspace 共通）。`external = 1` は標準語彙（変更不可） |
| `onto_subclass(class_id, parent_id)` | `rdfs:subClassOf`（多重継承可、循環は拒否） |
| `onto_properties(id, iri, …, kind, domain_id, range_id, symmetric, transitive, irreflexive, acyclic, inverse_of, status, replaced_by, external)` | プロパティ |
| `onto_versions(version, published_by, note, snapshot_json)` | 公開したスキーマのスナップショット（ロールバック用） |
| `onto_proposals(id, kind, payload_json, rationale, workspace, status, proposed_by, proposer_token, reviewed_by, review_note, applied_version)` | 変更提案。`workspace` が空ならスキーマ変更 |
| `graph_entities(id, workspace, project, key, class_id, label, label_ja, description, status, merged_into, origin, ref_kind, ref_id, same_as, …)` | 個体。`id = <workspace>:<key>`、`UNIQUE(workspace, key)` |
| `graph_entity_aliases(entity_id, alias, alias_norm)` | 同義語（正規化済みの値で照合） |
| `graph_facts(id, workspace, subject_id, predicate_id, object_id / object_literal, status, verification, inferred, rule, justification_json, source_*, evidence, conditions_json, software_versions_json, hardware_json, valid_from, valid_to, created_by, reviewed_by, …)` | 事実と来歴。システム由来は `sys-…`、推論は `inf-…` |

初期データとして、クラス 22 件（PROV-O の4クラスを含む）とプロパティ 18 件を投入します。

## 005_graph_sync（追加分）

| テーブル / トリガー | 内容 |
|---|---|
| `graph_sync_dirty(workspace, gen)` | システムグラフの作り直しが必要な Workspace。`gen` は変更の回数 |
| `trg_graph_dirty_<table>_<insert/update/delete>` | projects、skills、skill_relations、tool_bindings、wiki_articles、wiki_sources、wiki_links、experiences の変更で、その Workspace に印を付ける（24 個） |

グラフを読む前に、印のある Workspace だけを作り直します。同期の開始時に読んだ `gen` と一致する場合だけ印を消すので、同期中の変更は取りこぼしません。

## 移行と互換

- 起動時に未適用のマイグレーションを順番に適用します。それぞれ1トランザクションです。
- テスト `internal/store/migrate_test.go` で、v0.5 の DB（001 と 002 のみ）に 003 以降を適用してデータが残ること、2回適用しても変化しないことを確認しています。004 は追加のみ（新しいテーブルと `domains` への列追加）です。
- 戻す場合は、移行前の DB とリポジトリのバックアップから復元してください（[backup-restore.md](backup-restore.md)）。003 を取り消すダウンマイグレーションはありません。

## 006_wiki_slug_workspace（変更分）

`wiki_articles` を作り直し、slug の一意性を **全体 → Workspace ごと**（`UNIQUE(workspace, slug)`）に変えました。`storage_path` にも一意制約を付け、2つの記事が Git の同じファイルを使わないようにしています。

- SQLite は列の `UNIQUE` を外せないため、テーブルを作り直します。古いテーブルを消すと出典・リンク・リビジョン・ドメイン・矛盾の行が連鎖削除されるので、この移行だけ外部キーを無効にして実行します（ファイル先頭の `-- migrate: foreign_keys=off`）。コミット前に `PRAGMA foreign_key_check` で整合性を確かめ、問題があれば何も変えずに失敗します。終わったら外部キーを有効に戻します。
- 本文を参照するトリガー（005 の wiki_articles / wiki_sources / wiki_links）は作り直します。
- 既存の記事のパスはそのままです。新しい記事は、`default` Workspace では従来どおり `wiki/{category}/{slug}.md`、それ以外では `workspaces/{workspace}/wiki/{category}/{slug}.md` に置きます。
- テスト `TestWikiSlugPerWorkspaceMigration` で、子テーブルの行が残ること、外部キーが有効に戻ること、トリガーが動くことを確かめています。

## 既知の制限

- ~~Wiki 記事の slug が全 Workspace で一意~~ → 006 で解消。
