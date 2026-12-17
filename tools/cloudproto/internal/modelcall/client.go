// Package modelcall defines the hosted controller's optional model boundary.
package modelcall

import (
	"context"
	"crypto/ed25519"
)

type Turn struct {
	Subject, Session, Vault, Revision, Lease, Question, Context string
	RepoID, Generation, Epoch                                   int64
	GuestKey                                                    ed25519.PublicKey
}

type SignGuest func(context.Context, [32]byte) ([]byte, error)

type Client interface {
	Ask(context.Context, Turn, SignGuest, func(context.Context) error) (string, error)
}
