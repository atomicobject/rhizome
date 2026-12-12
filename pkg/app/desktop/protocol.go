// Package desktop is the process boundary between the native launcher and
// repository-selected Rhizome runtimes. It never exposes runtime control tokens.
package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"io"
)

const Protocol = 1
const MaxRequestBytes = 1 << 20

type Request struct {
	Source           *repoconfig.CredentialSource `json:"source,omitempty"`
	ImportID         string                       `json:"importId,omitempty"`
	Protocol         int                          `json:"protocol"`
	Operation        string                       `json:"operation"`
	Folder           string                       `json:"folder,omitempty"`
	Executable       string                       `json:"executable,omitempty"`
	GlobalExecutable string                       `json:"globalExecutable,omitempty"`
	Primary          string                       `json:"primary,omitempty"`
	Setup            *SetupChoices                `json:"setup,omitempty"`
	Settings         *SettingsChoices             `json:"settings,omitempty"`
	Key              string                       `json:"key,omitempty"`
	Provider         string                       `json:"provider,omitempty"`
	Preference       string                       `json:"preference,omitempty"`
	// Harness and Enabled turn a chat agent on or off.
	Harness string      `json:"harness,omitempty"`
	Enabled *bool       `json:"enabled,omitempty"`
	Edits   *ScopeEdits `json:"edits,omitempty"`
	// Changes are the file decisions change-summary describes.
	Changes []ChangeInput `json:"changes,omitempty"`
	// Restart makes open replace a live headless runtime with a fresh one.
	Restart bool `json:"restart,omitempty"`
	// HeadlessOnly limits a stop request to a verified headless runtime.
	HeadlessOnly bool `json:"headlessOnly,omitempty"`
	// RunID selects the instance to stop when HeadlessOnly is set.
	RunID string `json:"runId,omitempty"`
	// Folders and Repositories select what the status operation reports.
	Folders      []string        `json:"folders,omitempty"`
	Repositories []RepositoryRef `json:"repositories,omitempty"`
	// ExpectedGeneration guards a portable uninstall against a newer installation.
	ExpectedGeneration uint64 `json:"expectedGeneration,omitempty"`
	// Override sets or clears a worktree's user-local executable override.
	Override *LocalOverrideRequest `json:"override,omitempty"`
	// MigrateOverrides performs a one-time migration of legacy Tauri library choices.
	MigrateOverrides []LocalOverrideMigrateEntry `json:"migrateOverrides,omitempty"`
}

type Problem struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (p *Problem) Error() string         { return p.Message }
func problem(code, message string) error { return &Problem{Code: code, Message: message} }

type Response struct {
	Protocol int      `json:"protocol"`
	Result   any      `json:"result,omitempty"`
	Error    *Problem `json:"error,omitempty"`
}

// Serve consumes exactly one bounded request. Errors still produce a complete
// JSON response; the native host uses that response even on a nonzero exit.
func Serve(ctx context.Context, s *Service, input io.Reader, output io.Writer) error {
	data, err := io.ReadAll(io.LimitReader(input, MaxRequestBytes+1))
	var req Request
	if err == nil && len(data) > MaxRequestBytes {
		err = fmt.Errorf("request exceeds 1 MiB")
	}
	if err == nil {
		decoder := json.NewDecoder(bytes.NewReader(data))
		decoder.DisallowUnknownFields()
		err = decoder.Decode(&req)
		if err == nil {
			var extra any
			if e := decoder.Decode(&extra); e != io.EOF {
				err = fmt.Errorf("expected exactly one JSON request")
			}
		}
	}
	response := Response{Protocol: Protocol}
	if err != nil {
		response.Error = &Problem{Code: "invalid_request", Message: "Send one valid JSON request of at most 1 MiB."}
	} else {
		response = s.Handle(ctx, req)
	}
	if err := json.NewEncoder(output).Encode(response); err != nil {
		return err
	}
	if response.Error != nil {
		return response.Error
	}
	return nil
}

func (s *Service) Handle(ctx context.Context, req Request) Response {
	response := Response{Protocol: Protocol}
	var err error
	if req.Key != "" && req.Operation != "initialize" && req.Operation != "provider-key-set" {
		err = problem("invalid_request", "A key is accepted only when saving a provider key or initializing a repository.")
	} else if req.ExpectedGeneration != 0 && req.Operation != "cli-link-remove" {
		err = problem("invalid_request", "An installation generation is accepted only when removing the command-line tool.")
	} else if req.Protocol != Protocol {
		err = problem("invalid_request", "Unsupported desktop bridge protocol.")
	} else {
		switch req.Operation {
		case "inspect":
			response.Result, err = s.Inspect(req.Folder)
		case "repository":
			response.Result, err = s.Repository(req.Folder, req.Primary)
		case "status":
			response.Result, err = s.Status(ctx, req)
		case "seed":
			response.Result, err = s.Seed(ctx, req)
		case "trust":
			response.Result, err = s.Trust(req.Folder)
		case "open":
			response.Result, err = s.Open(ctx, req)
		case "stop":
			response.Result, err = s.Stop(ctx, req)
		case "preview":
			response.Result, err = s.Preview(ctx, req)
		case "setup-report":
			response.Result, err = s.SetupReport(ctx, req)
		case "scope", "scope-edit":
			response.Result, err = s.Scope(ctx, req)
		case "initialize":
			response.Result, err = s.Initialize(ctx, req)
		case "settings-report", "settings-apply":
			response.Result, err = s.Settings(ctx, req)
		case "credential-status":
			response.Result, err = s.CredentialStatus()
		case "credential-import":
			response.Result, err = s.ImportCredentials(ctx, req)
		case "provider-preference-set", "provider-key-set", "provider-key-clear":
			response.Result, err = s.SetProviderAccess(req)
		case "chat-settings":
			response.Result, err = s.ChatSettings(ctx)
		case "chat-settings-set":
			response.Result, err = s.SetChatSettings(ctx, req)
		case "change-summary":
			response.Result, err = s.SummarizeChanges(ctx, req.Changes)
		case "global-status":
			response.Result, err = s.GlobalStatus(ctx, req.GlobalExecutable)
		case "cli-link-status":
			response.Result, err = s.CLILinkStatus(ctx)
		case "cli-link-install":
			response.Result, err = s.CLILinkInstall(ctx)
		case "cli-link-remove":
			response.Result, err = s.CLILinkRemoveExpected(ctx, req.ExpectedGeneration)
		case "pin-advance":
			response.Result, err = s.PinAdvance(ctx, req.Folder)
		case "upgrade-plan":
			response.Result, err = s.UpgradePlan(ctx, req.Folder)
		case "local-override-set":
			response.Result, err = s.LocalOverrideSet(ctx, req)
		case "local-override-migrate":
			response.Result, err = s.LocalOverrideMigrate(req.MigrateOverrides)
		default:
			err = problem("invalid_request", "Unknown desktop bridge operation.")
		}
	}
	if err != nil {
		response.Error = asProblem(err)
	}
	return response
}

func asProblem(err error) *Problem {
	var p *Problem
	if errors.As(err, &p) {
		return p
	}
	return &Problem{Code: "runtime_error", Message: err.Error()}
}
