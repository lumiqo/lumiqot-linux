package issuewait

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

const (
	StreamName   = "LUMIQO_EVENTS"
	subjectBase  = "lumiqo.events.issue."
	SubjectFinal = subjectBase + "turn_finished"
)

// Exit codes.
const (
	ExitOK      = 0
	ExitError   = 1
	ExitAwait   = 2
	ExitFailed  = 3
	ExitTimeout = 4
	ExitUnknown = 5
)

// ExitCode maps a turn_finished result to an exit code.
func ExitCode(result string) int {
	switch result {
	case "implemented", "answered":
		return ExitOK
	case "pending", "implemented_pending", "stopped":
		return ExitAwait
	case "failed", "abandoned", "invalid":
		return ExitFailed
	}
	return ExitUnknown
}

// Worst returns the worst of several exit codes. Order, best first:
// 0, 2 (needs reply), 4 (timeout), 3 (failed), 5 (unknown), 1 (error).
func Worst(codes ...int) int {
	rank := map[int]int{ExitOK: 0, ExitAwait: 1, ExitTimeout: 2, ExitFailed: 3, ExitUnknown: 4, ExitError: 5}
	worst := ExitOK
	for _, c := range codes {
		if rank[c] > rank[worst] {
			worst = c
		}
	}
	return worst
}

// Event is the part of the v1 envelope that is used here.
type Event struct {
	EventID       string `json:"event_id"`
	Type          string `json:"type"`
	Timestamp     string `json:"timestamp"`
	Provider      string `json:"provider"`
	Repository    string `json:"repository"`
	RepositoryID  int64  `json:"repository_id"`
	IssueNumber   int    `json:"issue_number"`
	Result        string `json:"result"`
	AwaitingInput bool   `json:"awaiting_input"`
	Message       string `json:"message"`
}

// Matches reports whether the event belongs to the issue. A repository ID,
// when both sides know it, wins over the name, so renames are followed.
func (r Ref) Matches(e Event) bool {
	if e.Provider != r.Provider || e.IssueNumber != r.Number {
		return false
	}
	if r.RepositoryID != 0 && e.RepositoryID != 0 {
		return r.RepositoryID == e.RepositoryID
	}
	return e.Repository == r.Repository
}

// Outcome is the final or last known state of one issue.
type Outcome struct {
	Ref   Ref
	Done  bool
	Code  int
	Final *Event
	Raw   []byte
	// Progress is the latest started/session_started event type seen.
	Progress string
}

// Tracker applies events to the awaited issues.
type Tracker struct {
	any      bool
	seen     map[string]bool
	Outcomes []*Outcome
}

func NewTracker(refs []Ref, any bool) *Tracker {
	t := &Tracker{any: any, seen: map[string]bool{}}
	for _, r := range refs {
		t.Outcomes = append(t.Outcomes, &Outcome{Ref: r})
	}
	return t
}

// Handle processes one message. It returns the outcome that this message
// finished, if any. Duplicates, unrelated events and invalid JSON are ignored.
func (t *Tracker) Handle(raw []byte) *Outcome {
	var e Event
	if json.Unmarshal(raw, &e) != nil || e.EventID == "" {
		return nil
	}
	if t.seen[e.EventID] {
		return nil
	}
	t.seen[e.EventID] = true
	for _, o := range t.Outcomes {
		if o.Done || !o.Ref.Matches(e) {
			continue
		}
		switch e.Type {
		case SubjectFinal:
			o.Done, o.Final, o.Code = true, &e, ExitCode(e.Result)
			o.Raw = bytes.TrimSpace(raw)
			return o
		case subjectBase + "started", subjectBase + "session_started":
			o.Progress = e.Type[len(subjectBase):]
		}
	}
	return nil
}

// Finished reports whether waiting is over.
func (t *Tracker) Finished() bool {
	all := true
	for _, o := range t.Outcomes {
		if o.Done && t.any {
			return true
		}
		all = all && o.Done
	}
	return all
}

// Code returns the exit code: the first finished issue's with any, else the
// worst of all, counting unfinished issues as timeouts.
func (t *Tracker) Code(first *Outcome) int {
	if t.any {
		if first != nil {
			return first.Code
		}
		return ExitTimeout
	}
	var codes []int
	for _, o := range t.Outcomes {
		if o.Done {
			codes = append(codes, o.Code)
		} else {
			codes = append(codes, ExitTimeout)
		}
	}
	return Worst(codes...)
}

type Options struct {
	Any     bool
	Timeout time.Duration
	Since   time.Time
	// Finished is called for each issue as it finishes.
	Finished func(*Outcome)
}

// Wait subscribes before returning events from Since, so events published
// before the subscription are not missed. It returns the tracker and the exit
// code. A deadline ends with ExitTimeout.
func Wait(ctx context.Context, url, token string, refs []Ref, opt Options) (*Tracker, int, error) {
	tracker := NewTracker(refs, opt.Any)
	nc, err := nats.Connect(url, nats.Name("lumiqot-issue-wait"), nats.Token(token), nats.Timeout(5*time.Second))
	if err != nil {
		return tracker, ExitError, fmt.Errorf("NATS connection failed: %w", err)
	}
	defer nc.Close()
	js, err := jetstream.New(nc)
	if err != nil {
		return tracker, ExitError, err
	}
	setup, cancelSetup := context.WithTimeout(ctx, 15*time.Second)
	defer cancelSetup()
	stream, err := js.Stream(setup, StreamName)
	if err != nil {
		return tracker, ExitError, fmt.Errorf("stream %s: %w", StreamName, err)
	}
	since := opt.Since
	cons, err := stream.OrderedConsumer(setup, jetstream.OrderedConsumerConfig{
		FilterSubjects: []string{SubjectFinal, subjectBase + "started", subjectBase + "session_started"},
		DeliverPolicy:  jetstream.DeliverByStartTimePolicy,
		OptStartTime:   &since,
	})
	if err != nil {
		return tracker, ExitError, fmt.Errorf("create consumer: %w", err)
	}
	if opt.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, opt.Timeout)
		defer cancel()
	}
	msgs := make(chan []byte, 256)
	cc, err := cons.Consume(func(m jetstream.Msg) {
		select {
		case msgs <- m.Data():
		case <-ctx.Done():
		}
	})
	if err != nil {
		return tracker, ExitError, err
	}
	defer cc.Stop()
	var first *Outcome
	for !tracker.Finished() {
		select {
		case raw := <-msgs:
			if o := tracker.Handle(raw); o != nil {
				if first == nil {
					first = o
				}
				if opt.Finished != nil {
					opt.Finished(o)
				}
			}
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return tracker, tracker.Code(first), nil
			}
			return tracker, ExitError, ctx.Err()
		}
	}
	return tracker, tracker.Code(first), nil
}
