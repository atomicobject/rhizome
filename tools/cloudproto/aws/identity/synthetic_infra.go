package identity

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"slices"
	"strconv"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudformation"
	cfntypes "github.com/aws/aws-sdk-go-v2/service/cloudformation/types"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	iamtypes "github.com/aws/aws-sdk-go-v2/service/iam/types"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/sts"
)

type syntheticSTS struct{ env *SyntheticEnv }

func (s *syntheticSTS) GetCallerIdentity(_ context.Context, _ *sts.GetCallerIdentityInput, _ ...func(*sts.Options)) (*sts.GetCallerIdentityOutput, error) {
	s.env.mu.Lock()
	account := s.env.AccountID
	s.env.mu.Unlock()
	return &sts.GetCallerIdentityOutput{
		UserId:  aws.String("AIDATESTUSER000000001"),
		Account: aws.String(account),
		Arn:     aws.String(fmt.Sprintf("arn:aws:iam::%s:user/synthetic-operator", account)),
	}, nil
}

type syntheticS3 struct{ env *SyntheticEnv }

func (s *syntheticS3) PutObject(_ context.Context, in *s3.PutObjectInput, _ ...func(*s3.Options)) (*s3.PutObjectOutput, error) {
	body, err := io.ReadAll(in.Body)
	if err != nil {
		return nil, err
	}
	s.env.mu.Lock()
	defer s.env.mu.Unlock()
	if aws.ToString(in.ExpectedBucketOwner) != s.env.AccountID {
		return nil, &SyntheticAPIError{Code: "AccessDenied", Message: "Bucket owner mismatch"}
	}
	s.env.S3Objects[S3ObjectKey{Bucket: aws.ToString(in.Bucket), Key: aws.ToString(in.Key)}] = SyntheticS3Object{
		Body:        body,
		Tagging:     aws.ToString(in.Tagging),
		ContentType: aws.ToString(in.ContentType),
	}
	return &s3.PutObjectOutput{ETag: aws.String(`"synthetic-etag"`)}, nil
}

func (s *syntheticS3) DeleteObject(_ context.Context, in *s3.DeleteObjectInput, _ ...func(*s3.Options)) (*s3.DeleteObjectOutput, error) {
	s.env.mu.Lock()
	defer s.env.mu.Unlock()
	if aws.ToString(in.ExpectedBucketOwner) != s.env.AccountID {
		return nil, &SyntheticAPIError{Code: "AccessDenied", Message: "Bucket owner mismatch"}
	}
	k := S3ObjectKey{Bucket: aws.ToString(in.Bucket), Key: aws.ToString(in.Key)}
	s.env.S3DeleteCalls = append(s.env.S3DeleteCalls, k)
	delete(s.env.S3Objects, k)
	return &s3.DeleteObjectOutput{}, nil
}

type syntheticCFN struct{ env *SyntheticEnv }

func (c *syntheticCFN) DescribeStacks(_ context.Context, in *cloudformation.DescribeStacksInput, _ ...func(*cloudformation.Options)) (*cloudformation.DescribeStacksOutput, error) {
	c.env.mu.Lock()
	defer c.env.mu.Unlock()
	name := aws.ToString(in.StackName)
	st := c.env.Stacks[name]
	if st == nil || st.Status == cfntypes.StackStatusDeleteComplete {
		return nil, &SyntheticAPIError{Code: "ValidationError", Message: fmt.Sprintf("Stack with id %s does not exist", name)}
	}
	return &cloudformation.DescribeStacksOutput{
		Stacks: []cfntypes.Stack{{
			StackName:    aws.String(st.Name),
			StackStatus:  st.Status,
			Tags:         slices.Clone(st.Tags),
			Parameters:   slices.Clone(st.Parameters),
			Capabilities: slices.Clone(st.Capabilities),
			Outputs:      slices.Clone(st.Outputs),
		}},
	}, nil
}

func (c *syntheticCFN) DescribeStackEvents(_ context.Context, in *cloudformation.DescribeStackEventsInput, _ ...func(*cloudformation.Options)) (*cloudformation.DescribeStackEventsOutput, error) {
	c.env.mu.Lock()
	defer c.env.mu.Unlock()
	return &cloudformation.DescribeStackEventsOutput{
		StackEvents: slices.Clone(c.env.StackEvents[aws.ToString(in.StackName)]),
	}, nil
}

func (c *syntheticCFN) CreateStack(_ context.Context, in *cloudformation.CreateStackInput, _ ...func(*cloudformation.Options)) (*cloudformation.CreateStackOutput, error) {
	c.env.mu.Lock()
	defer c.env.mu.Unlock()
	name := aws.ToString(in.StackName)
	recorded := SyntheticStack{
		Name:         name,
		Tags:         slices.Clone(in.Tags),
		Parameters:   slices.Clone(in.Parameters),
		Capabilities: slices.Clone(in.Capabilities),
	}
	c.env.CFNCreateCalls = append(c.env.CFNCreateCalls, recorded)
	if existing := c.env.Stacks[name]; existing != nil && existing.Status != cfntypes.StackStatusDeleteComplete {
		return nil, &SyntheticAPIError{Code: "AlreadyExistsException", Message: fmt.Sprintf("Stack [%s] already exists", name)}
	}

	var runID string
	for _, p := range in.Parameters {
		if aws.ToString(p.ParameterKey) == "RunId" {
			runID = aws.ToString(p.ParameterValue)
		}
	}
	if c.env.FailNextCreateStack {
		c.env.FailNextCreateStack = false
		c.env.Stacks[name] = &SyntheticStack{
			Name:   name,
			Status: cfntypes.StackStatusRollbackComplete,
			Tags:   slices.Clone(in.Tags),
		}
		c.env.StackEvents[name] = []cfntypes.StackEvent{{
			LogicalResourceId:    aws.String("PolicyStore"),
			ResourceStatus:       cfntypes.ResourceStatusCreateFailed,
			ResourceStatusReason: aws.String("Simulated policy store quota error"),
		}}
		return &cloudformation.CreateStackOutput{
			StackId: aws.String(fmt.Sprintf("arn:aws:cloudformation:%s:%s:stack/%s/failed", c.env.Region, c.env.AccountID, name)),
		}, nil
	}

	c.env.Stacks[name] = &SyntheticStack{
		Name:         name,
		Status:       cfntypes.StackStatusCreateComplete,
		Tags:         slices.Clone(in.Tags),
		Parameters:   slices.Clone(in.Parameters),
		Capabilities: slices.Clone(in.Capabilities),
		Outputs:      c.env.BuildStackOutputs(runID),
	}
	return &cloudformation.CreateStackOutput{
		StackId: aws.String(fmt.Sprintf("arn:aws:cloudformation:%s:%s:stack/%s/ok", c.env.Region, c.env.AccountID, name)),
	}, nil
}

func (c *syntheticCFN) UpdateStack(_ context.Context, _ *cloudformation.UpdateStackInput, _ ...func(*cloudformation.Options)) (*cloudformation.UpdateStackOutput, error) {
	return nil, &SyntheticAPIError{Code: "ValidationError", Message: "No updates are to be performed."}
}

func (c *syntheticCFN) DeleteStack(_ context.Context, in *cloudformation.DeleteStackInput, _ ...func(*cloudformation.Options)) (*cloudformation.DeleteStackOutput, error) {
	c.env.mu.Lock()
	defer c.env.mu.Unlock()
	name := aws.ToString(in.StackName)
	c.env.CFNDeleteCalls = append(c.env.CFNDeleteCalls, name)
	st := c.env.Stacks[name]
	if st == nil {
		return &cloudformation.DeleteStackOutput{}, nil
	}
	if c.env.FailNextDeleteStack {
		c.env.FailNextDeleteStack = false
		st.Status = cfntypes.StackStatusDeleteFailed
		c.env.StackEvents[name] = []cfntypes.StackEvent{{
			LogicalResourceId:    aws.String("PolicyStore"),
			ResourceStatus:       cfntypes.ResourceStatusDeleteFailed,
			ResourceStatusReason: aws.String("Simulated deletion protection failure"),
		}}
		return &cloudformation.DeleteStackOutput{}, nil
	}
	st.Status = cfntypes.StackStatusDeleteComplete
	return &cloudformation.DeleteStackOutput{}, nil
}

type syntheticIAM struct{ env *SyntheticEnv }

func (m *syntheticIAM) TagPolicy(_ context.Context, in *iam.TagPolicyInput, _ ...func(*iam.Options)) (*iam.TagPolicyOutput, error) {
	m.env.mu.Lock()
	defer m.env.mu.Unlock()
	m.env.IAMPolicyTags[aws.ToString(in.PolicyArn)] = slices.Clone(in.Tags)
	return &iam.TagPolicyOutput{}, nil
}

func (m *syntheticIAM) GetRole(_ context.Context, in *iam.GetRoleInput, _ ...func(*iam.Options)) (*iam.GetRoleOutput, error) {
	m.env.mu.Lock()
	defer m.env.mu.Unlock()
	trust := m.env.IAMTrustOverride
	if trust == nil {
		trust = map[string]any{
			"Version": "2012-10-17",
			"Statement": []map[string]any{{
				"Sid":       "AllowLambdaServiceFromAccount",
				"Effect":    "Allow",
				"Principal": map[string]any{"Service": "lambda.amazonaws.com"},
				"Action":    "sts:AssumeRole",
				"Condition": map[string]any{"StringEquals": map[string]any{"aws:SourceAccount": m.env.AccountID}},
			}},
		}
	}
	trustBytes, _ := json.Marshal(trust)
	roleName := aws.ToString(in.RoleName)
	role := &iamtypes.Role{
		RoleName:                 aws.String(roleName),
		Arn:                      aws.String(fmt.Sprintf("arn:aws:iam::%s:role/%s", m.env.AccountID, roleName)),
		AssumeRolePolicyDocument: aws.String(url.PathEscape(string(trustBytes))),
	}
	if !m.env.IAMOmitBoundary {
		role.PermissionsBoundary = &iamtypes.AttachedPermissionsBoundary{
			PermissionsBoundaryType: iamtypes.PermissionsBoundaryAttachmentTypePolicy,
			PermissionsBoundaryArn:  aws.String(m.env.BoundaryARN),
		}
	}
	return &iam.GetRoleOutput{Role: role}, nil
}

func (m *syntheticIAM) SimulatePrincipalPolicy(_ context.Context, in *iam.SimulatePrincipalPolicyInput, _ ...func(*iam.Options)) (*iam.SimulatePrincipalPolicyOutput, error) {
	m.env.mu.Lock()
	defer m.env.mu.Unlock()
	resources := in.ResourceArns
	if len(resources) == 0 {
		resources = []string{"*"}
	}
	pairs := make([]IAMSimKey, 0, len(in.ActionNames)*len(resources))
	for _, a := range in.ActionNames {
		for _, r := range resources {
			pairs = append(pairs, IAMSimKey{Action: a, Resource: r})
		}
	}
	start := 0
	if marker := aws.ToString(in.Marker); marker != "" {
		start, _ = strconv.Atoi(marker)
	}
	pageSize := m.env.IAMPageSize
	if pageSize <= 0 {
		pageSize = max(len(pairs), 1)
	}
	end := min(start+pageSize, len(pairs))
	chunk := pairs[start:end]

	results := make([]iamtypes.EvaluationResult, 0, len(chunk))
	for _, pair := range chunk {
		var decision iamtypes.PolicyEvaluationDecisionType
		if override, ok := m.env.IAMDecisionOverrides[pair]; ok {
			decision = iamtypes.PolicyEvaluationDecisionType(override)
		} else if m.env.IAMAllowedActionsOverride[pair.Action] ||
			(pair.Action == "verifiedpermissions:IsAuthorized" && pair.Resource == m.env.PolicyStoreARN) {
			decision = iamtypes.PolicyEvaluationDecisionTypeAllowed
		} else {
			decision = iamtypes.PolicyEvaluationDecisionTypeImplicitDeny
		}
		results = append(results, iamtypes.EvaluationResult{
			EvalActionName:   aws.String(pair.Action),
			EvalResourceName: aws.String(pair.Resource),
			EvalDecision:     decision,
		})
	}
	out := &iam.SimulatePrincipalPolicyOutput{
		EvaluationResults: results,
		IsTruncated:       end < len(pairs),
	}
	if out.IsTruncated {
		out.Marker = aws.String(strconv.Itoa(end))
	}
	return out, nil
}
