package board

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"unicode/utf8"
)

// object is a JSON object that keeps its key order and fields this package does
// not know. People and Studio edit board.json too, so a rewrite must only
// change what was meant to change.
type object struct {
	keys   []string
	values map[string]any
}

func newObject() *object { return &object{values: map[string]any{}} }

func (o *object) get(key string) any { return o.values[key] }

func (o *object) has(key string) bool {
	_, ok := o.values[key]
	return ok
}

func (o *object) set(key string, value any) {
	if !o.has(key) {
		o.keys = append(o.keys, key)
	}
	o.values[key] = value
}

func (o *object) update(other *object) {
	for _, key := range other.keys {
		o.set(key, other.values[key])
	}
}

func (o *object) clone() *object {
	c := newObject()
	c.update(o)
	return c
}

func (o *object) text(key string) string {
	s, _ := o.values[key].(string)
	return s
}

func (o *object) flag(key string) bool {
	b, _ := o.values[key].(bool)
	return b
}

// objects returns the objects of an array field.
func (o *object) objects(key string) []*object {
	list, _ := o.values[key].([]any)
	result := make([]*object, 0, len(list))
	for _, item := range list {
		if child, ok := item.(*object); ok {
			result = append(result, child)
		}
	}
	return result
}

func (o *object) setObjects(key string, items []*object) {
	list := make([]any, len(items))
	for i, item := range items {
		list[i] = item
	}
	o.set(key, list)
}

func (o *object) MarshalJSON() ([]byte, error) {
	var out bytes.Buffer
	out.WriteByte('{')
	for i, key := range o.keys {
		if i > 0 {
			out.WriteByte(',')
		}
		if err := writeValue(&out, key); err != nil {
			return nil, err
		}
		out.WriteByte(':')
		if err := writeValue(&out, o.values[key]); err != nil {
			return nil, err
		}
	}
	out.WriteByte('}')
	return out.Bytes(), nil
}

func writeValue(out *bytes.Buffer, value any) error {
	encoder := json.NewEncoder(out)
	encoder.SetEscapeHTML(false)
	return encoder.Encode(value)
}

// encode uses the layout of the Studio editor: two spaces and a final newline.
func encode(value any) ([]byte, error) {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	err := encoder.Encode(value)
	return out.Bytes(), err
}

func decode(data []byte) (*object, error) {
	if !utf8.Valid(data) {
		return nil, errors.New("board data is not UTF-8")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	value, err := decodeValue(decoder)
	if err != nil {
		return nil, err
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("unexpected data after the board")
	}
	result, ok := value.(*object)
	if !ok {
		return nil, errors.New("board data is not an object")
	}
	return result, nil
}

func decodeValue(decoder *json.Decoder) (any, error) {
	token, err := decoder.Token()
	if err != nil {
		return nil, err
	}
	switch token {
	case json.Delim('{'):
		result := newObject()
		for decoder.More() {
			key, err := decoder.Token()
			if err != nil {
				return nil, err
			}
			value, err := decodeValue(decoder)
			if err != nil {
				return nil, err
			}
			result.set(key.(string), value)
		}
		_, err := decoder.Token()
		return result, err
	case json.Delim('['):
		result := []any{}
		for decoder.More() {
			value, err := decodeValue(decoder)
			if err != nil {
				return nil, err
			}
			result = append(result, value)
		}
		_, err := decoder.Token()
		return result, err
	}
	return token, nil
}

// equal ignores key order and the spelling of numbers.
func equal(a, b any) bool {
	switch a := a.(type) {
	case *object:
		b, ok := b.(*object)
		if !ok || len(a.keys) != len(b.keys) {
			return false
		}
		for _, key := range a.keys {
			if !b.has(key) || !equal(a.values[key], b.values[key]) {
				return false
			}
		}
		return true
	case []any:
		b, ok := b.([]any)
		return ok && slices.EqualFunc(a, b, equal)
	case json.Number:
		b, ok := b.(json.Number)
		if !ok {
			return false
		}
		if a == b {
			return true
		}
		x, errX := a.Float64()
		y, errY := b.Float64()
		return errX == nil && errY == nil && x == y
	}
	return a == b
}
