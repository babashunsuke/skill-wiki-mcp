# WIKI_SCHEMA

LLM Wiki の記事の構造と規則です。エージェント向けの規則は、リポジトリ直下の `SCHEMA.md` にも書かれています（`ingest_begin` が返します）。`SCHEMA.md` は初回起動時にだけ作られるので、既存の環境では内容が古いままのことがあります。

## 保存場所

```text
repo/
├── SCHEMA.md            エージェント向けの規則
├── index.md             全記事の索引（全 Workspace 分。エージェントには権限で絞って返す）
├── changelog.md         変更履歴（同上）
├── raw/skills/{project}/{slug}/v{version}/   原典（変更しない）
├── published/skills/{project}/{slug}/        公開 Skill
├── wiki/{category}/{slug}.md                 Wiki 記事（default Workspace）
└── workspaces/{workspace}/wiki/{category}/{slug}.md   Wiki 記事（その他の Workspace）
```

slug は Workspace ごとに一意です（別の Workspace なら同じ slug を使えます）。default 以外の Workspace に以前からある記事は、カテゴリーを変えるまで `wiki/{category}/{slug}.md` のままです。

## 記事の frontmatter

```yaml
---
wiki_id: "…"
slug: "camera-build"
title: "Camera image build"
workspace: "corporate"
category: "workflows"
domains:
  - "yocto"
status: "active"            # active | conflict_review | archived
revision: 3
updated_at: "2026-12-12T00:00:00Z"
sources:
  - skill_id: "…"
    version: "1.0.0"
    raw_ref: "raw/skills/camera/yocto-gstreamer-build/v1.0.0"
---
```

## 規則

1. **出典は必須です。** すべての記事に `source_refs`（skill_id と skill_version）を付けます。出典は**同じ Workspace の Skill に限ります**。
2. **原典を写さないでください。** 複数の Skill に共通する知識、手順、制約、依存関係、注意点を整理して書きます。
3. **矛盾は上書きしないでください。** Skill の間で食い違う内容は `ingest_commit` の `conflicts_detected` で報告します。記事は `conflict_review` になり、Web UI の Conflicts で解決します。
4. **リンク:** `[[slug]]` または `[タイトル](wiki://slug)`。同じ Workspace の記事にだけリンクできます。
5. **分類:** 記事は複数のドメインに属せます（`domains`）。`category` は保存場所と index の見出しに使う既存の項目です。
6. **更新:** `expected_revision` による楽観ロックを使います。同時に更新すると、後から来た方が失敗します。
7. **履歴:** 作成・更新・統合のたびに `wiki_revisions` に、作成者、メモ、出典、内容の SHA-256 を記録します（`wiki_history`）。

## Wiki 化の流れ

```text
ingest_begin(skill_ids: 同じ Workspace)  → ingest_id, SCHEMA.md
ingest_context(ingest_id)                → 対象 Skill、同じ Workspace の関連記事、index
wiki_create / wiki_update(ingest_id, …)  → ステージング（まだ反映されない）
ingest_status(ingest_id)                 → 状態とステージ済みの記事（中断後の再開）
ingest_commit(ingest_id, conflicts)      → 一括で DB と Git に反映
ingest_abort(ingest_id)                  → 破棄
```

## 原典が更新されたとき

`wiki_lint` が、古いバージョンを参照している記事（stale）を報告します。新しいバージョンを対象に Wiki 化を再実行し、`wiki_update` で記事を更新してください（Bootstrap Skill `skill-wiki-maintenance`）。

## Wiki から Skill を作るとき

- `skill_register` に `origin_type: "wiki_generated"` を指定すると、ドラフトとして保存されます。
- 既存の Skill を直すときは `skill_update` で新しいバージョンを追加します。既存のバージョン（原典）は上書きしません。
- 公開は publisher が `skill_publish` で行います。公開時に Agent Skills 形式を検証します。
