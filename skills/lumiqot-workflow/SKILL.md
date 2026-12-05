---
name: lumiqot-workflow
description: Lumiqot Workflow の配布用 GitHub repo を設計し、Workflow Installer と Global Shortcut を使って導入・運用する。Issue Worker、Git Artifact、JetStream を組み合わせる Workflow の開発に使う。
---

# Lumiqot Workflow

Workflow は通常の Node.js / Python / Go プログラムとして実装する。決定論的な処理はコードで実行し、判断や生成が必要な部分だけを、独立して実行できる Issue として Worker に委任する。入力、期待する Artifact、完了条件を Issue ごとに明記する。

固定の依存は `/ai needs`、実行時の分岐・起票・fan-out/fan-in はプログラムが扱う。確定した Git commit の Artifact を受け渡しに使う。AI 同士の通信や無条件の AI 再試行を前提にしない。常駐・定期実行・ログには systemd service / timer / journald を使う。

- 配布 repo の構成、導入、短い指示「W4」からの解決、運用には [配布と運用](references/package.md) を読む。
- タスク投入、認可、静的依存、成果物の検証には [Issue と Artifact](references/issues-and-artifacts.md) を読む。
- イベントで駆動する場合は [JetStream 購読](references/jetstream.md) を読む。

CLI は引数配列で実行し、終了状態と JSON / REST の契約を使う。Issue の書き込みは明示的に認可された Workflow 実行主体に限る。Worker 内の AI は Issue 操作や push を行わず、成果の反映と応答を Worker に委ねる。信頼済みの配布 revision を導入し、設定値として受け取った既存 repo は変更しない。
