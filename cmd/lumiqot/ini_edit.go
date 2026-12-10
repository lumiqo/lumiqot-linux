package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

type iniSetting struct{ section, key, value string }

// editINI sets and removes keys in an INI document while keeping every other
// line, comment and ordering unchanged. Keys match case-insensitively. A set
// key replaces its first occurrence and drops duplicates in the same section.
// Missing keys are added at the end of their section, creating it if needed.
func editINI(document string, set, remove []iniSetting) string {
	lines := strings.Split(strings.TrimRight(document, "\n"), "\n")
	if document == "" {
		lines = nil
	}
	sectionOf := func(line string) (string, bool) {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "[") && strings.HasSuffix(t, "]") {
			return strings.TrimSpace(t[1 : len(t)-1]), true
		}
		return "", false
	}
	keyOf := func(line string) string {
		t := strings.TrimSpace(line)
		if t == "" || t[0] == ';' || t[0] == '#' {
			return ""
		}
		k, _, ok := strings.Cut(t, "=")
		if !ok {
			return ""
		}
		return strings.TrimSpace(k)
	}
	matches := func(section, key string, s iniSetting) bool {
		return strings.EqualFold(section, s.section) && strings.EqualFold(key, s.key)
	}
	done := make([]bool, len(set))
	emptied := make(map[string]bool)
	var result []string
	section := ""
	for _, line := range lines {
		if name, ok := sectionOf(line); ok {
			section = name
			result = append(result, line)
			continue
		}
		key := keyOf(line)
		keep := true
		for i, s := range set {
			if key != "" && matches(section, key, s) {
				if !done[i] {
					result = append(result, s.key+" = "+s.value)
					done[i] = true
				}
				keep = false
			}
		}
		for _, s := range remove {
			if key != "" && matches(section, key, s) {
				keep = false
				emptied[strings.ToLower(section)] = true
			}
		}
		if keep {
			result = append(result, line)
		}
	}
	result = dropEmptySections(result, emptied, sectionOf)
	for i, s := range set {
		if done[i] {
			continue
		}
		// Insert after the last non-blank line of the section's last occurrence.
		insert := -1
		current := ""
		for j, line := range result {
			if name, ok := sectionOf(line); ok {
				current = name
				if strings.EqualFold(current, s.section) {
					insert = j + 1
				}
				continue
			}
			if strings.EqualFold(current, s.section) && strings.TrimSpace(line) != "" && insert >= 0 {
				insert = j + 1
			}
		}
		entry := s.key + " = " + s.value
		if insert < 0 {
			result = append(result, "["+s.section+"]", entry)
		} else {
			result = append(result[:insert], append([]string{entry}, result[insert:]...)...)
		}
	}
	return strings.Join(result, "\n") + "\n"
}

// dropEmptySections removes the headers of sections that lost keys and now
// hold only blank lines.
func dropEmptySections(lines []string, emptied map[string]bool, sectionOf func(string) (string, bool)) []string {
	var result []string
	for i := 0; i < len(lines); i++ {
		name, ok := sectionOf(lines[i])
		if ok && emptied[strings.ToLower(name)] {
			end := i + 1
			for end < len(lines) && strings.TrimSpace(lines[end]) == "" {
				end++
			}
			if end == len(lines) {
				break
			}
			if _, next := sectionOf(lines[end]); next {
				i = end - 1
				continue
			}
		}
		result = append(result, lines[i])
	}
	return result
}

// editINIFile rewrites an owner-only INI file atomically.
func editINIFile(path string, set, remove []iniSetting) error {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return errors.New("cannot read Gitea app.ini")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	updated := editINI(string(data), set, remove)
	if updated == string(data) {
		return nil
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".app.ini-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if err := file.Chmod(info.Mode().Perm()); err != nil {
		file.Close()
		return err
	}
	if _, err := file.WriteString(updated); err != nil {
		file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}
