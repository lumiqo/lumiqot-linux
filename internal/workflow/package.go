package workflow

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"gopkg.in/yaml.v3"
)

var (
	sourcePattern      = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9-]*/[a-zA-Z0-9_.-]+$`)
	shaPattern         = regexp.MustCompile(`^[0-9a-f]{40}$`)
	gitObjectIDPattern = regexp.MustCompile(`^(?:[0-9a-f]{40}|[0-9a-f]{64})$`)
	markerPattern      = regexp.MustCompile(`^[0-9a-f]{32}$`)
	idPattern          = regexp.MustCompile(`^[a-z0-9]{2,32}$`)
	requestedIDPattern = regexp.MustCompile(`^[a-zA-Z0-9]{2,32}$`)
	namePattern        = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)
)

type literal string

func (s *literal) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind != yaml.ScalarNode || node.ShortTag() != "!!str" {
		return errors.New("expected a YAML string")
	}
	*s = literal(node.Value)
	return nil
}

type manifest struct {
	Version     int     `yaml:"version"`
	Name        literal `yaml:"name"`
	Description literal `yaml:"description"`
	Parameters  map[string]struct {
		Required bool     `yaml:"required"`
		Default  *literal `yaml:"default"`
	} `yaml:"parameters"`
	Repositories map[string]struct {
		Template literal `yaml:"template"`
	} `yaml:"repositories"`
	Setup    [][]literal `yaml:"setup"`
	Services []struct {
		Name    literal   `yaml:"name"`
		Command []literal `yaml:"command"`
	} `yaml:"services"`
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

func validateNode(node *yaml.Node) error {
	switch node.Kind {
	case yaml.AliasNode:
		return errors.New("YAML aliases are unsupported")
	case yaml.MappingNode:
		keys := make(map[string]bool)
		for i := 0; i < len(node.Content); i += 2 {
			key := node.Content[i]
			if key.Kind != yaml.ScalarNode || key.ShortTag() != "!!str" || keys[key.Value] {
				return fmt.Errorf("invalid or duplicate YAML key on line %d", key.Line)
			}
			keys[key.Value] = true
			if err := validateNode(node.Content[i+1]); err != nil {
				return err
			}
		}
		return nil
	case yaml.ScalarNode:
		if !slices.Contains([]string{"!!str", "!!int", "!!bool"}, node.ShortTag()) {
			return fmt.Errorf("unsupported YAML value on line %d", node.Line)
		}
	}
	for _, child := range node.Content {
		if err := validateNode(child); err != nil {
			return err
		}
	}
	return nil
}

func validateManifestTypes(root *yaml.Node) error {
	if root.Kind != yaml.MappingNode {
		return errors.New("workflow manifest must be a YAML mapping")
	}
	for i := 0; i < len(root.Content); i += 2 {
		key, value := root.Content[i].Value, root.Content[i+1]
		switch key {
		case "version":
			if value.ShortTag() != "!!int" {
				return errors.New("workflow version must be an integer")
			}
		case "parameters":
			if value.Kind != yaml.MappingNode {
				return errors.New("parameters must be a mapping")
			}
			for j := 1; j < len(value.Content); j += 2 {
				fields := value.Content[j]
				if fields.Kind != yaml.MappingNode {
					return errors.New("parameter declaration must be a mapping")
				}
				for k := 0; k < len(fields.Content); k += 2 {
					if fields.Content[k].Value == "required" && fields.Content[k+1].ShortTag() != "!!bool" {
						return errors.New("parameter required must be a boolean")
					}
				}
			}
		}
	}
	return nil
}

func readManifest(program string, supplied map[string]string) (manifest, map[string]string, error) {
	var m manifest
	file, err := os.Open(filepath.Join(program, ".lumiqo/workflow.yaml"))
	if err != nil {
		return m, nil, err
	}
	defer file.Close()
	const maxManifest = 256 << 10
	data, err := io.ReadAll(io.LimitReader(file, maxManifest+1))
	if err != nil {
		return m, nil, err
	}
	if len(data) > maxManifest {
		return m, nil, errors.New("workflow manifest exceeds 256 KiB")
	}
	decoder := yaml.NewDecoder(strings.NewReader(string(data)))
	var node, extra yaml.Node
	if err := decoder.Decode(&node); err != nil {
		return m, nil, err
	}
	if err := decoder.Decode(&extra); err != io.EOF {
		return m, nil, errors.New("expected one workflow manifest document")
	}
	if err := validateNode(&node); err != nil {
		return m, nil, err
	}
	if err := validateManifestTypes(node.Content[0]); err != nil {
		return m, nil, err
	}
	decoder = yaml.NewDecoder(strings.NewReader(string(data)))
	decoder.KnownFields(true)
	if err := decoder.Decode(&m); err != nil {
		return m, nil, err
	}
	if m.Version != 1 || strings.TrimSpace(string(m.Name)) == "" {
		return m, nil, errors.New("workflow manifest requires version 1 and a nonblank name")
	}
	params := make(map[string]string, len(m.Parameters))
	for key, spec := range m.Parameters {
		if strings.TrimSpace(key) == "" || strings.Contains(key, "=") || strings.ContainsFunc(key, unicode.IsControl) {
			return m, nil, fmt.Errorf("invalid parameter name %q", key)
		}
		value, exists := supplied[key]
		if !exists && spec.Default != nil {
			value, exists = string(*spec.Default), true
		}
		if spec.Required && (!exists || value == "") {
			return m, nil, fmt.Errorf("required parameter %q is missing", key)
		}
		if exists {
			if strings.ContainsRune(value, 0) {
				return m, nil, fmt.Errorf("parameter %q contains NUL", key)
			}
			params[key] = value
		}
	}
	for key := range supplied {
		if _, exists := m.Parameters[key]; !exists {
			return m, nil, fmt.Errorf("unknown parameter %q", key)
		}
	}
	for name, repo := range m.Repositories {
		repo.Template = literal(strings.TrimPrefix(string(repo.Template), "./"))
		m.Repositories[name] = repo
		if !namePattern.MatchString(name) || !validPath(string(repo.Template)) {
			return m, nil, fmt.Errorf("invalid repository name or template for %q", name)
		}
		info, err := os.Stat(filepath.Join(program, string(repo.Template)))
		if err != nil || !info.IsDir() {
			return m, nil, fmt.Errorf("template for %q must be a directory inside the package", name)
		}
	}
	services := make(map[literal]bool)
	for _, svc := range m.Services {
		if !namePattern.MatchString(string(svc.Name)) || services[svc.Name] {
			return m, nil, fmt.Errorf("invalid or duplicate service name %q", svc.Name)
		}
		services[svc.Name] = true
		if err := validateCommand(svc.Command); err != nil {
			return m, nil, fmt.Errorf("service %s: %w", svc.Name, err)
		}
	}
	for _, argv := range m.Setup {
		if err := validateCommand(argv); err != nil {
			return m, nil, fmt.Errorf("setup: %w", err)
		}
	}
	return m, params, nil
}

func validateCommand(argv []literal) error {
	if len(argv) == 0 || argv[0] == "" || strings.ContainsFunc(string(argv[0]), unicode.IsControl) {
		return errors.New("expected an argv array with a nonempty executable")
	}
	if strings.Contains(string(argv[0]), "/") && !filepath.IsAbs(string(argv[0])) {
		if !validPath(strings.TrimPrefix(string(argv[0]), "./")) {
			return errors.New("relative executable must be inside the package")
		}
	}
	for _, arg := range argv {
		if strings.ContainsRune(string(arg), 0) {
			return errors.New("argv contains NUL")
		}
	}
	return nil
}

func resolveRevision(ctx context.Context, source, ref string) (string, error) {
	if !sourcePattern.MatchString(source) || strings.HasSuffix(source, "/.") || strings.HasSuffix(source, "/..") {
		return "", errors.New("expected a GitHub owner/repository")
	}
	if ref == "" {
		ref = "HEAD"
	} else if strings.TrimSpace(ref) == "" || strings.ContainsFunc(ref, unicode.IsControl) || ref == "." || ref == ".." {
		return "", errors.New("invalid GitHub revision")
	}
	endpoint := "repos/" + source + "/commits/" + url.PathEscape(ref)
	out, err := exec.CommandContext(ctx, "gh", "api", "--hostname", "github.com", endpoint).Output()
	var commit struct {
		SHA string `json:"sha"`
	}
	if err != nil || json.Unmarshal(out, &commit) != nil || !shaPattern.MatchString(commit.SHA) {
		return "", fmt.Errorf("could not resolve GitHub revision for %s", source)
	}
	return commit.SHA, nil
}

func downloadPackage(ctx context.Context, source, revision, destination string) error {
	cmd := exec.CommandContext(ctx, "gh", "api", "--hostname", "github.com", "repos/"+source+"/tarball/"+revision)
	output, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	extractErr := extractPackage(output, destination)
	if extractErr != nil {
		_ = cmd.Process.Kill()
	}
	waitErr := cmd.Wait()
	if extractErr != nil {
		return fmt.Errorf("GitHub archive: %w", extractErr)
	}
	if waitErr != nil {
		return fmt.Errorf("GitHub archive download failed: %w", waitErr)
	}
	return nil
}

func extractPackage(input io.Reader, destination string) error {
	gzipReader, err := gzip.NewReader(input)
	if err != nil {
		return err
	}
	defer gzipReader.Close()
	reader := tar.NewReader(gzipReader)
	var root string
	var sawGitHeader bool
	seen := make(map[string]bool)
	for {
		header, err := reader.Next()
		if err == io.EOF {
			// Consume the trailer to verify the gzip checksum and drain stdout.
			_, err = io.Copy(io.Discard, gzipReader)
			return err
		}
		if err != nil {
			return err
		}
		// git archive includes the commit ID in a leading global PAX header.
		// Accept only that metadata, without allowing global path overrides.
		if header.Typeflag == tar.TypeXGlobalHeader {
			if root != "" || sawGitHeader || header.Name != "pax_global_header" ||
				len(header.PAXRecords) != 1 || !gitObjectIDPattern.MatchString(header.PAXRecords["comment"]) {
				return errors.New("invalid global archive metadata")
			}
			sawGitHeader = true
			continue
		}
		name := strings.TrimSuffix(header.Name, "/")
		if !validPath(name) || seen[name] {
			return fmt.Errorf("invalid or repeated archive entry %q", name)
		}
		seen[name] = true
		top, relative, nested := strings.Cut(name, "/")
		if root == "" {
			root = top
		}
		if top != root {
			return errors.New("archive must have one root directory")
		}
		if !nested {
			if header.Typeflag != tar.TypeDir {
				return errors.New("archive root must be a directory")
			}
			continue
		}
		target := filepath.Join(destination, relative)
		switch header.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
				return err
			}
			mode := os.FileMode(0644) | os.FileMode(header.Mode&0111)
			file, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
			if err != nil {
				return err
			}
			_, err = io.Copy(file, reader)
			if err := errors.Join(err, file.Close()); err != nil {
				return err
			}
		default:
			return fmt.Errorf("unsupported archive entry type for %q", name)
		}
	}
}
