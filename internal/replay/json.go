// Package replay compares recorded JSON fixtures against two OpenAPI contracts.
package replay

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	MaxInputBytes   = 1 << 20
	maxJSONDepth    = 48
	maxJSONNodes    = 30000
	maxKeyLength    = 256
	maxStringLength = 65536
)

type object = map[string]any

// decodeJSON rejects ambiguous duplicate keys, unbounded numbers, deep trees
// and trailing content. Decoder.UseNumber preserves the exact decimal value.
func decodeJSON(data []byte) (any, error) {
	if len(data) > MaxInputBytes {
		return nil, errors.New("input exceeds 1 MiB")
	}
	if !utf8.Valid(data) {
		return nil, errors.New("input must be UTF-8")
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	left := maxJSONNodes
	value, err := parseValue(d, 0, &left)
	if err != nil {
		return nil, err
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, errors.New("expected exactly one JSON value")
	}
	return value, nil
}

func parseValue(d *json.Decoder, depth int, left *int) (any, error) {
	*left--
	if *left < 0 || depth > maxJSONDepth {
		return nil, errors.New("JSON structure exceeds complexity limit")
	}
	token, err := d.Token()
	if err != nil {
		return nil, fmt.Errorf("invalid JSON: %w", err)
	}
	switch v := token.(type) {
	case json.Delim:
		switch v {
		case '{':
			out := make(object)
			for d.More() {
				keyToken, err := d.Token()
				if err != nil {
					return nil, err
				}
				key, ok := keyToken.(string)
				if !ok || len(key) > maxKeyLength {
					return nil, errors.New("invalid or oversized object key")
				}
				if _, exists := out[key]; exists {
					return nil, fmt.Errorf("duplicate JSON object key %q", key)
				}
				value, err := parseValue(d, depth+1, left)
				if err != nil {
					return nil, err
				}
				out[key] = value
			}
			if closer, err := d.Token(); err != nil || closer != json.Delim('}') {
				return nil, errors.New("invalid object")
			}
			return out, nil
		case '[':
			out := make([]any, 0)
			for d.More() {
				value, err := parseValue(d, depth+1, left)
				if err != nil {
					return nil, err
				}
				out = append(out, value)
			}
			if closer, err := d.Token(); err != nil || closer != json.Delim(']') {
				return nil, errors.New("invalid array")
			}
			return out, nil
		default:
			return nil, errors.New("unexpected JSON delimiter")
		}
	case json.Number:
		if _, ok := exactNumber(v); !ok {
			return nil, errors.New("JSON number exceeds precision or exponent limit")
		}
		return v, nil
	case string:
		if len(v) > maxStringLength {
			return nil, errors.New("oversized JSON string")
		}
		return v, nil
	case bool, nil:
		return v, nil
	default:
		return nil, errors.New("invalid JSON value")
	}
}

func exactNumber(v any) (*big.Rat, bool) {
	n, ok := v.(json.Number)
	if !ok || len(n.String()) > 128 {
		return nil, false
	}
	if e := strings.IndexAny(n.String(), "eE"); e >= 0 {
		exp, err := strconv.Atoi(n.String()[e+1:])
		if err != nil || exp < -256 || exp > 256 {
			return nil, false
		}
	}
	r, ok := new(big.Rat).SetString(n.String())
	return r, ok
}

func jsonPointer(parent, key string) string {
	return parent + "/" + strings.ReplaceAll(strings.ReplaceAll(key, "~", "~0"), "/", "~1")
}

func sortedKeys(o object) []string {
	keys := make([]string, 0, len(o))
	for k := range o {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
