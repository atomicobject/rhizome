package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
)

const (
	maxMessageBytes = 4096
	maxFieldBytes   = 128

	kindHealth = "health"
	kindDecide = "decide"
)

type request struct {
	Kind      string `json:"kind"`
	ID        string `json:"id"`
	Subject   string `json:"subject,omitempty"`
	Vault     string `json:"vault,omitempty"`
	Operation string `json:"operation,omitempty"`
}

type response struct {
	Kind      string `json:"kind"`
	ID        string `json:"id"`
	OK        *bool  `json:"ok,omitempty"`
	Subject   string `json:"subject,omitempty"`
	Vault     string `json:"vault,omitempty"`
	Operation string `json:"operation,omitempty"`
	Allow     *bool  `json:"allow,omitempty"`
}

type decisionInput struct {
	subject   string
	vault     string
	operation string
}

var (
	errUnexpectedArgs = errors.New("unexpected command-line arguments")
	errMessageTooLong = errors.New("message exceeds byte limit")
	errInvalidRequest = errors.New("invalid request")
)

func main() {
	if len(os.Args) != 1 {
		fmt.Fprintln(os.Stderr, errUnexpectedArgs.Error())
		os.Exit(2)
	}
	if err := run(os.Stdin, os.Stdout, evaluateDecision); err != nil {
		fmt.Fprintln(os.Stderr, err.Error())
		os.Exit(1)
	}
}

func run(in io.Reader, out io.Writer, eval func(decisionInput) bool) error {
	reader := bufio.NewReaderSize(in, maxMessageBytes)
	for {
		line, eof, err := readBoundedLine(reader)
		if err != nil {
			return err
		}
		if eof {
			return nil
		}

		req, err := parseRequest(line)
		if err != nil {
			return err
		}

		resp := handleRequest(req, eval)
		encoded, err := json.Marshal(resp)
		if err != nil {
			return err
		}
		encoded = append(encoded, '\n')
		if len(encoded) > maxMessageBytes {
			return errMessageTooLong
		}
		if _, err := out.Write(encoded); err != nil {
			return err
		}
	}
}

func readBoundedLine(reader *bufio.Reader) ([]byte, bool, error) {
	raw, err := reader.ReadSlice('\n')
	if err != nil {
		if errors.Is(err, bufio.ErrBufferFull) {
			return nil, false, errMessageTooLong
		}
		if errors.Is(err, io.EOF) {
			if len(raw) == 0 {
				return nil, true, nil
			}
			return nil, false, errInvalidRequest
		}
		return nil, false, err
	}
	line := bytes.TrimSuffix(raw, []byte{'\n'})
	line = bytes.TrimSuffix(line, []byte{'\r'})
	if len(line) == 0 {
		return nil, false, errInvalidRequest
	}
	return line, false, nil
}

func parseRequest(raw []byte) (request, error) {
	var req request
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		return request{}, errInvalidRequest
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return request{}, errInvalidRequest
	}
	if !validToken(req.ID) {
		return request{}, errInvalidRequest
	}

	switch req.Kind {
	case kindHealth:
		if req.Subject != "" || req.Vault != "" || req.Operation != "" {
			return request{}, errInvalidRequest
		}
		return req, nil
	case kindDecide:
		if !validToken(req.Subject) || !validToken(req.Vault) || !validToken(req.Operation) {
			return request{}, errInvalidRequest
		}
		return req, nil
	default:
		return request{}, errInvalidRequest
	}
}

func handleRequest(req request, eval func(decisionInput) bool) response {
	if req.Kind == kindHealth {
		ok := true
		return response{
			Kind: kindHealth,
			ID:   req.ID,
			OK:   &ok,
		}
	}

	allowed := eval(decisionInput{
		subject:   req.Subject,
		vault:     req.Vault,
		operation: req.Operation,
	})
	return response{
		Kind:      kindDecide,
		ID:        req.ID,
		Subject:   req.Subject,
		Vault:     req.Vault,
		Operation: req.Operation,
		Allow:     &allowed,
	}
}

func validToken(s string) bool {
	if len(s) == 0 || len(s) > maxFieldBytes {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		isAlpha := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
		isDigit := c >= '0' && c <= '9'
		isPunct := c == '.' || c == '_' || c == ':' || c == '-'
		if !isAlpha && !isDigit && !isPunct {
			return false
		}
	}
	return true
}
