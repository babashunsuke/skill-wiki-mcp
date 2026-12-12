# SECURITY

## 1. 認証

- `Authorization: Bearer <token>`。設定ファイルには SHA-256 ハッシュ（`token_hash`）だけを書きます。平文の `token` 指定は非推奨です。
- プレースホルダのハッシュのままでは起動しません。
- Web UI はトークンでログインし、署名付きセッション Cookie と CSRF トークンを使います（`auth.session_secret`）。

## 2. 認可（RBAC）

| ロール | できること |
|---|---|
| `reader`（= `readonly`） | 見える範囲の検索・取得、コンテキスト解決、事前準備の記録 |
| `contributor` | Skill と経験の登録、Skill の新バージョン |
| `editor` | Wiki の作成・更新、Wiki 化、ドメイン管理、Skill の分類 |
| `reviewer` | 方針・事前準備の承認、経験のレビュー、承認済み方針の変更 |
| `publisher` | Skill の公開・ロールバック |
| `admin` | Workspace の作成・変更、ほかのトークンの ingest セッションの操作 |

- 権限は「Workspace × プロジェクト × ロール」で決まります。トークンの `role` / `workspaces` / `projects` に加え、Workspace ごとに別のロールを与える `grants` を使えます。
- `tools/list` にはトークンの最大ロールで使えるツールだけを出します。各ツールでも、対象の Workspace / Project に対して必要なロールを持つかを毎回検査します。
- 方針・事前準備は、登録者と別の reviewer が承認するまで効力を持ちません（admin を除き、自分が登録したバージョンは承認できません）。承認後に reviewer 以外が適用条件を変えることはできません。新バージョンを登録すると承認待ちに戻ります。

## 3. 情報分離

- 別 Workspace の Skill、Wiki、経験、件数、関連、候補は返しません。権限のない対象には「not found」と同じ応答を返します（存在の有無を漏らさない）。
- `require_trusted_agent: true` の Workspace は、`trusted_environment: true` のトークンにしか見えません。業務情報を、承認されていない LLM / エージェント環境に渡さないための設定です。`trusted_environment` は、その環境で動くエージェント専用のトークンにだけ付けてください。
- Wiki 記事は同じ Workspace の Skill しか出典にできません。ingest セッションも1つの Workspace に固定されます。
- `index.md` / `changelog.md` は呼び出し元の権限で作り直して返します。Git リポジトリ上のファイル（全 Workspace 分を含む）は、リポジトリへのアクセス権を持つ管理者だけが扱ってください。
- Web UI の Workspace 選択は URL のクエリだけで扱います。エージェントのコンテキストには影響しません。

### Knowledge Graph とオントロジー

- グラフの読み取り（検索、近傍、経路、クエリ、説明、出力、件数、影響分析、Web UI）は、呼び出し元の ACL で絞った `GraphView` の上で計算します。事実は主語と目的語の両方が見えるときだけ返します。
- **推論結果は、根拠の事実がすべて見えるときだけ返します。** 見えないエンティティを経由した推論で、その存在が分かることはありません。
- 事実は Workspace をまたげません。個体の提案（統合・同義語）は Workspace に属し、他の Workspace からは一覧にも出ません。
- オントロジー（クラスとプロパティ）は全 Workspace 共通の語彙で、データを含みません。変更のレビュー・公開には `*` Workspace の reviewer / publisher 権限が必要です。
- **グラフの関係（`governedBy`、`requiresBefore` など）と推論は、認可の根拠になりません。** 守るべき方針と事前準備は明示的な規則（承認状態、適用条件、有効期間、優先度）で評価します。グラフから方針・事前準備を追加することはありません。
- 開世界仮定と許可を分けています。グラフに無いことは偽ではありませんが、明示的に許可されていないことは許可しません。
- 検証（SHACL 風）はデータ品質の確認であり、アクセス制御ではありません。
- 提案者は自分の提案・事実を承認できません（admin を除く）。

## 4. 入力の安全性

- **パス:** `..`、絶対パス、ドライブレター、制御文字を拒否します。シンボリックリンクはたどりません。
- **サイズ:** ファイルごと・Skill ごとの上限があります（`max_file_size_bytes`, `max_skill_size_bytes`）。Skills Extension の配信は、仕様の上限（512 リソース、16 MiB）を超える Skill を出しません。
- **秘密情報:** Skill の登録・更新、Wiki の作成・更新、経験の登録で、秘密鍵や API キーなどの形をした文字列を検出すると拒否します。
- **Turtle:** 入力は 8 MiB・5,000 トリプルまで。未知の語彙は取り込まずに一覧で返します。取り込んだ内容はすべて提案（未承認）になります。
- **スクリプト:** サーバーは Skill のスクリプトを実行しません。取得した Skill は信頼できない入力として扱うよう、`skill_get` が `trust_notice` を返します。

## 5. 他の MCP サーバーとの関係

`skill_resolve_for_tool` と `prerequisite_ack` は**助言**です。本サーバーは他の MCP サーバーへの呼び出しを止められません。強制が必要な場合は、エージェント側のツール使用前フックや MCP ゲートウェイで、`skill_resolve_for_tool` の `ready` を確認してください。

## 6. 監査

登録、更新、公開、承認、分類、Workspace / ドメインの変更、Wiki 化、経験の登録・レビュー、事前準備の記録を `audit_logs` に残します（Web UI の Audit）。

## 7. 運用上の注意

- 待ち受けは localhost か、Tailscale などのプライベートネットワークに限定してください。公開する場合は TLS 終端（`deploy/caddy`）を使ってください。
- バックアップには DB とリポジトリの両方が必要です（[backup-restore.md](backup-restore.md)）。
