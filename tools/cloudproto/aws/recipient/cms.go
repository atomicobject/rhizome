package main

import (
	"encoding/asn1"
	"errors"
)

const (
	maxCMSEnvelopeBytes = 64 * 1024
	maxASN1Depth        = 64
	expectedSecretBytes = 32
	aes256KeyBytes      = 32

	asn1ClassUniversal uint8 = 0
	asn1ClassContext   uint8 = 2

	asn1TagInteger     = 2
	asn1TagOctetString = 4
	asn1TagNull        = 5
	asn1TagOID         = 6
	asn1TagSequence    = 16
	asn1TagSet         = 17
)

var (
	oidData              = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 7, 1}
	oidEnvelopedData     = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 7, 3}
	oidAuthEnvelopedData = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 9, 16, 1, 23}
	oidRSAESOAEP         = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 1, 7}
	oidMGF1              = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 1, 8}
	oidPSpecified        = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 1, 9}
	oidSHA256            = asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 2, 1}
	oidAES256CBC         = asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 1, 42}
	oidAES256GCM         = asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 1, 46}
)

type berNode struct {
	class       uint8
	constructed bool
	tag         int
	bytes       []byte
	children    []berNode
}

func (n berNode) isUniversal(tag int) bool {
	return n.class == asn1ClassUniversal && n.tag == tag
}

func (n berNode) isContext(tag int) bool {
	return n.class == asn1ClassContext && n.tag == tag
}

func (n berNode) isEOC() bool {
	return n.class == asn1ClassUniversal && !n.constructed && n.tag == 0 && len(n.bytes) == 0
}

func (n berNode) isNull() bool {
	return n.isUniversal(asn1TagNull) && !n.constructed && len(n.bytes) == 0
}

func parseBER(data []byte) (berNode, error) {
	if len(data) == 0 {
		return berNode{}, errors.New("empty cms envelope")
	}
	if len(data) > maxCMSEnvelopeBytes {
		return berNode{}, errors.New("cms envelope exceeds size limit")
	}
	node, consumed, err := parseBERElement(data, 0)
	if err != nil {
		return berNode{}, err
	}
	if node.isEOC() {
		return berNode{}, errors.New("unexpected end-of-contents marker")
	}
	if consumed != len(data) {
		return berNode{}, errors.New("trailing bytes after cms envelope")
	}
	return node, nil
}

func parseBERElement(data []byte, depth int) (berNode, int, error) {
	if depth > maxASN1Depth {
		return berNode{}, 0, errors.New("asn.1 nesting depth exceeded")
	}
	if len(data) < 2 {
		return berNode{}, 0, errors.New("truncated asn.1 element")
	}

	b0 := data[0]
	class := (b0 >> 6) & 0x03
	constructed := (b0 & 0x20) != 0
	tag := int(b0 & 0x1f)
	offset := 1

	if tag == 0x1f {
		tag = 0
		first := true
		for {
			if offset >= len(data) {
				return berNode{}, 0, errors.New("truncated high-tag-number")
			}
			b := data[offset]
			offset++
			if first && b == 0x80 {
				return berNode{}, 0, errors.New("non-canonical high-tag-number")
			}
			first = false
			if tag > (1<<23)-1 {
				return berNode{}, 0, errors.New("asn.1 tag overflow")
			}
			tag = (tag << 7) | int(b&0x7f)
			if (b & 0x80) == 0 {
				break
			}
		}
		if tag < 31 {
			return berNode{}, 0, errors.New("non-canonical high-tag-number")
		}
	}

	if offset >= len(data) {
		return berNode{}, 0, errors.New("truncated asn.1 length")
	}

	lenByte := data[offset]
	offset++

	if lenByte == 0x80 {
		if !constructed {
			return berNode{}, 0, errors.New("indefinite length on primitive asn.1 element")
		}
		var children []berNode
		for {
			if offset >= len(data) {
				return berNode{}, 0, errors.New("unterminated indefinite-length asn.1 element")
			}
			child, n, err := parseBERElement(data[offset:], depth+1)
			if err != nil {
				return berNode{}, 0, err
			}
			offset += n
			if child.isEOC() {
				return berNode{
					class:       class,
					constructed: true,
					tag:         tag,
					children:    children,
				}, offset, nil
			}
			children = append(children, child)
		}
	}

	var length int
	if lenByte < 0x80 {
		length = int(lenByte)
	} else {
		if lenByte == 0xff {
			return berNode{}, 0, errors.New("invalid asn.1 length byte 0xff")
		}
		numBytes := int(lenByte & 0x7f)
		if numBytes == 0 || numBytes > 4 {
			return berNode{}, 0, errors.New("unsupported asn.1 length width")
		}
		if offset+numBytes > len(data) {
			return berNode{}, 0, errors.New("truncated asn.1 long length")
		}
		var ulen uint64
		for i := 0; i < numBytes; i++ {
			ulen = (ulen << 8) | uint64(data[offset+i])
		}
		offset += numBytes
		if ulen > uint64(len(data)-offset) {
			return berNode{}, 0, errors.New("asn.1 length exceeds input")
		}
		length = int(ulen)
	}

	if length < 0 || length > len(data)-offset {
		return berNode{}, 0, errors.New("asn.1 length exceeds input")
	}

	content := data[offset : offset+length]
	total := offset + length

	if !constructed {
		return berNode{
			class:       class,
			constructed: false,
			tag:         tag,
			bytes:       content,
		}, total, nil
	}

	var children []berNode
	pos := 0
	for pos < len(content) {
		child, n, err := parseBERElement(content[pos:], depth+1)
		if err != nil {
			return berNode{}, 0, err
		}
		if child.isEOC() {
			return berNode{}, 0, errors.New("unexpected end-of-contents in definite-length element")
		}
		children = append(children, child)
		pos += n
	}

	return berNode{
		class:       class,
		constructed: true,
		tag:         tag,
		children:    children,
	}, total, nil
}

func encodeDERLength(length int) []byte {
	if length < 0x80 {
		return []byte{byte(length)}
	}
	var buf [4]byte
	n := 0
	for v := length; v > 0; v >>= 8 {
		n++
		buf[4-n] = byte(v & 0xff)
	}
	out := make([]byte, 1+n)
	out[0] = byte(0x80 | n)
	copy(out[1:], buf[4-n:])
	return out
}

func encodeDERHeader(class uint8, constructed bool, tag int, contentLen int) []byte {
	var out []byte
	first := (class << 6)
	if constructed {
		first |= 0x20
	}
	if tag < 31 {
		out = append(out, first|byte(tag))
	} else {
		out = append(out, first|0x1f)
		var tmp [5]byte
		n := 0
		for v := tag; v > 0; v >>= 7 {
			n++
			tmp[5-n] = byte(v & 0x7f)
		}
		for i := 5 - n; i < 4; i++ {
			tmp[i] |= 0x80
		}
		out = append(out, tmp[5-n:]...)
	}
	return append(out, encodeDERLength(contentLen)...)
}

func (n berNode) encodeDER() []byte {
	if !n.constructed {
		hdr := encodeDERHeader(n.class, false, n.tag, len(n.bytes))
		out := make([]byte, len(hdr)+len(n.bytes))
		copy(out, hdr)
		copy(out[len(hdr):], n.bytes)
		return out
	}
	var body []byte
	for _, child := range n.children {
		body = append(body, child.encodeDER()...)
	}
	hdr := encodeDERHeader(n.class, true, n.tag, len(body))
	out := make([]byte, len(hdr)+len(body))
	copy(out, hdr)
	copy(out[len(hdr):], body)
	return out
}

func (n berNode) asOID() (asn1.ObjectIdentifier, error) {
	if !n.isUniversal(asn1TagOID) || n.constructed {
		return nil, errors.New("expected asn.1 object identifier")
	}
	var oid asn1.ObjectIdentifier
	rest, err := asn1.Unmarshal(n.encodeDER(), &oid)
	if err != nil || len(rest) != 0 {
		return nil, errors.New("invalid asn.1 object identifier")
	}
	return oid, nil
}

func (n berNode) asInt() (int, error) {
	if !n.isUniversal(asn1TagInteger) || n.constructed {
		return 0, errors.New("expected asn.1 integer")
	}
	var v int
	rest, err := asn1.Unmarshal(n.encodeDER(), &v)
	if err != nil || len(rest) != 0 {
		return 0, errors.New("invalid asn.1 integer")
	}
	return v, nil
}

func (n berNode) asOctetString() ([]byte, error) {
	if !n.constructed {
		out := make([]byte, len(n.bytes))
		copy(out, n.bytes)
		return out, nil
	}
	var out []byte
	for _, child := range n.children {
		if !child.isUniversal(asn1TagOctetString) {
			return nil, errors.New("constructed octet string contains non-octet-string child")
		}
		part, err := child.asOctetString()
		if err != nil {
			return nil, err
		}
		out = append(out, part...)
	}
	return out, nil
}

func (n berNode) expectOctetString() ([]byte, error) {
	if !n.isUniversal(asn1TagOctetString) {
		return nil, errors.New("expected asn.1 octet string")
	}
	return n.asOctetString()
}
