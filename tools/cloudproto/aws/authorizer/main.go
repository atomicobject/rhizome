package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"os"
	"strings"

	"github.com/aws/aws-lambda-go/lambda"
)

const (
	maxPayloadBytes = 4096
	maxFieldBytes   = 128

	defaultPrincipalEntityType = "RhizomeCloud::User"
	defaultActionType          = "RhizomeCloud::Action"
	defaultResourceEntityType  = "RhizomeCloud::Vault"
)

type Request struct {
	Principal     string `json:"principal"`
	Action        string `json:"action"`
	Resource      string `json:"resource"`
	CorrelationID string `json:"correlation_id"`
}

type Response struct {
	Principal     string `json:"principal"`
	Action        string `json:"action"`
	Resource      string `json:"resource"`
	CorrelationID string `json:"correlation_id"`
	Allow         bool   `json:"allow"`
}

type evaluator interface {
	Decide(ctx context.Context, req Request) (bool, error)
}

var (
	errPayloadTooLarge = errors.New("payload exceeds byte limit")
	errInvalidRequest  = errors.New("invalid authorization request")
)

func main() {
	eval, err := newRuntimeEvaluator(context.Background())
	if err != nil {
		log.Fatal(err)
	}
	lambda.Start(makeHandler(eval))
}

func makeHandler(eval evaluator) func(context.Context, json.RawMessage) (Response, error) {
	return func(ctx context.Context, raw json.RawMessage) (Response, error) {
		if eval == nil {
			return Response{}, errors.New("authorizer not initialized")
		}
		req, err := parseRequest(raw)
		if err != nil {
			return Response{}, err
		}
		allow, err := eval.Decide(ctx, req)
		if err != nil {
			return Response{}, err
		}
		return Response{
			Principal:     req.Principal,
			Action:        req.Action,
			Resource:      req.Resource,
			CorrelationID: req.CorrelationID,
			Allow:         allow,
		}, nil
	}
}

func parseRequest(raw []byte) (Request, error) {
	if len(raw) == 0 {
		return Request{}, errInvalidRequest
	}
	if len(raw) > maxPayloadBytes {
		return Request{}, errPayloadTooLarge
	}

	var req Request
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		return Request{}, errInvalidRequest
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return Request{}, errInvalidRequest
	}

	if !validPrincipal(req.Principal) || !validAction(req.Action) || !validResource(req.Resource) || !validCorrelationID(req.CorrelationID) {
		return Request{}, errInvalidRequest
	}
	return req, nil
}

// validPrincipal enforces Cognito's <userPoolId>|<sub> format and rejects dots so JWTs cannot pass as principals.
func validPrincipal(s string) bool {
	if len(s) == 0 || len(s) > maxFieldBytes {
		return false
	}
	pool, sub, ok := strings.Cut(s, "|")
	if !ok || len(pool) == 0 || len(sub) == 0 || strings.ContainsRune(sub, '|') {
		return false
	}
	return validIdentifier(pool, false) && validIdentifier(sub, false)
}

func validAction(s string) bool {
	return s == "search" || s == "read"
}

func validResource(s string) bool {
	return validIdentifier(s, true)
}

func validCorrelationID(s string) bool {
	return validIdentifier(s, false)
}

func validIdentifier(s string, allowDotColon bool) bool {
	if len(s) == 0 || len(s) > maxFieldBytes {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		isAlpha := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
		isDigit := c >= '0' && c <= '9'
		isBasic := c == '_' || c == '-'
		isExtra := allowDotColon && (c == '.' || c == ':')
		if !isAlpha && !isDigit && !isBasic && !isExtra {
			return false
		}
	}
	return true
}

func envOrDefault(key, fallback string) string {
	val := strings.TrimSpace(os.Getenv(key))
	if val == "" {
		return fallback
	}
	return val
}
