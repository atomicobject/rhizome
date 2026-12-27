package agentcode

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const (
	DefaultExecuteTimeout = 30 * time.Second
	MaxExecuteTimeout     = 24 * time.Hour
	MaxExecuteCodeBytes   = 1 << 20

	maxExecuteOutputBytes = MaxExecuteCodeBytes + 128<<10
	maxExecuteDiagnostics = 64 << 10
)

// ExecuteOptions describes one managed JavaScript task. ReadWrite governs the
// code-mode connection only; JavaScript still runs with the caller's host
// permissions.
type ExecuteOptions struct {
	Code string
	// Input is an optional JSON value the script reads as input; null when absent.
	Input     json.RawMessage
	VaultPath string
	SessionID string
	ReadWrite bool
	Timeout   time.Duration
	// OperationHost serves the existing code-mode protocol with invocation-owned
	// configuration. It must finish all operations when its context is cancelled.
	OperationHost func(context.Context, io.Reader, io.Writer, bool) error
}

type ExecuteError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Details any    `json:"details,omitempty"`
}

type ExecuteResult struct {
	OK          bool            `json:"ok"`
	Result      json.RawMessage `json:"result"`
	Error       *ExecuteError   `json:"error,omitempty"`
	Diagnostics []string        `json:"diagnostics,omitempty"`
	// Timing is diagnostic evidence for the caller's report, never script output.
	Timing ExecuteTiming `json:"-"`
}

// ExecuteTiming measures one managed execution. A zero duration means the
// runner never reached that point.
type ExecuteTiming struct {
	// Startup runs from starting Node until the runner is ready to evaluate the script.
	Startup time.Duration
	// Script runs from that readiness until the final result, or until the process ended.
	Script time.Duration
}

type executeInput struct {
	Code       string          `json:"code"`
	Input      json.RawMessage `json:"input,omitempty"`
	SessionID  string          `json:"sessionId,omitempty"`
	Module     string          `json:"module"`
	Operations []string        `json:"operations"`
	WriteRules []writeCallRule `json:"writeRules,omitempty"`
	// CallTimeoutMS lets a longer whole-execution deadline reach a single slow call.
	CallTimeoutMS int64 `json:"callTimeoutMs"`
}

type executeEnvelope struct {
	OK              bool             `json:"ok"`
	Result          json.RawMessage  `json:"result"`
	Error           *ExecuteError    `json:"error"`
	Diagnostics     []string         `json:"diagnostics"`
	OutcomeEvidence *outcomeEvidence `json:"outcomeEvidence,omitempty"`
}

// Execute evaluates a script against every cataloged code-mode operation. It
// owns the generated stream client, operation host and JavaScript child process.
func Execute(ctx context.Context, options ExecuteOptions) (result ExecuteResult, err error) {
	timeout, nodePath, err := validateExecuteOptions(options)
	if err != nil {
		return ExecuteResult{}, err
	}
	executionCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	description, err := Describe(supportedOperationNames())
	if err != nil {
		return ExecuteResult{}, fmt.Errorf("describe managed operations: %w", err)
	}
	// The stream constructor is internal to managed execution; standalone
	// generated artifacts expose only their process-owned createClient.
	module := generateModule(description) + "\nexport { createManagedClient };\n"
	input, err := json.Marshal(executeInput{
		Code: options.Code, Input: options.Input, SessionID: options.SessionID,
		Module: module, Operations: description.Selected, WriteRules: trackedWriteRules,
		CallTimeoutMS: min(max(timeout.Milliseconds(), defaultCallTimeoutMS), maxTimeout.Milliseconds()),
	})
	if err != nil {
		return ExecuteResult{}, fmt.Errorf("encode execution input: %w", err)
	}
	if err := executionCtx.Err(); err != nil {
		return interruptedExecution(err, nil, false), nil
	}
	command := exec.Command(nodePath, "--input-type=module", "--eval", executeRunner)
	configureExecuteCommand(command)
	command.Dir = options.VaultPath
	nodeInput, err := command.StdinPipe()
	if err != nil {
		return ExecuteResult{}, fmt.Errorf("open JavaScript input: %w", err)
	}
	transport := newExecuteTransport(executionCtx, nodeInput)
	defer transport.close()
	command.WaitDelay = time.Second
	var stderr cappedBuffer
	stderr.limit = maxExecuteDiagnostics
	command.Stdout, command.Stderr = transport, &stderr
	if err := command.Start(); err != nil {
		return ExecuteResult{}, fmt.Errorf("node_runtime_unavailable: start Node.js runtime %q: %w", nodePath, err)
	}
	started := time.Now()
	defer func() { result.Timing = transport.timing(started) }()
	defer func() { _ = terminateExecuteProcessTree(command) }()
	transport.start(options, input)
	wait := make(chan error, 1)
	go func() { wait <- command.Wait() }()
	var waitErr error
	select {
	case waitErr = <-wait:
	case <-executionCtx.Done():
		// Kill first: a script that outlives its deadline can report on itself.
		_ = terminateExecuteProcessTree(command)
		deadlineMessage := transport.evidence.deadlineMessage(timeout)
		transport.close()
		<-wait
		hostEv, hostDenial := transport.hostEvidence(true)
		interrupted := interruptedExecution(executionCtx.Err(), mergeDiagnosticsWithProtected(nil, stderr.diagnostics(), hostEv, hostDenial), true)
		if interrupted.Error.Code == "deadline_exceeded" {
			interrupted.Error.Message = deadlineMessage
		}
		return interrupted, nil
	case <-transport.failed:
		_ = terminateExecuteProcessTree(command)
		transport.close()
		<-wait
		hostEv, hostDenial := transport.hostEvidence(true)
		return failedExecution("execution_transport_failed", transport.failure().Error(), mergeDiagnosticsWithProtected(nil, stderr.diagnostics(), hostEv, hostDenial)), nil
	}
	if len(transport.frame) != 0 {
		transport.fail(errors.New("Node.js ended with an incomplete execution frame"))
	}
	transport.close()
	if err := transport.failure(); err != nil {
		hostEv, hostDenial := transport.hostEvidence(true)
		return failedExecution("execution_transport_failed", err.Error(), mergeDiagnosticsWithProtected(nil, stderr.diagnostics(), hostEv, hostDenial)), nil
	}
	result, evidence, parseErr := parseExecuteResult(transport.result)
	if parseErr != nil {
		hostEv, hostDenial := transport.hostEvidence(true)
		diags := mergeDiagnosticsWithProtected(nil, stderr.diagnostics(), hostEv, hostDenial)
		if waitErr != nil {
			return failedExecution("node_execution_failed", "Node.js execution failed", diags), nil
		}
		return failedExecution("invalid_execution_output", parseErr.Error(), diags), nil
	}
	result.Diagnostics = mergeDiagnosticsWithProtected(result.Diagnostics, stderr.diagnostics(), evidence, "")
	if waitErr != nil && result.OK {
		return failedExecution("node_execution_failed", "Node.js execution failed", result.Diagnostics), nil
	}
	if encoded, err := json.Marshal(result); err != nil || len(encoded) > maxExecuteOutputBytes {
		return failedExecution("execution_output_limit_exceeded", "encoded execution result exceeded its limit", protectedDiagnosticsOnly(result.Diagnostics)), nil
	}
	return result, nil
}

func validateExecuteOptions(options ExecuteOptions) (time.Duration, string, error) {
	if len(options.Code) > MaxExecuteCodeBytes {
		return 0, "", fmt.Errorf("code exceeds %d byte limit", MaxExecuteCodeBytes)
	}
	if err := ValidateExecuteInput(options.Input); err != nil {
		return 0, "", err
	}
	if options.OperationHost == nil {
		return 0, "", errors.New("managed execution requires an operation host")
	}
	if !filepath.IsAbs(options.VaultPath) {
		return 0, "", errors.New("vaultPath must be absolute")
	}
	if info, err := os.Stat(options.VaultPath); err != nil || !info.IsDir() {
		return 0, "", fmt.Errorf("vaultPath is not a directory: %q", options.VaultPath)
	}
	if strings.Contains(options.SessionID, "\x00") {
		return 0, "", errors.New("sessionId must not contain NUL")
	}
	timeout := options.Timeout
	if timeout == 0 {
		timeout = DefaultExecuteTimeout
	}
	if timeout < time.Millisecond || timeout > MaxExecuteTimeout {
		return 0, "", fmt.Errorf("timeout must be between 1ms and %s", MaxExecuteTimeout)
	}
	resolved, err := exec.LookPath("node")
	if err != nil {
		return 0, "", fmt.Errorf("node_runtime_unavailable: Node.js runtime %q was not found: %w", "node", err)
	}
	return timeout, resolved, nil
}

// ValidateExecuteInput accepts an absent input or one JSON value within the
// script size limit.
func ValidateExecuteInput(input json.RawMessage) error {
	if len(input) == 0 {
		return nil
	}
	if len(input) > MaxExecuteCodeBytes {
		return fmt.Errorf("input exceeds %d byte limit", MaxExecuteCodeBytes)
	}
	if !json.Valid(input) {
		return errors.New("input must be one JSON value")
	}
	return nil
}

func interruptedExecution(err error, diagnostics []string, started bool) ExecuteResult {
	code, message := "cancelled", "execution was cancelled"
	if errors.Is(err, context.DeadlineExceeded) {
		code, message = "deadline_exceeded", "execution exceeded its deadline"
	}
	result := failedExecution(code, message, diagnostics)
	result.Error.Details = map[string]any{"mayHaveExecuted": started}
	return result
}

func failedExecution(code, message string, diagnostics []string) ExecuteResult {
	return ExecuteResult{OK: false, Result: json.RawMessage("null"), Error: &ExecuteError{
		Code: code, Message: message, Details: map[string]any{"mayHaveExecuted": true},
	}, Diagnostics: diagnostics}
}

func parseExecuteResult(output []byte) (ExecuteResult, *outcomeEvidence, error) {
	output = bytes.TrimSpace(output)
	if len(output) == 0 {
		return ExecuteResult{}, nil, errors.New("Node.js runtime emitted no result")
	}
	var envelope executeEnvelope
	if err := json.Unmarshal(output, &envelope); err != nil {
		return ExecuteResult{}, nil, fmt.Errorf("decode Node.js result: %w", err)
	}
	if envelope.Result == nil {
		envelope.Result = json.RawMessage("null")
	}
	if !json.Valid(envelope.Result) {
		return ExecuteResult{}, nil, errors.New("Node.js result contains invalid JSON")
	}
	return ExecuteResult{OK: envelope.OK, Result: envelope.Result, Error: envelope.Error, Diagnostics: envelope.Diagnostics}, envelope.OutcomeEvidence, nil
}

type cappedBuffer struct {
	bytes.Buffer
	limit    int
	overflow bool
}

func (buffer *cappedBuffer) Write(value []byte) (int, error) {
	remaining := buffer.limit - buffer.Len()
	if remaining <= 0 {
		buffer.overflow = true
		return len(value), nil
	}
	if len(value) > remaining {
		buffer.overflow = true
		_, _ = buffer.Buffer.Write(value[:remaining])
		return len(value), nil
	}
	return buffer.Buffer.Write(value)
}

func (buffer *cappedBuffer) diagnostics() []string {
	if buffer.Len() == 0 {
		return nil
	}
	return []string{string(buffer.Bytes())}
}
