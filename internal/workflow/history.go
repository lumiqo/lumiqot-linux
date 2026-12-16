package workflow

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"time"

	_ "modernc.org/sqlite"
)

type HistoryOptions struct {
	Workflow string
	Active   bool
	States   []string
	Limit    int
}

type HistoryRun struct {
	Workflow     string         `json:"workflow"`
	WorkflowID   string         `json:"workflow_id"`
	RunID        string         `json:"run_id"`
	Revision     *int64         `json:"revision"`
	State        string         `json:"state"`
	CreatedAt    *float64       `json:"created_at"`
	StartedAt    *float64       `json:"started_at"`
	FinishedAt   *float64       `json:"finished_at"`
	Children     map[string]int `json:"children_by_state"`
	BlockedIssue *int64         `json:"blocked_issue"`
	Legacy       bool           `json:"legacy"`
}

type HistoryError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type History struct {
	SchemaVersion int                     `json:"schema_version"`
	GeneratedAt   float64                 `json:"generated_at"`
	Complete      bool                    `json:"complete"`
	Runs          []HistoryRun            `json:"runs"`
	Errors        map[string]HistoryError `json:"errors"`
	GlobalError   *HistoryError           `json:"global_error"`
}

// Keep these mappings in sync with lumiqot_workflow/control.py.
var publicStates = map[string]string{"ready": "submitted", "running": "running", "blocked": "blocked", "done": "completed", "error": "failed", "cancelled": "cancelled"}

func ActiveState(state string) bool {
	return state == "submitted" || state == "running" || state == "blocked" || state == "cancelling"
}

func ValidState(state string) bool {
	return ActiveState(state) || state == "completed" || state == "failed" || state == "cancelled"
}

func ReadHistory(ctx context.Context, home string, o HistoryOptions) (h History) {
	h = History{SchemaVersion: 1, Runs: []HistoryRun{}, Errors: map[string]HistoryError{}}
	defer func() {
		h.GeneratedAt = float64(time.Now().UnixMicro()) / 1e6
		h.Complete = h.GlobalError == nil && len(h.Errors) == 0
	}()
	if !filepath.IsAbs(home) || os.Geteuid() == 0 {
		h.GlobalError = &HistoryError{"invalid_user", "run workflow commands as the non-root Lumiqot user"}
		return
	}
	root := filepath.Join(home, ".local", "share", "lumiqot", "script-workflows")
	// List skips broken registrations and queries systemd. Preserve failures here.
	dirs, err := os.ReadDir(root)
	if err != nil && !os.IsNotExist(err) {
		h.GlobalError = &HistoryError{"registration_list_failed", err.Error()}
		return
	}
	found := false
	for _, d := range dirs {
		name := d.Name()
		if !d.IsDir() || name[0] == '.' || (o.Workflow != "" && name != o.Workflow) {
			continue
		}
		r, err := load(filepath.Join(root, name))
		if err == nil && r.Status == "retired" {
			continue
		}
		found = true
		if err != nil {
			h.Errors[name] = HistoryError{"registration_invalid", err.Error()}
			continue
		}
		runs, err := readRuns(ctx, r)
		if err != nil {
			h.Errors[name] = HistoryError{"database_unavailable", err.Error()}
			continue
		}
		for _, run := range runs {
			if o.Active && !ActiveState(run.State) || len(o.States) > 0 && !slices.Contains(o.States, run.State) {
				continue
			}
			h.Runs = append(h.Runs, run)
		}
	}
	if o.Workflow != "" && !found {
		h.Errors[o.Workflow] = HistoryError{"not_installed", "workflow is not installed"}
	}
	slices.SortFunc(h.Runs, func(a, b HistoryRun) int {
		if a.CreatedAt == nil && b.CreatedAt != nil {
			return 1
		}
		if b.CreatedAt == nil && a.CreatedAt != nil {
			return -1
		}
		if a.CreatedAt != nil {
			if c := cmp.Compare(*b.CreatedAt, *a.CreatedAt); c != 0 {
				return c
			}
		}
		return cmp.Or(cmp.Compare(a.WorkflowID, b.WorkflowID), cmp.Compare(a.RunID, b.RunID))
	})
	if o.Limit > 0 && len(h.Runs) > o.Limit {
		h.Runs = h.Runs[:o.Limit]
	}
	return
}

// Read one snapshot without running user code or invoking the SDK's schema migrations.
func readRuns(parent context.Context, r registration) ([]HistoryRun, error) {
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()
	u := url.URL{Scheme: "file", Path: filepath.Join(r.StateDir, "workflow-v2.sqlite3"), RawQuery: "mode=ro&_pragma=busy_timeout(1000)"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	defer db.Close()
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	cols, err := tx.QueryContext(ctx, `SELECT m.name || '.' || p.name FROM sqlite_master m,
 pragma_table_info(m.name) p WHERE m.type='table' AND m.name IN ('runs','outbox','issues')`)
	if err != nil {
		return nil, err
	}
	have := map[string]bool{}
	for cols.Next() {
		var key string
		if err := cols.Scan(&key); err != nil {
			cols.Close()
			return nil, err
		}
		have[key] = true
	}
	if err := cols.Err(); err != nil {
		return nil, err
	}
	// Only constant identifiers from the supported schemas enter this query.
	column := func(name string) string {
		if have[name] {
			return name
		}
		return "NULL"
	}
	children := have["outbox.root"] && have["outbox.number"] && have["issues.number"] && have["issues.state"]
	query := fmt.Sprintf(`SELECT runs.root, runs.state, %s, %s, %s, %s, %s, %s IS NOT NULL FROM runs`,
		column("runs.revision"), column("runs.created_at"), column("runs.started_at"),
		column("runs.finished_at"), column("runs.blocked_issue"), column("runs.cancel_requested_at"))
	rows, err := tx.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	var runs []HistoryRun
	byRoot := map[int64]map[string]int{}
	for rows.Next() {
		var root int64
		var state string
		var stopping bool
		run := HistoryRun{Workflow: r.Name, WorkflowID: r.WorkflowID}
		if err := rows.Scan(&root, &state, &run.Revision, &run.CreatedAt, &run.StartedAt, &run.FinishedAt, &run.BlockedIssue, &stopping); err != nil {
			rows.Close()
			return nil, err
		}
		for _, stamp := range []*float64{run.CreatedAt, run.StartedAt, run.FinishedAt} {
			if stamp != nil && (math.IsInf(*stamp, 0) || math.IsNaN(*stamp)) {
				rows.Close()
				return nil, fmt.Errorf("invalid timestamp for run root %d", root)
			}
		}
		run.State = publicStates[state]
		if run.State == "" {
			rows.Close()
			return nil, fmt.Errorf("unknown run state %q", state)
		}
		if stopping && ActiveState(run.State) {
			run.State = "cancelling"
		}
		if state != "blocked" {
			run.BlockedIssue = nil
		}
		run.Legacy = root > 0
		if run.Legacy {
			run.RunID = fmt.Sprintf("issue-%d", root)
		} else {
			run.RunID = fmt.Sprintf("run-%d", -root)
		}
		if children {
			run.Children = map[string]int{}
			byRoot[root] = run.Children
		}
		runs = append(runs, run)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if !children || len(runs) == 0 {
		return runs, nil
	}
	counts, err := tx.QueryContext(ctx, `SELECT outbox.root,COALESCE(NULLIF(issues.state,''),CASE WHEN `+column("outbox.cancelled_at")+` IS NULL THEN 'dispatching' ELSE 'cancelled' END),count(*)
 FROM outbox LEFT JOIN issues ON issues.number=outbox.number GROUP BY 1,2`)
	if err != nil {
		return nil, err
	}
	defer counts.Close()
	for counts.Next() {
		var root int64
		var state string
		var count int
		if err := counts.Scan(&root, &state, &count); err != nil {
			return nil, err
		}
		if m := byRoot[root]; m != nil {
			m[state] = count
		}
	}
	return runs, counts.Err()
}
