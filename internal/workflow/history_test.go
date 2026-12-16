package workflow

import (
	"context"
	"database/sql"
	"maps"
	"os"
	"path/filepath"
	"testing"
)

func TestHistory(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("non-root workflow registrations")
	}
	home := t.TempDir()
	fakeRegistration(t, home, "/never/invoke")
	root := filepath.Join(home, ".local/share/lumiqot/script-workflows")
	path := filepath.Join(root, "demo/state/workflow-v2.sqlite3")
	read := func(o HistoryOptions) History { return ReadHistory(context.Background(), home, o) }
	if h := read(HistoryOptions{}); h.Complete || h.Errors["demo"].Code != "database_unavailable" {
		t.Fatal(h)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("reader created database")
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	exec := func(q string) {
		t.Helper()
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	exec(`CREATE TABLE runs(root INTEGER PRIMARY KEY,state TEXT);
 INSERT INTO runs VALUES(7,'done');`)
	h := read(HistoryOptions{})
	if !h.Complete || len(h.Runs) != 1 || !h.Runs[0].Legacy || h.Runs[0].RunID != "issue-7" || h.Runs[0].Children != nil || h.Runs[0].Revision != nil {
		t.Fatal(h)
	}
	exec(`ALTER TABLE runs ADD created_at REAL;
 ALTER TABLE runs ADD cancel_requested_at REAL;
 ALTER TABLE runs ADD blocked_issue INTEGER;
 INSERT INTO runs VALUES(-1,'blocked',1,NULL,12),(-2,'ready',2,3,NULL),(-3,'cancelled',4,3,NULL),(-4,'error',5,NULL,2);
 CREATE TABLE issues(number INTEGER PRIMARY KEY,state TEXT);
 CREATE TABLE outbox(root INTEGER,number INTEGER,cancelled_at REAL);
 INSERT INTO issues VALUES(12,'failed'),(13,'verified');
 INSERT INTO outbox VALUES(-1,12,NULL),(-1,NULL,NULL),(-1,NULL,3),(7,13,NULL);`)
	h = read(HistoryOptions{Active: true})
	if !h.Complete || len(h.Runs) != 2 || h.Runs[0].State != "cancelling" || h.Runs[0].Children == nil || h.Runs[1].State != "blocked" || *h.Runs[1].BlockedIssue != 12 || !maps.Equal(h.Runs[1].Children, map[string]int{"failed": 1, "dispatching": 1, "cancelled": 1}) {
		t.Fatal(h)
	}
	h = read(HistoryOptions{States: []string{"completed", "cancelled"}, Limit: 1})
	if len(h.Runs) != 1 || h.Runs[0].RunID != "run-3" {
		t.Fatal(h)
	}
	if err := os.Mkdir(filepath.Join(root, "broken"), 0700); err != nil {
		t.Fatal(err)
	}
	h = read(HistoryOptions{})
	if h.Complete || h.Errors["broken"].Code != "registration_invalid" || len(h.Runs) != 5 || h.Runs[0].State != "failed" || h.Runs[0].BlockedIssue != nil || !h.Runs[4].Legacy {
		t.Fatal(h)
	}
	if !read(HistoryOptions{Workflow: "demo"}).Complete || read(HistoryOptions{Workflow: "missing"}).Complete {
		t.Fatal("workflow selection")
	}
}
