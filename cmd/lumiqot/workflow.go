package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/lumiqo/lumiqot-linux/internal/workflow"
	"gopkg.in/yaml.v3"
)

const workflowUsage = `  lumiqot workflow install OWNER/REPOSITORY [--provider github|gitea] [--id ID] [--ref REVISION] [--param KEY=VALUE]...
  lumiqot workflow install --resume ID
  lumiqot workflow list [--json]
  lumiqot workflow info ID [--json]
  lumiqot workflow uninstall ID
`

func workflowCommand(args []string) error {
	help := func() {
		fmt.Print("Usage:\n" + workflowUsage + `
Install trusted packages from GitHub (default) or Internal Gitea.
Setup and services execute arbitrary code
as the non-root Lumiqot user. Never pass credentials in --param.
Archives must contain regular files and directories within the package root.
Install registers systemd services without starting or enabling them.
Setup and services require Manager NATS provisioning and receive NATS_URL and
NATS_TOKEN. Workflow programs manage their own Consumers.
Resume retries the unfinished step. Uninstall keeps task repositories and state.

Example .lumiqo/workflow.yaml
  version: 1
  name: discovery
  repositories:
    research:
      template: tasks/research
  services:
    - name: discovery
      command: [node, src/workflow.js]

Start a registered service with sudo systemctl start lumiqot-workflow-w1-discovery.service.
LUMIQOT_WORKFLOW_CONFIG points to ~/.local/share/lumiqot/workflows/w1/installation.yaml.
Example fields in that file
  id: w1
  source: lumiqo/product-discovery-workflow
  source_provider: github
  status: installed
  state_directory: /home/lumiqo/.local/share/lumiqot/workflows/w1/state

See the README for the complete record and package constraints.
`)
	}
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" || args[0] == "-h" {
		help()
		return nil
	}
	action, options := args[0], args[1:]
	flags := flag.NewFlagSet("workflow "+action, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.Usage = func() {}
	var position, id, ref, resume, provider string
	var asJSON bool
	params := make(map[string]string)
	switch action {
	case "install":
		flags.StringVar(&id, "id", "", "explicit instance ID")
		flags.StringVar(&ref, "ref", "", "source revision")
		flags.StringVar(&provider, "provider", "github", "source provider (github or gitea)")
		flags.StringVar(&resume, "resume", "", "resume an interrupted instance")
		flags.Func("param", "instance parameter KEY=VALUE", func(value string) error {
			key, value, found := strings.Cut(value, "=")
			if !found || key == "" {
				return errors.New("expected --param KEY=VALUE")
			}
			if _, exists := params[key]; exists {
				return fmt.Errorf("parameter %q supplied more than once", key)
			}
			params[key] = value
			return nil
		})
	case "list", "info":
		flags.BoolVar(&asJSON, "json", false, "write JSON")
	case "uninstall":
	default:
		return fmt.Errorf("%w: see lumiqot workflow --help", errUsage)
	}
	if action != "list" && len(options) > 0 && !strings.HasPrefix(options[0], "-") {
		position, options = options[0], options[1:]
	}
	if err := flags.Parse(options); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			help()
			return err
		}
		return fmt.Errorf("%w: %v", errUsage, err)
	}
	if position == "" && action != "list" && flags.NArg() == 1 {
		position = flags.Arg(0)
	} else if flags.NArg() != 0 {
		return fmt.Errorf("%w: unexpected workflow arguments", errUsage)
	}
	if action == "install" {
		var resumeSet, emptyOption, otherOption bool
		flags.Visit(func(option *flag.Flag) {
			if option.Name == "resume" {
				resumeSet = true
			} else {
				otherOption = true
				if (option.Name == "id" && id == "") || (option.Name == "ref" && ref == "") {
					emptyOption = true
				}
			}
		})
		if provider != "github" && provider != "gitea" {
			return fmt.Errorf("%w: workflow provider must be github or gitea", errUsage)
		}
		if emptyOption || (resumeSet && (resume == "" || position != "" || otherOption)) || (!resumeSet && position == "") {
			return fmt.Errorf("%w: provide a source or --resume ID; see lumiqot workflow --help", errUsage)
		}
	}
	if (action == "info" || action == "uninstall") && position == "" {
		return fmt.Errorf("%w: workflow %s requires an ID", errUsage, action)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	executable, err = filepath.EvalSymlinks(executable)
	if err != nil {
		return err
	}
	worker := filepath.Join(filepath.Dir(executable), "..", "libexec", "lumiqot", "lumiqo-worker")
	installer, err := workflow.New(home, worker, filepath.Join(home, ".config", "lumiqot", "worker.json"))
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	switch action {
	case "install":
		fmt.Fprintln(os.Stderr, "Workflow setup and services execute trusted package code as your Linux user.")
		var cfg *workflow.Installation
		if resume != "" {
			cfg, err = installer.Resume(ctx, resume)
		} else {
			cfg, err = installer.InstallFrom(ctx, provider, position, ref, id, params)
		}
		if err != nil {
			return err
		}
		fmt.Println(cfg.ID)
		return nil
	case "list":
		records, err := installer.List()
		if err != nil {
			return err
		}
		if asJSON {
			return json.NewEncoder(os.Stdout).Encode(records)
		}
		for _, record := range records {
			fmt.Printf("%s\t%s\t%s\n", record.ID, record.Status, record.Source)
		}
		return nil
	case "info":
		record, err := installer.Info(position)
		if err != nil {
			return err
		}
		if asJSON {
			return json.NewEncoder(os.Stdout).Encode(record)
		}
		encoder := yaml.NewEncoder(os.Stdout)
		encoder.SetIndent(2)
		return encoder.Encode(record)
	case "uninstall":
		return installer.Uninstall(ctx, position)
	}
	return errUsage
}
