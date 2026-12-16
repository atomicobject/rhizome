package main

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/asn1"
	"errors"
	"fmt"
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

func decryptCMSEnvelope(priv *rsa.PrivateKey, envelope []byte) ([]byte, error) {
	if priv == nil {
		return nil, errors.New("missing recipient private key")
	}
	root, err := parseBER(envelope)
	if err != nil {
		return nil, err
	}
	if !root.isUniversal(asn1TagSequence) || !root.constructed || len(root.children) != 2 {
		return nil, errors.New("invalid cms contentInfo")
	}

	contentType, err := root.children[0].asOID()
	if err != nil {
		return nil, fmt.Errorf("invalid cms contentType: %w", err)
	}
	contentWrapper := root.children[1]
	if !contentWrapper.isContext(0) || !contentWrapper.constructed || len(contentWrapper.children) != 1 {
		return nil, errors.New("invalid cms content wrapper")
	}
	content := contentWrapper.children[0]

	var plaintext []byte
	switch {
	case contentType.Equal(oidEnvelopedData):
		plaintext, err = decryptEnvelopedData(priv, content)
	case contentType.Equal(oidAuthEnvelopedData):
		plaintext, err = decryptAuthEnvelopedData(priv, content)
	default:
		return nil, errors.New("unsupported cms content type")
	}
	if err != nil {
		return nil, err
	}
	if len(plaintext) != expectedSecretBytes {
		clear(plaintext)
		return nil, fmt.Errorf("decrypted secret length %d does not match required %d bytes", len(plaintext), expectedSecretBytes)
	}
	return plaintext, nil
}

func decryptEnvelopedData(priv *rsa.PrivateKey, node berNode) ([]byte, error) {
	if !node.isUniversal(asn1TagSequence) || !node.constructed || len(node.children) < 3 {
		return nil, errors.New("invalid cms envelopedData")
	}
	idx := 0
	version, err := node.children[idx].asInt()
	if err != nil {
		return nil, errors.New("invalid envelopedData version")
	}
	if version != 0 && version != 2 && version != 3 && version != 4 {
		return nil, errors.New("unsupported envelopedData version")
	}
	idx++

	if idx < len(node.children) && node.children[idx].isContext(0) {
		idx++
	}
	if idx+1 >= len(node.children) {
		return nil, errors.New("envelopedData missing required fields")
	}
	recipientInfos := node.children[idx]
	idx++
	encryptedContentInfo := node.children[idx]
	idx++
	if idx < len(node.children) && node.children[idx].isContext(1) {
		idx++
	}
	if idx != len(node.children) {
		return nil, errors.New("unexpected trailing fields in envelopedData")
	}

	cek, err := unwrapRecipientCEK(priv, recipientInfos)
	if err != nil {
		return nil, err
	}
	defer clear(cek)
	if len(cek) != aes256KeyBytes {
		return nil, errors.New("unsupported content encryption key length")
	}

	algOID, algParams, ciphertext, err := parseEncryptedContentInfo(encryptedContentInfo)
	if err != nil {
		return nil, err
	}
	if !algOID.Equal(oidAES256CBC) {
		return nil, errors.New("unsupported content encryption algorithm")
	}
	if algParams == nil {
		return nil, errors.New("missing aes-256-cbc iv")
	}
	iv, err := algParams.expectOctetString()
	if err != nil || len(iv) != aes.BlockSize {
		return nil, errors.New("invalid aes-256-cbc iv")
	}
	if len(ciphertext) == 0 || len(ciphertext)%aes.BlockSize != 0 {
		return nil, errors.New("invalid aes-256-cbc ciphertext length")
	}

	block, err := aes.NewCipher(cek)
	if err != nil {
		return nil, err
	}
	padded := make([]byte, len(ciphertext))
	cipher.NewCBCDecrypter(block, iv).CryptBlocks(padded, ciphertext)
	plaintext, err := unpadPKCS7ConstantTime(padded, aes.BlockSize)
	if err != nil {
		clear(padded)
		return nil, err
	}
	out := make([]byte, len(plaintext))
	copy(out, plaintext)
	clear(padded)
	return out, nil
}

func decryptAuthEnvelopedData(priv *rsa.PrivateKey, node berNode) ([]byte, error) {
	if !node.isUniversal(asn1TagSequence) || !node.constructed || len(node.children) < 4 {
		return nil, errors.New("invalid cms authEnvelopedData")
	}
	idx := 0
	version, err := node.children[idx].asInt()
	if err != nil || version != 0 {
		return nil, errors.New("unsupported authEnvelopedData version")
	}
	idx++

	if idx < len(node.children) && node.children[idx].isContext(0) {
		idx++
	}
	if idx+2 >= len(node.children) {
		return nil, errors.New("authEnvelopedData missing required fields")
	}
	recipientInfos := node.children[idx]
	idx++
	encryptedContentInfo := node.children[idx]
	idx++

	var aad []byte
	if idx < len(node.children) && node.children[idx].isContext(1) && node.children[idx].constructed {
		// RFC 5083 section 2.3 computes GCM AAD using the EXPLICIT SET tag (0x31).
		authAttrsSet := berNode{
			class:       asn1ClassUniversal,
			constructed: true,
			tag:         asn1TagSet,
			children:    node.children[idx].children,
		}
		aad = authAttrsSet.encodeDER()
		idx++
	}
	if idx >= len(node.children) {
		return nil, errors.New("authEnvelopedData missing mac")
	}
	mac, err := node.children[idx].expectOctetString()
	if err != nil {
		return nil, errors.New("invalid authEnvelopedData mac")
	}
	idx++
	if idx < len(node.children) && node.children[idx].isContext(2) {
		idx++
	}
	if idx != len(node.children) {
		return nil, errors.New("unexpected trailing fields in authEnvelopedData")
	}

	cek, err := unwrapRecipientCEK(priv, recipientInfos)
	if err != nil {
		return nil, err
	}
	defer clear(cek)
	if len(cek) != aes256KeyBytes {
		return nil, errors.New("unsupported content encryption key length")
	}

	algOID, algParams, ciphertext, err := parseEncryptedContentInfo(encryptedContentInfo)
	if err != nil {
		return nil, err
	}
	if !algOID.Equal(oidAES256GCM) {
		return nil, errors.New("unsupported authenticated content encryption algorithm")
	}
	if algParams == nil || !algParams.isUniversal(asn1TagSequence) || !algParams.constructed {
		return nil, errors.New("invalid aes-256-gcm parameters")
	}
	if len(algParams.children) < 1 || len(algParams.children) > 2 {
		return nil, errors.New("invalid aes-256-gcm parameters")
	}
	nonce, err := algParams.children[0].expectOctetString()
	if err != nil || len(nonce) != 12 {
		return nil, errors.New("invalid aes-256-gcm nonce")
	}
	tagLen := 12
	if len(algParams.children) == 2 {
		tagLen, err = algParams.children[1].asInt()
		if err != nil || tagLen < 12 || tagLen > 16 {
			return nil, errors.New("invalid aes-256-gcm tag length")
		}
	}
	if len(mac) != tagLen {
		return nil, errors.New("aes-256-gcm tag length mismatch")
	}

	block, err := aes.NewCipher(cek)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCMWithTagSize(block, tagLen)
	if err != nil {
		return nil, err
	}
	sealed := make([]byte, len(ciphertext)+len(mac))
	copy(sealed, ciphertext)
	copy(sealed[len(ciphertext):], mac)
	plaintext, err := aead.Open(nil, nonce, sealed, aad)
	if err != nil {
		return nil, errors.New("aes-256-gcm authentication failed")
	}
	return plaintext, nil
}

func parseEncryptedContentInfo(node berNode) (asn1.ObjectIdentifier, *berNode, []byte, error) {
	if !node.isUniversal(asn1TagSequence) || !node.constructed || len(node.children) != 3 {
		return nil, nil, nil, errors.New("invalid encryptedContentInfo")
	}
	contentType, err := node.children[0].asOID()
	if err != nil || !contentType.Equal(oidData) {
		return nil, nil, nil, errors.New("unexpected encryptedContentInfo contentType")
	}
	algNode := node.children[1]
	if !algNode.isUniversal(asn1TagSequence) || !algNode.constructed || len(algNode.children) < 1 || len(algNode.children) > 2 {
		return nil, nil, nil, errors.New("invalid contentEncryptionAlgorithm")
	}
	algOID, err := algNode.children[0].asOID()
	if err != nil {
		return nil, nil, nil, errors.New("invalid contentEncryptionAlgorithm oid")
	}
	var params *berNode
	if len(algNode.children) == 2 {
		p := algNode.children[1]
		params = &p
	}
	encContentNode := node.children[2]
	if !encContentNode.isContext(0) {
		return nil, nil, nil, errors.New("invalid encryptedContent tag")
	}
	ciphertext, err := encContentNode.asOctetString()
	if err != nil {
		return nil, nil, nil, fmt.Errorf("invalid encryptedContent: %w", err)
	}
	return algOID, params, ciphertext, nil
}

func unwrapRecipientCEK(priv *rsa.PrivateKey, recipientInfos berNode) ([]byte, error) {
	if !recipientInfos.isUniversal(asn1TagSet) || !recipientInfos.constructed || len(recipientInfos.children) == 0 {
		return nil, errors.New("invalid recipientInfos")
	}

	var lastErr error
	foundKTRI := false
	for _, ri := range recipientInfos.children {
		if !ri.isUniversal(asn1TagSequence) || !ri.constructed {
			continue
		}
		foundKTRI = true
		cek, err := unwrapKeyTransRecipientInfo(priv, ri)
		if err == nil {
			return cek, nil
		}
		lastErr = err
	}
	if !foundKTRI {
		return nil, errors.New("no keyTransRecipientInfo in cms envelope")
	}
	return nil, lastErr
}

func unwrapKeyTransRecipientInfo(priv *rsa.PrivateKey, node berNode) ([]byte, error) {
	if len(node.children) != 4 {
		return nil, errors.New("invalid keyTransRecipientInfo")
	}
	version, err := node.children[0].asInt()
	if err != nil {
		return nil, errors.New("invalid keyTransRecipientInfo version")
	}
	rid := node.children[1]
	switch version {
	case 0:
		if !rid.isUniversal(asn1TagSequence) || !rid.constructed {
			return nil, errors.New("invalid issuerAndSerialNumber recipient identifier")
		}
	case 2:
		if !rid.isContext(0) {
			return nil, errors.New("invalid subjectKeyIdentifier recipient identifier")
		}
		if _, err := rid.asOctetString(); err != nil {
			return nil, errors.New("invalid subjectKeyIdentifier bytes")
		}
	default:
		return nil, errors.New("unsupported keyTransRecipientInfo version")
	}

	label, err := parseRSAOAEPParams(node.children[2])
	if err != nil {
		return nil, err
	}
	encryptedKey, err := node.children[3].expectOctetString()
	if err != nil || len(encryptedKey) == 0 {
		return nil, errors.New("invalid encryptedKey")
	}
	cek, err := rsa.DecryptOAEP(sha256.New(), nil, priv, encryptedKey, label)
	if err != nil {
		return nil, errors.New("rsa-oaep key unwrap failed")
	}
	return cek, nil
}

func parseRSAOAEPParams(alg berNode) ([]byte, error) {
	if !alg.isUniversal(asn1TagSequence) || !alg.constructed || len(alg.children) != 2 {
		return nil, errors.New("unsupported keyEncryptionAlgorithm")
	}
	oid, err := alg.children[0].asOID()
	if err != nil || !oid.Equal(oidRSAESOAEP) {
		return nil, errors.New("keyEncryptionAlgorithm must be RSAES-OAEP")
	}
	params := alg.children[1]
	if !params.isUniversal(asn1TagSequence) || !params.constructed {
		return nil, errors.New("invalid RSAES-OAEP parameters")
	}

	var hasHash, hasMGF bool
	var label []byte
	lastTag := -1
	for _, field := range params.children {
		if field.class != asn1ClassContext || !field.constructed || len(field.children) != 1 {
			return nil, errors.New("invalid RSAES-OAEP parameter field")
		}
		if field.tag <= lastTag {
			return nil, errors.New("out-of-order RSAES-OAEP parameters")
		}
		lastTag = field.tag
		switch field.tag {
		case 0:
			if err := expectSHA256AlgID(field.children[0]); err != nil {
				return nil, err
			}
			hasHash = true
		case 1:
			if err := expectMGF1SHA256AlgID(field.children[0]); err != nil {
				return nil, err
			}
			hasMGF = true
		case 2:
			pLabel, err := parsePSourceAlgID(field.children[0])
			if err != nil {
				return nil, err
			}
			label = pLabel
		default:
			return nil, errors.New("unknown RSAES-OAEP parameter tag")
		}
	}
	if !hasHash || !hasMGF {
		return nil, errors.New("RSAES-OAEP must explicitly use SHA-256 and MGF1-SHA-256")
	}
	return label, nil
}

func expectSHA256AlgID(node berNode) error {
	if !node.isUniversal(asn1TagSequence) || !node.constructed || len(node.children) < 1 || len(node.children) > 2 {
		return errors.New("invalid digest algorithmIdentifier")
	}
	oid, err := node.children[0].asOID()
	if err != nil || !oid.Equal(oidSHA256) {
		return errors.New("RSAES-OAEP hash algorithm must be SHA-256")
	}
	if len(node.children) == 2 && !node.children[1].isNull() {
		return errors.New("unexpected SHA-256 algorithm parameters")
	}
	return nil
}

func expectMGF1SHA256AlgID(node berNode) error {
	if !node.isUniversal(asn1TagSequence) || !node.constructed || len(node.children) != 2 {
		return errors.New("invalid maskGenAlgorithm")
	}
	oid, err := node.children[0].asOID()
	if err != nil || !oid.Equal(oidMGF1) {
		return errors.New("RSAES-OAEP maskGenAlgorithm must be MGF1")
	}
	return expectSHA256AlgID(node.children[1])
}

func parsePSourceAlgID(node berNode) ([]byte, error) {
	if !node.isUniversal(asn1TagSequence) || !node.constructed || len(node.children) != 2 {
		return nil, errors.New("invalid pSourceAlgorithm")
	}
	oid, err := node.children[0].asOID()
	if err != nil || !oid.Equal(oidPSpecified) {
		return nil, errors.New("unsupported pSourceAlgorithm")
	}
	return node.children[1].expectOctetString()
}

func unpadPKCS7ConstantTime(data []byte, blockSize int) ([]byte, error) {
	if len(data) == 0 || len(data)%blockSize != 0 {
		return nil, errors.New("invalid padded plaintext length")
	}
	padLen := int(data[len(data)-1])
	valid := subtle.ConstantTimeLessOrEq(1, padLen) & subtle.ConstantTimeLessOrEq(padLen, blockSize)
	start := len(data) - blockSize
	for i := 0; i < blockSize; i++ {
		inPad := subtle.ConstantTimeLessOrEq(blockSize-padLen, i)
		eq := subtle.ConstantTimeByteEq(data[start+i], byte(padLen))
		valid &= subtle.ConstantTimeSelect(inPad, eq, 1)
	}
	if valid != 1 {
		return nil, errors.New("invalid pkcs7 padding")
	}
	return data[:len(data)-padLen], nil
}
