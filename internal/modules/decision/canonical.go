package decision

import (
	"encoding/json"
	"strconv"
)

// CanonicalizeObject produces deterministic canonical JSON bytes for an arbitrary JSON object
// decoded with json.Decoder.UseNumber(). Key order and whitespace differences are eliminated
// while preserving all keys (including unlisted extra fields) and exact value types.
func CanonicalizeObject(obj map[string]any) ([]byte, error) {
	norm := normalizeJSONValue(obj)
	return json.Marshal(norm)
}

func normalizeJSONValue(v any) any {
	switch val := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(val))
		for k, child := range val {
			out[k] = normalizeJSONValue(child)
		}
		return out
	case []any:
		out := make([]any, len(val))
		for i, child := range val {
			out[i] = normalizeJSONValue(child)
		}
		return out
	case json.Number:
		s := val.String()
		if s == "-0" {
			return json.Number("0")
		}
		if iv, err := strconv.ParseInt(s, 10, 64); err == nil {
			return json.Number(strconv.FormatInt(iv, 10))
		}
		if fv, err := strconv.ParseFloat(s, 64); err == nil {
			return json.Number(strconv.FormatFloat(fv, 'g', -1, 64))
		}
		return val
	default:
		return v
	}
}
