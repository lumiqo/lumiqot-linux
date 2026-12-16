package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"maps"
	"math"
	"os"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/lumiqo/lumiqot-linux/internal/workflow"
)

func parseHistory(args []string) (workflow.HistoryOptions, bool, error) {
	var o workflow.HistoryOptions
	f := flag.NewFlagSet("history", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	jsonMode := f.Bool("json", false, "")
	f.BoolVar(&o.Active, "active", false, "")
	f.StringVar(&o.Workflow, "workflow", "", "")
	f.IntVar(&o.Limit, "limit", 0, "")
	f.Func("state", "", func(s string) error {
		if !workflow.ValidState(s) {
			return fmt.Errorf("unknown state %q", s)
		}
		o.States = append(o.States, s)
		return nil
	})
	if err := f.Parse(args); err != nil {
		return o, false, fmt.Errorf("%w: %v", errUsage, err)
	}
	var invalid bool
	f.Visit(func(a *flag.Flag) {
		if a.Name == "limit" && o.Limit < 1 || a.Name == "workflow" && (o.Workflow == "" || strings.HasPrefix(o.Workflow, "-")) {
			invalid = true
		}
	})
	if invalid || f.NArg() != 0 || o.Active && len(o.States) > 0 {
		return o, false, fmt.Errorf("%w: see lumiqot workflow --help", errUsage)
	}
	return o, *jsonMode, nil
}

func workflowHistory(args []string) error {
	o, jsonMode, err := parseHistory(args)
	if err != nil {
		return err
	}
	home, _ := os.UserHomeDir()
	h := workflow.ReadHistory(context.Background(), home, o)
	if jsonMode {
		err = json.NewEncoder(os.Stdout).Encode(h)
	} else {
		err = printHistory(os.Stdout, h)
		for _, name := range slices.Sorted(maps.Keys(h.Errors)) {
			fmt.Fprintf(os.Stderr, "%s: %s\n", name, h.Errors[name].Message)
		}
		if h.GlobalError != nil {
			fmt.Fprintln(os.Stderr, h.GlobalError.Message)
		}
	}
	if err != nil {
		return err
	}
	if !h.Complete {
		return fmt.Errorf("workflow history is incomplete")
	}
	return nil
}

func printHistory(out io.Writer, h workflow.History) error {
	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "WORKFLOW\tRUN\tREV\tSTATE\tCHILDREN\tSTARTED\tDURATION")
	for _, r := range h.Runs {
		rev, started, duration, children := "-", "-", "-", "?"
		if r.Revision != nil {
			rev = fmt.Sprint(*r.Revision)
		}
		if r.StartedAt != nil {
			started = time.Unix(int64(math.Floor(*r.StartedAt)), 0).UTC().Format(time.RFC3339)
			if r.FinishedAt != nil || workflow.ActiveState(r.State) {
				end := h.GeneratedAt
				if r.FinishedAt != nil {
					end = *r.FinishedAt
				}
				elapsed := time.Duration(max(0, end-*r.StartedAt) * float64(time.Second))
				duration = elapsed.Truncate(time.Second).String()
			}
		}
		if r.Children != nil {
			var parts []string
			for _, s := range slices.Sorted(maps.Keys(r.Children)) {
				parts = append(parts, fmt.Sprintf("%d %s", r.Children[s], s))
			}
			children = strings.Join(parts, ", ")
			if children == "" {
				children = "-"
			}
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", r.Workflow, r.RunID, rev, r.State, children, started, duration)
	}
	return w.Flush()
}
