# スクリプトの導入と運用

[SDK の実行例](https://github.com/lumiqo/lumiqot-workflow-sdk-python/blob/main/examples/workflow.py)を参考に、PEP 723 の `script` ブロックと `lumiqot` TOML コメントブロックを持つ Python スクリプトを用意する。依存には SDK の Git URL を指定できる。スクリプトでは `script_workflow()` から Workflow を構築し、hook を登録して `await workflow.run()` を呼ぶ。

```sh
lumiqot workflow install < workflow.py > installed.json
```

`lumiqot` ブロックでは `name`、`description`、`root_types`、`root_authors` と `[artifacts]` を指定する。型ごとに必要な相対パスを `[artifacts]` に列挙する。許可する root 投稿者の ID は Internal Gitea の数値 ID。関連 repo があれば Worker 名 `owner/repo` または `owner.gitea/repo` を `repositories` に列挙する。Installer が `main` の read member として workspace v2 manifest を生成する。

Installer が private repo `workflow/NAME` に入力ソースと生成した定義を初回コミットし、既存の Worker 機能で `+local` を用意する。NATS、Gitea と永続状態は実行環境から渡される。秘密を入力、依存 URL やログに書かない。信頼された呼び出し元が利用する。

JSON が返ったら `root_issue.body_by_type` から型に対応する本文を選び、依頼内容を追記する。返された repo に、`root_issue.author_ids` のいずれかのアカウントで `codex` ラベル付き Issue を起票する。REST で送る場合は `root_issue.url` と `root_issue.label_id` を使う。marker と型の指定行はそのまま使う。

```sh
journalctl -u lumiqot-workflow-script-NAME.service
lumiqot workflow uninstall NAME
```

起動失敗の原因を解消してから同じバイト列を stdin に渡す。変更したスクリプトには別名を使う。起動準備が完了した登録は systemd がブート時とプロセス終了後に再起動し、同じ SQLite と durable を使う。uninstall で unit を取り除いた後も、repo、Issue、成果物、永続状態は残る。

詳細は [CLI の手順](https://github.com/lumiqo/lumiqot-linux#script-workflows)、[Worker workspace v2](https://github.com/lumiqo/lumiqo-worker/blob/main/docs/WORKSPACES_V2.md)。
