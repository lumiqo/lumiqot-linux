package board

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestMain doubles as the detached refresh worker of TestRefreshOutlivesLauncher.
func TestMain(m *testing.M) {
	if dir := os.Getenv("BOARD_TEST_WORKER"); dir != "" {
		s := &Syncer{UI: dir, State: dir,
			output: func(context.Context, string, ...string) ([]byte, error) { return []byte("[]"), nil },
			run: func(context.Context, string, ...string) error {
				for range 500 {
					if _, err := os.Stat(filepath.Join(dir, "finish")); err == nil {
						return errors.New("finished")
					}
					time.Sleep(20 * time.Millisecond)
				}
				return nil
			}}
		if err := s.Work(context.Background()); err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

const twoSessions = `{"version":1,"topics":[
 {"id":"a","title":"New Session","session":"pi:a","auto":true,"started_at":100},
 {"id":"b","title":"New Session","session":"pi:b","auto":true,"started_at":700.5}]}`

func parse(t *testing.T, text string) *object {
	t.Helper()
	board, err := decode([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return board
}

func text(t *testing.T, value any) string {
	t.Helper()
	data, err := encode(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func syncer(t *testing.T, board string) *Syncer {
	t.Helper()
	dir := t.TempDir()
	s := &Syncer{UI: dir, State: dir, Sessiondex: "sessiondex", Runner: "runner",
		output: func(context.Context, string, ...string) ([]byte, error) { return []byte("[]"), nil },
		run: func(context.Context, string, ...string) error {
			t.Error("unexpected review")
			return nil
		}}
	if err := os.WriteFile(s.boardPath(), []byte(text(t, parse(t, board))), 0600); err != nil {
		t.Fatal(err)
	}
	return s
}

// reviewer makes the agent replace the draft with the result of edit.
func (s *Syncer) reviewer(t *testing.T, edit func(draft *object)) *int {
	calls := 0
	s.run = func(_ context.Context, _ string, args ...string) error {
		calls++
		drafts, _ := filepath.Glob(filepath.Join(s.UI, ".review-*/board.json"))
		if len(drafts) != 1 || !strings.Contains(args[len(args)-1], drafts[0]) {
			t.Fatalf("prompt does not name the draft %v", drafts)
		}
		data, err := os.ReadFile(drafts[0])
		if err != nil {
			t.Fatal(err)
		}
		draft := parse(t, string(data))
		edit(draft)
		return os.WriteFile(drafts[0], []byte(text(t, draft)), 0600)
	}
	return &calls
}

func finish(board *object) {
	for _, topic := range board.objects("topics") {
		topic.set("title", "整理済み "+topic.text("id"))
		topic.keys = slices.DeleteFunc(topic.keys, func(key string) bool { return key == "auto" })
		delete(topic.values, "auto")
	}
	board.set("welcome_markdown", "Hello")
}

func current(t *testing.T, s *Syncer) string {
	t.Helper()
	data, err := os.ReadFile(s.boardPath())
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func at(seconds float64) time.Time { return time.Unix(0, int64(seconds*1e9)) }

func exitError(t *testing.T) error {
	t.Helper()
	err := exec.Command("false").Run()
	if err == nil {
		t.Fatal("false succeeded")
	}
	return err
}

func TestEncodingKeepsOrderAndUnknownFields(t *testing.T) {
	source := "{\n  \"version\": 1,\n  \"z\": \"<&> 日本語\",\n  \"topics\": [],\n  \"a\": {\n    \"y\": 1767222000.25,\n    \"x\": null\n  }\n}\n"
	if got := text(t, parse(t, source)); got != source {
		t.Fatalf("%s", got)
	}
	for _, bad := range []string{"[]", "{} {}", "{\"a\":\"\xff\"}", "{"} {
		if _, err := decode([]byte(bad)); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if !equal(parse(t, `{"a":1,"b":[1.0]}`), parse(t, `{"b":[1],"a":1.0}`)) || equal(parse(t, `{"a":null}`), parse(t, `{"b":null}`)) {
		t.Fatal("equality")
	}
}

func TestValidate(t *testing.T) {
	for name, topic := range map[string]string{
		"empty title":     `{"id":"a","title":" "}`,
		"null session":    `{"id":"a","title":"t","session":null}`,
		"auto no start":   `{"id":"a","title":"t","session":"pi:a","auto":true}`,
		"numeric hidden":  `{"id":"a","title":"t","children":[{"type":"session","ref":"pi:a","hidden":1}]}`,
		"missing ref":     `{"id":"a","title":"t","children":[{"type":"issue"}]}`,
		"text child":      `{"id":"a","title":"t","children":[{"type":"text"}]}`,
		"scalar children": `{"id":"a","title":"t","children":{}}`,
		"empty seen":      `{"id":"a","title":"t","seen":[""]}`,
		"duplicate":       `{"id":"a","title":"t"},{"id":"a","title":"t"}`,
		"not an object":   `3`,
	} {
		if validate(parse(t, `{"version":1,"topics":[`+topic+`]}`)) == nil {
			t.Errorf("%s accepted", name)
		}
	}
	if err := validate(parse(t, twoSessions)); err != nil {
		t.Fatal(err)
	}
}

func TestTickWaitsForTheLastSession(t *testing.T) {
	s := syncer(t, twoSessions)
	calls := s.reviewer(t, finish)
	for _, step := range []struct {
		now  float64
		want int
	}{{2500, 0}, {2500.5, 1}} {
		if err := s.sync(context.Background(), at(step.now), false); err != nil {
			t.Fatal(err)
		}
		if *calls != step.want {
			t.Fatalf("%v: %d reviews", step.now, *calls)
		}
	}
	if !strings.Contains(current(t, s), `"title": "整理済み a"`) {
		t.Fatal(current(t, s))
	}
	if _, err := os.Stat(s.state("retry")); !os.IsNotExist(err) {
		t.Fatalf("retry marker left: %v", err)
	}
}

func TestMissingBoard(t *testing.T) {
	s := &Syncer{UI: t.TempDir(), State: t.TempDir()}
	if err := s.sync(context.Background(), time.Now(), false); err != nil {
		t.Fatal(err)
	}
	if state := outcome(s.sync(context.Background(), time.Now(), true)); state != "host" {
		t.Fatal(state)
	}
}

func TestConcurrentEditWins(t *testing.T) {
	for _, manual := range []bool{false, true} {
		s := syncer(t, twoSessions)
		s.reviewer(t, func(draft *object) {
			finish(draft)
			if err := os.WriteFile(s.boardPath(), []byte("newer"), 0600); err != nil {
				t.Fatal(err)
			}
		})
		if err := os.WriteFile(s.state("retry"), nil, 0600); err != nil {
			t.Fatal(err)
		}
		now, want := time.Now().Add(time.Hour), "done"
		if manual {
			// Neither the delay nor a recent attempt holds back a manual refresh.
			now, want = at(701), "conflict"
		}
		if state := outcome(s.sync(context.Background(), now, manual)); state != want {
			t.Fatalf("manual %t: %s", manual, state)
		}
		if current(t, s) != "newer" {
			t.Fatal("edit lost")
		}
	}
}

func TestFailureKeepsPendingAndBacksOff(t *testing.T) {
	s := syncer(t, twoSessions)
	before := current(t, s)
	calls := s.reviewer(t, func(*object) {})
	now := time.Now()
	if state := outcome(s.sync(context.Background(), now, false)); state != "invalid" {
		t.Fatal(state)
	}
	for _, step := range []struct {
		later time.Duration
		want  int
	}{{time.Minute, 1}, {11 * time.Minute, 2}} {
		_ = s.sync(context.Background(), now.Add(step.later), false)
		if *calls != step.want {
			t.Fatalf("%v: %d reviews", step.later, *calls)
		}
	}
	if current(t, s) != before {
		t.Fatal("board changed")
	}
}

func TestLinkAddsOnceAndFollowsRewrites(t *testing.T) {
	board := parse(t, twoSessions)
	topics := board.objects("topics")
	topics[0].set("children", []any{parse(t, `{"type":"session","ref":"pi:old"}`)})
	commit := parse(t, `{"type":"commit","ref":"a","origin":"a"}`)
	scan := func() {
		t.Helper()
		if err := link(topics, func(string) ([]*object, error) {
			return []*object{parse(t, `{"type":"issue","ref":"https://github.com/o/r/issues/1"}`), commit}, nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	scan()
	scan()
	children := topics[0].objects("children")
	if len(children) != 3 {
		t.Fatal(text(t, topics[0]))
	}
	topics[0].setObjects("children", []*object{children[0], children[2]})
	commit.set("ref", "b")
	scan()
	children = topics[0].objects("children")
	if len(children) != 2 || children[0].text("ref") != "pi:old" || children[1].text("ref") != "b" {
		t.Fatal(text(t, topics[0]))
	}
	if len(topics[1].objects("children")) != 2 {
		t.Fatal(text(t, topics[1]))
	}
}

func TestQueryUsesEarliestOrigin(t *testing.T) {
	s := syncer(t, twoSessions)
	s.output = func(_ context.Context, name string, args ...string) ([]byte, error) {
		if args[0] == "issues" {
			return []byte("null"), nil
		}
		return []byte(`[{"commit":"second","latest_commits":["third"],"origins":[
			{"commit":"first","remote":"http://127.0.0.1:3031/o/r.git"}]}]`), nil
	}
	items, err := s.discover(context.Background(), "pi:b", true)
	if err != nil || len(items) != 1 ||
		!equal(items[0], parse(t, `{"type":"commit","ref":"third","origin":"first","repo":"o.gitea/r"}`)) {
		t.Fatal(items, err)
	}
	for _, test := range [][3]string{
		{"git@github.com:o/r.git", "/x/y", "o/r"},
		{"https://github.com/o/r", "", "o/r"},
		{"http://localhost:3031/o/r+local.git", "", "o/r+local"},
		{"git@example.com:o/r.git", "/home/me/repos/own/app", "own/app"},
		{"", "", ""},
	} {
		if got := repository(test[0], test[1]); got != test[2] {
			t.Errorf("%v: %q", test, got)
		}
	}
}

func TestMergeKeepsReferences(t *testing.T) {
	before := parse(t, twoSessions)
	merged := parse(t, `{"version":1,"welcome_markdown":"Hello","topics":[
		{"id":"a","title":"work","session":"pi:b","children":[{"type":"session","ref":"pi:a"}]}]}`)
	if err := checkResult(before, merged, false); err != nil {
		t.Fatal(err)
	}
	merged.objects("topics")[0].set("children", []any{})
	if checkResult(before, merged, false) == nil {
		t.Fatal("lost session accepted")
	}
}

func TestHiddenSessionsSurviveReview(t *testing.T) {
	before := parse(t, twoSessions)
	for _, topic := range before.objects("topics") {
		child := parse(t, `{"type":"session","hidden":true}`)
		child.set("ref", topic.text("session"))
		topic.set("children", []any{child})
	}
	merged := parse(t, `{"version":1,"welcome_markdown":"Hello","topics":[{"id":"a","title":"work","session":"pi:b",
		"children":[{"type":"session","ref":"pi:a"},{"type":"session","ref":"pi:a","title":"old"}]}]}`)
	if err := checkResult(before, merged, false); err != nil {
		t.Fatal(err)
	}
	want := parse(t, `{"children":[{"type":"session","ref":"pi:a","title":"old","hidden":true},{"type":"session","ref":"pi:b","hidden":true}]}`)
	if got := merged.objects("topics")[0].get("children"); !equal(got, want.get("children")) {
		t.Fatal(text(t, got))
	}
}

func TestClosedAndPinnedAreProtected(t *testing.T) {
	before := parse(t, twoSessions)
	topics := before.objects("topics")
	topics[0].set("pinned", true)
	topics[1].set("closed", true)
	if len(pending(before)) != 0 {
		t.Fatal("protected topics are pending")
	}
	after := parse(t, text(t, before))
	after.set("welcome_markdown", "Hi")
	if err := checkResult(before, after, true); err != nil {
		t.Fatal(err)
	}
	after.objects("topics")[0].set("title", "different")
	if checkResult(before, after, false) == nil {
		t.Fatal("changed pinned topic accepted")
	}
}

func TestManualReviewsWithoutPending(t *testing.T) {
	s := syncer(t, `{"version":1,"topics":[
		{"id":"p","title":"New Session","session":"pi:p","auto":true,"started_at":1,"pinned":true},
		{"id":"current","title":"手動","session":"pi:work"}]}`)
	before := current(t, s)
	var queries []string
	s.output = func(_ context.Context, _ string, args ...string) ([]byte, error) {
		queries = append(queries, strings.Join(args, " "))
		return []byte("[]"), nil
	}
	calls := s.reviewer(t, func(draft *object) { draft.set("welcome_markdown", "Welcome") })
	if state := outcome(s.sync(context.Background(), time.Now(), true)); state != "done" || *calls != 1 {
		t.Fatal(state, *calls)
	}
	if !slices.Equal(queries, []string{"issues pi:work --json", "commits pi:work --json"}) {
		t.Fatal(queries)
	}
	want := parse(t, before)
	want.set("welcome_markdown", "Welcome")
	if current(t, s) != text(t, want) {
		t.Fatal(current(t, s))
	}
	if saved, err := os.ReadFile(s.state("before-review.json")); err != nil || string(saved) != before {
		t.Fatal(err, string(saved))
	}
}

func TestManualRejectsLostEditsAndOutOfScopeChanges(t *testing.T) {
	var topics []string
	for _, id := range strings.Split("abcdefghijk", "") {
		topics = append(topics, `{"id":"`+id+`","title":"Manual"}`)
	}
	before := parse(t, `{"version":1,"topics":[`+strings.Join(topics, ",")+`]}`)
	check := func(edit func(topics []*object, board *object)) error {
		after := parse(t, text(t, before))
		after.set("welcome_markdown", "ok")
		edit(after.objects("topics"), after)
		return checkResult(before, after, true)
	}
	if err := check(func([]*object, *object) {}); err != nil {
		t.Fatal(err)
	}
	for name, edit := range map[string]func([]*object, *object){
		"outside scope": func(topics []*object, _ *object) { topics[10].set("notice", "x") },
		"title":         func(topics []*object, _ *object) { topics[0].set("title", "replacement") },
		"removed":       func(topics []*object, board *object) { board.setObjects("topics", topics[1:]) },
		"welcome":       func(_ []*object, board *object) { board.set("welcome_markdown", " ") },
	} {
		if check(edit) == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestManualMergeKeepsCustomLabels(t *testing.T) {
	before := parse(t, `{"version":1,"topics":[{"id":"one","title":"First","session":"pi:one"},{"id":"two","title":"Second",
		"children":[{"type":"commit","ref":"abc","title":"Custom","repo":"owner/project"}]}]}`)
	for child, ok := range map[string]bool{
		`{"type":"commit","ref":"abc","title":"Custom","repo":"owner/project"}`: true,
		`{"type":"commit","ref":"abc","repo":"owner/project"}`:                  false,
	} {
		after := parse(t, `{"version":1,"welcome_markdown":"Ready","topics":[{"id":"one","title":"First","session":"pi:one","children":[`+child+`]}]}`)
		if err := checkResult(before, after, true); (err == nil) != ok {
			t.Errorf("%s: %v", child, err)
		}
	}
}

func TestManualFailureStates(t *testing.T) {
	s := syncer(t, twoSessions)
	before := current(t, s)
	s.output = func(context.Context, string, ...string) ([]byte, error) { return nil, exitError(t) }
	if state := outcome(s.sync(context.Background(), time.Now(), true)); state != "scan" {
		t.Fatal(state)
	}
	s = syncer(t, twoSessions)
	s.run = func(context.Context, string, ...string) error { return exitError(t) }
	if state := outcome(s.sync(context.Background(), time.Now(), true)); state != "ai" {
		t.Fatal(state)
	}
	s.run = func(context.Context, string, ...string) error { return exec.ErrNotFound }
	if state := outcome(s.sync(context.Background(), time.Now(), true)); state != "host" {
		t.Fatal(state)
	}
	if current(t, s) != before {
		t.Fatal("board changed")
	}
}

func TestPrompt(t *testing.T) {
	for manual, want := range map[bool][2]string{
		false: {"不明なら独立のまま。最新の未処理セッションに関連するものがある場合のみ、\n最近の10 Topic", "未処理が0件でも"},
		true:  {"不明なら独立のまま。未処理が0件でも、最近の10 Topic", "最新の未処理セッション"},
	} {
		prompt, err := renderPrompt("/ui/.review-1/board.json", manual)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(prompt, want[0]) || strings.Contains(prompt, want[1]) ||
			!strings.Contains(prompt, "編集対象は /ui/.review-1/board.json のみです。") || strings.Contains(prompt, "{{") {
			t.Errorf("manual %t:\n%s", manual, prompt)
		}
	}
}

func TestRefreshOutlivesLauncher(t *testing.T) {
	s := syncer(t, twoSessions)
	status := func(want string) {
		t.Helper()
		if got, err := s.Status(); err != nil || got.State != want {
			t.Fatalf("status %v %v, want %s", got, err, want)
		}
	}
	worker := func() *exec.Cmd {
		cmd := exec.Command(os.Args[0])
		cmd.Env = append(os.Environ(), "BOARD_TEST_WORKER="+s.State)
		return cmd
	}
	status("idle")
	lock, err := s.lock()
	if err != nil || lock == nil {
		t.Fatal(lock, err)
	}
	if got, err := s.Start(worker()); err != nil || got.State != "busy" {
		t.Fatal(got, err)
	}
	lock.Close()
	if _, err := s.writeStatus("running"); err != nil {
		t.Fatal(err)
	}
	status("interrupted")

	for range 2 { // the second request joins the first
		if got, err := s.Start(worker()); err != nil || got.State != "running" {
			t.Fatal(got, err)
		}
	}
	status("running")
	if lock, err := s.lock(); lock != nil || err != nil {
		t.Fatal("the worker does not hold the lock", err)
	}
	if err := os.WriteFile(s.state("finish"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	for range 200 {
		if got, _ := s.Status(); got.State != "running" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	status("host") // the worker's agent failed to start
	if data, err := os.ReadFile(s.state("manual.json")); err != nil || !bytes.HasSuffix(data, []byte("}\n")) {
		t.Fatal(string(data), err)
	}
}
