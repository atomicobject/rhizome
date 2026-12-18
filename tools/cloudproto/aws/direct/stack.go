package direct

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/aws/direct/eif"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudformation"
	cfntypes "github.com/aws/aws-sdk-go-v2/service/cloudformation/types"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"
	smithyhttp "github.com/aws/smithy-go/transport/http"
)

func formatMempoolSpec(mib int) string {
	return strconv.Itoa(mib) + "M@0"
}

func awsErrorCode(err error) string {
	var apiErr smithy.APIError
	if errors.As(err, &apiErr) {
		return apiErr.ErrorCode()
	}
	return ""
}

func awsHTTPStatus(err error) int {
	var respErr *smithyhttp.ResponseError
	if errors.As(err, &respErr) && respErr.Response != nil {
		return respErr.Response.StatusCode
	}
	return 0
}

func sleepContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

type bootstrapDigests struct {
	fcSHA                 string
	relaySHA              string
	hostAgentSHA          string
	nitrostreamSHA        string
	nitrostreamCASHA256   string
	nitrostreamCertSHA256 string
	nitrostreamKeySHA256  string
}

func (d *Direct) uploadBootstrapObjects(ctx context.Context, pf PreflightResult) (bootstrapDigests, error) {
	hostAgentBytes, err := os.ReadFile(d.hostAgentBin)
	if err != nil {
		return bootstrapDigests{}, newErr(ErrDirect, err, "read hostagent binary: %v", err)
	}
	hostAgentSHA := eif.SHA256Bytes(hostAgentBytes)

	fcBytes, err := os.ReadFile(d.firecrackerTarball)
	if err != nil {
		return bootstrapDigests{}, newErr(ErrDirect, err, "read Firecracker tarball: %v", err)
	}
	fcSHA := eif.SHA256Bytes(fcBytes)

	relayBytes, err := os.ReadFile(d.artifacts.Relay)
	if err != nil {
		return bootstrapDigests{}, newErr(ErrDirect, err, "read relay binary: %v", err)
	}
	relaySHA := d.artifacts.RelaySHA256

	digests := bootstrapDigests{
		fcSHA:        fcSHA,
		relaySHA:     relaySHA,
		hostAgentSHA: hostAgentSHA,
	}

	var nitrostreamBytes []byte
	if d.nitrostreamBin != "" {
		if err := eif.ValidateStaticARM64ELF(d.nitrostreamBin, "nitrostream"); err != nil {
			return bootstrapDigests{}, newErr(ErrPreflight, err, "%s", err.Error())
		}
		nitrostreamBytes, err = os.ReadFile(d.nitrostreamBin)
		if err != nil {
			return bootstrapDigests{}, newErr(ErrDirect, err, "read nitrostream binary: %v", err)
		}
		digests.nitrostreamSHA = eif.SHA256Bytes(nitrostreamBytes)
	}

	var tlsUploads []struct {
		key  string
		body []byte
	}
	tlsConfigured := d.nitrostreamCAPath != "" || d.nitrostreamCertPath != "" || d.nitrostreamKeyPath != ""
	if tlsConfigured {
		if d.nitrostreamBin == "" {
			return bootstrapDigests{}, newErr(ErrPreflight, nil, "WithNitrostreamTLS requires WithNitrostream")
		}
		if d.nitrostreamCAPath == "" || d.nitrostreamCertPath == "" || d.nitrostreamKeyPath == "" {
			return bootstrapDigests{}, newErr(ErrPreflight, nil, "WithNitrostreamTLS requires all three CA, host cert, and host key paths")
		}
		caBytes, err := os.ReadFile(d.nitrostreamCAPath)
		if err != nil {
			return bootstrapDigests{}, newErr(ErrDirect, err, "read nitrostream CA PEM: %v", err)
		}
		certBytes, err := os.ReadFile(d.nitrostreamCertPath)
		if err != nil {
			return bootstrapDigests{}, newErr(ErrDirect, err, "read nitrostream host cert PEM: %v", err)
		}
		keyBytes, err := os.ReadFile(d.nitrostreamKeyPath)
		if err != nil {
			return bootstrapDigests{}, newErr(ErrDirect, err, "read nitrostream host key PEM: %v", err)
		}
		digests.nitrostreamCASHA256 = eif.SHA256Bytes(caBytes)
		digests.nitrostreamCertSHA256 = eif.SHA256Bytes(certBytes)
		digests.nitrostreamKeySHA256 = eif.SHA256Bytes(keyBytes)
		tlsUploads = append(tlsUploads,
			struct {
				key  string
				body []byte
			}{d.bootstrapPrefix + "/tls/ca.pem", caBytes},
			struct {
				key  string
				body []byte
			}{d.bootstrapPrefix + "/tls/host.pem", certBytes},
			struct {
				key  string
				body []byte
			}{d.bootstrapPrefix + "/tls/host-key.pem", keyBytes},
		)
	}

	manifest := map[string]any{
		"run":                    d.run,
		"firecracker_version":    eif.FirecrackerVersion,
		"firecracker_tgz_sha256": fcSHA,
		"relay_sha256":           relaySHA,
		"host_agent_sha256":      hostAgentSHA,
		"guest_kernel_version":   pf.GuestKernelVersion,
		"mempool_spec":           pf.MempoolSpec,
		"require_cpu_overcommit": d.cpuOvercommit,
	}
	if digests.nitrostreamSHA != "" {
		manifest["nitrostream_sha256"] = digests.nitrostreamSHA
	}
	manifestBytes, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return bootstrapDigests{}, newErr(ErrDirect, err, "marshal bootstrap manifest: %v", err)
	}
	manifestBytes = append(manifestBytes, '\n')

	uploads := []struct {
		key  string
		body []byte
	}{
		{d.bootstrapPrefix + "/hostagent", hostAgentBytes},
		{d.bootstrapPrefix + "/relay", relayBytes},
		{d.bootstrapPrefix + "/firecracker-" + eif.FirecrackerVersion + "-aarch64.tgz", fcBytes},
		{d.bootstrapPrefix + "/manifest.json", manifestBytes},
	}
	if digests.nitrostreamSHA != "" {
		uploads = append(uploads, struct {
			key  string
			body []byte
		}{d.bootstrapPrefix + "/nitrostream", nitrostreamBytes})
	}
	uploads = append(uploads, tlsUploads...)
	for _, u := range uploads {
		_, err := d.s3Client.PutObject(ctx, &s3.PutObjectInput{
			Bucket: aws.String(d.bucket),
			Key:    aws.String(u.key),
			Body:   bytes.NewReader(u.body),
		})
		if err != nil {
			return bootstrapDigests{}, newErr(ErrDirect, err, "upload bootstrap object %s: %v", u.key, err)
		}
	}
	return digests, nil
}

func (d *Direct) ensureStack(ctx context.Context, pf PreflightResult, digests bootstrapDigests) (map[string]string, error) {
	userdata := RenderUserdata(UserdataParams{
		Run:                   d.run,
		Bucket:                d.bucket,
		Region:                d.region,
		BootstrapPrefix:       d.bootstrapPrefix,
		MempoolSpec:           pf.MempoolSpec,
		MinMempoolMiB:         d.guestMemMiB + ControlPageMiB + VsockDMBMiB,
		FirecrackerVersion:    pf.FirecrackerVersion,
		FirecrackerTgzSHA256:  digests.fcSHA,
		RelaySHA256:           digests.relaySHA,
		HostAgentSHA256:       digests.hostAgentSHA,
		NitrostreamSHA256:     digests.nitrostreamSHA,
		NitrostreamPort:       d.nitrostreamPort,
		NitrostreamCASHA256:   digests.nitrostreamCASHA256,
		NitrostreamCertSHA256: digests.nitrostreamCertSHA256,
		NitrostreamKeySHA256:  digests.nitrostreamKeySHA256,
		RequireOvercommit:     d.cpuOvercommit,
	})
	templateBody, err := RenderStackTemplate(userdata)
	if err != nil {
		return nil, err
	}
	params := []cfntypes.Parameter{
		{ParameterKey: aws.String("RunId"), ParameterValue: aws.String(d.run)},
		{ParameterKey: aws.String("BucketName"), ParameterValue: aws.String(d.bucket)},
		{ParameterKey: aws.String("HostSubnetId"), ParameterValue: aws.String(d.network.HostSubnet)},
		{ParameterKey: aws.String("SecurityGroupId"), ParameterValue: aws.String(d.network.SecurityGroup)},
		{ParameterKey: aws.String("HostAmiId"), ParameterValue: aws.String(pf.HostAMIID)},
		{ParameterKey: aws.String("InstanceType"), ParameterValue: aws.String(pf.InstanceType)},
		{ParameterKey: aws.String("BootstrapPrefix"), ParameterValue: aws.String(d.bootstrapRootPrefix)},
	}
	tags := []cfntypes.Tag{
		{Key: aws.String("RunId"), Value: aws.String(d.run)},
		{Key: aws.String("RhizomeComponent"), Value: aws.String("direct")},
	}

	existing, err := d.describeStackOrNone(ctx)
	if err != nil {
		return nil, err
	}
	var stack *cfntypes.Stack
	switch {
	case existing == nil:
		_, err := d.cfnClient.CreateStack(ctx, &cloudformation.CreateStackInput{
			StackName:    aws.String(d.stackName),
			TemplateBody: aws.String(templateBody),
			Parameters:   params,
			Capabilities: []cfntypes.Capability{cfntypes.CapabilityCapabilityNamedIam},
			OnFailure:    cfntypes.OnFailureDelete,
			Tags:         tags,
		})
		if err != nil {
			return nil, newErr(ErrDirect, err, "CreateStack %s failed: %v", d.stackName, err)
		}
		stack, err = d.waitForStack(ctx, map[string]bool{"CREATE_COMPLETE": true})
		if err != nil {
			return nil, err
		}
	case existing.StackStatus == cfntypes.StackStatusCreateComplete || existing.StackStatus == cfntypes.StackStatusUpdateComplete:
		stack = existing
	case existing.StackStatus == cfntypes.StackStatusCreateInProgress || existing.StackStatus == cfntypes.StackStatusUpdateInProgress:
		stack, err = d.waitForStack(ctx, map[string]bool{"CREATE_COMPLETE": true, "UPDATE_COMPLETE": true})
		if err != nil {
			return nil, err
		}
	default:
		return nil, newErr(ErrDirect, nil, "CloudFormation stack %s is in unexpected state %q", d.stackName, existing.StackStatus)
	}

	outputs := make(map[string]string, len(stack.Outputs))
	for _, o := range stack.Outputs {
		if o.OutputKey != nil && o.OutputValue != nil {
			outputs[*o.OutputKey] = *o.OutputValue
		}
	}
	return outputs, nil
}

func (d *Direct) describeStackOrNone(ctx context.Context) (*cfntypes.Stack, error) {
	out, err := d.cfnClient.DescribeStacks(ctx, &cloudformation.DescribeStacksInput{
		StackName: aws.String(d.stackName),
	})
	if err != nil {
		if awsErrorCode(err) == "ValidationError" && strings.Contains(err.Error(), "does not exist") {
			return nil, nil
		}
		return nil, err
	}
	if len(out.Stacks) == 0 {
		return nil, nil
	}
	stack := &out.Stacks[0]
	tags := make(map[string]string, len(stack.Tags))
	for _, t := range stack.Tags {
		tags[aws.ToString(t.Key)] = aws.ToString(t.Value)
	}
	if aws.ToString(stack.StackName) != d.stackName || tags["RunId"] != d.run {
		return nil, newErr(ErrDirect, nil, "direct stack ownership mismatch")
	}
	return stack, nil
}

func (d *Direct) waitForStack(ctx context.Context, targets map[string]bool) (*cfntypes.Stack, error) {
	deadline := time.Now().Add(d.stackTimeout)
	for {
		stack, err := d.describeStackOrNone(ctx)
		if err != nil {
			return nil, err
		}
		if stack == nil {
			if targets["DELETE_COMPLETE"] {
				return &cfntypes.Stack{}, nil
			}
			return nil, newErr(ErrDirect, nil, "stack %s disappeared while waiting", d.stackName)
		}
		status := string(stack.StackStatus)
		if targets[status] {
			return stack, nil
		}
		if strings.HasSuffix(status, "_FAILED") || strings.Contains(status, "ROLLBACK") {
			return nil, newErr(ErrDirect, nil, "CloudFormation stack %s entered %s: %s", d.stackName, status, aws.ToString(stack.StackStatusReason))
		}
		if time.Now().After(deadline) {
			return nil, newErr(ErrDirect, nil, "timed out waiting for stack %s (last status %s)", d.stackName, status)
		}
		if err := sleepContext(ctx, d.pollInterval); err != nil {
			return nil, err
		}
	}
}

func (d *Direct) deleteRunS3Objects(ctx context.Context) ([]string, error) {
	prefix := d.bootstrapRootPrefix + "/"
	var keys []string
	var contToken *string
	for {
		out, err := d.s3Client.ListObjectsV2(ctx, &s3.ListObjectsV2Input{
			Bucket:            aws.String(d.bucket),
			Prefix:            aws.String(prefix),
			ContinuationToken: contToken,
		})
		if err != nil {
			if awsErrorCode(err) == "NoSuchBucket" {
				return nil, nil
			}
			return nil, err
		}
		for _, obj := range out.Contents {
			k := aws.ToString(obj.Key)
			if strings.HasPrefix(k, prefix) {
				keys = append(keys, k)
			}
		}
		if !aws.ToBool(out.IsTruncated) {
			break
		}
		contToken = out.NextContinuationToken
	}

	var residual []string
	for idx := 0; idx < len(keys); idx += 1000 {
		end := idx + 1000
		if end > len(keys) {
			end = len(keys)
		}
		batch := make([]s3types.ObjectIdentifier, 0, end-idx)
		for _, k := range keys[idx:end] {
			batch = append(batch, s3types.ObjectIdentifier{Key: aws.String(k)})
		}
		out, err := d.s3Client.DeleteObjects(ctx, &s3.DeleteObjectsInput{
			Bucket: aws.String(d.bucket),
			Delete: &s3types.Delete{Objects: batch},
		})
		if err != nil {
			return nil, err
		}
		for _, e := range out.Errors {
			residual = append(residual, fmt.Sprintf("s3://%s/%s: %s", d.bucket, aws.ToString(e.Key), aws.ToString(e.Message)))
		}
	}
	return residual, nil
}
