package protocol

import (
	"bytes"
	"encoding/json"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Object uses json.Number so large integers never lose precision silently.
type Object = map[string]any

func ParseStrictJSON(raw []byte, limit int) (Object, error) {
	if len(raw) > limit {
		return nil, ErrLimit
	}
	if !utf8.Valid(raw) {
		return nil, ErrEncoding
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	value, err := readValue(d, 0)
	if err != nil {
		return nil, err
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, ErrParse
	}
	obj, ok := value.(Object)
	if !ok {
		return nil, ErrRequest
	}
	return obj, nil
}

func ParseObject(raw []byte) (Object, error) { return ParseStrictJSON(raw, MaxControl) }

func token(d *json.Decoder) (json.Token, error) {
	t, err := d.Token()
	if err != nil {
		return nil, ErrParse
	}
	if s, ok := t.(string); ok && strings.ContainsRune(s, utf8.RuneError) {
		return nil, ErrEncoding
	}
	return t, nil
}

func readValue(d *json.Decoder, depth int) (any, error) {
	t, err := token(d)
	if err != nil {
		return nil, err
	}
	switch v := t.(type) {
	case json.Number:
		if len(v) > 1024 {
			return nil, ErrLimit
		}
		if i := strings.IndexAny(string(v), "Ee"); i >= 0 {
			exp, err := strconv.Atoi(string(v[i+1:]))
			if err != nil || exp < -1024 || exp > 1024 {
				return nil, ErrLimit
			}
		}
		if _, err := v.Float64(); err != nil {
			return nil, ErrParse
		}
	case json.Delim:
		if depth >= 32 {
			return nil, ErrLimit
		}
		switch v {
		case '{':
			obj := Object{}
			for d.More() {
				key, err := token(d)
				if err != nil {
					return nil, err
				}
				name, ok := key.(string)
				if !ok {
					return nil, ErrParse
				}
				if _, dup := obj[name]; dup {
					return nil, ErrParse
				}
				if len(obj) >= 64 {
					return nil, ErrLimit
				}
				obj[name], err = readValue(d, depth+1)
				if err != nil {
					return nil, err
				}
			}
			if end, err := token(d); err != nil || end != json.Delim('}') {
				return nil, ErrParse
			}
			return obj, nil
		case '[':
			list := []any{}
			for d.More() {
				if len(list) >= 1024 {
					return nil, ErrLimit
				}
				item, err := readValue(d, depth+1)
				if err != nil {
					return nil, err
				}
				list = append(list, item)
			}
			if end, err := token(d); err != nil || end != json.Delim(']') {
				return nil, ErrParse
			}
			return list, nil
		default:
			return nil, ErrParse
		}
	}
	return t, nil
}
