# Lumiqot Worker 利用マニュアル

## 起票先と受付条件

- **GitHub** は Worker に個別登録されたリポジトリ、または設定済みの topic 探索で管理対象になったリポジトリです。起票と返信はリポジトリ所有者または現在の collaborator が行います。第三者の報告を依頼にする場合は、権限のある人が参照元と依頼内容を記載した別 Issue を作成します。
- **Managed Gitea** は Worker が管理するローカルの Gitea（既定は `http://127.0.0.1:3031`）です。個別登録や topic 設定なしでリポジトリを検出し、実行可能なリポジトリに `codex` ラベルを作成します。インスタンスの全ユーザーが依頼できます。起点の workspace に設定された書き込み可能な GitHub リポジトリへの変更も依頼できます。

管理対象の開いている Issue に `codex` ラベルを付けると、Worker が Webhook または定期照合を通じて、認可やリポジトリの追加選択条件（Issue Type や Issue Form など）を満たす依頼を自動で処理します。Pi を選ぶ場合もラベルは `codex` です。

## 起票と進捗確認

本文に目的、作業範囲、完了条件を記載します。実行設定を指定する場合は、以下の例のように本文の独立した行に置きます。例の内側を `issue.md` に保存してください。

```markdown
/ai timeout 60m
/ai provider codex

README のインストール手順を現行 CLI に合わせて更新してください。

## 完了条件

- 記載したコマンドが現行 CLI で使えることを確認する。
```

認証済みの `gh` または `tea` を使います。例のリポジトリ名、Gitea のログイン名、確認時の Issue 番号 `42` は実際の値に置き換えてください。Gitea のログイン名は `tea login list` で確認できます。Gitea の `--repo` には実際の `owner/repo` を指定します。

```sh
gh issue create --repo owner/repo --label codex --title 'インストール手順を更新' --body-file issue.md
gh issue list --repo owner/repo --label codex --state all
gh issue view 42 --repo owner/repo --comments
```

```sh
tea issues create --login managed-login --repo owner/repo --labels codex --title 'インストール手順を更新' --description-file issue.md
tea issues list --login managed-login --repo owner/repo --labels codex --state all
tea issues --login managed-login --repo owner/repo --comments 42
```

Worker は Issue のコメントに進捗や結果を記録します。確認や追加作業が必要な場合は Issue を開いたまま待機します。質問への回答や追加依頼は、権限のある人が開いている対象 Issue に通常のコメントとして投稿します。結果に応じて Worker が Git への反映や Issue のクローズを行います。反映に失敗した場合は Issue を開いたままにします。

## `/ai` ディレクティブ

起票本文の最上位に `/ai キー 値` を1行ずつ記載します。キーと列挙値は大文字・小文字を区別します。行内の空白で区切り、値を引用符で囲んだり行末に説明を付けたりしないでください。フェンス付きコードブロック、引用、行頭の4スペースまたはタブによるインデント、行頭から始まる HTML コメント内の例は読み飛ばします。

| 書式と例 | 意味と省略時の動作 |
| --- | --- |
| `/ai timeout 60m` | 1ターンの時間上限。省略時は受付時の Worker 設定 `timeout_seconds`。 |
| `/ai provider codex` | 実行エンジンを指定。値は `codex`、`pi openai`、`pi openai-codex`。省略時は `provider_defaults.codex`、未設定なら Codex CLI。 |
| `/ai model <モデルID>` | 使用するモデルを指定。省略時は Codex の既定、または Pi の provider 別既定。 |
| `/ai effort high` | 推論レベルを指定。省略時は使用する CLI の既定。 |
| `/ai branch release/v2` | 通常の書き込み可能なリポジトリ共通の作業起点・反映先。省略時は `main`。 |
| `/ai artifact-type report` | Issue 所属リポジトリの `.lumiqo/artifacts/report.yaml` を使って成果物の出力先を用意。省略時はこの出力機能を無効化。 |
| `/ai needs #13` | 指定 Issue の Worker による正常完了を待つ。1行につき1件。省略時は依存待ちなし。 |

`needs` だけ複数行指定できます。ほかのキーの重複、未知のキー、不正な値は受付時のエラーになります。設定は初回受付時に固定され、本文編集、返信、復旧でも引き継ぎます。受付前の入力エラーは本文を修正してください。受付済みの設定を変えるには別 Issue を起票します。

`/ai retry` と、第三者 Issue をコメントで採用する旧 `/ai` 操作は廃止済みです。Issue コメントによる実行中ジョブの停止・再起動にも対応していません。

### 実行時間、モデル、推論レベル

- `timeout` は秒の整数倍になる正の時間です。単位付きで `60s`、`60m`、`2h`、`1h30m` のように指定します。待機時間を除き、実装から必要な自動統合・成果反映までの1ターンに適用します。個々の Git 操作の上限も適用されます。
- `model` は英数字で始まる1〜200文字で、以降に英数字と `._:/-` を使えます。Pi では選択した provider 内の完全なモデル ID を指定します。同じ provider 名を接頭辞として付ける形式も使えます。Pi ではコロンを使わず、推論レベルは `effort` で指定します。
- `effort` の構文上の値は `none`、`minimal`、`low`、`medium`、`high`、`xhigh`、`max`、`ultra` です。Worker は選んだ CLI とモデルがその値を受け付けるか検証します。Pi は `none` を `off` に変換し、`ultra` は受け付けません。実装と必要な自動統合には同じ provider・モデル・effort を使います。

たとえば、Pi の `openai` provider で利用可能なモデルとして `gpt-5.6-sol` を指定する場合は次のように書きます。

```text
/ai provider pi openai
/ai model gpt-5.6-sol
```

### 作業ブランチ

`/ai branch release/v2` を使う場合は、起点と関連するすべての通常の書き込み可能リポジトリの上流に `release/v2` を用意してください。実行中に接続する書き込み可能リポジトリにも同じブランチが必要です。読み取り専用メンバーは既存の ref を維持し、Persistent Local（`+local`）は `main` を使います。既定以外のブランチを指定したジョブでは、リポジトリを新規作成して接続する機能は使えません。

ブランチ名には、空白・制御文字・`~^:?*[\` を使用できません。`@` 単独、先頭の `-`、末尾の `.`、途中の `..` と `@{`、およびスラッシュで区切った空の要素・ドットで始まる要素・`.lock` で終わる要素も不可です。

### 成果物の保存

`artifact-type` は英小文字・数字・ハイフンで構成する1〜64文字で、先頭は英小文字または数字です。たとえば `/ai artifact-type report` を指定する前に、書き込み可能な Issue 所属リポジトリの所定のブランチに `.lumiqo/artifacts/report.yaml` を通常ファイルとして用意します。Persistent Local が利用可能であることも必要です。定義や出力先のパスにシンボリックリンクは使えません。

本文に「調査結果を `$LUMIQO_ARTIFACT_DIR/report.md` に保存」と書くと、実行時に用意される起点の `+local` 内の `results/<Issue番号>/` を保存先として指定できます。正常な回答や成果反映の際に、Worker が Persistent Local の変更を内部 Gitea に保存します。

### 先行 Issue の完了待ち

```text
/ai needs #13
/ai needs owner/other-repo#5
/ai needs http://127.0.0.1:3031/owner/local-repo/issues/7
```

`#番号` は同じリポジトリ、`owner/repo#番号` は同じサービスのリポジトリです。サービスをまたぐ場合は完全な Issue URL を使います。GitHub は Worker が使うホストの HTTPS URL（例 `https://github.com/owner/repo/issues/5`）、Managed Gitea は設定されたローカル URL とポートを指定します。URL は `/owner/repo/issues/番号` で終え、クエリやフラグメントを付けません。

すべての依存先が同じ Worker の状態 DB に正常完了として記録されるまで待ちます。依存先は起票者が Worker の入力認可上利用できる管理対象リポジトリの Issue に限ります。不正な参照、自己参照、読めない Issue は受付時にエラーになり、重複参照は1件にまとめます。先行 Issue の起票やラベル付与は依頼者が行います。

手動クローズ、無効、失敗、保留、回答待ち、部分反映後の継続待ちは依存条件を満たしません。待機中は実行枠、workspace ロック、実行時間を消費しません。依存待ちの詳細は管理者が Worker の `-mode status` の `scheduling.unresolved_needs` で確認できます。依存が循環した場合は、関係する依頼を取り消し、循環しない設定で起票し直してください。
