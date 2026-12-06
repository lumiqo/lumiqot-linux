# Issue と Artifact

Installer の ready 応答から取得した `root_issue.body` に依頼内容を追記する。明示的に認可された呼び出し元が、指定された managed Gitea アカウントで `root_issue.url` に `title`、`body`、`labels: [root_issue.label_id]` を渡して起票する。Worker 内の AI は成果を作業ツリーに保存し、公開と応答を Worker に委ねる。[Worker の認可](https://github.com/lumiqo/lumiqo-worker/blob/main/docs/INPUT_AUTHORIZATION.md)

SDK は各 `agent` に対し、共通の `/ai artifact-type workflow-results`、検証済み入力の参照、保存先と出力契約を Issue 本文に追加する。関連 repo へのアクセスは認可済みの workspace を使う。Worker は `LUMIQO_ARTIFACT_DIR` に primary の `+local` の `results/<issue_number>/` を渡す。[Worker の Artifact 出力](https://github.com/lumiqo/lumiqo-worker/blob/main/docs/WORKSPACES_V2.md#issue-の-artifact-出力)

出力は UTF-8 の `results.jsonl` に 1 行 1 JSON 値を保存する。空集合は 0 バイトのファイルで表す。大きなレポートや画像は `files/` に保存し、該当 JSON オブジェクトの `files` 配列に `files/report.md` のような相対パスを入れる。成果参照は companion の公開済み commit SHA と Issue 番号を使い、移動するブランチ先端の内容で代用しない。

`Results` を入力に渡すと JSONL 全体が、個々の `Record` を渡すと特定行と添付ファイルが参照される。SDK は Worker の `completed` イベントを受け、公開 branch に属する commit、正確な成果パス、ファイルモード、JSONL と付随ファイルのパスを検証する。欠落、不正 JSON や検証に失敗した入力は後続処理に使えない。

Worker で停止した処理は同じ Issue の再試行・復旧で再開する。SDK は検証済み成果を再利用し、起票の応答が不明なときは Gitea の開閉両方の Issue を内部 marker と作成者で照合する。再起動時の制約と Map/Reduce のサンプルは SDK を参照する。[SDK v2](https://github.com/lumiqo/lumiqot-workflow-sdk-python)
