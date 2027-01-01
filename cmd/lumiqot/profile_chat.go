package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Chats with the environment of a Worker Profile. Worker owns the Profiles; a
// chat keeps the settings it started with, so later changes do not affect it.

const chatProfileRoot = ".local/share/lumiqot/chat-profile-sessions"

// exitChatGPU tells the Host that the GPU is busy (EX_TEMPFAIL).
const exitChatGPU = 75

var chatModelID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/@+-]{0,255}$`)

type chatGPU struct {
	Ollama      string `json:"ollama"`
	Model       string `json:"model"`
	MinFreeVRAM string `json:"min_free_vram"`
}

// chatWorkerProfile is the part of a Worker Profile that applies to chats.
// Limits for Issues (timeout, concurrency, retries) do not.
type chatWorkerProfile struct {
	Harness     string `json:"harness"`
	Provider    string `json:"provider"`
	Model       string `json:"model"`
	Effort      string `json:"effort"`
	Runtime     string `json:"runtime"`
	Network     string `json:"network"`
	Image       string `json:"image"`
	ToolsImage  string `json:"tools_image"`
	Description string `json:"description"`
	Plugin      *struct {
		Image string `json:"image"`
		ID    string `json:"id"`
	} `json:"plugin"`
	GPU       *chatGPU `json:"gpu"`
	GPUAccess bool     `json:"gpu_access"`
}

// chatSettings is what a chat stores. PluginID pins the approved image.
type chatSettings struct {
	Profile    string   `json:"profile"`
	Provider   string   `json:"provider"`
	Model      string   `json:"model,omitempty"`
	Thinking   string   `json:"thinking,omitempty"`
	Network    string   `json:"network"`
	Image      string   `json:"image,omitempty"`
	ToolsImage string   `json:"toolsImage,omitempty"`
	PluginID   string   `json:"pluginId,omitempty"`
	GPU        *chatGPU `json:"gpu,omitempty"`
	GPUAccess  bool     `json:"gpuAccess,omitempty"`
}

func (s chatSettings) validate() error {
	if s.Profile == "" || !chatProviderID.MatchString(s.Provider) || s.Model != "" && !chatModelID.MatchString(s.Model) ||
		s.Network != "bridge" && s.Network != "closed" || s.PluginID != "" && !chatImageID.MatchString(s.PluginID) {
		return errors.New("invalid Chat settings")
	}
	return nil
}

// chatProfiles returns the active Profiles that add an environment to a chat: a
// Pi Profile on the host is the same as choosing its model, and chats cannot
// drive other harnesses.
func chatProfiles(ctx context.Context) (map[string]chatWorkerProfile, error) {
	var all map[string]chatWorkerProfile
	if err := workerRequest(ctx, http.MethodGet, "profiles", nil, &all); err != nil {
		return nil, fmt.Errorf("Worker Profiles are unavailable: %w", err)
	}
	var status map[string]struct {
		Active bool `json:"active"`
	}
	if err := workerRequest(ctx, http.MethodGet, "profiles/status", nil, &status); err != nil {
		return nil, fmt.Errorf("Worker Profiles are unavailable: %w", err)
	}
	for name, p := range all {
		if !status[name].Active || p.Harness != "pi" || p.Runtime != "docker" {
			delete(all, name)
		}
	}
	return all, nil
}

func (p chatWorkerProfile) settings(name string) chatSettings {
	s := chatSettings{Profile: name, Provider: p.Provider, Model: strings.TrimPrefix(p.Model, p.Provider+"/"), Thinking: p.Effort,
		Network: p.Network, Image: p.Image, ToolsImage: p.ToolsImage, GPU: p.GPU, GPUAccess: p.GPUAccess}
	if s.Thinking == "none" {
		s.Thinking = "off"
	}
	if s.Network == "" {
		s.Network = "bridge"
	}
	if p.Plugin != nil {
		s.Image, s.PluginID = "", p.Plugin.ID
		if s.ToolsImage == "" {
			s.ToolsImage = chatToolsImage
		}
	}
	return s
}

func chatProfileCommand(args []string, out io.Writer) error {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	switch {
	case len(args) == 2 && args[0] == "list" && args[1] == "--json":
		profiles, err := chatProfiles(ctx)
		if err != nil {
			return err
		}
		type listed struct {
			Name        string `json:"name"`
			Description string `json:"description,omitempty"`
			Provider    string `json:"provider"`
			Model       string `json:"model,omitempty"`
			Effort      string `json:"effort,omitempty"`
			Plugin      string `json:"plugin,omitempty"`
			GPU         bool   `json:"gpu,omitempty"`
		}
		result := []listed{}
		for name, p := range profiles {
			s := p.settings(name)
			item := listed{Name: name, Description: p.Description, Provider: s.Provider, Model: s.Model, Effort: p.Effort, GPU: p.GPUAccess}
			if p.Plugin != nil {
				item.Plugin = p.Plugin.Image
			}
			result = append(result, item)
		}
		sort.Slice(result, func(i, j int) bool { return result[i].Name < result[j].Name })
		return json.NewEncoder(out).Encode(result)
	case len(args) == 4 && args[0] == "_run" && (args[1] == "") != (args[3] == ""):
		return runChatProfile(ctx, args[1], args[2], args[3])
	}
	return errUsage
}

// runChatProfile starts a chat with the Profile name, or reopens file.
func runChatProfile(prep context.Context, name, cwd, file string) error {
	cwd, err := chatWorkspace(cwd)
	if err != nil {
		return err
	}
	var settings chatSettings
	if file == "" {
		profiles, err := chatProfiles(prep)
		if err != nil {
			return err
		}
		p, ok := profiles[name]
		if !ok {
			return fmt.Errorf("Profile %q is not available for Chat", name)
		}
		settings = p.settings(name)
		if err := settings.validate(); err != nil {
			return err
		}
	}
	session, err := openChatSession(chatProfileRoot, ".json", file)
	if err != nil {
		return err
	}
	defer session.discardUnused()
	if file == "" {
		data, err := json.Marshal(settings)
		if err != nil {
			return err
		}
		if err := os.WriteFile(session.settings, data, 0600); err != nil {
			return err
		}
	} else {
		data, err := os.ReadFile(session.settings)
		if err != nil {
			return fmt.Errorf("load the settings of the stored session: %w", err)
		}
		if err := json.Unmarshal(data, &settings); err != nil {
			return errors.New("invalid Chat settings")
		}
		if err := settings.validate(); err != nil {
			return err
		}
	}
	if settings.GPU != nil {
		if err := checkChatGPU(prep, *settings.GPU); err != nil {
			return err
		}
	}
	launch := chatLaunch{cwd: cwd, session: session, image: settings.Image, tools: settings.ToolsImage, network: settings.Network,
		provider: settings.Provider, model: settings.Model, thinking: settings.Thinking, gpu: settings.GPUAccess}
	if settings.PluginID != "" {
		// Worker pinned the image after its mounts were approved.
		p, err := inspectChatPlugin(prep, settings.PluginID)
		if err != nil {
			return err
		}
		launch.plugin = &p
	}
	return launch.run(prep)
}

// checkChatGPU applies the GPU precondition of the Profile. Worker waits for
// it; a person is told instead.
func checkChatGPU(ctx context.Context, g chatGPU) error {
	isolator, err := chatIsolator()
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, isolator, "gpu", "check", "--ollama", g.Ollama, "--model", g.Model, "--min-free-vram", g.MinFreeVRAM)
	cmd.Stderr = os.Stderr
	cmd.WaitDelay = time.Second
	err = cmd.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return &exitCodeError{Code: exitChatGPU, Message: fmt.Sprintf("not enough free GPU memory for %s (needs %s)", g.Model, g.MinFreeVRAM)}
	}
	if err != nil {
		return fmt.Errorf("GPU check: %w", err)
	}
	return nil
}
