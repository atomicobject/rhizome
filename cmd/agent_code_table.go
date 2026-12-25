package cmd

import (
	"bytes"
	"encoding/json"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	agentCodeTableFormat = "table"
	minTableRows         = 2
	minTableSavingsBytes = 32
	minTableSavingsPct   = 10
)

// Keep scalar tokens as raw JSON so table presentation never rounds numbers
// or guesses whether a string, null or boolean is a missing value.
type agentCodeTable struct {
	Format  string              `json:"format"`
	Columns []string            `json:"columns"`
	Rows    [][]json.RawMessage `json:"rows"`
}

func compactAgentCodeTable(raw json.RawMessage) json.RawMessage {
	src := bytes.TrimSpace(raw)
	var original bytes.Buffer
	if len(src) == 0 || src[0] != '[' || json.Compact(&original, src) != nil {
		return raw
	}
	dec := json.NewDecoder(&original)
	originalSize := original.Len()
	if _, err := dec.Token(); err != nil {
		return raw
	}
	table := agentCodeTable{Format: agentCodeTableFormat}
	for dec.More() {
		if !table.readRow(dec) {
			return raw
		}
	}
	if len(table.Rows) < minTableRows {
		return raw
	}
	encoded, err := encodeJSONLine(table)
	if err != nil {
		return raw
	}
	encoded = bytes.TrimSuffix(encoded, []byte{'\n'})
	if originalSize-len(encoded) < minTableSavingsBytes || int64(len(encoded))*100 > int64(originalSize)*(100-minTableSavingsPct) {
		return raw
	}
	return encoded
}

// Read keys in authored order. Decoding straight to a map would silently
// coalesce duplicate columns, including differently escaped spellings.
func (t *agentCodeTable) readRow(dec *json.Decoder) bool {
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return false
	}
	first := len(t.Rows) == 0
	cells := make(map[string]json.RawMessage, len(t.Columns))
	folded := make(map[string]bool)
	for dec.More() {
		tok, err := dec.Token()
		key, ok := tok.(string)
		if err != nil || !ok || cells[key] != nil {
			return false
		}
		if first {
			// A decoder maps invalid UTF-8 or unpaired surrogates to RuneError.
			// Leave ambiguous headings in their original object representation.
			lower := strings.ToLower(key)
			if key == "" || strings.TrimSpace(key) != key || folded[lower] ||
				strings.ContainsRune(key, utf8.RuneError) || strings.IndexFunc(key, unicode.IsControl) >= 0 {
				return false
			}
			folded[lower] = true
			t.Columns = append(t.Columns, key)
		}
		var value json.RawMessage
		if dec.Decode(&value) != nil || value[0] == '[' || value[0] == '{' || preservesSpillOmission(key, value) {
			return false
		}
		cells[key] = value
	}
	if tok, err := dec.Token(); err != nil || tok != json.Delim('}') || len(cells) == 0 || len(cells) != len(t.Columns) {
		return false
	}
	row := make([]json.RawMessage, len(t.Columns))
	for i, key := range t.Columns {
		if row[i] = cells[key]; row[i] == nil {
			return false
		}
	}
	t.Rows = append(t.Rows, row)
	return true
}

// Keep the named cells that omissionScan needs for the spill summary.
func preservesSpillOmission(key string, rawVal []byte) bool {
	switch key {
	case "contentOmittedReason", "metadataStatus":
		var value string
		if json.Unmarshal(rawVal, &value) != nil {
			return false
		}
		if key == "metadataStatus" {
			return value == "differs_from_live"
		}
		return value != ""
	case "contentTruncated":
		return bytes.Equal(rawVal, []byte("true"))
	}
	return false
}
