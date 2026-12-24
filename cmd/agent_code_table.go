package cmd

import (
	"bytes"
	"encoding/json"
	"strings"
	"unicode/utf8"
)

const (
	agentCodeTableFormat = "table"
	minTableRows         = 2
	minTableSavingsBytes = 32
	minTableSavingsPct   = 10
)

// compactAgentCodeTable encodes a top-level JSON array of uniform flat objects
// into {"format":"table","columns":[...],"rows":[[...]]} when doing so is
// lossless and meaningfully smaller than the compacted original JSON.
// Ineligible, ambiguous, or marginally smaller inputs are returned unchanged.
func compactAgentCodeTable(raw json.RawMessage) json.RawMessage {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) < 2 || trimmed[0] != '[' || !json.Valid(trimmed) {
		return raw
	}
	columns, rows, compactOrigBytes, ok := parseUniformFlatRows(trimmed)
	if !ok {
		return raw
	}
	tableBytes, ok := encodeAgentCodeTable(columns, rows, compactOrigBytes)
	if !ok {
		return raw
	}
	saved := compactOrigBytes - len(tableBytes)
	if saved < minTableSavingsBytes || int64(len(tableBytes))*100 > int64(compactOrigBytes)*(100-minTableSavingsPct) {
		return raw
	}
	return json.RawMessage(tableBytes)
}

func encodeAgentCodeTable(columns []string, rows [][]json.RawMessage, hintBytes int) ([]byte, bool) {
	var out bytes.Buffer
	out.Grow(hintBytes)
	out.WriteString(`{"format":"`)
	out.WriteString(agentCodeTableFormat)
	out.WriteString(`","columns":[`)
	for i, col := range columns {
		if i > 0 {
			out.WriteByte(',')
		}
		encoded, err := encodeJSONLine(col)
		if err != nil {
			return nil, false
		}
		out.Write(bytes.TrimSuffix(encoded, []byte{'\n'}))
	}
	out.WriteString(`],"rows":[`)
	for i, row := range rows {
		if i > 0 {
			out.WriteByte(',')
		}
		out.WriteByte('[')
		for j, cell := range row {
			if j > 0 {
				out.WriteByte(',')
			}
			out.Write(cell)
		}
		out.WriteByte(']')
	}
	out.WriteString(`]}`)
	return out.Bytes(), true
}

func parseUniformFlatRows(trimmed []byte) ([]string, [][]json.RawMessage, int, bool) {
	s := tableJSONScanner{src: trimmed, pos: 1}
	s.skipWS()
	if s.pos >= len(s.src) || s.src[s.pos] == ']' {
		return nil, nil, 0, false
	}

	var (
		columns          []string
		colIndex         map[string]int
		normCols         map[string]struct{}
		rows             [][]json.RawMessage
		seen             []bool
		compactOrigBytes int
	)

	for {
		s.skipWS()
		if s.pos >= len(s.src) || s.src[s.pos] != '{' {
			return nil, nil, 0, false
		}
		s.pos++
		s.skipWS()
		if s.pos >= len(s.src) || s.src[s.pos] == '}' {
			return nil, nil, 0, false
		}

		firstRow := len(rows) == 0
		var row []json.RawMessage
		seenCount := 0
		if firstRow {
			colIndex = make(map[string]int)
			normCols = make(map[string]struct{})
		} else {
			row = make([]json.RawMessage, len(columns))
			clear(seen)
		}

		for {
			s.skipWS()
			rawKey, ok := s.scanString()
			if !ok {
				return nil, nil, 0, false
			}
			key, ok := decodeSafeTableKey(rawKey)
			if !ok {
				return nil, nil, 0, false
			}

			s.skipWS()
			if s.pos >= len(s.src) || s.src[s.pos] != ':' {
				return nil, nil, 0, false
			}
			s.pos++

			rawVal, ok := s.scanScalar()
			if !ok || preservesSpillOmission(key, rawVal) {
				return nil, nil, 0, false
			}

			if firstRow {
				if _, dup := colIndex[key]; dup {
					return nil, nil, 0, false
				}
				norm := strings.ToLower(key)
				if _, dup := normCols[norm]; dup {
					return nil, nil, 0, false
				}
				colIndex[key] = len(columns)
				normCols[norm] = struct{}{}
				columns = append(columns, key)
				row = append(row, json.RawMessage(rawVal))
			} else {
				idx, exists := colIndex[key]
				if !exists || seen[idx] {
					return nil, nil, 0, false
				}
				seen[idx] = true
				seenCount++
				row[idx] = json.RawMessage(rawVal)
			}
			compactOrigBytes += len(rawKey) + 1 + len(rawVal)

			s.skipWS()
			if s.pos >= len(s.src) {
				return nil, nil, 0, false
			}
			if s.src[s.pos] == ',' {
				s.pos++
				continue
			}
			if s.src[s.pos] == '}' {
				s.pos++
				break
			}
			return nil, nil, 0, false
		}

		if firstRow {
			seen = make([]bool, len(columns))
		} else if seenCount != len(columns) {
			return nil, nil, 0, false
		}

		compactOrigBytes += 2 + len(columns) - 1
		rows = append(rows, row)

		s.skipWS()
		if s.pos >= len(s.src) {
			return nil, nil, 0, false
		}
		if s.src[s.pos] == ',' {
			s.pos++
			continue
		}
		if s.src[s.pos] == ']' {
			s.pos++
			break
		}
		return nil, nil, 0, false
	}

	if len(rows) < minTableRows {
		return nil, nil, 0, false
	}
	compactOrigBytes += 2 + len(rows) - 1
	return columns, rows, compactOrigBytes, true
}

func decodeSafeTableKey(rawKey []byte) (string, bool) {
	if !utf8.Valid(rawKey) || hasLoneSurrogate(rawKey) {
		return "", false
	}
	var key string
	if err := json.Unmarshal(rawKey, &key); err != nil {
		return "", false
	}
	if key == "" || key != strings.TrimSpace(key) {
		return "", false
	}
	for _, r := range key {
		if r < 0x20 || r == 0x7f {
			return "", false
		}
	}
	return key, true
}

// preservesSpillOmission declines table encoding when a row carries an rzm.files
// omission marker so buildSpillEnvelope's omissionScan still surfaces fileOmissions.
func preservesSpillOmission(key string, rawVal []byte) bool {
	if key == "contentOmittedReason" {
		if len(rawVal) < 2 || rawVal[0] != '"' {
			return false
		}
		var reason string
		return json.Unmarshal(rawVal, &reason) == nil && reason != ""
	}
	return key == "contentTruncated" && bytes.Equal(rawVal, []byte("true"))
}

func hasLoneSurrogate(raw []byte) bool {
	for i := 1; i < len(raw)-1; i++ {
		if raw[i] != '\\' {
			continue
		}
		if i+1 >= len(raw)-1 {
			return true
		}
		if raw[i+1] != 'u' {
			i++
			continue
		}
		u, ok := parseHex4(raw[i+2 : min(i+6, len(raw)-1)])
		if !ok {
			return true
		}
		switch {
		case u >= 0xD800 && u <= 0xDBFF:
			if i+12 > len(raw)-1 || raw[i+6] != '\\' || raw[i+7] != 'u' {
				return true
			}
			low, ok := parseHex4(raw[i+8 : i+12])
			if !ok || low < 0xDC00 || low > 0xDFFF {
				return true
			}
			i += 11
		case u >= 0xDC00 && u <= 0xDFFF:
			return true
		default:
			i += 5
		}
	}
	return false
}

func parseHex4(b []byte) (uint16, bool) {
	if len(b) != 4 {
		return 0, false
	}
	var v uint16
	for _, c := range b {
		v <<= 4
		switch {
		case c >= '0' && c <= '9':
			v |= uint16(c - '0')
		case c >= 'a' && c <= 'f':
			v |= uint16(c-'a') + 10
		case c >= 'A' && c <= 'F':
			v |= uint16(c-'A') + 10
		default:
			return 0, false
		}
	}
	return v, true
}

type tableJSONScanner struct {
	src []byte
	pos int
}

func (s *tableJSONScanner) skipWS() {
	for s.pos < len(s.src) {
		switch s.src[s.pos] {
		case ' ', '\t', '\r', '\n':
			s.pos++
		default:
			return
		}
	}
}

func (s *tableJSONScanner) scanString() ([]byte, bool) {
	if s.pos >= len(s.src) || s.src[s.pos] != '"' {
		return nil, false
	}
	start := s.pos
	s.pos++
	for s.pos < len(s.src) {
		c := s.src[s.pos]
		s.pos++
		if c == '\\' {
			if s.pos >= len(s.src) {
				return nil, false
			}
			s.pos++
			continue
		}
		if c == '"' {
			return s.src[start:s.pos], true
		}
	}
	return nil, false
}

func (s *tableJSONScanner) scanScalar() ([]byte, bool) {
	s.skipWS()
	if s.pos >= len(s.src) {
		return nil, false
	}
	switch s.src[s.pos] {
	case '{', '[':
		return nil, false
	case '"':
		return s.scanString()
	}
	start := s.pos
	for s.pos < len(s.src) {
		switch s.src[s.pos] {
		case ' ', '\t', '\r', '\n', ',', '}', ']':
			return s.src[start:s.pos], s.pos > start
		default:
			s.pos++
		}
	}
	return s.src[start:s.pos], s.pos > start
}
