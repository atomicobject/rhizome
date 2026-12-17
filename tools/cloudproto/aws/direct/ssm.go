package direct

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/aws/direct/hostagent"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
)

func shellQuote(s string) string {
	if s == "" {
		return "''"
	}
	safe := true
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-' || c == '.' || c == '/' || c == ':') {
			safe = false
			break
		}
	}
	if safe {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func (d *Direct) buildStartCommand(handle string, prep PreparedVaultRecord) string {
	oc := "0"
	if d.cpuOvercommit {
		oc = "1"
	}
	return strings.Join([]string{
		HostAgentRemotePath,
		"start",
		"--handle", shellQuote(handle),
		"--vault", shellQuote(prep.Vault),
		"--issuer", shellQuote(prep.IssuerHex),
		"--eif-s3-key", shellQuote(prep.EIFS3Key),
		"--eif-sha256", shellQuote(prep.EIFSHA256),
		"--mem-mib", strconv.Itoa(prep.MemSizeMiB),
		"--vcpu-count", strconv.Itoa(prep.VCPUCount),
		"--cpu-overcommit", oc,
		"--bucket", shellQuote(d.bucket),
		"--region", shellQuote(d.region),
	}, " ")
}

func (d *Direct) buildStartPooledCommand(handle string, prep PreparedPoolRecord) string {
	oc := "0"
	if d.cpuOvercommit {
		oc = "1"
	}
	return strings.Join([]string{
		HostAgentRemotePath,
		"start-pooled",
		"--handle", shellQuote(handle),
		"--eif-s3-key", shellQuote(prep.EIFS3Key),
		"--eif-sha256", shellQuote(prep.EIFSHA256),
		"--mem-mib", strconv.Itoa(prep.MemSizeMiB),
		"--vcpu-count", strconv.Itoa(prep.VCPUCount),
		"--cpu-overcommit", oc,
		"--bucket", shellQuote(d.bucket),
		"--region", shellQuote(d.region),
	}, " ")
}

func buildStopCommand(handle string) string {
	return HostAgentRemotePath + " stop --handle " + shellQuote(handle)
}

func buildHealthCommand(handle string) string {
	return HostAgentRemotePath + " health --handle " + shellQuote(handle)
}

type ssmCommandResult struct {
	Status       string
	ResponseCode int32
	Stdout       string
	Stderr       string
	Parsed       map[string]any
}

func (d *Direct) runSSMCommand(ctx context.Context, instanceID, command string) (ssmCommandResult, error) {
	timeoutSec := int32(d.ssmTimeout / time.Second)
	if timeoutSec < 30 {
		timeoutSec = 30
	}
	sendOut, err := d.ssmClient.SendCommand(ctx, &ssm.SendCommandInput{
		InstanceIds:    []string{instanceID},
		DocumentName:   aws.String("AWS-RunShellScript"),
		Parameters:     map[string][]string{"commands": {command}},
		TimeoutSeconds: aws.Int32(timeoutSec),
	})
	if err != nil {
		return ssmCommandResult{}, newErr(ErrDirect, err, "SSM SendCommand failed on %s: %v", instanceID, err)
	}
	cmdID := ""
	if sendOut.Command != nil {
		cmdID = aws.ToString(sendOut.Command.CommandId)
	}
	deadline := time.Now().Add(d.ssmTimeout)
	for {
		inv, err := d.ssmClient.GetCommandInvocation(ctx, &ssm.GetCommandInvocationInput{
			CommandId:  aws.String(cmdID),
			InstanceId: aws.String(instanceID),
		})
		if err != nil {
			if awsErrorCode(err) == "InvocationDoesNotExist" {
				if time.Now().After(deadline) {
					return ssmCommandResult{}, newErr(ErrDirect, err, "SSM command %s timed out waiting for invocation", cmdID)
				}
				if sErr := sleepContext(ctx, d.pollInterval); sErr != nil {
					return ssmCommandResult{}, sErr
				}
				continue
			}
			return ssmCommandResult{}, newErr(ErrDirect, err, "SSM GetCommandInvocation failed on %s: %v", instanceID, err)
		}

		status := string(inv.Status)
		if status == "Pending" || status == "InProgress" || status == "Delayed" {
			if time.Now().After(deadline) {
				return ssmCommandResult{}, newErr(ErrDirect, nil, "SSM command %s on %s timed out (%s)", cmdID, instanceID, status)
			}
			if sErr := sleepContext(ctx, d.pollInterval); sErr != nil {
				return ssmCommandResult{}, sErr
			}
			continue
		}

		stdout := strings.TrimSpace(aws.ToString(inv.StandardOutputContent))
		stderr := strings.TrimSpace(aws.ToString(inv.StandardErrorContent))
		parsed := make(map[string]any)
		if stdout != "" {
			if json.Unmarshal([]byte(stdout), &parsed) != nil {
				lines := strings.Split(stdout, "\n")
				lastLine := lines[len(lines)-1]
				_ = json.Unmarshal([]byte(lastLine), &parsed)
			}
		}
		return ssmCommandResult{
			Status:       status,
			ResponseCode: inv.ResponseCode,
			Stdout:       stdout,
			Stderr:       stderr,
			Parsed:       parsed,
		}, nil
	}
}

func ssmFailureError(instanceID string, res ssmCommandResult) error {
	errMsg := ""
	if v, ok := res.Parsed["error"].(string); ok && v != "" {
		errMsg = v
	} else if res.Stderr != "" {
		errMsg = res.Stderr
	} else if res.Stdout != "" {
		errMsg = res.Stdout
	} else {
		errMsg = "SSM status " + res.Status
	}
	return newErr(ErrDirect, nil, "SSM command failed on %s: %s", instanceID, errMsg)
}

func (d *Direct) runSSMJSON(ctx context.Context, instanceID, command string) (map[string]any, error) {
	res, err := d.runSSMCommand(ctx, instanceID, command)
	if err != nil {
		return nil, err
	}
	if res.Status != "Success" {
		return nil, ssmFailureError(instanceID, res)
	}
	return res.Parsed, nil
}

// confirmedPreBootStartFailure returns true only on positive, unambiguous
// hostagent -> SSM evidence that no Firecracker process started for handle.
func confirmedPreBootStartFailure(res ssmCommandResult, expectedHandle string) bool {
	if res.Status != "Failed" || res.ResponseCode != 1 || expectedHandle == "" || res.Stdout == "" {
		return false
	}
	fields, ok := decodeStrictFlatJSONObject(res.Stdout)
	if !ok || len(fields) != 4 {
		return false
	}
	okVal, hasOK := fields["ok"].(bool)
	handleVal, hasHandle := fields["handle"].(string)
	errStage, hasErr := fields["error"].(string)
	fcStarted, hasFC := fields["firecracker_started"].(bool)
	if !hasOK || okVal {
		return false
	}
	if !hasHandle || handleVal != expectedHandle {
		return false
	}
	if !hasFC || fcStarted {
		return false
	}
	if !hasErr || !hostagent.IsPreBootStartStage(errStage) {
		return false
	}
	return true
}

// confirmedStopSuccess returns true only on positive, unambiguous
// hostagent -> SSM evidence that handle stopped cleanly.
func confirmedStopSuccess(res ssmCommandResult, expectedHandle string) bool {
	if res.Status != "Success" || res.ResponseCode != 0 || expectedHandle == "" || res.Stdout == "" {
		return false
	}
	fields, ok := decodeStrictFlatJSONObject(res.Stdout)
	if !ok || len(fields) != 2 {
		return false
	}
	okVal, hasOK := fields["ok"].(bool)
	handleVal, hasHandle := fields["handle"].(string)
	if !hasOK || !okVal {
		return false
	}
	if !hasHandle || handleVal != expectedHandle {
		return false
	}
	return true
}

func decodeStrictFlatJSONObject(raw string) (map[string]any, bool) {
	dec := json.NewDecoder(strings.NewReader(raw))
	tok, err := dec.Token()
	if err != nil {
		return nil, false
	}
	delim, ok := tok.(json.Delim)
	if !ok || delim != '{' {
		return nil, false
	}
	out := make(map[string]any, 4)
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return nil, false
		}
		key, ok := keyTok.(string)
		if !ok {
			return nil, false
		}
		if _, dup := out[key]; dup {
			return nil, false
		}
		valTok, err := dec.Token()
		if err != nil {
			return nil, false
		}
		if _, isDelim := valTok.(json.Delim); isDelim {
			return nil, false
		}
		out[key] = valTok
	}
	endTok, err := dec.Token()
	if err != nil {
		return nil, false
	}
	if endDelim, ok := endTok.(json.Delim); !ok || endDelim != '}' {
		return nil, false
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, false
	}
	return out, true
}
