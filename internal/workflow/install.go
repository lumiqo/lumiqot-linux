// Package workflow installs trusted Workflow packages and records their resources.
package workflow

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/lumiqo/lumiqot-linux/internal/shortcut"
	"gopkg.in/yaml.v3"
)

const recordName = "installation.yaml"

type taskRepository struct {
	Provider   string `yaml:"provider" json:"provider"`
	Host       string `yaml:"host" json:"host"`
	InstanceID string `yaml:"instance_id" json:"instance_id"`
	Name       string `yaml:"name" json:"name"`
	ID         int64  `yaml:"repository_id,omitempty" json:"repository_id,omitempty"`
	Commit     string `yaml:"initial_commit,omitempty" json:"initial_commit,omitempty"`
	Published  bool   `yaml:"published" json:"published"`
	Template   string `yaml:"template" json:"template"`
}

type servicePlan struct {
	Unit       string    `yaml:"unit" json:"unit"`
	Command    []literal `yaml:"command" json:"command"`
	Executable string    `yaml:"executable,omitempty" json:"executable,omitempty"`
}

type Installation struct {
	Version          int                       `yaml:"version" json:"version"`
	ID               string                    `yaml:"id" json:"id"`
	Source           string                    `yaml:"source" json:"source"`
	SourceProvider   string                    `yaml:"source_provider" json:"source_provider"`
	SourceInstanceID string                    `yaml:"source_instance_id,omitempty" json:"source_instance_id,omitempty"`
	Revision         string                    `yaml:"revision" json:"revision"`
	Name             string                    `yaml:"name" json:"name"`
	Description      string                    `yaml:"description,omitempty" json:"description,omitempty"`
	Status           string                    `yaml:"status" json:"status"`
	Stage            string                    `yaml:"stage,omitempty" json:"stage,omitempty"`
	CreatedAt        time.Time                 `yaml:"created_at" json:"created_at"`
	Parameters       map[string]string         `yaml:"parameters" json:"parameters"`
	Repositories     map[string]taskRepository `yaml:"repositories" json:"repositories"`
	Services         map[string]servicePlan    `yaml:"services" json:"services"`
	StateDirectory   string                    `yaml:"state_directory" json:"state_directory"`
	Setup            [][]literal               `yaml:"setup,omitempty" json:"-"`
	SetupDone        int                       `yaml:"setup_done" json:"setup_done"`
	UID              int                       `yaml:"uid" json:"uid"`
	Home             string                    `yaml:"home" json:"-"`
	Ownership        string                    `yaml:"ownership" json:"-"`
}

func (cfg *Installation) marker() string {
	return "lumiqot-workflow:" + cfg.ID + ":" + cfg.Ownership
}

type Installer struct {
	root            string
	home            string
	natsEnvironment string
	registry        shortcut.Registry
	units           units
	gitea           func(context.Context) (*gitea, error)
	resolve         func(context.Context, string, string) (string, error)
	download        func(context.Context, string, string, string) error
}

func New(home, worker, workerConfig string) (*Installer, error) {
	if !filepath.IsAbs(home) || !utf8.ValidString(home) || strings.ContainsFunc(home, unicode.IsControl) {
		return nil, errors.New("workflow requires an absolute, valid home directory")
	}
	home = filepath.Clean(home)
	config := filepath.Join(home, ".config", "lumiqot")
	return &Installer{
		root:            filepath.Join(home, ".local", "share", "lumiqot", "workflows"),
		home:            home,
		natsEnvironment: natsEnvironmentPath(os.Getuid()),
		registry:        shortcut.Registry{Path: filepath.Join(config, "shortcuts.yaml")},
		units:           systemUnits{directory: "/etc/systemd/system", call: systemCall},
		resolve:         resolveRevision, download: downloadPackage,
		gitea: func(ctx context.Context) (*gitea, error) { return managedGitea(ctx, worker, workerConfig) },
	}, nil
}

func (i *Installer) path(id string) string {
	return filepath.Join(i.root, id)
}

func normalizeID(id string) (string, error) {
	if !requestedIDPattern.MatchString(id) {
		return "", errors.New("workflow ID must contain 2–32 ASCII letters or digits")
	}
	return strings.ToLower(id), nil
}

func (i *Installer) Info(id string) (*Installation, error) {
	id, err := normalizeID(id)
	if err != nil {
		return nil, err
	}
	var cfg Installation
	data, err := os.ReadFile(filepath.Join(i.path(id), recordName))
	if err != nil {
		return nil, err
	}
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("read installation %s: %w", id, err)
	}
	if cfg.Version != 1 || cfg.ID != id || cfg.UID <= 0 || cfg.Home != i.home ||
		cfg.StateDirectory != filepath.Join(i.path(id), "state") || !markerPattern.MatchString(cfg.Ownership) {
		return nil, fmt.Errorf("invalid installation identity for %s", id)
	}
	// Records created before provider selection always came from GitHub.
	if cfg.SourceProvider == "" {
		cfg.SourceProvider = "github"
	}
	switch cfg.SourceProvider {
	case "github":
		if cfg.SourceInstanceID != "" {
			return nil, fmt.Errorf("invalid saved GitHub source for %s", id)
		}
	case "gitea":
		if cfg.SourceInstanceID == "" || !validGiteaSource(cfg.Source) || !gitObjectIDPattern.MatchString(cfg.Revision) {
			return nil, fmt.Errorf("invalid saved Managed Gitea source for %s", id)
		}
	default:
		return nil, fmt.Errorf("invalid saved source provider for %s", id)
	}
	for alias, plan := range cfg.Services {
		if !namePattern.MatchString(alias) || plan.Unit != unitName(id, alias) || validateCommand(plan.Command) != nil {
			return nil, fmt.Errorf("invalid saved service for %s", id)
		}
	}
	for alias, repo := range cfg.Repositories {
		if !namePattern.MatchString(alias) || repo.Name != namespace+"/"+id+"-"+alias || !validPath(repo.Template) ||
			repo.Provider != "gitea" || repo.InstanceID == "" || (repo.Commit != "" && !shaPattern.MatchString(repo.Commit)) {
			return nil, fmt.Errorf("invalid saved repository for %s", id)
		}
	}
	if cfg.SetupDone < 0 || cfg.SetupDone > len(cfg.Setup) {
		return nil, errors.New("invalid saved setup progress")
	}
	for _, argv := range cfg.Setup {
		if err := validateCommand(argv); err != nil {
			return nil, err
		}
	}
	return &cfg, nil
}

func (i *Installer) List() ([]*Installation, error) {
	items := []*Installation{}
	entries, err := os.ReadDir(i.root)
	if errors.Is(err, os.ErrNotExist) {
		return items, nil
	}
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if !entry.IsDir() || !idPattern.MatchString(entry.Name()) {
			continue
		}
		cfg, err := i.Info(entry.Name())
		if err != nil {
			return nil, err
		}
		items = append(items, cfg)
	}
	return items, nil
}

func requireNonRoot() error {
	if os.Geteuid() == 0 || os.Getuid() == 0 || os.Geteuid() != os.Getuid() {
		return errors.New("run workflow mutations as the non-root Lumiqot user")
	}
	return nil
}

func (i *Installer) locked(ctx context.Context, operation func() error) error {
	if err := requireNonRoot(); err != nil {
		return err
	}
	if err := os.MkdirAll(i.root, 0700); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(i.root, ".lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	for {
		err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return operation()
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func save(dir string, cfg *Installation) error {
	data, err := yaml.Marshal(cfg)
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".installation-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	if _, err := file.Write(data); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if err := os.Rename(file.Name(), filepath.Join(dir, recordName)); err != nil {
		return err
	}
	return syncDirectory(dir)
}

func syncDirectory(path string) error {
	dir, err := os.Open(path)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

func (i *Installer) Install(ctx context.Context, source, ref, id string, params map[string]string) (*Installation, error) {
	return i.InstallFrom(ctx, "github", source, ref, id, params)
}

func (i *Installer) InstallFrom(ctx context.Context, provider, source, ref, id string, params map[string]string) (*Installation, error) {
	if id != "" {
		var err error
		id, err = normalizeID(id)
		if err != nil {
			return nil, err
		}
	}
	if err := requireNonRoot(); err != nil {
		return nil, err
	}
	resolve, download := i.resolve, i.download
	var g *gitea
	var sourceInstanceID string
	switch provider {
	case "github":
	case "gitea":
		if !validGiteaSource(source) {
			return nil, errors.New("expected a Managed Gitea owner/repository")
		}
		var err error
		g, err = i.gitea(ctx)
		if err != nil {
			return nil, err
		}
		sourceInstanceID = g.InstanceID
		resolve, download = g.resolveRevision, g.downloadPackage
	default:
		return nil, errors.New("workflow provider must be github or gitea")
	}
	revision, err := resolve(ctx, source, ref)
	if err != nil {
		return nil, err
	}
	packageDir, err := os.MkdirTemp("", "lumiqot-workflow-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(packageDir)
	if err := download(ctx, source, revision, packageDir); err != nil {
		return nil, err
	}
	m, effective, err := readManifest(packageDir, params)
	if err != nil {
		return nil, err
	}
	var cfg *Installation
	err = i.locked(ctx, func() error {
		if len(m.Setup)+len(m.Services) != 0 {
			if _, err := readNATSEnvironment(i.natsEnvironment); err != nil {
				return err
			}
		}
		if len(m.Repositories) != 0 {
			if g == nil {
				g, err = i.gitea(ctx)
				if err != nil {
					return err
				}
			}
			if err := g.organization(ctx, false); err != nil {
				return err
			}
		}
		staging, err := os.MkdirTemp(i.root, ".package-*")
		if err != nil {
			return err
		}
		defer os.RemoveAll(staging)
		if err := os.CopyFS(filepath.Join(staging, "program"), os.DirFS(packageDir)); err != nil {
			return err
		}
		prefix := ""
		if id == "" {
			prefix = "w"
		}
		_, err = i.registry.RegisterTarget(id, prefix, "workflow", func(allocated string) (string, error) {
			if !idPattern.MatchString(allocated) {
				return "", errors.New("allocated workflow ID is too long")
			}
			target := i.path(allocated)
			if _, err := os.Lstat(target); err == nil {
				return "", fmt.Errorf("installation %s already exists; use install --resume %s if interrupted", allocated, allocated)
			} else if !errors.Is(err, os.ErrNotExist) {
				return "", err
			}
			record := &Installation{
				Version: 1, ID: allocated, Source: source, SourceProvider: provider, SourceInstanceID: sourceInstanceID,
				Revision: revision, Name: string(m.Name), Description: string(m.Description),
				Status: "reserved", CreatedAt: time.Now().UTC().Truncate(time.Second), Parameters: effective,
				Repositories: make(map[string]taskRepository), Services: make(map[string]servicePlan),
				Setup: m.Setup, UID: os.Getuid(), Home: i.home,
				Ownership:      fmt.Sprintf("%x", randomMarker()),
				StateDirectory: filepath.Join(target, "state"),
			}
			for _, alias := range slices.Sorted(maps.Keys(m.Repositories)) {
				name := namespace + "/" + allocated + "-" + alias
				if _, err := g.repository(ctx, name); err == nil {
					return "", fmt.Errorf("repository %s already exists", name)
				} else if !errors.Is(err, errMissing) {
					return "", err
				}
				record.Repositories[alias] = taskRepository{
					Provider: "gitea", Host: g.URL, InstanceID: g.InstanceID, Name: name, Template: string(m.Repositories[alias].Template),
				}
			}
			for _, service := range m.Services {
				name := unitName(allocated, string(service.Name))
				if err := i.units.check(ctx, name, record.marker(), false); err != nil {
					return "", err
				}
				record.Services[string(service.Name)] = servicePlan{Unit: name, Command: service.Command}
			}
			if err := os.Mkdir(filepath.Join(staging, "state"), 0700); err != nil {
				return "", err
			}
			if err := save(staging, record); err != nil {
				return "", err
			}
			if err := os.Rename(staging, target); err != nil {
				return "", err
			}
			cfg = record
			return filepath.Join(target, recordName), syncDirectory(i.root)
		})
		if err != nil {
			return err
		}
		return i.finishInstall(ctx, cfg, g)
	})
	if err != nil && cfg != nil {
		return cfg, fmt.Errorf("workflow %s: %w (resume with lumiqot workflow install --resume %s)", cfg.ID, err, cfg.ID)
	}
	return cfg, err
}

func (i *Installer) Resume(ctx context.Context, id string) (*Installation, error) {
	var cfg *Installation
	err := i.locked(ctx, func() error {
		var err error
		cfg, err = i.Info(id)
		if err != nil {
			return err
		}
		if !slices.Contains([]string{"reserved", "installing", "failed", "installed"}, cfg.Status) {
			return fmt.Errorf("workflow %s cannot resume from status %s", cfg.ID, cfg.Status)
		}
		if err := i.verifyShortcut(cfg, cfg.Status == "reserved"); err != nil {
			return err
		}
		if cfg.Status == "installed" {
			return nil
		}
		// The reserved program was extracted before saving the record. Resume
		// uses that local copy without resolving a ref or contacting its source.
		return i.finishInstall(ctx, cfg, nil)
	})
	return cfg, err
}

func (i *Installer) verifyShortcut(cfg *Installation, recoverReservation bool) error {
	if cfg.UID != os.Getuid() {
		return errors.New("installation belongs to a different Linux user")
	}
	target := filepath.Join(i.path(cfg.ID), recordName)
	record, err := i.registry.Resolve(cfg.ID)
	if errors.Is(err, shortcut.ErrUnknown) && recoverReservation {
		_, err = i.registry.Register(cfg.ID, "", "workflow", target)
		return err
	}
	if err == nil && (record.Type != "workflow" || record.Target != target) {
		return errors.New("shortcut does not point to this workflow installation")
	}
	return err
}

func (i *Installer) finishInstall(ctx context.Context, cfg *Installation, g *gitea) (err error) {
	dir := i.path(cfg.ID)
	cfg.Status = "installing"
	defer func() {
		if err != nil {
			cfg.Status = "failed"
			err = errors.Join(err, save(dir, cfg))
		}
	}()
	var natsEnv []string
	if cfg.SetupDone < len(cfg.Setup) || len(cfg.Services) != 0 {
		natsEnv, err = readNATSEnvironment(i.natsEnvironment)
		if err != nil {
			return err
		}
	}
	if err := cfg.progress(dir, "repositories"); err != nil {
		return err
	}
	if len(cfg.Repositories) != 0 {
		if g == nil {
			g, err = i.gitea(ctx)
			if err != nil {
				return err
			}
		}
		for _, repo := range cfg.Repositories {
			if repo.Host != g.URL || repo.InstanceID != g.InstanceID {
				return errors.New("Managed Gitea identity changed since installation was reserved")
			}
		}
		if err := g.organization(ctx, true); err != nil {
			return err
		}
		for _, alias := range slices.Sorted(maps.Keys(cfg.Repositories)) {
			if err := installRepository(ctx, cfg, g, dir, alias); err != nil {
				return err
			}
		}
	}
	if err := cfg.progress(dir, "setup"); err != nil {
		return err
	}
	program := filepath.Join(dir, "program")
	for cfg.SetupDone < len(cfg.Setup) {
		if err := runSetup(ctx, cfg, dir, cfg.Setup[cfg.SetupDone], natsEnv); err != nil {
			return fmt.Errorf("setup step %d: %w", cfg.SetupDone+1, err)
		}
		cfg.SetupDone++
		if err := save(dir, cfg); err != nil {
			return err
		}
	}
	if err := cfg.progress(dir, "units"); err != nil {
		return err
	}
	for _, name := range slices.Sorted(maps.Keys(cfg.Services)) {
		svc := cfg.Services[name]
		if err := i.units.check(ctx, svc.Unit, cfg.marker(), true); err != nil {
			return err
		}
		if svc.Executable == "" {
			executable, err := unitExecutable(program, string(svc.Command[0]), cfg.Home)
			if err != nil {
				return err
			}
			svc.Executable = executable
			cfg.Services[name] = svc
			if err := save(dir, cfg); err != nil {
				return err
			}
		}
		if err := i.units.register(ctx, svc.Unit, renderUnit(cfg, dir, svc.Unit, svc.Executable, svc.Command)); err != nil {
			return err
		}
	}
	if len(cfg.Services) != 0 {
		if err := i.units.reload(ctx); err != nil {
			return err
		}
	}
	cfg.Status = "installed"
	return cfg.progress(dir, "")
}

func (cfg *Installation) progress(dir, stage string) error {
	cfg.Stage = stage
	return save(dir, cfg)
}

func installRepository(ctx context.Context, cfg *Installation, g *gitea, dir, alias string) error {
	repo := cfg.Repositories[alias]
	if repo.Published {
		remote, err := g.repository(ctx, repo.Name)
		if err != nil {
			return err
		}
		if remote.ID != repo.ID || remote.Description != cfg.marker() {
			return fmt.Errorf("previously published repository %s changed identity", repo.Name)
		}
		return nil
	}
	scratch, err := os.MkdirTemp(dir, ".initial-git-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(scratch)
	commit, err := initialCommit(ctx, scratch, filepath.Join(dir, "program", repo.Template), repo.Name, cfg.CreatedAt)
	if err != nil {
		return err
	}
	if repo.Commit != "" && repo.Commit != commit {
		return fmt.Errorf("template for %s changed since creation began", repo.Name)
	}
	repo.Commit = commit
	cfg.Repositories[alias] = repo
	if err := save(dir, cfg); err != nil {
		return err
	}
	repo.ID, err = g.ensureRepository(ctx, repo, cfg.marker())
	if err != nil {
		return err
	}
	cfg.Repositories[alias] = repo
	if err := save(dir, cfg); err != nil {
		return err
	}
	if err := g.publish(ctx, repo, scratch); err != nil {
		return err
	}
	if err := g.verifyPublished(ctx, repo, cfg.marker()); err != nil {
		return err
	}
	repo.Published = true
	cfg.Repositories[alias] = repo
	return save(dir, cfg)
}

func runSetup(ctx context.Context, cfg *Installation, dir string, command []literal, natsEnv []string) error {
	args := make([]string, len(command))
	for k, arg := range command {
		args[k] = string(arg)
	}
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.Dir = filepath.Join(dir, "program")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
	cmd.Env = append(os.Environ(),
		"LUMIQOT_WORKFLOW_CONFIG="+filepath.Join(dir, recordName),
		"LUMIQOT_WORKFLOW_STATE_DIR="+cfg.StateDirectory)
	// Go exec uses the last value for duplicate keys.
	cmd.Env = append(cmd.Env, natsEnv...)
	// Reserve stdout for the CLI result.
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	return cmd.Run()
}

func (i *Installer) Uninstall(ctx context.Context, id string) error {
	return i.locked(ctx, func() error {
		cfg, err := i.Info(id)
		if err != nil {
			return err
		}
		err = i.verifyShortcut(cfg, cfg.Status == "reserved")
		if errors.Is(err, shortcut.ErrRetired) && cfg.Status == "uninstalled" {
			if cfg.Stage == "" {
				return nil
			}
			return cfg.progress(i.path(cfg.ID), "")
		}
		if err != nil {
			return err
		}
		dir := i.path(cfg.ID)
		if cfg.Status != "uninstalled" {
			cfg.Status = "uninstalling"
			if err := cfg.progress(dir, "units"); err != nil {
				return err
			}
			var registered []string
			for _, name := range slices.Sorted(maps.Keys(cfg.Services)) {
				svc := cfg.Services[name]
				if svc.Executable != "" {
					registered = append(registered, svc.Unit)
				}
			}
			if len(registered) != 0 {
				// Refresh stale FragmentPath data after an interrupted removal.
				if err := i.units.reload(ctx); err != nil {
					return err
				}
				for _, unit := range registered {
					if err := i.units.remove(ctx, unit, cfg.marker()); err != nil {
						return err
					}
				}
				if err := i.units.reload(ctx); err != nil {
					return err
				}
			}
			if err := cfg.progress(dir, "program"); err != nil {
				return err
			}
			if err := os.RemoveAll(filepath.Join(dir, "program")); err != nil {
				return err
			}
			cfg.Status = "uninstalled"
			if err := cfg.progress(dir, "retire"); err != nil {
				return err
			}
		}
		if err := i.registry.Retire(cfg.ID); err != nil {
			return err
		}
		return cfg.progress(dir, "")
	})
}

func randomMarker() [16]byte {
	var marker [16]byte
	rand.Read(marker[:])
	return marker
}
