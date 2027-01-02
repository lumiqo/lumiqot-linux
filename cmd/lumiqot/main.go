package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
)

var version = "dev"

const usage = `Usage:
  lumiqot status [--json]
  lumiqot status --quota          Print the latest Worker quota as JSON ({} if missing)
  lumiqot status --refresh-quota  Update cached quota and agent instructions silently
  lumiqot github-cli set-account-type LOGIN {personal|work|ai}
` + githubAppUsage + `  lumiqot version
  lumiqot codex-bridge
` + shortcutUsage + workflowUsage + `  lumiqot ollama {status|install|cancel}
  lumiqot ollama {pull|delete|test} MODEL
  lumiqot plugin list --json
  lumiqot plugin install [--version REF] [--update] IDENTITY
  lumiqot plugin {status [--json]|cancel}
  lumiqot plugin inspect [--version REF] IDENTITY --json
  lumiqot plugin remove [--dry-run] [--force] [--keep-latest] (IMAGE|ID|IDENTITY) --json
  lumiqot profile list
  lumiqot profile status --json
  lumiqot profile chat list --json
  lumiqot profile validate NAME < profile.json
  lumiqot profile {add|update} [--approve] NAME < profile.json
  lumiqot profile {enable|disable|remove} NAME
  lumiqot worker fetch-all [--config FILE]
  lumiqot worker push-all [--config FILE] [--dry-run]
  lumiqot service {drain|resume} worker [--timeout SECONDS]
  lumiqot service restart worker --if-enabled [--timeout SECONDS]
  lumiqot service list [--json]
  lumiqot service {start|stop|restart} SERVICE [--timeout SECONDS]
  lumiqot service {enable|disable|status} SERVICE [--timeout SECONDS] [--json]
  lumiqot service manifest
  lumiqot closed COMMAND [ARGS...]
  lumiqot isolator COMMAND [ARGS...]
  lumiqot runner COMMAND [ARGS...]
  lumiqot ghm [ARGS...]
  lumiqot artifactdex [ARGS...]
  lumiqot taskdex [ARGS...]
  lumiqot testdex [ARGS...]
  lumiqot diffdex [ARGS...]
  lumiqot ops [ARGS...]
  lumiqot sessiondex [ARGS...]
  lumiqot issuedex [ARGS...]
  lumiqot apc [ARGS...]
  lumiqot kakiko [ARGS...]
  lumiqot forkwork [ARGS...]
  lumiqot adopt [ARGS...]
  lumiqot notify COMMAND [OPTIONS...]
  lumiqot linkdex COMMAND [OPTIONS...]
  lumiqot desktop connection --json
` + studioUsage + `  lumiqot gateway --help
  lumiqot gateway COMMAND [ARGS...]
  lumiqot gateway worker-webhook register --secret-file FILE --installation ID
  lumiqot lifecycle {drain|stop|start|restart|status} [--timeout SECONDS] [--json]
` + claudeRemoteUsage + hooksUsage + issueUsage + indexUsage + boardUsage + giteaWebUsage + urlUsage + `
Services: worker, remote, host, sessiondex, gateway, hooks, studio, notify (all enabled by default)
Service enable and disable save intent. Service start, stop, restart and lifecycle commands preserve intent.
Additional services: claude-remote, ollama, gitea, nats (excluded from lifecycle commands).
Use --json with status or service list.
`

func main() {
	if err := run(os.Args[1:]); err != nil && !errors.Is(err, flag.ErrHelp) {
		var exit *exitCodeError
		if errors.As(err, &exit) {
			// The message was already written in its machine-readable form.
			if exit.Message != "" {
				fmt.Fprintln(os.Stderr, exit.Message)
			}
			os.Exit(exit.Code)
		}
		fmt.Fprintln(os.Stderr, "lumiqot:", err)
		if errors.Is(err, errUsage) {
			os.Exit(2)
		}
		if errors.Is(err, context.DeadlineExceeded) {
			os.Exit(124)
		}
		os.Exit(1)
	}
}

func run(args []string) error {
	switch {
	case len(args) == 0 || slices.Equal(args, []string{"--help"}) ||
		slices.Equal(args, []string{"-h"}) || slices.Equal(args, []string{"help"}):
		fmt.Print(usage)
		return nil
	case slices.Equal(args, []string{"version"}), slices.Equal(args, []string{"--version"}):
		fmt.Println(version)
		return nil
	case slices.Equal(args, []string{"status"}), slices.Equal(args, []string{"status", "--json"}):
		return collectStatus(os.Stdout, nil)
	case slices.Equal(args, []string{"status", "--quota"}):
		return printQuotaStatus(os.Stdout)
	case slices.Equal(args, []string{"status", "--refresh-quota"}):
		return refreshQuotaStatus()
	case len(args) == 4 && args[0] == "github-cli" && args[1] == "set-account-type":
		if !githubLoginPattern.MatchString(args[2]) || !validGitHubAccountType(args[3]) {
			return errUsage
		}
		return collectStatus(os.Stdout, &githubCLIAccount{Login: args[2], AccountType: args[3]})
	case len(args) > 0 && args[0] == "github-app":
		return githubAppCommand(args[1:], os.Stdin, os.Stdout)
	case slices.Equal(args, []string{"codex-bridge"}):
		return codexBridge()
	case slices.Equal(args, []string{"service", "--help"}), slices.Equal(args, []string{"lifecycle", "--help"}):
		fmt.Print(usage)
		return nil
	case len(args) > 0 && args[0] == "workflow":
		return workflowCommand(args[1:])
	case len(args) > 0 && args[0] == "shortcut":
		return shortcutCommand(args[1:])
	case len(args) > 0 && args[0] == "ollama":
		return ollamaCommand(args[1:])
	case len(args) > 0 && args[0] == "plugin":
		return pluginCommand(args[1:], os.Stdin, os.Stdout)
	case len(args) > 0 && args[0] == "closed":
		path, err := installedCLIPath("../libexec/lumiqot/lumiqot-closed")
		if err != nil {
			return err
		}
		return execCLI(path, path, args[1:], os.Environ())
	case len(args) > 0 && (args[0] == "isolator" || args[0] == "runner"):
		path, err := installedCLIPath("../libexec/lumiqot/lumiqo-" + args[0])
		if err != nil {
			return err
		}
		return execCLI(path, path, args[1:], os.Environ())
	case len(args) > 0 && slices.Contains([]string{"linkdex", "artifactdex", "taskdex", "testdex", "diffdex", "sessiondex", "issuedex", "ghm", "apc", "kakiko", "adopt", "forkwork"}, args[0]):
		path, err := installedCLIPath("../libexec/lumiqot/" + args[0])
		if err != nil {
			return err
		}
		return execCLI(path, path, args[1:], os.Environ())
	case len(args) > 0 && args[0] == "ops":
		path, err := installedCLIPath("../libexec/lumiqot/" + opsBinary)
		if err != nil {
			return err
		}
		return execCLI(path, path, args[1:], os.Environ())
	case len(args) > 0 && (args[0] == "notify" || args[0] == "pwa"): // pwa is its former name
		path, err := installedCLIPath(notifyBinary)
		if err != nil {
			return err
		}
		return execCLI(path, path, args[1:], os.Environ())
	case slices.Equal(args, []string{"desktop", "connection", "--json"}):
		return desktopConnection(os.Stdout)
	case len(args) > 0 && args[0] == "studio":
		return studioCommand(args[1:])
	case len(args) > 0 && args[0] == "gateway":
		return gatewayCLI(args[1:])
	case len(args) > 0 && args[0] == "claude-remote":
		return claudeRemoteCommand(args[1:])
	case len(args) > 0 && args[0] == "hooks":
		return hooksCommand(args[1:])
	case len(args) > 0 && args[0] == "issue":
		return issueCommand(args[1:])
	case len(args) > 0 && args[0] == "index":
		return indexCommand(args[1:])
	case len(args) > 0 && args[0] == "board":
		return boardCommand(args[1:])
	case len(args) > 0 && args[0] == "gitea":
		return giteaCommand(args[1:])
	case len(args) > 0 && args[0] == "url":
		return urlCommand(args[1:])
	case len(args) > 0 && args[0] == "service":
		return serviceCommand(args[1:])
	case len(args) > 0 && args[0] == "lifecycle":
		return lifecycle(args[1:])
	case len(args) > 0 && args[0] == "run-worker":
		return workerExec(args[1:])
	case len(args) > 0 && args[0] == "profile":
		return profileCommand(args[1:], os.Stdin, os.Stdout)
	case len(args) > 0 && args[0] == "worker":
		return workerCommand(args[1:])
	}
	return fmt.Errorf("%w: unknown command; see lumiqot --help", errUsage)
}

func workerCommand(args []string) error {
	if slices.Equal(args, []string{"--help"}) || slices.Equal(args, []string{"-h"}) {
		fmt.Print("Usage:\n  lumiqot worker fetch-all [--config FILE]\n  lumiqot worker push-all [--config FILE] [--dry-run]\n")
		return nil
	}
	if len(args) == 0 || (args[0] != "fetch-all" && args[0] != "push-all") {
		return fmt.Errorf("%w: see lumiqot worker --help", errUsage)
	}
	mode := args[0]
	flags := flag.NewFlagSet("worker "+mode, flag.ContinueOnError)
	config := flags.String("config", "", "Worker configuration file (default ~/.config/lumiqot/worker.json)")
	var dryRun bool
	if mode == "push-all" {
		flags.BoolVar(&dryRun, "dry-run", false, "preview push candidates")
	}
	if err := flags.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return err
		}
		return fmt.Errorf("%w: %v", errUsage, err)
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("%w: unexpected arguments for worker %s", errUsage, mode)
	}
	if *config == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		*config = filepath.Join(home, ".config", "lumiqot", "worker.json")
	}
	workerArgs := []string{"-mode", mode, "-config", *config}
	if dryRun {
		workerArgs = append(workerArgs, "-dry-run")
	}
	return workerExec(workerArgs)
}

func workerExec(args []string) error {
	worker, err := installedCLIPath("..", "libexec", "lumiqot", "lumiqo-worker")
	if err != nil {
		return err
	}
	return execCLI(worker, worker, args, os.Environ())
}
