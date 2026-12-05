package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/lumiqo/lumiqot-linux/internal/shortcut"
)

const shortcutUsage = `  lumiqot shortcut register (--id ID | --prefix PREFIX) --type TYPE --target TARGET [--json]
  lumiqot shortcut resolve ID [--json]
  lumiqot shortcut list [--json]
  lumiqot shortcut retire ID
`

func shortcutCommand(args []string) error {
	if len(args) == 0 || slices.Equal(args, []string{"--help"}) ||
		slices.Equal(args, []string{"-h"}) || slices.Equal(args, []string{"help"}) {
		_, err := fmt.Print("Usage:\n" + shortcutUsage + "\nRegistry: ~/.config/lumiqot/shortcuts.yaml\n")
		return err
	}

	action := args[0]
	flags := flag.NewFlagSet("shortcut "+action, flag.ContinueOnError)
	line := strings.Split(strings.TrimSuffix(shortcutUsage, "\n"), "\n")
	var syntax string
	var id, prefix, resourceType, target string
	var asJSON bool
	switch action {
	case "register":
		syntax = line[0]
		flags.StringVar(&id, "id", "", "explicit shortcut ID")
		flags.StringVar(&prefix, "prefix", "", "letters for sequential ID allocation")
		flags.StringVar(&resourceType, "type", "", "resource type")
		flags.StringVar(&target, "target", "", "resource reference")
	case "resolve":
		syntax = line[1]
	case "list":
		syntax = line[2]
	case "retire":
		syntax = line[3]
	default:
		return fmt.Errorf("%w: unknown shortcut command. See lumiqot shortcut --help", errUsage)
	}
	if action != "retire" {
		flags.BoolVar(&asJSON, "json", false, "write JSON")
	}
	flags.SetOutput(io.Discard)
	flags.Usage = func() { fmt.Println("Usage:\n" + syntax) }

	options := args[1:]
	wantID := action == "resolve" || action == "retire"
	if wantID && len(options) > 0 && !strings.HasPrefix(options[0], "-") {
		id, options = options[0], options[1:]
	}
	if err := flags.Parse(options); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return err
		}
		return fmt.Errorf("%w: %v", errUsage, err)
	}
	if wantID && id == "" && flags.NArg() == 1 {
		id = flags.Arg(0)
	} else if flags.NArg() != 0 || (wantID && id == "") {
		return fmt.Errorf("%w: expected %s", errUsage, strings.TrimSpace(syntax))
	}
	if action == "register" {
		var hasID, hasPrefix bool
		flags.Visit(func(option *flag.Flag) {
			switch option.Name {
			case "id":
				hasID = true
			case "prefix":
				hasPrefix = true
			}
		})
		if hasID == hasPrefix || (hasID && id == "") || (hasPrefix && prefix == "") {
			return fmt.Errorf("%w: provide exactly one nonempty --id or --prefix", errUsage)
		}
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	registry := shortcut.Registry{Path: filepath.Join(home, ".config", "lumiqot", "shortcuts.yaml")}
	err = runShortcut(registry, action, id, prefix, resourceType, target, asJSON)
	if errors.Is(err, shortcut.ErrInput) {
		return fmt.Errorf("%w: %v", errUsage, err)
	}
	return err
}

func runShortcut(registry shortcut.Registry, action, id, prefix, resourceType, target string, asJSON bool) error {
	switch action {
	case "register":
		record, err := registry.Register(id, prefix, resourceType, target)
		if err != nil {
			return err
		}
		if asJSON {
			return json.NewEncoder(os.Stdout).Encode(struct {
				ID string `json:"id"`
			}{ID: record.ID})
		}
		_, err = fmt.Println(record.ID)
		return err
	case "resolve":
		record, err := registry.Resolve(id)
		if err != nil {
			return err
		}
		if asJSON {
			return json.NewEncoder(os.Stdout).Encode(record)
		}
		_, err = fmt.Printf("%s\t%s\n", record.Type, record.Target)
		return err
	case "list":
		records, err := registry.List()
		if err != nil {
			return err
		}
		if asJSON {
			return json.NewEncoder(os.Stdout).Encode(records)
		}
		for _, record := range records {
			if record.Retired {
				_, err = fmt.Printf("%s\tretired\n", record.ID)
			} else {
				_, err = fmt.Printf("%s\tactive\t%s\t%s\n", record.ID, record.Type, record.Target)
			}
			if err != nil {
				return err
			}
		}
		return nil
	case "retire":
		return registry.Retire(id)
	}
	return errUsage
}
