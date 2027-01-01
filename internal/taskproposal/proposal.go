package taskproposal

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

type plan struct{ Key, Repo, Profile, Title, Body string }

func (h hook) checkTarget(ctx context.Context, e event, repo string) error {
	data, err := os.ReadFile(filepath.Join(h.dir, "adopt.json"))
	if err != nil {
		return err
	}
	var cfg struct {
		Allow []string `json:"allow_repos"`
	}
	if json.Unmarshal(data, &cfg) != nil {
		return errors.New("invalid adopt.json")
	}
	allowed := false
	for _, pattern := range cfg.Allow {
		if match, _ := path.Match(pattern, repo); match {
			allowed = true
			break
		}
	}
	if !allowed {
		return errors.New("target outside adopt allow_repos")
	}
	if e.Repository != "" && target(e.Repository) == repo {
		return nil
	}
	data, err = command(ctx, nil, h.worker, "-config", h.workerConfig, "-mode", "repositories")
	if err != nil {
		return err
	}
	var report struct {
		Repositories []struct{ Repo struct{ Name string } }
	}
	if json.Unmarshal(data, &report) != nil {
		return errors.New("invalid Worker repository report")
	}
	for _, r := range report.Repositories {
		if target(r.Repo.Name) == repo {
			return nil
		}
	}
	return errors.New("diagnosed target is not a Worker repository")
}

// Keep model and task text on one line, outside Markdown syntax and Worker
// command lines. The hook alone supplies links, markers and the issue fence.
var markup = strings.NewReplacer("\x60", "｀", "~", "～", "<", "＜", ">", "＞", "[", "［", "]", "］", "@", "＠", "*", "＊", "\\", "＼")

func plain(s string) string { return markup.Replace(s) }

func (h hook) propose(ctx context.Context, e event, a answer) error {
	if err := h.checkTarget(ctx, e, a.Repo); err != nil {
		return err
	}
	service, name, _ := strings.Cut(a.Repo, "/")
	cli := "gt"
	if service == "github" {
		cli = "gh"
		var user account
		if err := api(ctx, cli, "user", nil, &user); err != nil {
			return err
		}
		if user.Login == "" {
			return errors.New("missing gh identity")
		}
	}
	type label struct{ Name string }
	labels, err := list[label](ctx, cli, "repos/"+name+"/labels")
	if err != nil {
		return err
	}
	if !slices.Contains(labels, label{h.Profile}) {
		return errors.New("configured profile label missing on target")
	}
	description := fmt.Sprintf(`Task「%s」 %s (exit %s)

実行時の clone は調査した heads と異なる可能性があります。修正前に再現を確認してください。

- 原因（推定） %s
- 根拠 %s
- 修正方針 %s
- 確認方法 %s`, plain(clean(e.Task)), e.link(), e.exit(), plain(a.Reason), plain(a.Evidence), plain(a.Fix), plain(a.Verify))
	if strings.HasSuffix(e.Repository, "+local") {
		description += "\n\nTask の定義は Persistent Local（" + e.Repository + "）にあります。"
	}
	// A single typed YAML document with a fixed key, no dependencies or
	// additional labels. Validate the exact payload before publishing.
	p := plan{"fix", a.Repo, h.Profile, plain(a.Title), description}
	block, err := yaml.Marshal(p)
	if err != nil {
		return err
	}
	var decoded plan
	if strings.Contains(string(block), "\x60\x60\x60") || yaml.Unmarshal(block, &decoded) != nil || decoded != p {
		return errors.New("invalid proposal block")
	}
	task, eventID := e.markers()
	body := task + "\n" + eventID + "\n<!-- target:" + p.Repo + " -->\n\n" + description + "\n\n```lumiqot-issue\n" + string(block) + "```\n"
	if err := api(ctx, "gt", h.endpoint(), map[string]string{"title": p.Title, "body": body}, nil); err != nil {
		return err
	}
	fmt.Fprintln(h.out, "created task proposal for", e.RunID)
	return nil
}
