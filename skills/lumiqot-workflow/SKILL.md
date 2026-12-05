---
name: lumiqot-workflow
description: Lumiqot Workflow のGitHub または Internal Gitea の配布用 repo を設計し、Workflow Installer と Global Shortcut を使って導入・運用する。Issue Worker、Git Artifact、JetStream を組み合わせる Workflow の開発に使う。
---

# Lumiqot Workflow

Workflow は通常の Node.js / Python / Go プログラムとして実装する。決定論的な処理はコードで実行し、判断や生成が必要な部分だけを、独立して実行できる Issue として Worker に委任する。入力、期待する Artifact、完了条件を Issue ごとに明記する。

原則として Workflow インスタンスごとに、配布用 repo とは別のタスク repo を1つ用意する。同じ repo の Issue は Worker が直列実行する前提で設計し、成果の種類は起票本文の `/ai artifact-type <type>` で選ぶ。定義はタスク repo の `.lumiqo/artifacts/<type>.yaml` に置く。型付き Issue には Persistent Local が必要で、Worker は primary の `+local` に成果を保存する。

固定の依存は `/ai needs`、動的な分岐・起票・fan-out/fan-in は Daemon が扱う。Daemon は後続 Issue の本文に入力元の Issue 番号、`+local` の repo 識別名、検証済み SHA と成果パスを記載し、Worker はその commit の `results/<issue_number>/` を参照する。関連 repo は認可済みの workspace 経由で参照する。

Daemon は JetStream の `artifact_type` を起票時の型と照合し、`completed` を受けた後に、`artifact_commit` で指定された `+local` の公開済み SHA、成果ファイル、標準配布の `artifact-collector scan --json` の結果を確認する。AI 同士の通信や無条件の AI 再試行を前提にしない。常駐・定期実行・ログには systemd service / timer / journald を使う。

Daemon は `failed` を台帳に保存し、失敗で停止したタスクを成果待ちと区別する。Reduce の成功条件には検証済み成果だけを使う。

- 配布 repo の構成、導入、短い指示「W4」からの解決、運用には [配布と運用](references/package.md) を読む。
- タスク投入、認可、静的依存、成果物の検証には [Issue と Artifact](references/issues-and-artifacts.md) を読む。
- イベントで駆動する場合は [JetStream 購読](references/jetstream.md) を読む。

CLI は引数配列で実行し、終了状態と JSON / REST の契約を使う。Issue の書き込みは明示的に認可された Workflow 実行主体に限る。Worker 内の AI は Issue 操作や push を行わず、成果の反映と応答を Worker に委ねる。信頼済みの配布 revision を導入し、設定値として受け取った既存 repo は変更しない。
