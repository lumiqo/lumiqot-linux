package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"text/template"
)

// This projection deliberately excludes credentials and raw configuration maps.
// Defaults mirror Worker config validation, rather than guessed live availability.
type docsWorker struct {
	Discovery       bool
	Repositories    []string
	GiteaEnabled    bool
	GiteaURL        string
	PersistentLocal bool
	TimeoutSeconds  int
	Provider        string
}

type docsData struct {
	Home   string
	Worker docsWorker
}

func readDocsData(home string) (docsData, error) {
	data, err := os.ReadFile(filepath.Join(home, ".config", "lumiqot", "worker.json"))
	if err != nil {
		return docsData{}, fmt.Errorf("read documentation settings: %w", err)
	}
	var config *struct {
		Discovery *struct {
			Enabled bool `json:"enabled"`
		} `json:"repository_discovery"`
		Repos []struct {
			Name string `json:"name"`
		} `json:"repos"`
		Gitea *struct {
			Enabled         *bool `json:"enabled"`
			Port            int   `json:"port"`
			PersistentLocal *bool `json:"persistent_local"`
		} `json:"gitea"`
		Timeout   int `json:"timeout_seconds"`
		Providers struct {
			Codex string `json:"codex"`
		} `json:"provider_defaults"`
	}
	if err := json.Unmarshal(data, &config); err != nil {
		return docsData{}, errors.New("invalid documentation settings")
	}
	if config == nil {
		return docsData{}, errors.New("missing documentation settings")
	}
	worker := docsWorker{GiteaEnabled: true, PersistentLocal: true, GiteaURL: "http://127.0.0.1:3031", TimeoutSeconds: 1800, Provider: "codex"}
	worker.Discovery = config.Discovery != nil && config.Discovery.Enabled
	if !worker.Discovery {
		for _, repo := range config.Repos {
			owner, _, _ := strings.Cut(repo.Name, "/")
			if !strings.HasSuffix(strings.ToLower(owner), ".gitea") {
				worker.Repositories = append(worker.Repositories, repo.Name)
			}
		}
	}
	if config.Gitea != nil {
		g := config.Gitea
		worker.GiteaEnabled = g.Enabled == nil || *g.Enabled
		if worker.GiteaEnabled && g.Port != 0 {
			if g.Port < 1024 || g.Port > 65535 {
				return docsData{}, errors.New("invalid documentation Gitea port")
			}
			worker.GiteaURL = fmt.Sprintf("http://127.0.0.1:%d", g.Port)
		}
		worker.PersistentLocal = g.PersistentLocal == nil || *g.PersistentLocal
	}
	worker.PersistentLocal = worker.GiteaEnabled && worker.PersistentLocal
	if config.Timeout != 0 {
		worker.TimeoutSeconds = config.Timeout
	}
	if worker.TimeoutSeconds < 1 {
		return docsData{}, errors.New("invalid documentation timeout")
	}
	if config.Providers.Codex != "" {
		worker.Provider = config.Providers.Codex
	}
	switch worker.Provider {
	case "codex", "pi openai", "pi openai-codex":
	default:
		return docsData{}, errors.New("invalid documentation provider")
	}
	return docsData{Home: home, Worker: worker}, nil
}

func renderDocs(source string, data docsData) (map[string][]byte, error) {
	files := make(map[string][]byte)
	err := filepath.WalkDir(source, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		if !entry.Type().IsRegular() {
			return fmt.Errorf("documentation template is not a regular file: %s", path)
		}
		relative, err := filepath.Rel(source, path)
		if err != nil {
			return err
		}
		contents, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		parsed, err := template.New(relative).Option("missingkey=error").Parse(string(contents))
		if err != nil {
			return err
		}
		var output bytes.Buffer
		if err := parsed.Execute(&output, data); err != nil {
			return fmt.Errorf("render %s: %w", relative, err)
		}
		files[relative] = output.Bytes()
		return nil
	})
	if err != nil {
		return nil, err
	}
	if _, ok := files["SKILL.md"]; !ok {
		return nil, errors.New("documentation templates are missing SKILL.md")
	}
	return files, nil
}

// Publish an entire generation with one symlink rename. Readers retain the last
// good generation on configuration, parsing or write failures. A dedicated lock
// serializes status refreshes with package activation.
func updateDocs(home, root string) error {
	source := filepath.Join(root, "current", "share", "lumiqot", "skills", "lumiqot-docs")
	if _, err := os.Stat(source); errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	parent := filepath.Join(home, ".local", "share", "lumiqot", "skills")
	if err := os.MkdirAll(parent, 0755); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(parent, ".docs.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	data, err := readDocsData(home)
	if err != nil {
		return err
	}
	files, err := renderDocs(source, data)
	if err != nil {
		return err
	}
	destination := filepath.Join(parent, "lumiqot-docs")
	old, err := os.Readlink(destination)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	same := err == nil
	count := 0
	if same {
		walkErr := filepath.WalkDir(filepath.Join(parent, old), func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() {
				return nil
			}
			relative, err := filepath.Rel(filepath.Join(parent, old), path)
			if err != nil {
				return err
			}
			expected, exists := files[relative]
			actual, err := os.ReadFile(path)
			if err != nil || !exists || !bytes.Equal(actual, expected) {
				same = false
			}
			count++
			return nil
		})
		same = same && walkErr == nil && count == len(files)
	}
	if same {
		return nil
	}
	generation, err := os.MkdirTemp(parent, ".lumiqot-docs-")
	if err != nil {
		return err
	}
	published := false
	defer func() {
		if !published {
			os.RemoveAll(generation)
		}
	}()
	for name, contents := range files {
		target := filepath.Join(generation, name)
		if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
			return err
		}
		if err := os.WriteFile(target, contents, 0644); err != nil {
			return err
		}
	}
	link := generation + ".link"
	if err := os.Symlink(filepath.Base(generation), link); err != nil {
		return err
	}
	defer os.Remove(link)
	if err := os.Rename(link, destination); err != nil {
		return err
	}
	published = true
	// Remove only our previous generation, never arbitrary user paths.
	if filepath.Base(old) == old && strings.HasPrefix(old, ".lumiqot-docs-") {
		if err := os.RemoveAll(filepath.Join(parent, old)); err != nil {
			return err
		}
	}
	return nil
}

// Status also registers docs after Worker is configured on a fresh installation.
func refreshDocs(home, root string) error {
	source := filepath.Join(root, "current", "share", "lumiqot", "skills", "lumiqot-docs")
	if _, err := os.Stat(source); errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	if err := updateDocs(home, root); err != nil {
		return err
	}
	skills := filepath.Join(home, ".agents", "skills")
	if err := os.MkdirAll(skills, 0755); err != nil {
		return err
	}
	err := os.Symlink(filepath.Join(home, ".local", "share", "lumiqot", "skills", "lumiqot-docs"), filepath.Join(skills, "lumiqot-docs"))
	if errors.Is(err, fs.ErrExist) {
		return nil
	}
	return err
}
