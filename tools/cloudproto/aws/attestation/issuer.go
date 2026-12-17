package attestation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudformation"
	cftypes "github.com/aws/aws-sdk-go-v2/service/cloudformation/types"
)

const (
	defaultIssuerRegion      = "us-east-1"
	defaultIssuerPollDelay   = 3 * time.Second
	defaultIssuerWaitTimeout = 5 * time.Minute
	issuerStackTimeoutMins   = 5
)

var operatorPrincipalRe = regexp.MustCompile(`^arn:aws:(?:sts::[0-9]{12}:assumed-role|iam::[0-9]{12}:user)/[A-Za-z0-9_+=,.@/-]+$`)

// CloudFormationAPI is the minimal AWS CloudFormation interface required to provision an issuer role.
// *cloudformation.Client satisfies this interface directly.
type CloudFormationAPI interface {
	CreateStack(ctx context.Context, params *cloudformation.CreateStackInput, optFns ...func(*cloudformation.Options)) (*cloudformation.CreateStackOutput, error)
	DescribeStacks(ctx context.Context, params *cloudformation.DescribeStacksInput, optFns ...func(*cloudformation.Options)) (*cloudformation.DescribeStacksOutput, error)
}

type CloudFormationTemplate struct {
	Resources map[string]CFNResource `json:"Resources"`
	Outputs   map[string]CFNOutput   `json:"Outputs"`
}

type CFNResource struct {
	Type       string         `json:"Type"`
	Properties map[string]any `json:"Properties"`
}

type CFNOutput struct {
	Value any `json:"Value"`
}

type IssuerRoleOptions struct {
	Region      string
	PollDelay   time.Duration
	WaitTimeout time.Duration
}

// IssuerTemplate builds the per-run CloudFormation template provisioning a bounded issuer role in us-east-1.
func IssuerTemplate(run, principal string) (CloudFormationTemplate, error) {
	return IssuerTemplateForRegion(run, principal, defaultIssuerRegion)
}

// IssuerTemplateForRegion builds the per-run CloudFormation template for a specific AWS region.
func IssuerTemplateForRegion(run, principal, region string) (CloudFormationTemplate, error) {
	if err := ValidateRunID(run); err != nil {
		return CloudFormationTemplate{}, errors.New("invalid run ID")
	}
	if !operatorPrincipalRe.MatchString(principal) {
		return CloudFormationTemplate{}, errors.New("unsupported operator principal")
	}
	if err := ValidateRegion(region); err != nil {
		return CloudFormationTemplate{}, err
	}

	accountID := strings.Split(principal, ":")[4]
	boundary, err := IssuerPermissionsBoundary(accountID, region, run, "aws")
	if err != nil {
		return CloudFormationTemplate{}, err
	}
	trust, err := IssuerTrustPolicy(principal, "")
	if err != nil {
		return CloudFormationTemplate{}, err
	}
	name := run + "-issuer"

	return CloudFormationTemplate{
		Resources: map[string]CFNResource{
			"Boundary": {
				Type: "AWS::IAM::ManagedPolicy",
				Properties: map[string]any{
					"ManagedPolicyName": name,
					"PolicyDocument":    boundary,
				},
			},
			"Issuer": {
				Type: "AWS::IAM::Role",
				Properties: map[string]any{
					"RoleName":                 name,
					"Tags":                     []map[string]string{{"Key": "RunId", "Value": run}},
					"AssumeRolePolicyDocument": trust,
					"PermissionsBoundary":      map[string]string{"Ref": "Boundary"},
				},
			},
		},
		Outputs: map[string]CFNOutput{
			"IssuerArn": {
				Value: map[string][]string{"Fn::GetAtt": {"Issuer", "Arn"}},
			},
		},
	}, nil
}

// CreateIssuerRole deploys the per-run CloudFormation issuer role stack and returns the resulting role ARN.
func CreateIssuerRole(
	ctx context.Context,
	client CloudFormationAPI,
	run, principal string,
	opts *IssuerRoleOptions,
) (string, error) {
	if client == nil {
		return "", errors.New("cloudformation client is required")
	}
	region := defaultIssuerRegion
	pollDelay := defaultIssuerPollDelay
	waitTimeout := defaultIssuerWaitTimeout
	if opts != nil {
		if opts.Region != "" {
			region = opts.Region
		}
		if opts.PollDelay > 0 {
			pollDelay = opts.PollDelay
		}
		if opts.WaitTimeout > 0 {
			waitTimeout = opts.WaitTimeout
		}
	}

	tmpl, err := IssuerTemplateForRegion(run, principal, region)
	if err != nil {
		return "", err
	}
	body, err := json.Marshal(tmpl)
	if err != nil {
		return "", fmt.Errorf("marshal issuer template: %w", err)
	}

	name := run + "-issuer"
	created, err := client.CreateStack(ctx, &cloudformation.CreateStackInput{
		StackName:          aws.String(name),
		TemplateBody:       aws.String(string(body)),
		Capabilities:       []cftypes.Capability{cftypes.CapabilityCapabilityNamedIam},
		ClientRequestToken: aws.String(name),
		Tags:               []cftypes.Tag{{Key: aws.String("RunId"), Value: aws.String(run)}},
		TimeoutInMinutes:   aws.Int32(issuerStackTimeoutMins),
		OnFailure:          cftypes.OnFailureDelete,
	})
	if err != nil {
		return "", err
	}
	if created == nil || created.StackId == nil || *created.StackId == "" {
		return "", newVaultKeyError("CloudFormation CreateStack returned empty StackId")
	}
	stackID := *created.StackId

	waiter := cloudformation.NewStackCreateCompleteWaiter(client, func(o *cloudformation.StackCreateCompleteWaiterOptions) {
		o.MinDelay = pollDelay
		o.MaxDelay = pollDelay
	})
	if err := waiter.Wait(ctx, &cloudformation.DescribeStacksInput{StackName: aws.String(stackID)}, waitTimeout); err != nil {
		return "", err
	}

	described, err := client.DescribeStacks(ctx, &cloudformation.DescribeStacksInput{StackName: aws.String(stackID)})
	if err != nil {
		return "", err
	}
	if described == nil || len(described.Stacks) == 0 {
		return "", newVaultKeyError("CloudFormation DescribeStacks returned no stacks")
	}
	for _, out := range described.Stacks[0].Outputs {
		if aws.ToString(out.OutputKey) == "IssuerArn" {
			arn := aws.ToString(out.OutputValue)
			if _, err := ValidateRoleARN(arn); err != nil {
				return "", &VaultKeyError{Msg: fmt.Sprintf("CloudFormation IssuerArn output invalid: %v", err), Err: err}
			}
			return arn, nil
		}
	}
	return "", newVaultKeyError("CloudFormation stack missing IssuerArn output")
}
