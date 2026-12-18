package attestation

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// PolicyDecision is the deterministic outcome of evaluating an IAM policy
// document against an EvaluationRequest.
type PolicyDecision string

const (
	PolicyDecisionAllow        PolicyDecision = "allow"
	PolicyDecisionImplicitDeny PolicyDecision = "implicit_deny"
	PolicyDecisionExplicitDeny PolicyDecision = "explicit_deny"
)

// EvaluationRequest describes a single AWS API call evaluated against a
// PolicyDocument.
type EvaluationRequest struct {
	PrincipalARN     string
	Action           string
	Resource         string
	Context          map[string]any
	AccountID        string
	Partition        string
	IsResourcePolicy bool
}

// EvaluatePolicy deterministically evaluates doc against req following AWS IAM
// semantics (Explicit Deny > Explicit Allow > Implicit Deny), round-tripping
// the document through JSON to verify serialized wire shape.
func EvaluatePolicy(doc PolicyDocument, req EvaluationRequest) (PolicyDecision, error) {
	if strings.TrimSpace(req.Action) == "" {
		return PolicyDecisionImplicitDeny, errors.New("evaluation action must be non-empty")
	}
	if strings.TrimSpace(req.Resource) == "" {
		return PolicyDecisionImplicitDeny, errors.New("evaluation resource must be non-empty")
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		return PolicyDecisionImplicitDeny, fmt.Errorf("marshal policy document: %w", err)
	}
	var parsed PolicyDocument
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return PolicyDecisionImplicitDeny, fmt.Errorf("unmarshal policy document: %w", err)
	}
	partition := req.Partition
	if partition == "" {
		partition = "aws"
	}

	allowed := false
	for _, stmt := range parsed.Statement {
		if req.IsResourcePolicy && !evalPrincipalMatches(stmt.Principal, req.PrincipalARN, req.AccountID, partition) {
			continue
		}
		if !evalActionMatches(stmt.Action, req.Action) {
			continue
		}
		if !evalResourceMatches(stmt.Resource, req.Resource) {
			continue
		}
		condOK, err := evalConditions(stmt.Condition, req.Context)
		if err != nil {
			return PolicyDecisionImplicitDeny, err
		}
		if !condOK {
			continue
		}
		if strings.EqualFold(stmt.Effect, "Deny") {
			return PolicyDecisionExplicitDeny, nil
		}
		if strings.EqualFold(stmt.Effect, "Allow") {
			allowed = true
		}
	}
	if allowed {
		return PolicyDecisionAllow, nil
	}
	return PolicyDecisionImplicitDeny, nil
}

// --- Deterministic IAM policy evaluation helpers ---

func evalAsStringSlice(v any) []string {
	switch x := v.(type) {
	case nil:
		return nil
	case string:
		return []string{x}
	case []string:
		return x
	case []any:
		out := make([]string, len(x))
		for i, item := range x {
			out[i] = fmt.Sprint(item)
		}
		return out
	default:
		return []string{fmt.Sprint(v)}
	}
}

func evalWildcardMatch(pattern, text string) bool {
	type state struct{ pi, ti int }
	memo := make(map[state]bool)
	var match func(int, int) bool
	match = func(pi, ti int) bool {
		st := state{pi, ti}
		if v, ok := memo[st]; ok {
			return v
		}
		for pi < len(pattern) && ti < len(text) {
			ch := pattern[pi]
			if ch == '*' {
				res := match(pi+1, ti) || match(pi, ti+1)
				memo[st] = res
				return res
			}
			if ch == '?' || ch == text[ti] {
				pi++
				ti++
				continue
			}
			memo[st] = false
			return false
		}
		for pi < len(pattern) && pattern[pi] == '*' {
			pi++
		}
		res := pi == len(pattern) && ti == len(text)
		memo[st] = res
		return res
	}
	return match(0, 0)
}

func evalPrincipalMatches(stmtPrincipal any, principalARN, accountID, partition string) bool {
	if s, ok := stmtPrincipal.(string); ok && s == "*" {
		return true
	}
	if m, ok := stmtPrincipal.(map[string]any); ok {
		awsPrincipal, exists := m["AWS"]
		if !exists {
			return false
		}
		rootARN := fmt.Sprintf("arn:%s:iam::%s:root", partition, accountID)
		acctPrefix := fmt.Sprintf("arn:%s:iam::%s:", partition, accountID)
		for _, cand := range evalAsStringSlice(awsPrincipal) {
			if cand == "*" || cand == principalARN {
				return true
			}
			if accountID != "" && cand == rootARN && strings.HasPrefix(principalARN, acctPrefix) {
				return true
			}
		}
	}
	return false
}

func evalActionMatches(stmtAction any, action string) bool {
	target := strings.ToLower(action)
	for _, a := range evalAsStringSlice(stmtAction) {
		if evalWildcardMatch(strings.ToLower(a), target) {
			return true
		}
	}
	return false
}

func evalResourceMatches(stmtResource any, resource string) bool {
	for _, r := range evalAsStringSlice(stmtResource) {
		if evalWildcardMatch(r, resource) {
			return true
		}
	}
	return false
}

func evalConditions(conds map[string]map[string]any, reqCtx map[string]any) (bool, error) {
	for op, kv := range conds {
		for key, rawPV := range kv {
			ok, err := evalSingleCondition(op, key, evalAsStringSlice(rawPV), reqCtx)
			if err != nil {
				return false, err
			}
			if !ok {
				return false, nil
			}
		}
	}
	return true, nil
}

func evalSingleCondition(operator, key string, policyVals []string, reqCtx map[string]any) (bool, error) {
	rawVal, present := reqCtx[key]
	if rawVal == nil {
		present = false
	}
	if len(policyVals) == 0 {
		return false, fmt.Errorf("empty policy values for condition %s/%s", operator, key)
	}

	switch operator {
	case "Null":
		wantNull := strings.EqualFold(policyVals[0], "true")
		return (!present) == wantNull, nil
	case "Bool":
		if !present {
			return false, nil
		}
		got := strings.ToLower(fmt.Sprint(rawVal))
		for _, pv := range policyVals {
			if got == strings.ToLower(pv) {
				return true, nil
			}
		}
		return false, nil
	case "StringEquals", "ArnEquals":
		if !present {
			return false, nil
		}
		got := fmt.Sprint(rawVal)
		for _, pv := range policyVals {
			if got == pv {
				return true, nil
			}
		}
		return false, nil
	case "StringNotEquals", "ArnNotEquals":
		if !present {
			return true, nil
		}
		got := fmt.Sprint(rawVal)
		for _, pv := range policyVals {
			if got == pv {
				return false, nil
			}
		}
		return true, nil
	case "StringEqualsIgnoreCase":
		if !present {
			return false, nil
		}
		got := strings.ToLower(fmt.Sprint(rawVal))
		for _, pv := range policyVals {
			if got == strings.ToLower(pv) {
				return true, nil
			}
		}
		return false, nil
	case "StringNotEqualsIgnoreCase":
		if !present {
			return true, nil
		}
		got := strings.ToLower(fmt.Sprint(rawVal))
		for _, pv := range policyVals {
			if got == strings.ToLower(pv) {
				return false, nil
			}
		}
		return true, nil
	case "StringLike", "ArnLike":
		if !present {
			return false, nil
		}
		got := fmt.Sprint(rawVal)
		for _, pv := range policyVals {
			if evalWildcardMatch(pv, got) {
				return true, nil
			}
		}
		return false, nil
	case "StringNotLike", "ArnNotLike":
		if !present {
			return true, nil
		}
		got := fmt.Sprint(rawVal)
		for _, pv := range policyVals {
			if evalWildcardMatch(pv, got) {
				return false, nil
			}
		}
		return true, nil
	case "ForAllValues:StringEquals":
		if !present {
			return true, nil
		}
		for _, rv := range evalAsStringSlice(rawVal) {
			matched := false
			for _, pv := range policyVals {
				if rv == pv {
					matched = true
					break
				}
			}
			if !matched {
				return false, nil
			}
		}
		return true, nil
	case "ForAllValues:StringLike":
		if !present {
			return true, nil
		}
		for _, rv := range evalAsStringSlice(rawVal) {
			matched := false
			for _, pv := range policyVals {
				if evalWildcardMatch(pv, rv) {
					matched = true
					break
				}
			}
			if !matched {
				return false, nil
			}
		}
		return true, nil
	case "ForAnyValue:StringEquals":
		if !present {
			return false, nil
		}
		for _, rv := range evalAsStringSlice(rawVal) {
			for _, pv := range policyVals {
				if rv == pv {
					return true, nil
				}
			}
		}
		return false, nil
	case "ForAnyValue:StringLike":
		if !present {
			return false, nil
		}
		for _, rv := range evalAsStringSlice(rawVal) {
			for _, pv := range policyVals {
				if evalWildcardMatch(pv, rv) {
					return true, nil
				}
			}
		}
		return false, nil
	case "ForAnyValue:StringNotEquals":
		if !present {
			return false, nil
		}
		reqVals := evalAsStringSlice(rawVal)
		if len(reqVals) == 0 {
			return false, nil
		}
		for _, rv := range reqVals {
			diffAll := true
			for _, pv := range policyVals {
				if rv == pv {
					diffAll = false
					break
				}
			}
			if diffAll {
				return true, nil
			}
		}
		return false, nil
	default:
		return false, fmt.Errorf("unsupported IAM condition operator: %s", operator)
	}
}
