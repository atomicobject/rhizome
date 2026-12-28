package agentchat

import (
	"crypto/rand"
	"encoding/hex"
	"strings"
)

func newID(prefix string) string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	if prefix = strings.TrimSpace(prefix); prefix != "" {
		return prefix + "_" + hex.EncodeToString(b[:])
	}
	return hex.EncodeToString(b[:])
}
