//go:build !unix

package ghsource

import "fmt"

type askPassServer struct{}

func startAskPass(token, expectedHostMarker string, maxReads int) (*askPassServer, error) {
	return nil, fmt.Errorf("%w: credential-safe git askpass requires a unix host", ErrUnavailable)
}

func (s *askPassServer) ScriptPath() string { return "" }
func (s *askPassServer) Close()             {}

func ensurePrivateDir(string) error { return nil }

func gitSSHFalseCommand() string { return "false" }
