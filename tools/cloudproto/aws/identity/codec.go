package identity

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/verifiedpermissions"
	avptypes "github.com/aws/aws-sdk-go-v2/service/verifiedpermissions/types"
	"github.com/aws/smithy-go"
	smithyhttp "github.com/aws/smithy-go/transport/http"
)

func parseAndVerifyLambdaReply(
	raw []byte,
	expectedPrincipal, expectedAction, expectedResource, expectedCorrelationID string,
) (bool, error) {
	if len(raw) == 0 || len(raw) > MaxLambdaReplyBytes {
		return false, permErr("authorizer reply outside size bounds")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	tok, err := dec.Token()
	if err != nil {
		return false, permErr("malformed authorizer reply")
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return false, permErr("authorizer reply must be a JSON object")
	}

	seen := make(map[string]bool, 5)
	var principal, action, resource, correlationID string
	var allow bool

	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return false, permErr("malformed authorizer reply")
		}
		key, ok := keyTok.(string)
		if !ok {
			return false, permErr("malformed authorizer reply")
		}
		if seen[key] {
			return false, permErr("duplicate JSON key in authorizer reply")
		}
		seen[key] = true

		valTok, err := dec.Token()
		if err != nil {
			return false, permErr("malformed authorizer reply")
		}
		if _, isDelim := valTok.(json.Delim); isDelim {
			if key == "allow" {
				return false, permErr("authorizer allow field must be boolean")
			}
			return false, permErr("malformed authorizer reply")
		}

		switch key {
		case "allow":
			b, ok := valTok.(bool)
			if !ok {
				return false, permErr("authorizer allow field must be boolean")
			}
			allow = b
		case "principal":
			s, ok := valTok.(string)
			if !ok {
				return false, permErr("authorizer reply correlation mismatch")
			}
			principal = s
		case "action":
			s, ok := valTok.(string)
			if !ok {
				return false, permErr("authorizer reply correlation mismatch")
			}
			action = s
		case "resource":
			s, ok := valTok.(string)
			if !ok {
				return false, permErr("authorizer reply correlation mismatch")
			}
			resource = s
		case "correlation_id":
			s, ok := valTok.(string)
			if !ok {
				return false, permErr("authorizer reply correlation mismatch")
			}
			correlationID = s
		default:
			return false, permErr("unexpected fields in authorizer reply")
		}
	}

	endTok, err := dec.Token()
	if err != nil {
		return false, permErr("malformed authorizer reply")
	}
	if delim, ok := endTok.(json.Delim); !ok || delim != '}' {
		return false, permErr("malformed authorizer reply")
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return false, permErr("malformed authorizer reply")
	}
	if len(seen) != 5 {
		return false, permErr("unexpected fields in authorizer reply")
	}
	if principal != expectedPrincipal ||
		action != expectedAction ||
		resource != expectedResource ||
		correlationID != expectedCorrelationID {
		return false, permErr("authorizer reply correlation mismatch")
	}
	return allow, nil
}

func verifyAVPTokenDecision(
	out *verifiedpermissions.IsAuthorizedWithTokenOutput,
	expectedUserPoolID, expectedSub string,
) error {
	if out == nil {
		return permErr("invalid Verified Permissions response")
	}
	if out.Decision != avptypes.DecisionAllow {
		return permErr("Verified Permissions denied request")
	}
	if len(out.Errors) > 0 {
		return permErr("Verified Permissions returned evaluation errors")
	}
	if len(out.DeterminingPolicies) == 0 {
		return permErr("Verified Permissions returned no determining policy")
	}
	if out.Principal == nil {
		return permErr("Verified Permissions response missing principal")
	}
	if aws.ToString(out.Principal.EntityType) != EntityTypeUser {
		return permErr("Verified Permissions principal entityType mismatch")
	}
	poolID, sub, err := ValidatePrincipalID(aws.ToString(out.Principal.EntityId))
	if err != nil {
		return permErr("Verified Permissions principal entityId invalid")
	}
	if poolID != expectedUserPoolID || sub != expectedSub {
		return permErr("Verified Permissions principal mismatch between token and authorizer")
	}
	return nil
}

func verifyAVPTokenDenial(
	out *verifiedpermissions.IsAuthorizedWithTokenOutput,
	expectedUserPoolID, expectedSub, expectedForbidPolicyID string,
) (bool, string, error) {
	if out == nil {
		return false, "", &RevocationProofError{Reason: "invalid Verified Permissions response"}
	}
	if len(out.Errors) > 0 {
		return false, "", &RevocationProofError{Reason: "Verified Permissions returned evaluation errors"}
	}
	if out.Principal == nil {
		return false, "", &RevocationProofError{Reason: "Verified Permissions response missing principal"}
	}
	if aws.ToString(out.Principal.EntityType) != EntityTypeUser {
		return false, "", &RevocationProofError{Reason: "Verified Permissions principal entityType mismatch"}
	}
	poolID, sub, err := ValidatePrincipalID(aws.ToString(out.Principal.EntityId))
	if err != nil {
		return false, "", &RevocationProofError{Reason: "Verified Permissions principal entityId invalid"}
	}
	if poolID != expectedUserPoolID || sub != expectedSub {
		return false, "", &RevocationProofError{Reason: "Verified Permissions principal mismatch"}
	}
	determiningIDs := make(map[string]struct{}, len(out.DeterminingPolicies))
	for _, item := range out.DeterminingPolicies {
		pid := aws.ToString(item.PolicyId)
		if pid == "" {
			return false, "", &RevocationProofError{Reason: "Verified Permissions determiningPolicies malformed"}
		}
		determiningIDs[pid] = struct{}{}
	}
	if out.Decision == avptypes.DecisionAllow {
		return false, "Verified Permissions continued to allow revoked token", nil
	}
	if out.Decision != avptypes.DecisionDeny {
		return false, "", &RevocationProofError{Reason: "Verified Permissions returned indeterminate decision"}
	}
	if _, ok := determiningIDs[expectedForbidPolicyID]; !ok {
		return false, "Verified Permissions denial did not cite revoke forbid policy", nil
	}
	return true, "", nil
}

func parseAssumeRoleTrustPolicy(doc, accountID string) bool {
	if doc == "" {
		return false
	}
	unescaped, err := url.PathUnescape(doc)
	if err != nil {
		return false
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(unescaped), &parsed); err != nil {
		return false
	}
	rawStmts, ok := parsed["Statement"]
	if !ok {
		return false
	}
	var stmts []map[string]any
	switch v := rawStmts.(type) {
	case map[string]any:
		stmts = []map[string]any{v}
	case []any:
		for _, item := range v {
			m, ok := item.(map[string]any)
			if !ok {
				return false
			}
			stmts = append(stmts, m)
		}
	default:
		return false
	}
	if len(stmts) == 0 {
		return false
	}
	for _, stmt := range stmts {
		if stmt["Effect"] != "Allow" {
			return false
		}
		principal, ok := stmt["Principal"].(map[string]any)
		if !ok || len(principal) != 1 || principal["Service"] != "lambda.amazonaws.com" {
			return false
		}
		cond, ok := stmt["Condition"].(map[string]any)
		if !ok {
			return false
		}
		strEq, ok := cond["StringEquals"].(map[string]any)
		if !ok || strEq["aws:SourceAccount"] != accountID {
			return false
		}
	}
	return true
}

func awsErrorCode(err error) string {
	var apiErr smithy.APIError
	if errors.As(err, &apiErr) {
		return apiErr.ErrorCode()
	}
	return ""
}

func awsErrorMessage(err error) string {
	var apiErr smithy.APIError
	if errors.As(err, &apiErr) {
		return apiErr.ErrorMessage()
	}
	return ""
}

func isNotFoundS3Error(err error) bool {
	switch awsErrorCode(err) {
	case "NoSuchKey", "NoSuchBucket", "404", "NotFound":
		return true
	}
	var respErr *smithyhttp.ResponseError
	return errors.As(err, &respErr) && respErr.HTTPStatusCode() == http.StatusNotFound
}

func isTimeoutError(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout()
}
