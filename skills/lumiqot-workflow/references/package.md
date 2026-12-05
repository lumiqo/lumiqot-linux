# 配布と運用

## 最小パッケージ

配布用 repo とタスク repo を分け、通常は Workflow インスタンスにタスク repo を1つ用意する。この例では各工程の Issue を同じタスク repo で直列実行し、工程ごとに Artifact Type を選ぶ。以下を配布用 repo の同じ revision に含める。例のサービスは状態ディレクトリに動作確認用ファイルを残す短いコマンドで、定期実行にも使える。

```text
.lumiqo/workflow.yaml
src/run.py
tasks/report/AGENTS.md
tasks/report/.lumiqo/artifacts/review.yaml
tasks/report/.lumiqo/artifacts/report.yaml
```

`.lumiqo/workflow.yaml`

```yaml
version: 1
name: report-example
parameters:
  source_repository:
    required: true
repositories:
  report:
    template: tasks/report
setup:
  - [python3, --version]
services:
  - name: report
    command: [python3, src/run.py]
```

`src/run.py`

```python
import os
from pathlib import Path

config = Path(os.environ["LUMIQOT_WORKFLOW_CONFIG"])
if not config.is_file():
    raise SystemExit("installation record missing")
state = Path(os.environ["LUMIQOT_WORKFLOW_STATE_DIR"])
(state / "ran.txt").write_text("ok\n", encoding="utf-8")
```

テンプレート内の `AGENTS.md` には用途と成果物の規約を、`.lumiqo/artifacts/<type>.yaml` には [型ごとの Artifact Set 定義](issues-and-artifacts.md#artifact-の検証) を置く。Installer は配布元の ref を commit SHA に解決し、archive の通常ファイルとディレクトリを展開する。dotfile と実行ビットを含められる。テンプレートのパスはパッケージルートからの相対ディレクトリで、キーごとに managed Gitea の private repo（この例では `workflow/w4-report`）の `main` に初回だけ展開される。複数のタスク repo が必要な構成では、既存仕様どおり `repositories` にキーとテンプレートを追加できる。既存の無関係な名前空間や同名 repo は衝突として扱う。再実行や新しいパッケージ revision を既存 repo の更新に使わない。

`parameters` は文字列を受け取る。既定値は `default: weekly` のように指定でき、数値や真偽値に見える文字列は引用する。関連 repo の値は `installation.yaml` に記録される設定で、クローン、権限付与、Worker workspace への追加は起こらない。関連 repo を読む場合は既存の読み取り権限を使う。Issue で関連 repo を参照する場合は、Worker の workspace manifest で認可済みの member として設定する。読み取りだけなら `read` を使い、Issue 本文で指定された入力コミットを member の worktree で確認する。

## インストールとショートカット

既定の GitHub 配布元には管理対象 Linux ユーザーの既存 `gh` 認証を使う。Internal Gitea の配布元を使うには `--provider gitea` を指定する。Worker の managed Gitea 接続と認証で、読み取り権限のある private repo も導入できる。`--ref` を省略すると配布元の既定ブランチの HEAD を使う。正確な revision のコードと依存を確認する。setup とサービスはそのユーザーの権限で動く。テンプレートを使う場合は Worker の managed Gitea、setup またはサービスを使う場合は Manager の NATS 接続ファイルを事前に用意する。秘密を `--param`、manifest の argv、ログに入れない。

```sh
lumiqot workflow install OWNER/PACKAGE --id w4 --ref v1.0.0 --param source_repository=OWNER/SOURCE
lumiqot workflow install --provider gitea --id w5 --ref v1.0.0 --param source_repository=OWNER/SOURCE OWNER/INTERNAL-PACKAGE
lumiqot workflow list --json
lumiqot shortcut resolve W4 --json
lumiqot workflow info w4 --json
```

「W4 のログを見て」のような短い指示では、まず resolve が成功し、JSON の `type` が `workflow` であることを確認する。`id` は正規化済みの `w4`、`target` は `installation.yaml` の絶対パス。次に `workflow info <id> --json` で状態と対象サービスを確認し、`services.<name>.unit` を使う。不明・退役済み ID や別種別では操作を止める。ID の自動採番も利用できる。プログラムが導入対象を確実に追跡するなら明示的な `--id` と JSON の照会を使う。

`installation.yaml` は配布元の source、source_provider、revision、Gitea 選択時の source_instance_id、parameters、タスク repo の repositories（host、instance_id、name、repository_id、initial_commit、published など）、services と状態を保持する。ホストや repo 名を推測せず記録を使う。setup とサービスの cwd は `program/`。argv 内でシェル展開やパイプを使いたい処理はプログラム側で記述する。setup はタスク repo の初期化後に順番に実行される。

- `LUMIQOT_WORKFLOW_CONFIG` はインストール記録の絶対パス。YAML ライブラリで読むか、外からは `workflow info --json` を使う。
- `LUMIQOT_WORKFLOW_STATE_DIR` は永続状態の絶対パス。DB、照合用チェックポイント、再起動後の処理状態を置く。
- `NATS_URL` と `NATS_TOKEN` は Manager が用意する接続情報。setup とサービスに渡される。

## 起動と停止

導入直後はサービスが停止・無効の状態。運用者が用途に合わせて起動する。

```sh
sudo systemctl start lumiqot-workflow-w4-report.service
journalctl -u lumiqot-workflow-w4-report.service
sudo systemctl stop lumiqot-workflow-w4-report.service
```

Installer の service は管理対象ユーザーで動き、失敗時に systemd が再起動する。Docker と NATS の unit より後に起動する順序指定は接続可能性を保証しないため、接続の準備待ちや再接続はプログラムで扱う。

常駐サービスをブート時にも起動するなら `systemctl enable` を使う。定期処理は起動ごとに終了するコマンドを登録し、運用者が管理する systemd timer からその service を指定する。たとえば対応する `.timer` の `[Timer]` に `OnCalendar=daily`、`Persistent=true`、`Unit=lumiqot-workflow-w4-report.service` を設定し、`[Install]` に `WantedBy=timers.target` を指定して timer を有効化する。Installer が登録するのは service で、運用者が追加した timer の停止・無効化・削除も運用者が行う。

失敗した導入は `workflow info w4 --json` の `status` / `stage` とエラーを確認し、原因解消後に `lumiqot workflow install --resume w4` で続ける。再開は保存済みのパッケージを使い、配布元からの再取得は行わない。完了済み setup はスキップされる。途中で止まった step が再実行されてもよいように作る。成功後の `lumiqot workflow uninstall w4` は service と `program/` を除去し ID を退役させる。タスク repo、Issue、成果物、`state/`、インストール記録、Consumer は保持される。

## 開発時の確認

Installer と Skill 登録の既存テストは `lumiqot-linux` で `go test ./...` を実行する。実 broker のテストを含める手順は README の Workflow packages にある。パッケージを導入して確認する場合は、使い捨ての環境と test repo を用意する。この例では service を起動した後に `state/ran.txt` が `ok` になり、uninstall の後にも読める。登録された Shortcut は uninstall の後に resolve が失敗する。

正本は [Workflow packages](https://github.com/lumiqo/lumiqot-linux#workflow-packages)、[manifest と Installer の実装](https://github.com/lumiqo/lumiqot-linux/tree/main/internal/workflow)、[CLI の実装](https://github.com/lumiqo/lumiqot-linux/blob/main/cmd/lumiqot/workflow.go)、[Worker workspace v2](https://github.com/lumiqo/lumiqo-worker/blob/main/docs/WORKSPACES_V2.md)。
