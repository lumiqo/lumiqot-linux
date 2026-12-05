package shortcut

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

const schemaVersion = 1

type registryFile struct {
	Version   int              `yaml:"version"`
	Shortcuts map[string]Entry `yaml:"shortcuts"`
}

func readEntries(path string) (map[string]Entry, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]Entry{}, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("registry must be a regular file")
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	decoder := yaml.NewDecoder(file)
	var doc yaml.Node
	if err := decoder.Decode(&doc); err != nil {
		return nil, fmt.Errorf("invalid YAML document: %w", err)
	}
	var extra yaml.Node
	if err := decoder.Decode(&extra); err != io.EOF {
		return nil, errors.New("registry must contain exactly one YAML document")
	}
	if len(doc.Content) != 1 {
		return nil, errors.New("missing registry document")
	}
	root, err := mapping(doc.Content[0])
	if err != nil {
		return nil, err
	}
	if len(root) != 2 || root["version"] == nil || root["shortcuts"] == nil {
		return nil, errors.New("registry requires version and shortcuts")
	}
	var version int
	if !scalar(root["version"], "!!int") || root["version"].Decode(&version) != nil || version != schemaVersion {
		return nil, errors.New("unsupported shortcut registry version")
	}

	contents, err := mapping(root["shortcuts"])
	if err != nil {
		return nil, fmt.Errorf("shortcuts: %w", err)
	}
	entries := make(map[string]Entry, len(contents))
	for key, value := range contents {
		id, err := normalizeID(key)
		if err != nil {
			return nil, fmt.Errorf("invalid stored shortcut ID %q", key)
		}
		if _, exists := entries[id]; exists {
			return nil, fmt.Errorf("duplicate normalized shortcut ID %q", id)
		}
		entry, err := readEntry(value)
		if err != nil {
			return nil, fmt.Errorf("shortcut %s: %w", id, err)
		}
		entries[id] = entry
	}
	return entries, nil
}

func scalar(node *yaml.Node, tag string) bool {
	return node != nil && node.Kind == yaml.ScalarNode && node.ShortTag() == tag
}

func mapping(node *yaml.Node) (map[string]*yaml.Node, error) {
	if node.Kind != yaml.MappingNode || node.ShortTag() != "!!map" {
		return nil, errors.New("expected a YAML mapping")
	}
	out := make(map[string]*yaml.Node, len(node.Content)/2)
	for i := 0; i < len(node.Content); i += 2 {
		key := node.Content[i]
		if !scalar(key, "!!str") {
			return nil, errors.New("expected a string key")
		}
		if _, exists := out[key.Value]; exists {
			return nil, fmt.Errorf("duplicate key %q", key.Value)
		}
		out[key.Value] = node.Content[i+1]
	}
	return out, nil
}

func readEntry(node *yaml.Node) (Entry, error) {
	fields, err := mapping(node)
	if err != nil {
		return Entry{}, err
	}
	retired := fields["retired"]
	if len(fields) == 1 && scalar(retired, "!!bool") {
		var value bool
		if retired.Decode(&value) == nil && value {
			return Entry{Retired: true}, nil
		}
	}
	resourceType, target := fields["type"], fields["target"]
	if len(fields) == 2 && scalar(resourceType, "!!str") && scalar(target, "!!str") &&
		validReference(resourceType.Value) && validReference(target.Value) {
		return Entry{Type: resourceType.Value, Target: target.Value}, nil
	}
	return Entry{}, errors.New("expected type and target strings or retired: true")
}

func writeEntries(path string, entries map[string]Entry) error {
	data, err := yaml.Marshal(registryFile{Version: schemaVersion, Shortcuts: entries})
	if err != nil {
		return err
	}
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer dir.Close()
	file, err := os.CreateTemp(dir.Name(), ".shortcuts-*")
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
	if err := os.Rename(file.Name(), path); err != nil {
		return err
	}
	if err := dir.Sync(); err != nil {
		return fmt.Errorf("shortcut registry replaced, but directory sync failed: %w", err)
	}
	return nil
}
