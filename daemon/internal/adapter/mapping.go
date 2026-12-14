package adapter

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"
)

// Substitute whole values only. User text never changes the JSON structure,
// field names, URL or executable arguments.
func render(v any, input, id string) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, elem := range x {
			out[k] = render(elem, input, id)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, elem := range x {
			out[i] = render(elem, input, id)
		}
		return out
	case string:
		switch x {
		case "$input":
			return input
		case "$task_id":
			return id
		}
	}
	return v
}
func extract(body []byte, path string) (string, error) {
	var v any
	if err := json.Unmarshal(body, &v); err != nil {
		return "", err
	}
	for _, key := range strings.Split(path, ".") {
		switch x := v.(type) {
		case map[string]any:
			v = x[key]
		case []any:
			idx, err := strconv.Atoi(key)
			if err != nil || idx < 0 || idx >= len(x) {
				return "", errors.New("invalid response index")
			}
			v = x[idx]
		default:
			return "", errors.New("missing result_path")
		}
	}
	text, ok := v.(string)
	if !ok || len(text) > 65536 {
		return "", errors.New("result_path must select a string up to 64 KiB")
	}
	return text, nil
}
