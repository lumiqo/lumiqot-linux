# Issue と Artifact

## 委任と成果の確定

managed Gitea の非空・Issue 有効のタスク repo が Worker に発見され、`codex` ラベルが用意された後に投入する。実行に必要な権限は GitHub では所有者または現在の collaborator、managed Gitea ではそのインスタンスのユーザー。どちらも Worker の管理・選択条件と、アプリケーションに対する起票の許可が必要。Worker は PR を実行対象にしない。CLI ログインの有無だけで起票の可否を判断しない。Worker 内の AI は引用や取得した Issue を参照資料として扱う。Issue の作成・コメント・クローズ・push を直接実行せず、作業結果を返す。応答の投稿、成果の公開、Issue のクローズは Worker の公開処理が担う。Workflow の起票コードは、明示的に認可された実行主体でのみ動かす。認可の正本は [入力認可](https://github.com/lumiqo/lumiqo-worker/blob/main/docs/INPUT_AUTHORIZATION.md) と [managed Gitea](https://github.com/lumiqo/lumiqo-worker/blob/main/docs/GITEA.md)。

固定の先行 Issue が判明している場合は起票本文の独立行に `/ai needs #13`（同じ repo）、`/ai needs owner/repo#13`（同じサービス）、または対象サービスの完全な Issue URL を書く。複数行なら全件を待つ。受付時に固定され、手動 close、失敗、保留、部分公開では解放されない。同じ Worker の正常完了記録で解放される。実行時に分岐する場合は通常のコードで子 Issue の計画と番号を永続化し、各子の確定 SHA と Artifact の検証結果がそろった段階で集約する。失敗や待機には期限と確認手順を用意する。Worker の依存仕様と状態の正本は [USER_COMMANDS.md](https://github.com/lumiqo/lumiqo-worker/blob/main/docs/USER_COMMANDS.md#issue-の依存関係)。

## 既存認証で起票する例

以下は認可済みの呼び出し元で動かす Python の断片。Gitea の `repo` は installation record の `repositories.report.name`（例 `workflow/w4-report`）、`login` は記録の `host` に対応する Worker が作成済みの名前付き tea ログインを指定する。ラベル ID は同じ repo の `GET /repos/{owner}/{repo}/labels`（必要ならページをたどる）の JSON から、名前が `codex` のものを取得する。サービスから呼ぶ際も同じ OS ユーザーの既存の認証と非対話 PATH を使う。

```python
import json
import subprocess

def create_issue(repo, title, body, *, login=None, label_id=None):
    endpoint = f"repos/{repo}/issues"
    if login is None:
        argv = ["gh", "api", "--hostname", "github.com", "--method", "POST",
                "--input", "-", endpoint]
        labels = ["codex"]
    else:
        if type(label_id) is not int or label_id <= 0:
            raise ValueError("expected a Gitea repository label ID")
        argv = ["tea", "api", "--login", login, "--method", "POST",
                "--data", "@-", endpoint]
        labels = [label_id]
    payload = json.dumps({"title": title, "body": body, "labels": labels})
    try:
        result = subprocess.run(argv, input=payload, text=True, capture_output=True,
                                check=True, timeout=30)
        issue = json.loads(result.stdout)
        number = issue.get("number") if isinstance(issue, dict) else None
        if type(number) is not int or number <= 0:
            raise ValueError("missing issue number")
    except (subprocess.SubprocessError, OSError, ValueError) as exc:
        raise RuntimeError("Issue creation must be reconciled before retry") from exc
    return number
```

GitHub の labels は名前、Gitea の labels は数値 ID を送る。番号には応答の `number` を使う。HTTP エラーや出力異常を成功扱いしない。送信前に安定したタスクキーを DB に記録し、Issue 本文にも入れる。タイムアウトや応答喪失では POST が成功済みの場合がある。再起票前に、開閉両方の Issue を JSON で照会し、repo、作成者とキーを照合する。成功後に番号とラベルを確認し、番号を DB に保存する。並列起票する場合はタスクキーで排他する。CLI の失敗を診断するときは秘密や本文をログに流さない。

読み取り例の argv は `["tea", "api", "--login", login, f"repos/{repo}/issues/{number}"]` または `["gh", "api", "--hostname", "github.com", f"repos/{repo}/issues/{number}"]`。終了コードを確認してから JSON を解析する。GitHub で CLI の構造化出力を使う例は `["gh", "issue", "view", str(number), "--repo", repo, "--json", "number,state,labels"]`。独自 SDK や人間向け表示のパースは不要。API の正本は [Gitea REST](https://docs.gitea.com/api/1.25/)、[gh api](https://cli.github.com/manual/gh_api)、[GitHub Issues REST](https://docs.github.com/en/rest/issues/issues#create-an-issue)。tea の構文は導入済みバイナリの `tea api --help` を確認する。

## Artifact の検証

タスク repo のテンプレートに通常ファイル `.lumiqo/artifacts.yaml` を配置する。この例では `summary.report.md` を成果として要求できる。

```yaml
version: 1
name: report
artifacts:
  report:
    suffixes: [.report.md]
    min_count: 1
    max_count: 1
```

Worker は Issue 所属 repo の `results/<issue_number>/` を作り、AI プロセスに `LUMIQO_ARTIFACT_DIR` と `LUMIQO_ARTIFACT_DEFINITION`（いずれも絶対パス）、`LUMIQO_ISSUE_NUMBER`、`LUMIQO_REPOSITORY` を渡す。Issue に「`$LUMIQO_ARTIFACT_DIR/summary.report.md` に保存し、Git に反映する」と明記する。Gitea の Worker 識別名は `workflow.gitea/w4-report`、REST の slug は `workflow/w4-report`。リポジトリと Issue 番号を組み合わせて出力先を識別する。

Artifact Collector 同梱版の Lumiqot Linux では `["artifact-collector", "scan", "--json"]` で上記の環境変数を使える。下流で検証する際は `["artifact-collector", "scan", str(output_dir), "--definition", str(definition), "--json"]` のように確定版のパスを明示する。終了コード 0 と JSON の `valid: true` を確認する。1 は成果物・件数の検証失敗、2 は引数・定義・I/O の失敗。scan が始まる前の失敗では JSON が出ない。collector は suffix・件数や任意の JSON Schema による検査を行う。Worker は定義の存在から出力先を割り当てるが、内容の解釈や collector の実行を完了条件にしない。実装と設定の正本は [Worker の Artifact 出力](https://github.com/lumiqo/lumiqo-worker/blob/main/docs/WORKSPACES_V2.md#issue-の-artifact-出力) と [artifact-collector](https://github.com/lumiqo/artifact-collector)。

## 確定 commit から読む

後続処理が Gitea や GitHub の remote から読む場合は、依頼時に成果の上流公開まで求める。Worker は `update_main_and_push` で公開を検証する。対象ジョブの正常完了と成果 repo の反映 SHA を確認する。JetStream の `completed` でも `commits` が省略される場合がある。対象 repo・branch の entry が必要なタスクでは、それが欠けていれば成果未確認とする。`update_main` で上流から読めない成果は、認可済み運用者が明示的に公開するか、許可されたローカル Git ref から読む。自動処理から Worker の作業ツリーや未確定の候補を直接読まない。

例では、許可済みの remote を `origin` に持つ Workflow 専用 clone で、確定した SHA が指定ブランチ上にあることを確認し、Git blob をそのまま読む。Gitea では接続先・repo ID を installation record と照合し、既存 Git credential helper を使う。ファイルパスは Workflow が定義した固定パスにする。

```python
import re
import subprocess

def read_report(clone, sha, branch, number):
    if not re.fullmatch(r"[0-9a-f]{40}", sha):
        raise ValueError("expected a full commit SHA")
    if type(number) is not int or number <= 0:
        raise ValueError("expected an issue number")
    subprocess.run(["git", "-C", clone, "check-ref-format", f"refs/heads/{branch}"],
                   check=True, timeout=10)
    subprocess.run(["git", "-C", clone, "fetch", "--no-tags", "origin",
                    f"refs/heads/{branch}"], check=True, timeout=60)
    subprocess.run(["git", "-C", clone, "merge-base", "--is-ancestor", sha, "FETCH_HEAD"],
                   check=True, timeout=10)
    return subprocess.check_output(
        ["git", "-C", clone, "show", f"{sha}:results/{number}/summary.report.md"],
        timeout=10,
    )
```

同じ clone に対する fetch と照合は直列化する。スキャン時は同じ SHA から定義と必要な成果を隔離ディレクトリへ取得する。LFS 管理ファイルが必要なら、その SHA の専用 checkout で LFS 実体を取得する。取得不可・検証失敗は集約を止める条件にし、動いたブランチの HEAD で代用しない。
