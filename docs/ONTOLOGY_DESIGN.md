# ONTOLOGY_DESIGN.md — オントロジー設計

対象: `feat/ontology-graph`（migration 004）

## 1. 目的と範囲

Skill / Wiki / Experience / MCP ツールなどの知識を、**種類（クラス）** と **関係（プロパティ）** で記述できるようにする。
既存の機能は作り直さず、上に積み増す。

| 標準 | 今回の扱い | 状態 |
|---|---|---|
| RDF 1.1 | 内部データを S-P-O で保持し、Turtle で入出力 | 実装（Turtle はサブセット。下記） |
| RDFS | `rdfs:Class`、`rdfs:subClassOf`、`rdfs:domain` / `rdfs:range`、`rdfs:label`（ja/en） | 実装 |
| SKOS | Knowledge Domain を `skos:ConceptScheme` / `skos:Concept` として出力（`prefLabel` ja/en、`altLabel`、`broader`、`related`） | 実装（出力のみ。SKOS の取り込みは未実装） |
| OWL 2 | `owl:SymmetricProperty`、`owl:TransitiveProperty`、`owl:IrreflexiveProperty`、`owl:inverseOf`、`owl:deprecated` | 一部実装。推論は OWL 2 RL 規則のサブセット（`prp-symp`、`prp-trp`、`prp-inv1/2`） |
| SHACL | domain / range / リテラル種別 / 非反射 / 非循環 / 矛盾の検査 | **SHACL 風の検査**。SHACL プロセッサではない |
| SPARQL | トリプルパターン（BGP）の結合のみ | **SPARQL ではない**。OPTIONAL / UNION / FILTER / プロパティパスなし |
| PROV-O | `prov:Entity` / `prov:Activity` / `prov:Agent` / `prov:Plan` を再利用。出力時の来歴は `prov:wasDerivedFrom`、`prov:generatedAtTime`、`prov:wasAttributedTo` | 実装 |

**OWL / SHACL / SPARQL への完全準拠は主張しない。** 実装している範囲は上の表のとおり。

## 2. 名前空間

| 接頭辞 | IRI | 用途 |
|---|---|---|
| `swo:` | `urn:skill-wiki:onto:` | このサービスの語彙 |
| `prov:` | `http://www.w3.org/ns/prov#` | 来歴（既存標準を再利用） |
| `dcterms:` | `http://purl.org/dc/terms/` | `isPartOf`、`isReplacedBy` |
| `skos:` | `http://www.w3.org/2004/02/skos/core#` | ドメイン、別名 |
| ドメイン | `urn:skill-wiki:domain:<既存のドメインID>` | 既存 ID をそのまま使う |
| エンティティ | `urn:skill-wiki:ws:<workspace>:e:<key>` | Workspace ごとの個体 |

標準語彙の項目（`external = 1`）は変更できない（`update_*` を拒否する）。Turtle 出力では再定義せず `rdfs:isDefinedBy` だけを出す。

## 3. クラスとインスタンスを分ける

- **クラス**（`onto_classes`）は全 Workspace 共通の語彙。データを含まない。
- **インスタンス**（`graph_entities`）は Workspace に属する個体。必ずクラスを1つ持つ。
- クラスの追加・変更はガバナンス（§6）を通す。個体は Agent が提案できる。

## 4. 分類階層とクラス継承を混同しない

| 階層 | 意味 | 保存先 | 用途 |
|---|---|---|---|
| `rdfs:subClassOf` | 「A は B の一種」（Framework は Software の一種） | `onto_subclass` | domain/range 検査、クラス絞り込み検索 |
| `skos:broader` | 「A は B という分野に含まれる」（gstreamer は video-processing の下） | `domains.parent_id` | Skill / Wiki の分類・絞り込み |

両者は別のテーブル・別の API にある。Knowledge Domain はクラスにはしない。

## 5. 初期オントロジー

### クラス（`rdfs:subClassOf`）

```
prov:Entity
├── prov:Plan
│   └── swo:Skill ── swo:Workflow / swo:Policy / swo:Prerequisite
├── swo:Experience
├── swo:WikiArticle
└── swo:Source
prov:Activity, prov:Agent
swo:Technology
├── swo:Software
│   ├── swo:Framework
│   └── swo:MCPServer
├── swo:Platform
└── swo:Hardware
swo:Task, swo:MCPTool, swo:Failure, swo:Solution, swo:Project
```

Skill の種類 → クラス: `policy` → `swo:Policy`、`prerequisite` → `swo:Prerequisite`、`workflow` → `swo:Workflow`、それ以外 → `swo:Skill`。

### プロパティ

| ID | 性質 | range | 備考 |
|---|---|---|---|
| `swo:uses` | 非反射 | `swo:Technology` | |
| `swo:requires` | 推移・非反射・非循環 | | |
| `swo:dependsOn` | 推移・非反射・非循環 | | `skill_relations.depends_on` を反映 |
| `swo:implements` / `swo:supports` | 非反射 | | |
| `swo:runsOn` / `swo:verifiedOn` | 非反射 | `swo:Technology` | |
| `swo:compatibleWith` | 対称・非反射 | | |
| `swo:conflictsWith` | 対称・非反射 | | `compatibleWith` と同時に立つと矛盾として報告 |
| `swo:governedBy` | 非反射 | `swo:Policy` | **表示と検索のため。認可には使わない** |
| `swo:requiresBefore` | 非反射 | `swo:Prerequisite` | 表示と検索のため |
| `swo:solves` | 非反射 | `swo:Failure` | |
| `prov:wasDerivedFrom` | 非反射 | | Wiki → 出典 Skill |
| `dcterms:isPartOf` | 推移・非反射・非循環 | | Skill → Project、Tool → Server |
| `swo:relatedTo` | 対称 | | 特定の関係が無いときの弱い関連 |
| `swo:supersedes` | 非反射・非循環 | | |
| `swo:about` | 非反射 | | Experience / 記事の対象 |
| `swo:version` | データ型（`xsd:string`） | | |

「非循環（acyclic）」は OWL の公理ではなく、このサービスの制約。提案時に循環を作る事実を拒否する。

## 6. ガバナンス

```
提案 (contributor) ──► レビュー (reviewer) ──► 公開 (publisher) ──► 新バージョン
ontology_propose        ontology_review          ontology_publish
                         承認 = 下書き             スナップショット保存
```

- 種類: `add_class` / `update_class` / `deprecate_class` / `add_property` / `update_property` / `deprecate_property`（スキーマ）、`merge_entities` / `add_synonym`（個体）。
- **スキーマ変更は全 Workspace に効くため、レビューと公開には `*` Workspace の権限が要る。** 個体の提案は、その Workspace の reviewer が承認し、承認と同時に反映する。
- 提案時に検証する: CURIE 形式、存在確認、親・domain・range・逆プロパティの存在、`subClassOf` の循環。
- **既存定義の再利用を促す。** ID やラベル（ja/en）が既存の項目と一致すると警告を返す。スキーマ変更には `rationale`（既存では足りない理由）が必須。
- 自分の提案は承認できない（admin を除く）。
- **承認済み未公開 = 下書き。** スキーマには入らない。`ontology_publish` が承認順に適用し、結果のスキーマを検証してから `onto_versions` にスナップショットを保存する。
- **廃止と移行:** `deprecate_*` に `replaced_by` を付ける。`migrate: true` なら公開時に既存の事実・個体を置き換え先へ書き換える。
- **影響分析:** `ontology_validate` の `term` で、利用中の個体・事実の数（呼び出し元に見える範囲だけ）、サブクラス、参照しているプロパティ、関連する未決提案を返す。
- **ロールバック:** `rollback_to` で過去のスナップショットを新しいバージョンとして復元する。後から増えた項目は削除せず廃止にする（既存の事実が参照を失わないように）。事実の書き戻しはしない。

## 7. 推論

- `ontology.Reasoner` インターフェース。内蔵の `RuleReasoner`（名前 `builtin-owl2rl-subset`）が対称・推移・逆を不動点まで適用する。上限は 20,000 件。
- 前提にするのは **承認済み・明示・有効期間内** の事実だけ。提案中の事実や推論結果の連鎖は使わない（推論結果同士の連鎖は不動点計算の内部でのみ使う）。
- 推論結果は `graph_facts.inferred = 1` で保存する。`rule` と `justification_json`（前提の事実 ID）を持つ。
- 非反射なプロパティで自己ループになる推論は作らない（検証で報告する）。
- 再計算するタイミング: 事実のレビュー後、個体の統合後、システムグラフの同期後、オントロジー公開後。
- 外部推論器は `Reasoner` を実装すれば差し替えられる。

## 8. 検証（SHACL 風）

`ontology.ValidateSchema` と `ontology.ValidateFacts`:

| コード | 内容 |
|---|---|
| `unknown_property` / `unknown_parent` / `unknown_domain` / `unknown_range` / `unknown_inverse` | 未定義の語彙 |
| `domain_violation` / `range_violation` | 主語・目的語のクラスが合わない（サブクラスは許可） |
| `literal_expected` / `resource_expected` | データ型プロパティと関係プロパティの取り違え |
| `irreflexive` | 自己参照 |
| `cycle` / `subclass_cycle` | 非循環プロパティ・クラス階層の循環 |
| `contradiction` | `compatibleWith` と `conflictsWith` の両立 |
| `deprecated_property` | 廃止語彙の使用（置き換え先を提示） |
| `dangling_subject` / `dangling_object` | 参照先がない |

**検証はデータ品質の確認であり、アクセス制御ではない。**
