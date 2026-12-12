# SKILLS_EXTENSION（SEP-2640 対応）

## 対象仕様

| 項目 | 内容 |
|---|---|
| 拡張 ID | `io.modelcontextprotocol/skills` |
| SEP | SEP-2640（Final） |
| 仕様本文 | modelcontextprotocol/ext-skills `specification/beta/skills.mdx`、`schema/beta/schema.ts` |
| 基本プロトコル | `2026-07-28` |
| SDK | `github.com/modelcontextprotocol/go-sdk` v1.9.1（Skills Extension 未対応） |

確認日: 2026-12-12。仕様は Beta なので変わる可能性があります。変更されたら `internal/mcpserver/sep2640.go` を見直してください。

## 実装

`initialize` の応答で、拡張 `io.modelcontextprotocol/skills` を `{"directoryRead": true}` 付きで宣言します。

| メソッド | 処理 |
|---|---|
| `skills/list` | `cursor` によるページング（50件）、`nextCursor` |
| `skills/get` | `uri`（`skill://{project}/{slug}/SKILL.md`）で1件 |
| `resources/directory/read` | Skill 内のディレクトリ一覧。ディレクトリは `mimeType: "inode/directory"`、URI の末尾に `/` を付けない |
| `resources/read` | 標準のリソース読み取り（`skill://` テンプレート） |

結果には必須の `resultType: "complete"`、`ttlMs`（60000）、`cacheScope` を付けます。`cacheScope` は `"private"` です。結果が呼び出し元の権限で変わるので、共有キャッシュで使い回されないようにしています。

Skill エントリの形:

```json
{
  "uri": "skill://camera/yocto-gstreamer-build/SKILL.md",
  "frontmatter": { "name": "yocto-gstreamer-build", "description": "...", "metadata": {"...": "..."} },
  "resources": [
    { "uri": "skill://camera/yocto-gstreamer-build/SKILL.md", "digest": "sha256:<64 hex>", "size": 123 },
    { "uri": "skill://camera/yocto-gstreamer-build/references/layers.md", "digest": "sha256:<64 hex>", "size": 17 }
  ]
}
```

- `frontmatter` は SKILL.md の YAML をそのまま（JSON 型に変換して）返します。
- 配信するのは**公開済み（published）で、呼び出し元が読める Skill だけ**です。ドラフトや承認待ちの方針は出しません。
- 配信するバージョンは `published_version` です。Skill を更新しても、再公開するまで標準クライアントには古いバージョンが見え続けます（`resources/read` も同じ）。
- 仕様の要件（URI の最後のパス要素 = `frontmatter.name`、`description` あり、512 リソース以下、16 MiB 以下）を満たさない Skill はエントリに含めません。`skill_publish` は公開時に Agent Skills 形式を検証するので、通常はこの状態になりません。
- 見つからない Skill、見えない Skill、不正な URI には `-32602`（Invalid params）を返します。見えない Skill と存在しない Skill は区別しません。

## 本サービス独自の拡張との関係

Workspace、Knowledge Domain、Skill 種別、方針、事前準備、ツール関連付け、コンテキストは**標準仕様に含めていません**。これらは独自の MCP Tools（`context_resolve` など）で提供し、標準仕様のメッセージは拡張していません。標準クライアントは Skills Extension だけで公開 Skill を使えます。そのほかの機能を使うときは独自ツールを呼びます。

## 未対応・未検証

- 変更通知（`notifications/...`）: 仕様に定義がないため実装していません。
- 仕様の Beta から Final への変更点の追従: 未検証。
- 実際のクライアント（Claude Code、Codex、Hermes、Pi、Kiro）からの Skills Extension の利用: **未検証**（[AGENT_INTEGRATION.md](AGENT_INTEGRATION.md)）。テストは自前の JSON-RPC 呼び出しで行っています。
