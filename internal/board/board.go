// Package board maintains ~/ui/board.json, the topic list of Lumiqot Studio:
// it links issues and commits to topics and lets an agent sort new sessions.
package board

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// recentTopics is how many editable topics a review may reorganize (see prompt.md).
const recentTopics = 10

// reference identifies an entry that must survive a review.
type reference struct{ kind, ref string }

func childKey(child *object) reference {
	if child.text("type") == "text" {
		return reference{"text", child.text("text")}
	}
	return reference{child.text("type"), child.text("ref")}
}

func editable(topic *object) bool { return !topic.flag("closed") && !topic.flag("pinned") }

// sessions returns the representative session of a topic and its child sessions.
func sessions(topic *object) []string {
	var refs []string
	if ref := topic.text("session"); ref != "" {
		refs = append(refs, ref)
	}
	for _, child := range topic.objects("children") {
		if child.text("type") == "session" {
			refs = append(refs, child.text("ref"))
		}
	}
	return refs
}

// pending returns the topics of new sessions that no review has sorted yet.
func pending(board *object) []*object {
	return slices.DeleteFunc(board.objects("topics"), func(topic *object) bool {
		return !topic.flag("auto") || !editable(topic)
	})
}

func startedAt(topic *object) float64 {
	number, _ := topic.get("started_at").(json.Number)
	seconds, _ := number.Float64()
	return seconds
}

func filled(value any) bool {
	s, ok := value.(string)
	return ok && strings.TrimSpace(s) != ""
}

func optional[T any](o *object, keys ...string) bool {
	for _, key := range keys {
		if _, ok := o.get(key).(T); o.has(key) && !ok {
			return false
		}
	}
	return true
}

func validate(board *object) error {
	topics, ok := board.get("topics").([]any)
	if !ok || !equal(board.get("version"), json.Number("1")) || !optional[string](board, "welcome_markdown") {
		return errors.New("invalid board: expected version 1 with topics")
	}
	ids := map[string]bool{}
	for i, item := range topics {
		topic, ok := item.(*object)
		if !ok || !validTopic(topic) || ids[topic.text("id")] {
			return fmt.Errorf("invalid board: topic %d", i)
		}
		ids[topic.text("id")] = true
	}
	return nil
}

func validTopic(topic *object) bool {
	if !filled(topic.get("id")) || !filled(topic.get("title")) ||
		!optional[string](topic, "description", "notice", "conclusion") ||
		!optional[bool](topic, "auto", "closed", "pinned") ||
		!optional[[]any](topic, "children", "seen") {
		return false
	}
	if (topic.has("session") || topic.flag("auto")) && !filled(topic.get("session")) {
		return false
	}
	if _, ok := topic.get("started_at").(json.Number); topic.flag("auto") && !ok {
		return false
	}
	seen, _ := topic.get("seen").([]any)
	if slices.ContainsFunc(seen, func(key any) bool { return !filled(key) }) {
		return false
	}
	children, _ := topic.get("children").([]any)
	return !slices.ContainsFunc(children, func(item any) bool {
		child, ok := item.(*object)
		return !ok || !validChild(child)
	})
}

func validChild(child *object) bool {
	if !filled(child.get("type")) || !optional[bool](child, "hidden") || !optional[string](child, "repo", "title") {
		return false
	}
	if child.text("type") == "text" {
		_, ok := child.get("text").(string)
		return ok
	}
	return filled(child.get("ref"))
}

// link adds the issues and commits of every open topic's sessions. A reference
// recorded in `seen` was shown before: if a person removed it, it stays removed.
func link(topics []*object, lookup func(ref string) ([]*object, error)) error {
	cache := map[string][]*object{}
	for _, topic := range topics {
		if topic.flag("closed") {
			continue
		}
		children := topic.objects("children")
		seen := map[string]bool{}
		for _, key := range seenKeys(topic) {
			seen[key] = true
		}
		for _, ref := range sessions(topic) {
			items, ok := cache[ref]
			if !ok {
				var err error
				if items, err = lookup(ref); err != nil {
					return err
				}
				cache[ref] = items
			}
			for _, item := range items {
				kind, identity := item.text("type"), origin(item)
				key := kind + ":" + identity
				i := slices.IndexFunc(children, func(c *object) bool {
					return c.text("type") == kind && (origin(c) == identity || c.text("ref") == item.text("ref"))
				})
				if i >= 0 {
					if kind == "commit" && children[i].text("source") == "sessiondex" {
						children[i].update(item)
					}
				} else if !seen[key] {
					child := item.clone()
					child.set("source", "sessiondex")
					children = append(children, child)
					topic.setObjects("children", children)
				}
				seen[key] = true
			}
		}
		if len(seen) > 0 {
			keys := make([]string, 0, len(seen))
			for key := range seen {
				keys = append(keys, key)
			}
			slices.Sort(keys)
			list := make([]any, len(keys))
			for i, key := range keys {
				list[i] = key
			}
			topic.set("seen", list)
		}
	}
	return nil
}

// origin is the first SHA of a rewritten commit, or the reference itself.
func origin(child *object) string {
	if child.has("origin") {
		return child.text("origin")
	}
	return child.text("ref")
}

func seenKeys(topic *object) []string {
	list, _ := topic.get("seen").([]any)
	keys := make([]string, 0, len(list))
	for _, item := range list {
		if key, ok := item.(string); ok {
			keys = append(keys, key)
		}
	}
	return keys
}

// preserveVisibility restores `hidden` on references that a review moved. A
// representative can move between session and children, and its explicit
// metadata is recovered even when the reviewer removed it as a duplicate.
func preserveVisibility(before, after *object) {
	type source struct {
		topic string
		child *object
	}
	previous := map[string]map[reference]bool{}
	hidden := map[reference][]source{}
	for _, topic := range before.objects("topics") {
		if !editable(topic) {
			continue
		}
		id, keys := topic.text("id"), map[reference]bool{}
		for _, ref := range sessions(topic) {
			keys[reference{"session", ref}] = true
		}
		for _, child := range topic.objects("children") {
			key := childKey(child)
			keys[key] = true
			if !child.flag("hidden") {
				continue
			}
			i := slices.IndexFunc(hidden[key], func(s source) bool { return s.topic == id })
			if i >= 0 {
				hidden[key][i].child = child
			} else {
				hidden[key] = append(hidden[key], source{id, child})
			}
		}
		previous[id] = keys
	}
	remaining := map[string]bool{}
	for _, topic := range after.objects("topics") {
		if editable(topic) {
			remaining[topic.text("id")] = true
		}
	}

	for _, topic := range after.objects("topics") {
		if !editable(topic) {
			continue
		}
		id := topic.text("id")
		originalHidden := func(key reference) *object {
			sources := hidden[key]
			for _, s := range sources {
				if s.topic == id {
					return s.child
				}
			}
			// A visible copy on an unrelated card stays visible.
			if len(sources) == 0 || previous[id][key] &&
				slices.ContainsFunc(sources, func(s source) bool { return remaining[s.topic] }) {
				return nil
			}
			return sources[0].child
		}

		var children []*object
		bySession := map[reference]*object{}
		for _, child := range topic.objects("children") {
			key := childKey(child)
			if original := originalHidden(key); original != nil {
				merged := original.clone()
				merged.update(child)
				merged.set("hidden", true)
				child = merged
			}
			if key.kind == "session" {
				if existing := bySession[key]; existing != nil {
					for _, name := range child.keys {
						if !existing.has(name) {
							existing.set(name, child.get(name))
						}
					}
					if child.flag("hidden") {
						existing.set("hidden", true)
					}
					continue
				}
				bySession[key] = child
			}
			children = append(children, child)
		}
		representative := reference{"session", topic.text("session")}
		if original := originalHidden(representative); original != nil && bySession[representative] == nil {
			children = append(children, original.clone())
		}
		if len(children) > 0 {
			topic.setObjects("children", children)
		}
	}
}

// checkResult rejects a review that lost references or changed protected
// topics, and restores visibility in after.
func checkResult(before, after *object, manual bool) error {
	if err := validate(after); err != nil {
		return err
	}
	preserveVisibility(before, after)
	if len(pending(after)) > 0 || !filled(after.get("welcome_markdown")) {
		return errors.New("unfinished board review")
	}
	topics := after.objects("topics")
	for _, job := range pending(before) {
		if !slices.ContainsFunc(topics, func(topic *object) bool {
			return !topic.flag("closed") && topic.text("title") != "New Session" &&
				slices.Contains(sessions(topic), job.text("session"))
		}) {
			return errors.New("missing title for a reviewed session")
		}
	}
	if !sameKeys(inventory(before), inventory(after)) {
		return errors.New("board references changed")
	}
	for _, topic := range before.objects("topics") {
		if !editable(topic) && !slices.ContainsFunc(topics, func(t *object) bool { return equal(topic, t) }) {
			return errors.New("protected topic changed")
		}
	}
	if manual {
		return checkManualEdits(before, after)
	}
	return nil
}

func inventory(board *object) map[reference]bool {
	items := map[reference]bool{}
	for _, topic := range board.objects("topics") {
		if topic.flag("closed") {
			continue
		}
		for _, ref := range sessions(topic) {
			items[reference{"session", ref}] = true
		}
		for _, child := range topic.objects("children") {
			items[childKey(child)] = true
		}
		for _, key := range seenKeys(topic) {
			items[reference{"seen", key}] = true
		}
	}
	return items
}

func sameKeys(a, b map[reference]bool) bool {
	for key := range a {
		if !b[key] {
			return false
		}
	}
	return len(a) == len(b)
}

// checkManualEdits covers a review of already sorted topics. A reference alone
// cannot reveal a lost custom label or a changed commit repository.
func checkManualEdits(before, after *object) error {
	for _, key := range before.keys {
		if key != "topics" && key != "welcome_markdown" && !equal(before.get(key), after.get(key)) {
			return errors.New("board metadata changed")
		}
	}
	children, byID := map[reference][]*object{}, map[string]*object{}
	for _, topic := range after.objects("topics") {
		byID[topic.text("id")] = topic
		for _, child := range topic.objects("children") {
			children[childKey(child)] = append(children[childKey(child)], child)
		}
	}
	for _, topic := range before.objects("topics") {
		for _, child := range topic.objects("children") {
			if child.text("title") == "" && child.text("repo") == "" {
				continue
			}
			if !slices.ContainsFunc(children[childKey(child)], func(candidate *object) bool {
				return keepsFields(child, candidate, "hidden")
			}) {
				return errors.New("board reference metadata changed")
			}
		}
	}

	index := -1
	for _, topic := range before.objects("topics") {
		if !editable(topic) {
			continue
		}
		index++
		if topic.flag("auto") {
			continue
		}
		kept := byID[topic.text("id")]
		if index >= recentTopics && (kept == nil || !equal(topic, kept)) {
			return errors.New("older topic changed")
		}
		if kept == nil {
			if topic.text("session") == "" && len(topic.objects("children")) == 0 {
				return errors.New("standalone topic removed")
			}
			continue
		}
		if !keepsFields(topic, kept, "session", "children", "seen") {
			return errors.New("existing topic metadata changed")
		}
	}
	return nil
}

func keepsFields(before, after *object, except ...string) bool {
	return !slices.ContainsFunc(before.keys, func(key string) bool {
		return !slices.Contains(except, key) && !equal(before.get(key), after.get(key))
	})
}
