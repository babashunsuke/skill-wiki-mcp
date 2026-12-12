# KNOWLEDGE_GRAPH_DESIGN.md — Knowledge Graph 設計

対象: `feat/ontology-graph`（migration 004）

## 1. データモデル

### エンティティ（`graph_entities`）

| 項目 | 内容 |
|---|---|
| `id` | `<workspace>:<key>`。**安定 ID**（変わらない） |
| `key` | システム由来: `skill/<skill_id>`、`wiki/<slug>`、`project/<name>`、`experience/<id>`、`mcp-server/<server>`、`mcp-tool/<server>/<tool>`。Agent 由来: `<class>/<label の slug>` |
| `class_id` | オントロジーのクラス |
| `label`、`label_ja`、別名（`graph_entity_aliases`） | 表記ゆれ・同義語。正規化（小文字化、全角英数字の半角化、記号除去）して照合 |
| `project` | 空なら Workspace 全体で見える。値があればそのプロジェクトの権限が要る |
| `status` | `proposed` / `approved` / `rejected` / `merged`（`merged_into` で統合先） |
| `origin` | `system`（既存レコードの写し）/ `agent` / `import` |
| `same_as` | 取り込み元の外部 IRI（`owl:sameAs`） |

### 事実（`graph_facts`）

S-P-O と来歴を1行に持つ。

| 区分 | 項目 |
|---|---|
| 本体 | `subject_id`、`predicate_id`、`object_id` または `object_literal`（+ `literal_lang`、`literal_datatype`） |
| 出典 | `source_kind`（skill / wiki / experience / import / agent / inference）、`source_id`、`source_version`、`evidence`（引用・箇所） |
| 条件 | `conditions_json`、`software_versions_json`、`hardware_json` |
| 有効期間 | `valid_from`、`valid_to`。期間外の事実は既定の読み取りと推論から外れる |
| 状態 | `status`（proposed / approved / rejected / retracted）、`verification`（unverified / verified / disputed） |
| 主体 | `created_by`（Agent / トークン名）、`reviewed_by`、`reviewed_at`、`created_at`、`workspace` |
| 推論 | `inferred`、`rule`、`justification_json` |

**明示的な事実と推論された事実を区別する。** 推論結果は `inferred = 1` で、根拠の事実 ID と規則名を持つ。`graph_explain` で導出木を返す。

### 既存データのグラフ化（システムグラフ）

`SyncSystemGraph` が既存レコードから事実を作る。冪等。

**反映のタイミング:** 元テーブル（projects、skills、skill_relations、tool_bindings、wiki_articles、wiki_sources、wiki_links、experiences）の追加・更新・削除は、SQLite のトリガー（migration 005）が `graph_sync_dirty` に Workspace ごとの変更として記録する。グラフを読む操作（`LoadGraph`、`GetEntity`、`GetFact`、`ProposeFacts`、`graph_import`）は、先に変更のあった Workspace だけを作り直す（`RefreshSystemGraph`）。MCP ツール、Web UI、CLI の `push` のどの経路で書いても、次の読み取りから反映される。変更がなければ索引付きの1回の検索だけで済む。

- 同期中に新しい変更が入った場合、その印は消さずに残し、次の読み取りで作り直す。
- 作り直しに失敗しても読み取りは止めない。前のグラフを返してログに警告を出し、印を残して次の読み取りで再試行する。
- 同期は1つずつ実行する（排他）。待っている間に他の呼び出しが同期を終えていれば、作り直さない。
- 起動時、10 分ごと（念のため）、`graph_sync`、オントロジー公開時にも全体を同期する。

| 元データ | 事実 |
|---|---|
| projects | `swo:Project` |
| skills | `swo:Skill` 系。`dcterms:isPartOf` → Project |
| skill_relations | `depends_on` → `swo:dependsOn`、`related` → `swo:relatedTo`、`conflicts_with` → `swo:conflictsWith`、`supersedes` → `swo:supersedes` |
| tool_bindings（具体的なサーバー/ツールのみ） | Tool `dcterms:isPartOf` Server。Policy: 対象 `swo:governedBy` Skill、Prerequisite: 対象 `swo:requiresBefore` Skill、その他: Skill `swo:relatedTo` 対象。`*` やワイルドカードは対象外 |
| wiki_articles / wiki_sources / wiki_links | `swo:WikiArticle`、`prov:wasDerivedFrom` → Skill、`swo:relatedTo` → 記事 |
| experiences（rejected 以外） | `swo:Experience`、`swo:about` → Skill / 記事 |

システムの事実は ID が `sys-<hash>` で、同期のたびに作り直す（Agent は編集しない）。元レコードが消えたシステムエンティティは削除する。統合済みのエンティティは統合先に付け替える。

## 2. 取り込み（Ingest）の流れ

抽出は接続している Agent が行う。サーバーは LLM を持たない。手順は bootstrap skill `ontology-ingest` に書いてある。

1. 出典を読む（`wiki_read` / `skill_get` / `experience_get`）。ID と版を控える
2. 候補（技術、版、ハードウェア、ツール、障害、解決策）を挙げる
3. `graph_search` で既存エンティティを探す（同義語も照合される）
4. クラスとプロパティを選ぶ（`ontology_list_classes` / `ontology_list_properties`）
5. 1つの主張を1つの事実にする
6. 来歴（出典・版・根拠・条件・有効期間）を付ける
7. `graph_propose_facts`
8. サーバーが検証: クラス・domain/range・リテラル種別・非反射・循環・重複・矛盾
9. 拒否された事実は理由に従って直す
10. 重複候補は `merge_entities` を提案する
11. 足りない語彙は `ontology_propose`
12. reviewer が `graph_review_facts` で承認（自分の提案は承認できない）。承認でエンティティも承認され、推論を再計算する

### エンティティの登録と編集

- `graph_create_entity`（contributor）: 事実なしでエンティティを提案として登録する。解決は事実の提案と同じ（同名・同義語で互換クラスがあれば既存を返す）。承認は `graph_review_facts` の `entity_ids`。
- `graph_update_entity`（editor、Web UI のエンティティページにも編集フォーム）:
  - ラベル、日本語ラベル、説明、クラス、同義語を変更できる。**ID（キー）は変えない**ので、事実や外部からの参照は壊れない。
  - ラベルを変えると旧ラベルを同義語に残す（`keep_old_label: false` で無効）。古い名前でも検索・解決できる。
  - クラス変更は、そのエンティティにかかわる明示的な事実（提案中・承認済み）を変更前と変更後のクラスで検証し、**変更によって新たに生じる** domain / range 違反があれば事実 ID と理由を付けて拒否する。以前からある違反（オントロジーを後から狭めた場合など）は妨げにならない。廃止・未知のクラスも拒否。
  - 説明の改行は LF にそろえ、前後の空白を除いてから比較する（Web フォームの CRLF で「変更あり」にならない）。
  - **システム由来のエンティティ**（Skill、Wiki 記事、プロジェクト、経験の写し）は同義語だけ変更できる。名前・説明・種別は元レコードが正本なので、そちらを変更する（同期で上書きされるため）。追加した同義語は同期後も残る。
  - 同じ名前で互換クラスの別エンティティができた場合は、統合（`merge_entities`）を促す警告を返す。
  - `if_updated_at` で楽観ロック（読んだ後に他者が変更していれば拒否）。システムグラフの同期は、写している値が変わったときだけ `updated_at` を進め、戻すことはない（同期だけで競合扱いにならず、変更は見逃さない）。
  - Web フォームの同義語は1行に1つ（同義語にカンマを含められる）。現在のクラスが廃止済みでも選択肢に残し、保存でクラスが変わらないようにしている。
  - 権限: エンティティのプロジェクトで editor。統合済み・却下済みのエンティティは編集できない。変更前後の値を監査ログに残す。
  - プロジェクト（公開範囲）は変更できない。

エンティティの解決順序: ID → `same_as` → ラベル・別名（同じ Workspace、見えるもの、クラスが上下関係にあるもの）。1件に決まれば再利用し、渡された別名を追加する。複数なら曖昧としてエラー。クラスが合わない同名は新規作成して「重複候補」として返す。

## 3. 読み取りと権限

すべての読み取りは **`GraphView`**（呼び出し元の ACL で絞ったグラフ）の上で計算する。

- エンティティ: `acl.Allows(workspace, project)` を満たすものだけ。
- 事実: 主語と目的語の両方が見えるときだけ。
- **推論結果: 根拠の事実がすべて見えるときだけ。** 隠れたエンティティを経由した推論は出さない。
- 検索候補、近傍、経路、クエリ結果、件数（`GraphStatistics`、影響分析）、Web UI も同じビューから作る。
- 見えないエンティティは「not found」として扱う（存在を確認させない）。
- 事実は Workspace をまたげない（他 Workspace の ID を指定すると拒否）。
- 個体の提案（統合・同義語）は Workspace に属し、他の Workspace からは一覧にも出ない。
- **レビューは、変更が及ぶすべてのプロジェクトで reviewer 権限が要る**（`store.ReviewScopes`）。プロジェクト限定の reviewer は、読める事実でも、他のプロジェクトのエンティティを含むものは承認・却下できない。
  - 事実: 主語と目的語のプロジェクト（承認すると提案中のエンティティも承認されるため）
  - エンティティ: そのエンティティと、提案中の事実の相手側（却下するとそれらの事実も却下されるため）
  - 統合・同義語の提案: 対象のすべてのエンティティ（統合は統合元の事実を書き換えるため）
  - プロジェクトを持たないエンティティは、その Workspace の reviewer なら扱える
  - 拒否の理由には、どのプロジェクトかを書かない（見えないプロジェクトの存在を漏らさない）

## 4. 探索

| 機能 | 制限 |
|---|---|
| 近傍 `graph_get_neighbors` | 深さ 1〜4、辺 100（最大 500）、各ノードは1回だけ展開（循環しても止まる） |
| 経路 `graph_find_path` | 幅優先、最大 6 ホップ、訪問 20,000 ノードで打ち切り |
| パターン `graph_query` | 1〜6 パターン、中間結果 20,000 行、出力 100（最大 500）行 |
| 説明 `graph_explain` | 深さ 12、100 行 |
| Turtle 出力 | 512 KiB で打ち切り（`truncated`） |

## 5. Semantic Context Resolver

`context_resolve` に `graph` セクションを追加した（既定で有効。`graph: false` で無効、`graph_depth` 1〜3）。

1. タスク文でエンティティを検索（上位 5 件）、選ばれた Skill のエンティティを起点に加える
2. 起点から両方向に最大 2 ホップ探索（`dcterms:isPartOf` は除く。同じプロジェクトというだけで関連扱いしない）
3. 各到達点について最短経路、理由（最後の関係の種類）、出典（経路上の事実の出典）を返す。推論を含む経路はその旨を書く
4. `environment` の各ラベルに完全一致するエンティティを探し、範囲内の `conflictsWith` / `compatibleWith` / `runsOn` / `verifiedOn` を `compatibility` に出す。`conflictsWith` は `warnings` にも出す
5. グラフで見つかった Skill（policy / prerequisite を除く）と Wiki 記事を、上限内で `skills` / `wiki` に追加する（理由は `graph: ...`）
6. 上限: 関連 10 件、訪問 2,000 ノード

`skill_search` と `wiki_search` には `expand_graph` を追加した。検索語からグラフで関連する Skill / 記事を `graph_related` に返す。

## 6. ポリシーと認可の分離

- **グラフ推論は認可の根拠にならない。** `swo:governedBy` / `swo:requiresBefore` は表示と検索のため。
- 守るべきポリシーと事前準備は、従来どおり `resolveGoverned`（`applies_to`、承認状態、有効期間、優先度、競合、`supersedes`）で明示的に評価する。
- グラフから Policy / Prerequisite を `skills` に追加することはない。
- 開世界仮定: グラフに無いことは「偽」ではない。一方、許可は明示的なものだけ。**不明は許可しない。**
- SHACL 風の検証はデータ品質の確認であり、アクセス制御ではない。

## 7. RDF 入出力

- **出力**（`graph_export`、`ontology_get_schema format=turtle`、`/ui/ontology.ttl`）
  - 承認済みの明示的事実 → 通常のトリプル
  - `include_provenance` → `rdf:Statement` で具象化し、状態・検証・`prov:generatedAtTime`・`prov:wasAttributedTo`・`prov:wasDerivedFrom`（出典 / 推論の前提）・条件・有効期間を付ける
  - 推論結果・提案中の事実は具象化した文としてだけ出す（通常のトリプルにはしない）
  - 注釈用の `swo:status`、`swo:verification`、`swo:evidence`、`swo:condition` などは出力専用の語彙（オントロジー表には登録しない）
- **入力**（`graph_import`）: 語彙は IRI でオントロジーと照合。未知の語彙はスキップして一覧で返す。エンティティは自 Workspace の IRI → `owl:sameAs` → ラベルで解決。すべて **提案** として入る（承認が必要）。再取り込みは重複として扱う。具象化した文は事実として取り込まない。
- **Turtle の対応範囲:** `@prefix` / `PREFIX`、`@base` / `BASE`、IRI、接頭辞付き名前、`a`、`;` と `,`、ラベル付き空白ノード、文字列（短い・長い、エスケープ）、言語タグ、データ型、整数・小数・真偽値、コメント。**非対応:** `[ ]`（無名空白ノード）、`( )`（コレクション）。入力上限 8 MiB、5,000 トリプル。

## 8. ストレージの抽象化

- `store.GraphBackend` インターフェース（`LoadSchema`、提案・公開、`LoadGraph`、`ProposeFacts`、`ReviewFacts`、`RunInference`、`SyncSystemGraph`、`ImportGraphTurtle` など）。SQLite 実装は `*store.Store`。
- 推論は `ontology.Reasoner` で別に差し替える。
- 外部トリプルストアを足す場合は `GraphBackend` を実装する。探索・検索は `GraphView`（メモリ上）で行うので、巨大なグラフでは外部ストア側で絞り込んでから `GraphView` を作る設計にする（現状は Workspace 単位で全件読み込み。数万件規模を想定）。
