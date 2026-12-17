package direct

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"time"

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

func (d *Direct) runSSMJSON(ctx context.Context, instanceID, command string) (map[string]any, error) {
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
		return nil, newErr(ErrDirect, err, "SSM SendCommand failed on %s: %v", instanceID, err)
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
					return nil, newErr(ErrDirect, err, "SSM command %s timed out waiting for invocation", cmdID)
				}
				if sErr := sleepContext(ctx, d.pollInterval); sErr != nil {
					return nil, sErr
				}
				continue
			}
			return nil, newErr(ErrDirect, err, "SSM GetCommandInvocation failed on %s: %v", instanceID, err)
		}

		status := string(inv.Status)
		if status == "Pending" || status == "InProgress" || status == "Delayed" {
			if time.Now().After(deadline) {
				return nil, newErr(ErrDirect, nil, "SSM command %s on %s timed out (%s)", cmdID, instanceID, status)
			}
			if sErr := sleepContext(ctx, d.pollInterval); sErr != nil {
				return nil, sErr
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
		if status != "Success" {
			errMsg := ""
			if v, ok := parsed["error"].(string); ok && v != "" {
				errMsg = v
			} else if stderr != "" {
				errMsg = stderr
			} else if stdout != "" {
				errMsg = stdout
			} else {
				errMsg = "SSM status " + status
			}
			return nil, newErr(ErrDirect, nil, "SSM command failed on %s: %s", instanceID, errMsg)
		}
		return parsed, nil
	}
}
