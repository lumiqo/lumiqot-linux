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

	"github.com/lumiqo/lumiqot-linux/internal/workflow"
)

type manageOptions struct {
	name, run string
	json      bool
	lines     int
}

// parseManage accepts NAME followed by the flags the command allows.
func parseManage(command string, args []string) (manageOptions, error) {
	o := manageOptions{lines: 200}
	bad := fmt.Errorf("%w: see lumiqot workflow --help", errUsage)
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "--json" && (command == "list" || command == "status"):
			o.json = true
		case a == "--run" && (command == "status" || command == "logs") && i+1 < len(args) && o.run == "":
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
	return o, nil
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
		out, err := workflow.Control(ctx, home, opts.name, []string{"submit"}, os.Stdin)
		if err != nil {
			return err
		}
		var result map[string]any
		if json.Unmarshal(out, &result) != nil {
			return fmt.Errorf("unexpected submit output")
		}
		result["workflow"] = opts.name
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
	case "status":
		args := []string{"status"}
		if opts.run != "" {
			args = append(args, "--run", opts.run)
		}
		out, err := workflow.Control(ctx, home, opts.name, args, nil)
		if err != nil {
			return err
		}
		if opts.json {
			_, err = os.Stdout.Write(out)
			return err
		}
		return printStatus(opts.name, out)
	default:
		return workflow.Logs(ctx, home, opts.name, opts.run, opts.lines, os.Stdout)
	}
}

func printStatus(name string, data []byte) error {
	var status struct {
		Run *struct {
			RunID    string `json:"run_id"`
			State    string `json:"state"`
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
	fmt.Printf("%s %s: %s (%d runs)\n", name, r.RunID, r.State, len(status.Runs))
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
