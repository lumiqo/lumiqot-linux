# JetStream 購読

## 接続と購読対象

Manager は loopback の `nats://127.0.0.1:4222` で JetStream を運用する。標準の stream は `LUMIQO_EVENTS`、対象は `lumiqo.events.>`、file storage と LimitsPolicy。初期値は 30 日・1 GiB で、実際の制限は稼働環境の stream 設定を確認する。setup / service では `NATS_URL` と `NATS_TOKEN` を使用する。手動 CLI で接続する際は Manager の手順で `/etc/lumiqo/nats/clients/<uid>.env` を読み込み、`nats --no-context` を使う。共有トークンには同一アカウント内で広い権限があり、Consumer 名は権限境界にならない。[Manager の NATS 設定](https://github.com/lumiqo/lumiqo-manager#nats-event-bus)

Worker の Issue イベントは `lumiqo.events.issue.started`、`lumiqo.events.issue.completed`、`lumiqo.events.issue.failed`。v1 JSON は `version`、`event_id`、`type`、`timestamp`、`provider`、`repository`、`issue_number`、`job_id`、`turn`、`attempt`、`status` と、省略可能な `commits`、`artifact_type`、`artifact_commit` を持つ。購読側は version・type と必須項目を検証し、台帳の対象 provider、Worker の repo 識別名、Issue 番号と突き合わせる。未知フィールドは無視する。通知の `completed` は Worker の正常完了を示し、回答のみの完了も含む。`artifact_type` は初回受付で確定した型で、`started`、`completed`、`failed` に共通する。型なしの Issue やフィールド追加前のイベントでは省略される。購読自体は省略を許容し、型付き成果を待つタスクでは起票記録の型と一致する場合に成果検証へ進む。型付きの正常完了で取得先を特定できる場合、`artifact_commit` に primary の `+local` の `repository`、`branch`、公開済みの `sha` が入る。Daemon は [確定 commit と Artifact](issues-and-artifacts.md#確定-commit-から読む) を検証し、期待する `+local`・branch のコミット、成果ファイル、scan の成功がそろってから後続処理に使う。保留や手動 close は完了通知の根拠にできない。Worker が AI を起動する入力は認可された Issue で、JetStream は確定した状態遷移の通知に使う。[Worker のイベント仕様と実行可能な Node.js 購読例](https://github.com/lumiqo/lumiqo-worker/blob/main/docs/ISSUE_EVENTS.md)

`failed` は Worker が処理を断念したことを示す。クオータや個別の失敗原因はこの通知から推定しない。待機や自動再試行中のロック解除は失敗通知の根拠にしない。SDK は失敗を永続化し、その Issue の await で `IssueFailed` を返す。呼び出し側が捕捉しない場合、root は同じ Issue の新しい Worker イベントが届くまで停止する。`turn` と `attempt` をこの順で比較し、古い試行の遅延通知や同じ試行の遅延した `started` で確定済みの状態を巻き戻さない。同じ試行の復旧後に `completed` が届いた場合も成果を検証してから成功に更新する。

## Consumer の作成と実行

接続環境変数を設定した隔離 broker で試す argv。stream が事前に用意されていることが前提。

```python
import subprocess

subprocess.run(
    ["nats", "--no-context", "consumer", "add", "LUMIQO_EVENTS",
     "report-w4-test-issues", "--filter", "lumiqo.events.issue.*",
     "--pull", "--deliver=all", "--ack=explicit", "--defaults"],
    check=True, timeout=15,
)
```

実運用では環境・インスタンス ID・用途を含んだ安定した名前を使う。Consumer を一度作成し、再起動後は同じ名前に bind する。既存 Consumer の filter や ack policy が意図と合うか確認する。別々に全通知を受けるインスタンス間では別名にする。テストはループバックの別 broker、別 store、別接続情報を用い、本番の Issue や Consumer、ACK 位置に触れない。

- 明示 ACK の durable pull で小さな batch と期限を使う。ACK 前に `event_id` と処理結果を `LUMIQOT_WORKFLOW_STATE_DIR` の DB に同一トランザクションで保存する。既処理なら副作用を繰り返さず ACK する。外部副作用は永続 outbox と冪等キーで管理し、Issue POST の結果が不明なら台帳と API を照合する。複数回の配送や異なる順序を想定する。同じ `job_id` に復旧後の `completed` が届く場合があるため、ジョブ ID だけで重複排除しない。集約の起票 intent はイベント ID と別に安定したタスクキーで一意に管理する。
- `AckWait` は通常の処理時間を見込んで設定する。未完了の処理は ACK せず、再配送時に保存済み状態から続ける。恒久的な検証エラーは診断と隔離を永続化し、無限に同じ AI 処理を起動しない。
- broker 停止、初回接続の失敗、再接続を扱う。期限付き pull を使い、一時エラーには上限付きバックオフを入れる。再起動時も同じ durable と DB から再開する。SIGTERM で新規 pull を止め、進行中の処理を期限内に確定させ、確定したものだけ ACK して接続と DB を閉じる。systemd には異常終了を終了コードで返す。
- Stream の保持期間・容量を超える停止や Consumer の消失では、未処理イベントが再生できない場合がある。stream の先頭 sequence と保存済みの進捗、Consumer 状態を照合する。未確定のタスクは永続台帳、Issue API、認可済み運用者が参照する Worker の状態、確認済み Git ref と SHA から再照合する。close だけで Worker の正常完了を推定せず、確定できない行は人間の確認を待つ。

[JetStream pull consumer の仕様](https://docs.nats.io/learn/jetstream/pull-consumers)。接続と保持の正本は Manager、subject と envelope の正本は Worker。Worker の Node.js 例を常駐化する際は固定 Consumer 名と DB のパスをインスタンスに合わせ、上記の停止・再接続・照合を組み込む。
