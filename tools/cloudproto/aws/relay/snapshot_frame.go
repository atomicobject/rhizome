package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
)

type refTreeNode struct {
	ref      *objectRef
	matched  bool
	children map[pathStep]*refTreeNode
}

func buildRefTree(refs []objectRef) (*refTreeNode, error) {
	root := &refTreeNode{}
	for i := range refs {
		r := &refs[i]
		cur := root
		for _, step := range r.path {
			if cur.ref != nil {
				return nil, errors.New("overlapping object reference paths")
			}
			if cur.children == nil {
				cur.children = make(map[pathStep]*refTreeNode)
			}
			next, ok := cur.children[step]
			if !ok {
				next = &refTreeNode{}
				cur.children[step] = next
			}
			cur = next
		}
		if cur.ref != nil || len(cur.children) > 0 {
			return nil, errors.New("duplicate or overlapping object reference paths")
		}
		cur.ref = r
	}
	return root, nil
}

func checkAllRefsMatched(node *refTreeNode) error {
	if node.ref != nil && !node.matched {
		return errors.New("object reference path not found in frame")
	}
	for _, child := range node.children {
		if err := checkAllRefsMatched(child); err != nil {
			return err
		}
	}
	return nil
}

func planFramePieces(frame json.RawMessage, refs []objectRef) ([]framePiece, error) {
	compacted, err := validateJSONObjectLine(frame, maxMailBytes)
	if err != nil {
		return nil, err
	}
	if len(refs) == 0 {
		return []framePiece{{literal: compacted}}, nil
	}

	tree, err := buildRefTree(refs)
	if err != nil {
		return nil, err
	}

	var b pieceBuilder
	if err := walkFrameValue(compacted, tree, &b); err != nil {
		return nil, err
	}
	if err := checkAllRefsMatched(tree); err != nil {
		return nil, err
	}
	return b.finish(), nil
}

type pieceBuilder struct {
	pieces []framePiece
	lit    bytes.Buffer
}

func (b *pieceBuilder) writeBytes(p []byte) {
	_, _ = b.lit.Write(p)
}

func (b *pieceBuilder) writeByte(c byte) {
	_ = b.lit.WriteByte(c)
}

func (b *pieceBuilder) addRef(r *objectRef) {
	if b.lit.Len() > 0 {
		cp := append([]byte(nil), b.lit.Bytes()...)
		b.pieces = append(b.pieces, framePiece{literal: cp})
		b.lit.Reset()
	}
	b.pieces = append(b.pieces, framePiece{ref: r})
}

func (b *pieceBuilder) finish() []framePiece {
	if b.lit.Len() > 0 {
		cp := append([]byte(nil), b.lit.Bytes()...)
		b.pieces = append(b.pieces, framePiece{literal: cp})
		b.lit.Reset()
	}
	return b.pieces
}

func walkFrameValue(raw []byte, node *refTreeNode, b *pieceBuilder) error {
	if node == nil {
		var compact bytes.Buffer
		if err := json.Compact(&compact, raw); err != nil {
			return errors.New("invalid json value in frame")
		}
		b.writeBytes(compact.Bytes())
		return nil
	}
	if node.ref != nil {
		if !bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			return errors.New("object reference slot in frame must be null")
		}
		node.matched = true
		b.addRef(node.ref)
		return nil
	}

	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	tok, err := dec.Token()
	if err != nil {
		return errors.New("malformed json container in frame")
	}
	delim, ok := tok.(json.Delim)
	if !ok {
		return errors.New("expected json container at object reference path")
	}

	switch delim {
	case '{':
		b.writeByte('{')
		seenKeys := make(map[string]struct{})
		first := true
		for dec.More() {
			keyTok, err := dec.Token()
			if err != nil {
				return errors.New("malformed json object key")
			}
			key, ok := keyTok.(string)
			if !ok {
				return errors.New("expected string key in json object")
			}
			if _, dup := seenKeys[key]; dup {
				return errors.New("duplicate key in json object along reference path")
			}
			seenKeys[key] = struct{}{}

			var val json.RawMessage
			if err := dec.Decode(&val); err != nil {
				return errors.New("malformed json object value")
			}
			if !first {
				b.writeByte(',')
			}
			first = false

			keyJSON, err := marshalJSONStringLiteral(key)
			if err != nil {
				return err
			}
			b.writeBytes(keyJSON)
			b.writeByte(':')

			child := node.children[pathStep{key: key}]
			if err := walkFrameValue(val, child, b); err != nil {
				return err
			}
		}
		endTok, err := dec.Token()
		if err != nil || endTok != json.Delim('}') {
			return errors.New("unterminated json object")
		}
		b.writeByte('}')

	case '[':
		b.writeByte('[')
		idx := 0
		for dec.More() {
			var elem json.RawMessage
			if err := dec.Decode(&elem); err != nil {
				return errors.New("malformed json array element")
			}
			if idx > 0 {
				b.writeByte(',')
			}
			child := node.children[pathStep{isIndex: true, index: idx}]
			if err := walkFrameValue(elem, child, b); err != nil {
				return err
			}
			idx++
		}
		endTok, err := dec.Token()
		if err != nil || endTok != json.Delim(']') {
			return errors.New("unterminated json array")
		}
		b.writeByte(']')

	default:
		return errors.New("unexpected json delimiter")
	}

	if _, err := dec.Token(); err != io.EOF {
		return errors.New("trailing token in json container")
	}
	return nil
}

func marshalJSONStringLiteral(s string) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(s); err != nil {
		return nil, err
	}
	out := buf.Bytes()
	return bytes.TrimSuffix(out, []byte("\n")), nil
}
