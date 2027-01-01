package taskproposal

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

type account struct {
	ID    int64
	Login string
	URL   string `json:"html_url"`
}
type issue struct {
	Number      int
	State, Body string
	User        account
}

func api(ctx context.Context, cli, endpoint string, input any, result any, flags ...string) error {
	args := []string{"api", endpoint}
	if cli == "gh" {
		args = append(args, "--hostname", "github.com")
	}
	var body []byte
	if input != nil {
		var err error
		body, err = json.Marshal(input)
		if err != nil {
			return err
		}
		args = append(args, "-X", "POST", "--input", "-")
	}
	args = append(args, flags...)
	data, err := command(ctx, body, cli, args...)
	if err != nil {
		return err
	}
	if result != nil && json.Unmarshal(data, result) != nil {
		return fmt.Errorf("invalid %s response", cli)
	}
	return nil
}

func list[T any](ctx context.Context, cli, endpoint string) ([]T, error) {
	var pages [][]T
	if err := api(ctx, cli, endpoint, nil, &pages, "--paginate", "--slurp"); err != nil {
		return nil, err
	}
	if pages == nil {
		return nil, errors.New("missing API pages")
	}
	return slices.Concat(pages...), nil
}

func (h hook) endpoint() string { return "repos/" + h.Repo + "/issues" }

func (h hook) existing(ctx context.Context, e event) (bool, error) {
	var me account
	if err := api(ctx, "gt", "user", nil, &me); err != nil {
		return false, err
	}
	if me.ID <= 0 || me.Login == "" {
		return false, errors.New("missing gt identity")
	}
	proposals, err := list[issue](ctx, "gt", h.endpoint()+"?state=all&type=issues")
	if err != nil {
		return false, err
	}
	task, eventID := e.markers()
	var open string
	type reference struct{ cli, endpoint string }
	var adopted []reference
	for _, p := range proposals {
		if p.User.ID != me.ID {
			continue
		}
		lines := strings.SplitN(strings.ReplaceAll(p.Body, "\r\n", "\n"), "\n", 4)
		if len(lines) < 3 || lines[0] != task {
			continue
		}
		if lines[1] == eventID {
			return true, nil
		}
		endpoint := fmt.Sprintf("%s/%d/comments", h.endpoint(), p.Number)
		comments, err := list[issue](ctx, "gt", endpoint)
		if err != nil {
			return false, err
		}
		for _, c := range comments {
			if c.User.ID != me.ID {
				continue
			}
			line, _, _ := strings.Cut(c.Body, "\n")
			line = strings.TrimSuffix(line, "\r")
			if line == eventID {
				return true, nil
			}
			link, marker := strings.CutPrefix(line, "<!-- adopt:key=fix url=")
			if !marker {
				continue
			}
			link, closed := strings.CutSuffix(link, " -->")
			cli, path, repo, ok := issueLink(me, link)
			if !closed || !ok || lines[2] != "<!-- target:"+repo+" -->" {
				return false, errors.New("unexpected adopt marker")
			}
			adopted = append(adopted, reference{cli, path})
		}
		if p.State != "open" && p.State != "closed" {
			return false, errors.New("unknown proposal state")
		}
		if p.State == "open" {
			open = endpoint
		}
	}
	// Check every matching proposal before writing, including older closed ones
	// that may contain this event from before an acknowledgement was lost.
	if open != "" {
		body := eventID + "\n再発 " + e.link() + " (exit " + e.exit() + ")"
		if err := api(ctx, "gt", open, map[string]string{"body": body}, nil); err != nil {
			return false, err
		}
		fmt.Fprintln(h.out, "linked repeated run", e.RunID)
		return true, nil
	}
	for _, ref := range adopted {
		var filed issue
		if err := api(ctx, ref.cli, ref.endpoint, nil, &filed); err != nil {
			return false, err
		}
		if filed.State == "open" {
			fmt.Fprintln(h.out, "adopted issue still open")
			return true, nil
		}
		if filed.State != "closed" {
			return false, errors.New("unknown adopted issue state")
		}
	}
	return false, nil
}

var issuePath = regexp.MustCompile("^(" + slug + ")/issues/([1-9][0-9]*)$")

// Never pass a URL from a comment to a CLI. Resolve a canonical link against
// the authenticated instance and the original proposal's target.
func issueLink(me account, link string) (cli, endpoint, repo string, ok bool) {
	base, valid := strings.CutSuffix(me.URL, "/"+me.Login)
	service := "gitea"
	cli = "gt"
	if strings.HasPrefix(link, "https://github.com/") {
		base, valid, cli, service = "https://github.com", true, "gh", "github"
	}
	rest, found := strings.CutPrefix(link, base+"/")
	m := issuePath.FindStringSubmatch(rest)
	if !valid || base == "" || !found || m == nil {
		return "", "", "", false
	}
	return cli, "repos/" + rest, service + "/" + m[1], true
}
