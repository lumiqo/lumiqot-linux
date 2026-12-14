package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"

	"github.com/lumiqo/lumiqot-linux/internal/workflow"
)

type manageOptions struct {
	name, run, reason   string
	json, all, children bool
	lines               int
}

// maxStopReason matches the SDK limit for a force-stop reason.
const maxStopReason = 200

// parseManage accepts NAME followed by the flags the command allows.
func parseManage(command string, args []string) (manageOptions, error) {
	o := manageOptions{lines: 200}
	bad := fmt.Errorf("%w: see lumiqot workflow --help", errUsage)
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "--json" && (command == "list" || command == "status" || command == "trace" || command == "force-stop"):
			o.json = true
		case a == "--all" && command == "force-stop" && !o.all:
			o.all = true
		case a == "--children" && command == "force-stop" && !o.children:
			o.children = true
		case a == "--reason" && command == "force-stop" && i+1 < len(args) && o.reason == "":
			i++
			o.reason = strings.TrimSpace(args[i])
			if o.reason == "" || len([]rune(o.reason)) > maxStopReason || strings.ContainsFunc(o.reason, unicode.IsControl) {
				return o, fmt.Errorf("%w: --reason must be one line of at most %d characters", errUsage, maxStopReason)
			}
		case a == "--run" && (command == "status" || command == "trace" || command == "logs" || command == "force-stop") && i+1 < len(args) && o.run == "":
			i++
			o.run = args[i]
			if !workflow.RunIDPattern.MatchString(o.run) {
				return o, fmt.Errorf("%w: run IDs look like run-1", errUsage)
			}
		case a == "--lines" && command == "logs" && i+1 < len(args):
			i++
			n, err := strconv.Atoi(args[i])
			if err != nil || n < 1 || n > 10000 {
				return o, fmt.Errorf("%w: --lines must be 1-10000", errUsage)
			}
			o.lines = n
		case command != "list" && o.name == "" && a != "" && !strings.HasPrefix(a, "-"):
			o.name = a
		default:
			return o, bad
		}
	}
	if (command == "list") != (o.name == "") {
		return o, bad
	}
	if command == "trace" && o.run == "" {
		return o, fmt.Errorf("%w: trace requires --run ID", errUsage)
	}
	if command == "force-stop" && (o.run == "") == !o.all {
		return o, fmt.Errorf("%w: force-stop requires exactly one of --run ID or --all", errUsage)
	}
	return o, nil
}

func (o manageOptions) controlArgs(command string) []string {
	if command == "force-stop" {
		args := []string{"cancel"}
		if o.all {
			args = append(args, "--all")
		} else {
			args = append(args, "--run", o.run)
		}
		if o.children {
			args = append(args, "--children")
		}
		if o.reason != "" {
			args = append(args, "--reason", o.reason)
		}
		return args
	}
	args := []string{command}
	if o.run != "" {
		args = append(args, "--run", o.run)
	}
	// status always returns JSON. The SDK formats trace output itself.
	if command == "trace" && o.json {
		args = append(args, "--json")
	}
	return args
}

func workflowManage(args []string) error {
	command := args[0]
	opts, err := parseManage(command, args[1:])
	if err != nil {
		return err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	signals, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(signals, 2*time.Minute)
	defer cancel()
	switch command {
	case "run":
		result, err := workflow.Submit(ctx, home, opts.name, os.Stdin)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(result)
	case "list":
		entries, err := workflow.List(ctx, home)
		if err != nil {
			return err
		}
		if opts.json {
			return json.NewEncoder(os.Stdout).Encode(map[string]any{"workflows": entries})
		}
		for _, e := range entries {
			fmt.Printf("%s\t%s\t%s\t%s\n", e.Name, e.Status, e.Service, e.Description)
		}
		return nil
	case "status", "trace":
		out, err := workflow.Control(ctx, home, opts.name, opts.controlArgs(command), nil)
		if err != nil {
			return err
		}
		if command == "trace" || opts.json {
			_, err = os.Stdout.Write(out)
			return err
		}
		return printStatus(opts.name, out)
	case "force-stop":
		out, err := workflow.Control(ctx, home, opts.name, opts.controlArgs(command), nil)
		if err != nil {
			return err
		}
		if opts.json {
			_, err = os.Stdout.Write(out)
			return err
		}
		return printForceStop(opts.name, out)
	default:
		return workflow.Logs(ctx, home, opts.name, opts.run, opts.lines, os.Stdout)
	}
}

func printStatus(name string, data []byte) error {
	var status struct {
		Run *struct {
			RunID    string `json:"run_id"`
			State    string `json:"state"`
			Revision *int   `json:"revision"`
			Legacy   bool   `json:"legacy"`
			Error    string `json:"error"`
			Result   any    `json:"result"`
			Children []struct {
				Issue   *int64 `json:"issue"`
				Title   string `json:"title"`
				Profile string `json:"profile"`
				State   string `json:"state"`
				Error   string `json:"error"`
			} `json:"children"`
		} `json:"run"`
		Runs []struct {
			RunID string `json:"run_id"`
			State string `json:"state"`
		} `json:"runs"`
	}
	if err := json.Unmarshal(data, &status); err != nil {
		return err
	}
	if status.Run == nil {
		fmt.Printf("%s: no runs yet\n", name)
		return nil
	}
	r := status.Run
	revision := ""
	if r.Revision != nil {
		revision = fmt.Sprintf(" revision %d", *r.Revision)
	}
	fmt.Printf("%s %s: %s%s (%d runs)\n", name, r.RunID, r.State, revision, len(status.Runs))
	if r.Error != "" {
		fmt.Println("error:", r.Error)
	}
	for _, c := range r.Children {
		issue := "-"
		if c.Issue != nil {
			issue = "#" + strconv.FormatInt(*c.Issue, 10)
		}
		line := fmt.Sprintf("  %s\t%s\t%s\t%s", issue, c.State, c.Profile, c.Title)
		if c.Error != "" {
			line += " (" + c.Error + ")"
		}
		fmt.Println(line)
	}
	if r.Result != nil {
		encoded, _ := json.Marshal(r.Result)
		fmt.Println("result:", string(encoded))
	}
	return nil
}

func printForceStop(name string, data []byte) error {
	var result struct {
		Runs []struct {
			RunID     string `json:"run_id"`
			State     string `json:"state"`
			Requested bool   `json:"requested"`
			Children  bool   `json:"cancel_children"`
		} `json:"runs"`
	}
	if err := json.Unmarshal(data, &result); err != nil {
		return err
	}
	if len(result.Runs) == 0 {
		fmt.Printf("%s: no unfinished runs\n", name)
		return nil
	}
	for _, r := range result.Runs {
		switch {
		case !r.Requested:
			fmt.Printf("%s %s: %s (already finished; not stopped)\n", name, r.RunID, r.State)
		case r.Children:
			fmt.Printf("%s %s: %s (child Issues are sent /ai stop)\n", name, r.RunID, r.State)
		default:
			fmt.Printf("%s %s: %s\n", name, r.RunID, r.State)
		}
	}
	return nil
}
