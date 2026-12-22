package agentchat

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/atomicobject/rhizome/pkg/app/agentchat/sessionmcp"
	"github.com/atomicobject/rhizome/pkg/harness"
)

func (s *Service) Bridge(ctx context.Context, sessionID, token string, call sessionmcp.Request, queryOntology func(context.Context, sessionmcp.OntologyQueryArgs) (string, error)) (string, error) {
	s.mu.Lock()
	live := s.live[sessionID]
	if live == nil || live.starting || s.closing {
		s.mu.Unlock()
		return "", ErrPageUnauthorized
	}
	live.page.mu.Lock()
	authenticated := live.page.matchesToken(token)
	live.page.mu.Unlock()
	caller := callerTurn{sessionID: sessionID, generation: live.generation}
	if live.turn != nil {
		caller.turnID = live.turn.record.id
	}
	s.mu.Unlock()
	if !authenticated {
		return "", ErrPageUnauthorized
	}
	switch call.Tool {
	case "page_text":
		if err := decodeBridgeArgs(call.Arguments, &struct{}{}); err != nil {
			return "", err
		}
		page, err := s.RequestPage(ctx, sessionID, token)
		if err != nil {
			return "", err
		}
		if page.Error != "" {
			return "", errors.New(page.Error)
		}
		return fmt.Sprintf("Title: %s\nRoute: %s\n\n%s", page.Title, page.Route, page.Text), nil
	case "inspect_element":
		var args struct {
			AttachmentID string `json:"attachmentId"`
		}
		if err := decodeBridgeArgs(call.Arguments, &args); err != nil {
			return "", err
		}
		return s.inspectElement(ctx, sessionID, args.AttachmentID)
	case sessionmcp.OntologyQueryTool:
		if len(call.Arguments) > 32<<10 {
			return "", errors.New("ontology_query arguments exceed 32 KiB")
		}
		var args sessionmcp.OntologyQueryArgs
		if err := decodeBridgeArgs(call.Arguments, &args); err != nil {
			return "", err
		}
		args.Query = strings.TrimSpace(args.Query)
		if args.Query == "" {
			return "", errors.New("ontology_query requires a query")
		}
		if queryOntology == nil {
			return "", errors.New("ontology_query is unavailable in this session")
		}
		return queryOntology(ctx, args)
	case "orchestrator_capabilities":
		if err := decodeBridgeArgs(call.Arguments, &struct{}{}); err != nil {
			return "", err
		}
		return bridgeJSON(s.Capabilities(ctx, sessionID))
	case "delegate_task":
		var request DelegateRequest
		if err := decodeBridgeArgs(call.Arguments, &request); err != nil {
			return "", err
		}
		return bridgeJSON(s.delegate(ctx, caller, request))
	case "ask_user":
		var args struct {
			Questions []harness.UserInputQuestion `json:"questions"`
		}
		if err := decodeBridgeArgs(call.Arguments, &args); err != nil {
			return "", err
		}
		// The answer returns as tool output, which the CLI's transcript keeps.
		for _, question := range args.Questions {
			if question.Secret {
				return "", errors.New("ask_user cannot ask for secrets: tool results are stored in the transcript")
			}
		}
		return bridgeJSON(s.askUser(ctx, live, caller, args.Questions))
	case "task_status", "task_cancel", "task_message":
		return s.bridgeTaskAction(ctx, caller, call)
	default:
		return "", errors.New("unknown session tool")
	}
}

// inspectElement returns a citation sent in this chat with the data saved
// behind it. Another chat's citations stay out of reach.
func (s *Service) inspectElement(ctx context.Context, sessionID, id string) (string, error) {
	citation, err := s.store.Citation(ctx, sessionID, id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("%w: no citation with attachmentId %q was sent in this chat", ErrNotFound, id)
	}
	if err != nil {
		return "", err
	}
	if citation.Inspection == nil {
		return "", fmt.Errorf("citation [%d] has no saved element data; its captured text is in the message", citation.Number)
	}
	citation.Inspection.Subject = citation.Inspection.subject()
	return bridgeJSON(citation, nil)
}

func (s *Service) bridgeTaskAction(ctx context.Context, caller callerTurn, call sessionmcp.Request) (string, error) {
	var args struct {
		TaskID  string `json:"taskId"`
		Message string `json:"message"`
	}
	if err := decodeBridgeArgs(call.Arguments, &args); err != nil {
		return "", err
	}
	node, err := s.store.Delegation(ctx, caller.sessionID, args.TaskID, false)
	if err != nil {
		return "", err
	}
	switch call.Tool {
	case "task_cancel":
		if err := s.stopTree(ctx, node.SessionID, false, &caller); err != nil {
			return "", err
		}
		return bridgeJSON(s.store.Delegation(ctx, caller.sessionID, args.TaskID, false))
	case "task_message":
		if strings.TrimSpace(args.Message) == "" {
			return "", errors.New("a follow-up message is required")
		}
		record, err := s.queueTurn(ctx, makeTurn(node.SessionID, delegationTrigger, "user", args.Message, nil), &caller)
		if err != nil {
			return "", err
		}
		if record.status == statusQueued {
			s.startBackgroundTurn(record)
		} else {
			// Nothing may run ahead of it: a restart left messages waiting,
			// which run now with it.
			s.mu.Lock()
			delete(s.held, node.SessionID)
			s.mu.Unlock()
			s.wake(node.SessionID)
		}
		return bridgeJSON(DelegateResult{TaskID: node.ID, ChildSessionID: node.SessionID, Status: record.status}, nil)
	default:
		return bridgeJSON(node, nil)
	}
}

func decodeBridgeArgs(raw json.RawMessage, dst any) error {
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return nil
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	return decoder.Decode(dst)
}

func bridgeJSON(result any, err error) (string, error) {
	if err != nil {
		return "", err
	}
	encoded, err := json.Marshal(result)
	return string(encoded), err
}
