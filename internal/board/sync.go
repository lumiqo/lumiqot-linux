package board

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"text/template"
	"time"
)

const (
	// reviewDelay lets a new session gather some content before it is sorted.
	reviewDelay  = 30 * time.Minute
	scanInterval = 5 * time.Minute
	retryDelay   = 10 * time.Minute
	reviewModel  = "openai/gpt-6-luna:low"
)

// prompt.md is the whole instruction of the reviewing agent. It carries no
// transcript or issue text; the agent looks those up itself.
//
//go:embed prompt.md
var promptText string

var promptTemplate = template.Must(template.New("prompt.md").Parse(promptText))

func renderPrompt(draft string, manual bool) (string, error) {
	var out strings.Builder
	err := promptTemplate.Execute(&out, struct {
		Draft  string
		Manual bool
		Recent int
	}{draft, manual, recentTopics})
	return strings.TrimSpace(out.String()), err
}

// Status of a manual refresh. Studio shows a message for each state.
type Status struct {
	State string `json:"state"`
}

// failure carries the Status state that explains an error.
type failure struct {
	state string
	err   error
}

func (f *failure) Error() string { return f.err.Error() }
func (f *failure) Unwrap() error { return f.err }

var errConflict = &failure{"conflict", errors.New("the board changed during the review")}

func invalid(err error) error {
	if err == nil {
		return nil
	}
	return &failure{"invalid", err}
}

// Syncer maintains one user's board.
type Syncer struct {
	UI    string // directory of board.json
	State string // backups, timestamps, lock and manual status

	Sessiondex string // sessiondex executable
	Runner     string // lumiqo-runner executable

	output func(ctx context.Context, name string, args ...string) ([]byte, error)
	run    func(ctx context.Context, name string, args ...string) error
}

// New uses the locations shared with Studio and earlier releases.
func New(home, sessiondex, runner string) *Syncer {
	return &Syncer{
		UI: filepath.Join(home, "ui"), State: filepath.Join(home, ".local/state/lumiqot-board-sync"),
		Sessiondex: sessiondex, Runner: runner,
		output: output,
		run: func(ctx context.Context, name string, args ...string) error {
			cmd := exec.CommandContext(ctx, name, args...)
			cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
			return cmd.Run()
		},
	}
}

func (s *Syncer) boardPath() string        { return filepath.Join(s.UI, "board.json") }
func (s *Syncer) state(name string) string { return filepath.Join(s.State, name) }
func age(now time.Time, path string) (time.Duration, bool) {
	info, err := os.Stat(path)
	if err != nil {
		return 0, false
	}
	return now.Sub(info.ModTime()), true
}

func touch(path string) error {
	now := time.Now()
	err := os.Chtimes(path, now, now)
	if errors.Is(err, fs.ErrNotExist) {
		return os.WriteFile(path, nil, 0600)
	}
	return err
}

func writeAtomic(path string, data []byte) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".board-")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(data)
	if err := errors.Join(writeErr, file.Sync(), file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

// publish replaces the board unless someone edited it since original was read.
// Studio's editor takes the same lock. It is never held while an agent runs.
func (s *Syncer) publish(original, data []byte) (bool, error) {
	lock, err := os.OpenFile(filepath.Join(s.UI, ".board.lock"), os.O_CREATE|os.O_RDWR|os.O_APPEND, 0600)
	if err != nil {
		return false, err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return false, err
	}
	current, err := os.ReadFile(s.boardPath())
	if err != nil || !bytes.Equal(current, original) {
		return false, err
	}
	if err := writeAtomic(s.state("previous.json"), original); err != nil {
		return false, err
	}
	return true, writeAtomic(s.boardPath(), data)
}

func read(data []byte) (*object, error) {
	board, err := decode(data)
	if err == nil {
		err = validate(board)
	}
	return board, invalid(err)
}

// sync does what is due at now. A manual sync skips every delay, reviews even
// without new sessions and treats a failed query as an error.
func (s *Syncer) sync(ctx context.Context, now time.Time, manual bool) error {
	original, err := os.ReadFile(s.boardPath())
	if errors.Is(err, fs.ErrNotExist) && !manual {
		return nil // Studio has not created a board
	}
	if err != nil {
		return err
	}
	board, err := read(original)
	if err != nil {
		return err
	}

	scanned, known := age(now, s.state("scan"))
	if manual || !known || scanned >= scanInterval {
		before, err := encode(board)
		if err != nil {
			return err
		}
		topics := board.objects("topics")
		if manual {
			open := topics[:0]
			for _, topic := range topics {
				if !topic.flag("pinned") {
					open = append(open, topic)
				}
			}
			topics = open
		}
		if err := link(topics, func(ref string) ([]*object, error) { return s.discover(ctx, ref, manual) }); err != nil {
			return &failure{"scan", err}
		}
		updated, err := encode(board)
		if err != nil {
			return err
		}
		if !bytes.Equal(updated, before) {
			published, err := s.publish(original, updated)
			if err != nil {
				return err
			}
			if !published {
				if manual {
					return errConflict
				}
				return nil
			}
			original = updated
		}
		if !manual {
			if err := touch(s.state("scan")); err != nil {
				return err
			}
		}
	}

	if !manual {
		jobs := pending(board)
		if len(jobs) == 0 {
			return nil
		}
		var latest float64
		for _, job := range jobs {
			latest = max(latest, startedAt(job))
		}
		if float64(now.UnixNano())/1e9 < latest+reviewDelay.Seconds() {
			return nil
		}
		if tried, known := age(now, s.state("retry")); known && tried < retryDelay {
			return nil
		}
		if err := touch(s.state("retry")); err != nil {
			return err
		}
	}
	if err := writeAtomic(s.state("before-review.json"), original); err != nil {
		return err
	}
	result, err := s.review(ctx, board, manual)
	if err != nil {
		return err
	}
	published, err := s.publish(original, result)
	switch {
	case err != nil:
		return err
	case !published && manual:
		return errConflict
	case !published:
		log.Print("Board changed during review. Keeping newer edits and retrying later.")
		return nil
	case !manual:
		return os.Remove(s.state("retry"))
	}
	return nil
}

// review lets an agent edit a staging copy and returns the checked result.
func (s *Syncer) review(ctx context.Context, board *object, manual bool) ([]byte, error) {
	dir, err := os.MkdirTemp(s.UI, ".review-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	draft := filepath.Join(dir, "board.json")
	data, err := encode(board)
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(draft, data, 0600); err != nil {
		return nil, err
	}
	prompt, err := renderPrompt(draft, manual)
	if err != nil {
		return nil, err
	}
	err = s.run(ctx, s.Runner, "exec", "--runtime", "host", "--dir", s.UI, "--max-time", "10m",
		"--", "pi", "--model", reviewModel, "--no-session", "-p", prompt)
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return nil, &failure{"ai", fmt.Errorf("board review: %w", err)}
	}
	if err != nil {
		return nil, err
	}
	if data, err = os.ReadFile(draft); err != nil {
		return nil, err
	}
	result, err := decode(data)
	if err == nil {
		err = checkResult(board, result, manual)
	}
	if err != nil {
		return nil, invalid(err)
	}
	return encode(result)
}

// lock takes the lock shared by the timer and manual refreshes, or returns nil
// when another run holds it.
func (s *Syncer) lock() (*os.File, error) {
	if err := os.MkdirAll(s.State, 0700); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(s.state("run.lock"), os.O_CREATE|os.O_RDWR|os.O_APPEND, 0600)
	if err != nil {
		return nil, err
	}
	err = syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if err == nil {
		return file, nil
	}
	file.Close()
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return nil, nil
	}
	return nil, err
}

// Tick is one run of the timer. It does nothing while another run is active.
func (s *Syncer) Tick(ctx context.Context) error {
	lock, err := s.lock()
	if lock == nil {
		return err
	}
	defer lock.Close()
	return s.sync(ctx, time.Now(), false)
}

func (s *Syncer) readStatus() (Status, error) {
	status := Status{State: "idle"}
	data, err := os.ReadFile(s.state("manual.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return status, nil
	}
	if err == nil {
		err = json.Unmarshal(data, &status)
	}
	return status, err
}

func (s *Syncer) writeStatus(state string) (Status, error) {
	status := Status{State: state}
	data, err := encode(status)
	if err == nil {
		err = writeAtomic(s.state("manual.json"), data)
	}
	return status, err
}

// Status reports the latest manual refresh.
func (s *Syncer) Status() (Status, error) {
	status, err := s.readStatus()
	if err != nil || status.State != "running" {
		return status, err
	}
	lock, err := s.lock()
	if err != nil {
		return status, err
	}
	if lock == nil {
		return s.readStatus()
	}
	defer lock.Close()
	// Read again under the lock: the worker may have just finished.
	if status, err = s.readStatus(); err != nil || status.State != "running" {
		return status, err
	}
	return s.writeStatus("interrupted") // the worker died or the Host restarted
}

// Start begins a manual refresh in worker, which must call Work. The worker
// gets the held lock as fd 3 and outlives the caller.
func (s *Syncer) Start(worker *exec.Cmd) (Status, error) {
	lock, err := s.lock()
	if err != nil {
		return Status{}, err
	}
	if lock == nil {
		// Another manual request joins the running job. A timer tick cannot
		// satisfy one, since it may skip both scan and review.
		status, err := s.readStatus()
		if err == nil && status.State != "running" {
			status.State = "busy"
		}
		return status, err
	}
	defer lock.Close()
	running, err := s.writeStatus("running")
	if err != nil {
		return running, err
	}
	worker.ExtraFiles = []*os.File{lock}
	worker.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := worker.Start(); err != nil {
		_, statusErr := s.writeStatus("host")
		return Status{}, errors.Join(err, statusErr)
	}
	return running, worker.Process.Release()
}

// Work runs a manual refresh with the lock inherited from Start.
func (s *Syncer) Work(ctx context.Context) error {
	syscall.CloseOnExec(3)
	if err := syscall.Flock(3, syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return fmt.Errorf("board refresh worker did not inherit the lock: %w", err)
	}
	_, err := s.writeStatus(outcome(s.sync(ctx, time.Now(), true)))
	return err
}

func outcome(err error) string {
	if err == nil {
		return "done"
	}
	var f *failure
	if errors.As(err, &f) {
		return f.state
	}
	return "host"
}
