// Package shortcut stores permanent, resource-independent shortcut IDs.
package shortcut

import (
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"unicode"
	"unicode/utf8"
)

var (
	ErrInput   = errors.New("invalid shortcut input")
	ErrUnknown = errors.New("unknown shortcut")
	ErrRetired = errors.New("retired shortcut")
	ErrExists  = errors.New("shortcut ID already registered")

	idPattern     = regexp.MustCompile(`^[a-zA-Z0-9]{2,}$`)
	prefixPattern = regexp.MustCompile(`^[a-zA-Z]+$`)
	digitsPattern = regexp.MustCompile(`^[0-9]+$`)
)

type Entry struct {
	Type    string `json:"type,omitempty" yaml:"type,omitempty"`
	Target  string `json:"target,omitempty" yaml:"target,omitempty"`
	Retired bool   `json:"retired" yaml:"retired,omitempty"`
}

type Record struct {
	ID string `json:"id"`
	Entry
}

type Registry struct {
	Path string
}

func normalizeID(id string) (string, error) {
	if !idPattern.MatchString(id) {
		return "", fmt.Errorf("%w: ID must contain at least two ASCII letters or digits", ErrInput)
	}
	return strings.ToLower(id), nil
}

func validReference(value string) bool {
	return utf8.ValidString(value) && strings.TrimSpace(value) != "" &&
		strings.IndexFunc(value, unicode.IsControl) == -1
}

func (r Registry) Register(id, prefix, resourceType, target string) (Record, error) {
	if !validReference(target) {
		return Record{}, fmt.Errorf("%w: type and target must be nonblank strings without control characters", ErrInput)
	}
	return r.RegisterTarget(id, prefix, resourceType, func(string) (string, error) { return target, nil })
}

// RegisterTarget resolves the target with the allocated ID while the registry is locked.
func (r Registry) RegisterTarget(id, prefix, resourceType string, targetFor func(string) (string, error)) (Record, error) {
	if (id == "") == (prefix == "") {
		return Record{}, fmt.Errorf("%w: provide exactly one of --id and --prefix", ErrInput)
	}
	if id != "" {
		var err error
		id, err = normalizeID(id)
		if err != nil {
			return Record{}, err
		}
	} else if !prefixPattern.MatchString(prefix) {
		return Record{}, fmt.Errorf("%w: prefix must contain only ASCII letters", ErrInput)
	}
	if !validReference(resourceType) {
		return Record{}, fmt.Errorf("%w: type and target must be nonblank strings without control characters", ErrInput)
	}

	record := Record{Entry: Entry{Type: resourceType}}
	err := r.withEntries(func(entries map[string]Entry) (bool, error) {
		if id == "" {
			id = nextID(entries, strings.ToLower(prefix))
		}
		if entry, exists := entries[id]; exists {
			if entry.Retired {
				return false, fmt.Errorf("%w: %s", ErrRetired, id)
			}
			return false, fmt.Errorf("%w: %s", ErrExists, id)
		}
		target, err := targetFor(id)
		if err != nil {
			return false, err
		}
		if !validReference(target) {
			return false, fmt.Errorf("%w: type and target must be nonblank strings without control characters", ErrInput)
		}
		record.ID, record.Target = id, target
		entries[id] = record.Entry
		return true, nil
	})
	if err != nil {
		return Record{}, err
	}
	return record, nil
}

// Start after the largest suffix ever used for this prefix, including tombstones.
func nextID(entries map[string]Entry, prefix string) string {
	maximum := "0"
	for id := range entries {
		suffix, found := strings.CutPrefix(id, prefix)
		if !found || !digitsPattern.MatchString(suffix) {
			continue
		}
		suffix = strings.TrimLeft(suffix, "0")
		if len(suffix) > len(maximum) || (len(suffix) == len(maximum) && suffix > maximum) {
			maximum = suffix
		}
	}
	number, _ := new(big.Int).SetString(maximum, 10)
	return prefix + number.Add(number, big.NewInt(1)).String()
}

func (r Registry) Resolve(id string) (Record, error) {
	id, err := normalizeID(id)
	if err != nil {
		return Record{}, err
	}
	var record Record
	err = r.withEntries(func(entries map[string]Entry) (bool, error) {
		entry, exists := entries[id]
		if !exists {
			return false, fmt.Errorf("%w: %s", ErrUnknown, id)
		}
		if entry.Retired {
			return false, fmt.Errorf("%w: %s", ErrRetired, id)
		}
		record = Record{ID: id, Entry: entry}
		return false, nil
	})
	return record, err
}

func (r Registry) List() ([]Record, error) {
	records := []Record{}
	err := r.withEntries(func(entries map[string]Entry) (bool, error) {
		for id, entry := range entries {
			records = append(records, Record{ID: id, Entry: entry})
		}
		return false, nil
	})
	slices.SortFunc(records, func(a, b Record) int { return strings.Compare(a.ID, b.ID) })
	return records, err
}

func (r Registry) Retire(id string) error {
	id, err := normalizeID(id)
	if err != nil {
		return err
	}
	return r.withEntries(func(entries map[string]Entry) (bool, error) {
		entry, exists := entries[id]
		if !exists {
			return false, fmt.Errorf("%w: %s", ErrUnknown, id)
		}
		if entry.Retired {
			return false, nil
		}
		entries[id] = Entry{Retired: true}
		return true, nil
	})
}

func (r Registry) withEntries(operation func(map[string]Entry) (bool, error)) error {
	if err := os.MkdirAll(filepath.Dir(r.Path), 0700); err != nil {
		return err
	}
	lock, err := os.OpenFile(r.Path+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	for {
		err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX)
		if !errors.Is(err, syscall.EINTR) {
			break
		}
	}
	if err != nil {
		return fmt.Errorf("lock shortcut registry: %w", err)
	}
	entries, err := readEntries(r.Path)
	if err != nil {
		return fmt.Errorf("read shortcut registry %s: %w", r.Path, err)
	}
	changed, err := operation(entries)
	if err != nil || !changed {
		return err
	}
	return writeEntries(r.Path, entries)
}
