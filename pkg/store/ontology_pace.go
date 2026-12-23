//go:build !e2efake

package store

import "context"

func paceOntologyWrite(context.Context) error { return nil }
