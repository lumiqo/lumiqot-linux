---
name: lumiqot-workflow
description: 単一 Python スクリプトを stdin から登録し、Internal Gitea の Issue から Lumiqot Workflow を起動する。Issue Worker、Git Artifact、JetStream を組み合わせる Workflow の開発に使う。
---

# Lumiqot Workflow

登録対象の Workflow は PEP 723 メタデータ付きの単一 Python スクリプトとして実装する。決定論的な処理はコードで実行し、判断や生成が必要な部分だけを、独立して実行できる Issue として Worker に委任する。入力、期待する Artifact、完了条件を Issue ごとに明記する。

Installer は Workflow ごとに Internal Gitea の task repo と共通 Artifact 定義を用意する。すべての Issue は `results.jsonl` に出力し、Worker は primary の `+local` に成果を保存する。付随ファイルは同じ Issue の `files/` に保存し、該当レコードから相対パスで参照する。

スクリプトは `@workflow` で async 関数を定義し、`await agent(...)` と `await parallel(...)` を使う。条件分岐・反復は Python で書く。SDK が入力参照つき Issue の起票、JetStream での完了待ち、Git commit と成果の検証を行う。同じ repo 内の Worker 実行順序を前提にせず、`parallel` の返り値はリクエスト順に扱う。

SDK が検証済み結果を台帳に保持し、再起動時に固定したスクリプトから処理を再生する。起票内容と順序は決定論的に組み立てる。Worker で失敗した Issue は既存の復旧手順で扱う。サービスとログには systemd と journald を使う。

- スクリプトの構成、導入と運用には [配布と運用](references/package.md) を読む。
- タスク投入、認可、静的依存、成果物の検証には [Issue と Artifact](references/issues-and-artifacts.md) を読む。
- SDK の購読基盤を調べる場合は [JetStream 購読](references/jetstream.md) を読む。

CLI は引数配列で実行し、終了状態と JSON / REST の契約を使う。Issue の書き込みは明示的に認可された Workflow 実行主体に限る。Worker 内の AI は Issue 操作や push を行わず、成果の反映と応答を Worker に委ねる。信頼済みのスクリプトと依存を導入する。
