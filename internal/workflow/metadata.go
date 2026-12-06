package workflow

import (
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/pelletier/go-toml/v2"
	"gopkg.in/yaml.v3"
)

const MaxSourceSize = 1 << 20

var (
	namePattern     = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,62}$`)
	artifactPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)
	shaPattern      = regexp.MustCompile(`^[0-9a-f]{40}$`)
	instancePattern = regexp.MustCompile(`^[0-9a-f]{32}$`)
	identityPattern = regexp.MustCompile(`^[a-zA-Z0-9_.-]+/[a-zA-Z0-9_.-]+$`)
)

type Metadata struct {
	Name         string              `toml:"name" json:"name"`
	Description  string              `toml:"description" json:"description"`
	Repositories []string            `toml:"repositories" json:"repositories,omitempty"`
	RootTypes    []string            `toml:"root_types" json:"root_types"`
	RootAuthors  []int64             `toml:"root_authors" json:"root_authors"`
	Artifacts    map[string][]string `toml:"artifacts" json:"artifacts"`
}

// inlineBlocks extracts PEP 723 comment blocks as data. The UV resolver
// validates Python version specifiers, dependency syntax and tool.uv settings.
func inlineBlocks(source string) (map[string]string, error) {
	blocks := make(map[string]string)
	var kind string
	var body strings.Builder
	for line := range strings.SplitSeq(source, "\n") {
		line = strings.TrimSuffix(line, "\r")
		if kind == "" {
			if name, ok := strings.CutPrefix(line, "# /// "); ok && (name == "script" || name == "lumiqot") {
				if _, exists := blocks[name]; exists {
					return nil, fmt.Errorf("duplicate %s metadata block", name)
				}
				kind = name
			}
			continue
		}
		switch {
		case line == "# ///":
			blocks[kind] = body.String()
			body.Reset()
			kind = ""
		case line == "#":
			body.WriteByte('\n')
		case strings.HasPrefix(line, "# ") && !strings.HasPrefix(line, "# /// "):
			body.WriteString(line[2:])
			body.WriteByte('\n')
		default:
			return nil, fmt.Errorf("invalid %s comment block", kind)
		}
	}
	if kind != "" {
		return nil, fmt.Errorf("unterminated %s comment block", kind)
	}
	if _, ok := blocks["script"]; !ok {
		return nil, errors.New("missing PEP 723 script block")
	}
	if _, ok := blocks["lumiqot"]; !ok {
		return nil, errors.New("missing lumiqot block")
	}
	return blocks, nil
}

// uv follows the PEP 723 reference parser, which takes the last closing
// marker in a contiguous run of comment lines. Isolate the script block
// when a lumiqot block or another comment follows it without a blank line.
func runtimeSource(source []byte) []byte {
	lines := strings.Split(string(source), "\n")
	inScript := false
	for index, line := range lines {
		switch strings.TrimSuffix(line, "\r") {
		case "# /// script":
			inScript = true
		case "# ///":
			if inScript && index+1 < len(lines) && strings.HasPrefix(lines[index+1], "#") {
				return []byte(strings.Join(lines[:index+1], "\n") + "\n\n" + strings.Join(lines[index+1:], "\n"))
			}
		}
	}
	return source
}

func Parse(source []byte) (Metadata, error) {
	var meta Metadata
	if len(source) > MaxSourceSize || !utf8.Valid(source) || strings.ContainsRune(string(source), 0) {
		return meta, errors.New("expected a UTF-8 Python script up to 1 MiB")
	}
	blocks, err := inlineBlocks(string(source))
	if err != nil {
		return meta, err
	}
	var script map[string]any
	if err := toml.Unmarshal([]byte(blocks["script"]), &script); err != nil {
		return meta, errors.New("invalid TOML in script metadata")
	}
	requires, ok := script["requires-python"].(string)
	if !ok || strings.TrimSpace(requires) == "" {
		return meta, errors.New("script.requires-python must be a nonempty string")
	}
	deps, ok := script["dependencies"].([]any)
	if !ok {
		return meta, errors.New("script.dependencies must be a list of dependency strings")
	}
	for _, dep := range deps {
		if value, ok := dep.(string); !ok || strings.TrimSpace(value) == "" {
			return meta, errors.New("script.dependencies must contain nonempty strings")
		}
	}
	if err := toml.NewDecoder(strings.NewReader(blocks["lumiqot"])).DisallowUnknownFields().Decode(&meta); err != nil {
		return meta, errors.New("invalid TOML, field or value in lumiqot metadata")
	}
	return meta, meta.validate()
}

func (m Metadata) validate() error {
	if !namePattern.MatchString(m.Name) || strings.TrimSpace(m.Description) == "" ||
		len(m.Description) > 1024 || strings.ContainsFunc(m.Description, unicode.IsControl) {
		return errors.New("lumiqot requires a 2–63 character lowercase name and a nonempty, single-line description")
	}
	if len(m.RootTypes) == 0 || len(m.RootAuthors) == 0 || len(m.Artifacts) > 32 {
		return errors.New("lumiqot requires root_types, root_authors and at most 32 artifact types")
	}
	authors := make(map[int64]bool)
	for _, author := range m.RootAuthors {
		if author <= 0 || authors[author] {
			return errors.New("root_authors must contain distinct positive Gitea user IDs")
		}
		authors[author] = true
	}
	roots := make(map[string]bool)
	for _, kind := range m.RootTypes {
		if len(m.Artifacts[kind]) == 0 || roots[kind] {
			return errors.New("root_types must be distinct and included in artifacts")
		}
		roots[kind] = true
	}
	for kind, paths := range m.Artifacts {
		if !artifactPattern.MatchString(kind) || len(paths) == 0 || len(paths) > 32 {
			return errors.New("artifact types require a lowercase name and 1–32 file paths")
		}
		seen := make(map[string]bool)
		for _, file := range paths {
			if !validPath(file) || len(file) > 255 || strings.TrimSpace(path.Base(file)) == "" || seen[file] {
				return errors.New("artifact paths must be distinct, safe relative file paths")
			}
			seen[file] = true
		}
		for file := range seen {
			for parent := path.Dir(file); parent != "."; parent = path.Dir(parent) {
				if seen[parent] {
					return errors.New("an artifact file cannot also be an artifact directory")
				}
			}
		}
	}
	if len(m.Repositories) > 16 {
		return errors.New("at most 16 related repositories are supported")
	}
	seen := map[string]bool{namespace + ".gitea/" + m.Name: true}
	for _, repo := range m.Repositories {
		identity := strings.ToLower(repo)
		owner, name, _ := strings.Cut(identity, "/")
		baseOwner := strings.TrimSuffix(owner, ".gitea")
		if len(repo) > 255 || !identityPattern.MatchString(repo) || strings.HasSuffix(owner, ".local.gitea") ||
			baseOwner == "" || baseOwner == "." || baseOwner == ".." ||
			name == "." || name == ".." || seen[identity] {
			return errors.New("repositories must contain distinct owner/repo or owner.gitea/repo identities")
		}
		seen[identity] = true
	}
	return nil
}

func validPath(value string) bool {
	if !filepath.IsLocal(value) || path.Clean(value) != value || value == "." ||
		strings.Contains(value, "\\") || strings.ContainsFunc(value, unicode.IsControl) {
		return false
	}
	for component := range strings.SplitSeq(value, "/") {
		if strings.EqualFold(component, ".git") {
			return false
		}
	}
	return true
}

func (m Metadata) workspace() ([]byte, error) {
	repos := make(map[string]map[string]string, len(m.Repositories))
	for index, identity := range m.Repositories {
		owner, repo, _ := strings.Cut(identity, "/")
		provider := "github"
		if strings.HasSuffix(strings.ToLower(owner), ".gitea") {
			provider, owner = "gitea", owner[:len(owner)-len(".gitea")]
		}
		alias := fmt.Sprintf("related-%d", index+1)
		if alias == m.Name {
			alias += "-repo"
		}
		repos[alias] = map[string]string{
			"provider": provider, "user": owner, "repository": repo, "access": "read", "ref": "main",
		}
	}
	return yaml.Marshal(map[string]any{"version": 2, "repositories": repos})
}

func artifactDefinition(kind string, paths []string) ([]byte, error) {
	suffixes := make([]string, len(paths))
	for index, file := range paths {
		suffixes[index] = path.Base(file)
	}
	slices.Sort(suffixes)
	suffixes = slices.Compact(suffixes)
	return yaml.Marshal(map[string]any{
		"version": 1, "name": kind,
		"artifacts": map[string]any{kind: map[string]any{
			"suffixes": suffixes, "min_count": len(paths), "max_count": len(paths),
		}},
	})
}
