package guard

import (
	"context"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudformation"
	cfntypes "github.com/aws/aws-sdk-go-v2/service/cloudformation/types"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs"
	logstypes "github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs/types"
	"github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider"
	cognitotypes "github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider/types"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/ecr"
	ecrtypes "github.com/aws/aws-sdk-go-v2/service/ecr/types"
	"github.com/aws/aws-sdk-go-v2/service/ecs"
	ecstypes "github.com/aws/aws-sdk-go-v2/service/ecs/types"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	iamtypes "github.com/aws/aws-sdk-go-v2/service/iam/types"
	"github.com/aws/aws-sdk-go-v2/service/kms"
	kmstypes "github.com/aws/aws-sdk-go-v2/service/kms/types"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	lambdatypes "github.com/aws/aws-sdk-go-v2/service/lambda/types"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/aws-sdk-go-v2/service/sts"
	"github.com/aws/aws-sdk-go-v2/service/verifiedpermissions"
	avptypes "github.com/aws/aws-sdk-go-v2/service/verifiedpermissions/types"
)

func (f *fakeAWS) GetCallerIdentity(_ context.Context, _ *sts.GetCallerIdentityInput, _ ...func(*sts.Options)) (*sts.GetCallerIdentityOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.recordLocked("sts", "get_caller_identity", "")
	return &sts.GetCallerIdentityOutput{
		Account: aws.String(f.account),
		Arn:     aws.String(fmt.Sprintf("arn:aws:sts::%s:assumed-role/test-operator/session", f.account)),
		UserId:  aws.String("AROAEXAMPLEROLE:session"),
	}, nil
}

func (f *fakeAWS) GetRole(_ context.Context, in *iam.GetRoleInput, _ ...func(*iam.Options)) (*iam.GetRoleOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	name := aws.ToString(in.RoleName)
	f.recordLocked("iam", "get_role", name)
	role := f.iamRoles[name]
	if role == nil {
		return nil, apiErr("NoSuchEntity", "Role "+name+" not found", "GetRole")
	}
	return &iam.GetRoleOutput{
		Role: &iamtypes.Role{
			RoleName:            aws.String(role.RoleName),
			Arn:                 aws.String(role.ARN),
			PermissionsBoundary: role.PermissionsBoundary,
		},
	}, nil
}

func (f *fakeAWS) ListRoles(_ context.Context, _ *iam.ListRolesInput, _ ...func(*iam.Options)) (*iam.ListRolesOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.recordLocked("iam", "list_roles", "")
	out := make([]iamtypes.Role, 0, len(f.iamRoles))
	for _, r := range f.iamRoles {
		out = append(out, iamtypes.Role{RoleName: aws.String(r.RoleName), Arn: aws.String(r.ARN)})
	}
	return &iam.ListRolesOutput{Roles: out}, nil
}

func (f *fakeAWS) ListRoleTags(_ context.Context, in *iam.ListRoleTagsInput, _ ...func(*iam.Options)) (*iam.ListRoleTagsOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	name := aws.ToString(in.RoleName)
	f.recordLocked("iam", "list_role_tags", name)
	role := f.iamRoles[name]
	if role == nil {
		return nil, apiErr("NoSuchEntity", name, "ListRoleTags")
	}
	return &iam.ListRoleTagsOutput{Tags: append([]iamtypes.Tag(nil), role.Tags...)}, nil
}

func (f *fakeAWS) ListRolePolicies(_ context.Context, in *iam.ListRolePoliciesInput, _ ...func(*iam.Options)) (*iam.ListRolePoliciesOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	name := aws.ToString(in.RoleName)
	f.recordLocked("iam", "list_role_policies", name)
	role := f.iamRoles[name]
	if role == nil {
		return nil, apiErr("NoSuchEntity", name, "ListRolePolicies")
	}
	names := make([]string, 0, len(role.InlinePolicies))
	for p := range role.InlinePolicies {
		names = append(names, p)
	}
	return &iam.ListRolePoliciesOutput{PolicyNames: names}, nil
}

func (f *fakeAWS) DeleteRolePolicy(_ context.Context, in *iam.DeleteRolePolicyInput, _ ...func(*iam.Options)) (*iam.DeleteRolePolicyOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	name := aws.ToString(in.RoleName)
	f.recordLocked("iam", "delete_role_policy", name)
	role := f.iamRoles[name]
	if role == nil {
		return nil, apiErr("NoSuchEntity", name, "DeleteRolePolicy")
	}
	delete(role.InlinePolicies, aws.ToString(in.PolicyName))
	return &iam.DeleteRolePolicyOutput{}, nil
}

func (f *fakeAWS) ListAttachedRolePolicies(_ context.Context, in *iam.ListAttachedRolePoliciesInput, _ ...func(*iam.Options)) (*iam.ListAttachedRolePoliciesOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	name := aws.ToString(in.RoleName)
	f.recordLocked("iam", "list_attached_role_policies", name)
	role := f.iamRoles[name]
	if role == nil {
		return nil, apiErr("NoSuchEntity", name, "ListAttachedRolePolicies")
	}
	out := make([]iamtypes.AttachedPolicy, 0, len(role.AttachedPolicies))
	for _, arn := range role.AttachedPolicies {
		out = append(out, iamtypes.AttachedPolicy{PolicyArn: aws.String(arn)})
	}
	return &iam.ListAttachedRolePoliciesOutput{AttachedPolicies: out}, nil
}

func (f *fakeAWS) DetachRolePolicy(_ context.Context, in *iam.DetachRolePolicyInput, _ ...func(*iam.Options)) (*iam.DetachRolePolicyOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	name := aws.ToString(in.RoleName)
	f.recordLocked("iam", "detach_role_policy", name)
	role := f.iamRoles[name]
	if role == nil {
		return nil, apiErr("NoSuchEntity", name, "DetachRolePolicy")
	}
	target := aws.ToString(in.PolicyArn)
	filtered := role.AttachedPolicies[:0]
	for _, arn := range role.AttachedPolicies {
		if arn != target {
			filtered = append(filtered, arn)
		}
	}
	role.AttachedPolicies = filtered
	return &iam.DetachRolePolicyOutput{}, nil
}

func (f *fakeAWS) ListInstanceProfilesForRole(_ context.Context, in *iam.ListInstanceProfilesForRoleInput, _ ...func(*iam.Options)) (*iam.ListInstanceProfilesForRoleOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	name := aws.ToString(in.RoleName)
	f.recordLocked("iam", "list_instance_profiles_for_role", name)
	role := f.iamRoles[name]
	if role == nil {
		return nil, apiErr("NoSuchEntity", name, "ListInstanceProfilesForRole")
	}
	out := make([]iamtypes.InstanceProfile, 0, len(role.InstanceProfiles))
	for _, pn := range role.InstanceProfiles {
		out = append(out, iamtypes.InstanceProfile{InstanceProfileName: aws.String(pn)})
	}
	return &iam.ListInstanceProfilesForRoleOutput{InstanceProfiles: out}, nil
}

func (f *fakeAWS) RemoveRoleFromInstanceProfile(_ context.Context, in *iam.RemoveRoleFromInstanceProfileInput, _ ...func(*iam.Options)) (*iam.RemoveRoleFromInstanceProfileOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.recordLocked("iam", "remove_role_from_instance_profile", aws.ToString(in.RoleName))
	if role := f.iamRoles[aws.ToString(in.RoleName)]; role != nil {
		target := aws.ToString(in.InstanceProfileName)
		filtered := role.InstanceProfiles[:0]
		for _, pn := range role.InstanceProfiles {
			if pn != target {
				filtered = append(filtered, pn)
			}
		}
		role.InstanceProfiles = filtered
	}
	return &iam.RemoveRoleFromInstanceProfileOutput{}, nil
}

func (f *fakeAWS) DeleteInstanceProfile(_ context.Context, in *iam.DeleteInstanceProfileInput, _ ...func(*iam.Options)) (*iam.DeleteInstanceProfileOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.recordLocked("iam", "delete_instance_profile", aws.ToString(in.InstanceProfileName))
	delete(f.iamProfiles, aws.ToString(in.InstanceProfileName))
	return &iam.DeleteInstanceProfileOutput{}, nil
}

func (f *fakeAWS) DeleteRole(_ context.Context, in *iam.DeleteRoleInput, _ ...func(*iam.Options)) (*iam.DeleteRoleOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	name := aws.ToString(in.RoleName)
	f.recordLocked("iam", "delete_role", name)
	if _, ok := f.iamRoles[name]; !ok {
		return nil, apiErr("NoSuchEntity", name, "DeleteRole")
	}
	delete(f.iamRoles, name)
	return &iam.DeleteRoleOutput{}, nil
}

func (f *fakeAWS) ListPolicies(_ context.Context, _ *iam.ListPoliciesInput, _ ...func(*iam.Options)) (*iam.ListPoliciesOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.recordLocked("iam", "list_policies", "")
	out := make([]iamtypes.Policy, 0, len(f.iamPolicies))
	for _, p := range f.iamPolicies {
		out = append(out, iamtypes.Policy{PolicyName: aws.String(p.PolicyName), Arn: aws.String(p.ARN)})
	}
	return &iam.ListPoliciesOutput{Policies: out}, nil
}

func (f *fakeAWS) GetPolicy(_ context.Context, in *iam.GetPolicyInput, _ ...func(*iam.Options)) (*iam.GetPolicyOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	arn := aws.ToString(in.PolicyArn)
	f.recordLocked("iam", "get_policy", arn)
	pol := f.iamPolicies[arn]
	if pol == nil {
		return nil, apiErr("NoSuchEntity", arn, "GetPolicy")
	}
	return &iam.GetPolicyOutput{
		Policy: &iamtypes.Policy{PolicyName: aws.String(pol.PolicyName), Arn: aws.String(pol.ARN), Tags: append([]iamtypes.Tag(nil), pol.Tags...)},
	}, nil
}

func (f *fakeAWS) ListPolicyVersions(_ context.Context, in *iam.ListPolicyVersionsInput, _ ...func(*iam.Options)) (*iam.ListPolicyVersionsOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	arn := aws.ToString(in.PolicyArn)
	f.recordLocked("iam", "list_policy_versions", arn)
	if f.iamPolicies[arn] == nil {
		return nil, apiErr("NoSuchEntity", arn, "ListPolicyVersions")
	}
	return &iam.ListPolicyVersionsOutput{
		Versions: []iamtypes.PolicyVersion{{VersionId: aws.String("v1"), IsDefaultVersion: true}},
	}, nil
}

func (f *fakeAWS) DeletePolicyVersion(_ context.Context, in *iam.DeletePolicyVersionInput, _ ...func(*iam.Options)) (*iam.DeletePolicyVersionOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.recordLocked("iam", "delete_policy_version", aws.ToString(in.PolicyArn))
	return &iam.DeletePolicyVersionOutput{}, nil
}

func (f *fakeAWS) DeletePolicy(_ context.Context, in *iam.DeletePolicyInput, _ ...func(*iam.Options)) (*iam.DeletePolicyOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	arn := aws.ToString(in.PolicyArn)
	f.recordLocked("iam", "delete_policy", arn)
	if _, ok := f.iamPolicies[arn]; !ok {
		return nil, apiErr("NoSuchEntity", arn, "DeletePolicy")
	}
	delete(f.iamPolicies, arn)
	return &iam.DeletePolicyOutput{}, nil
}

func (f *fakeAWS) ListStacks(_ context.Context, in *cloudformation.ListStacksInput, _ ...func(*cloudformation.Options)) (*cloudformation.ListStacksOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.recordLocked("cloudformation", "list_stacks", "")
	filter := make(map[cfntypes.StackStatus]bool, len(in.StackStatusFilter))
	for _, st := range in.StackStatusFilter {
		filter[st] = true
	}
	var out []cfntypes.StackSummary
	for _, st := range f.stacks {
		if len(filter) > 0 && !filter[st.Status] {
			continue
		}
		out = append(out, cfntypes.StackSummary{StackName: aws.String(st.Name), StackStatus: st.Status})
	}
	return &cloudformation.ListStacksOutput{StackSummaries: out}, nil
}

func (f *fakeAWS) DescribeStacks(_ context.Context, in *cloudformation.DescribeStacksInput, _ ...func(*cloudformation.Options)) (*cloudformation.DescribeStacksOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	name := aws.ToString(in.StackName)
	f.recordLocked("cloudformation", "describe_stacks", name)
	toSDK := func(s *fakeStack) cfntypes.Stack {
		return cfntypes.Stack{
			StackName:         aws.String(s.Name),
			StackId:           aws.String(s.ID),
			StackStatus:       s.Status,
			StackStatusReason: aws.String(s.StatusReason),
			Tags:              append([]cfntypes.Tag(nil), s.Tags...),
			Outputs:           append([]cfntypes.Output(nil), s.Outputs...),
		}
	}
	if name != "" {
		s := f.stacks[name]
		if s == nil {
			return nil, apiErr("ValidationError", fmt.Sprintf("Stack with id %s does not exist", name), "DescribeStacks")
		}
		return &cloudformation.DescribeStacksOutput{Stacks: []cfntypes.Stack{toSDK(s)}}, nil
	}
	out := make([]cfntypes.Stack, 0, len(f.stacks))
	for _, s := range f.stacks {
		out = append(out, toSDK(s))
	}
	return &cloudformation.DescribeStacksOutput{Stacks: out}, nil
}

func (f *fakeAWS) CreateStack(_ context.Context, in *cloudformation.CreateStackInput, _ ...func(*cloudformation.Options)) (*cloudformation.CreateStackOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	name := aws.ToString(in.StackName)
	f.recordLocked("cloudformation", "create_stack", name)
	if _, exists := f.stacks[name]; exists {
		return nil, apiErr("AlreadyExistsException", "Stack "+name+" exists", "CreateStack")
	}
	params := make(map[string]string, len(in.Parameters))
	for _, p := range in.Parameters {
		params[aws.ToString(p.ParameterKey)] = aws.ToString(p.ParameterValue)
	}
	outputs, res := f.provisionTemplateLocked(aws.ToString(in.TemplateBody), params, in.Tags)
	f.stackResources[name] = res
	stackID := fmt.Sprintf("arn:aws:cloudformation:%s:%s:stack/%s/%s", Region, f.account, name, f.nextIDLocked("cfn"))
	f.stacks[name] = &fakeStack{
		Name:    name,
		ID:      stackID,
		Status:  cfntypes.StackStatusCreateComplete,
		Tags:    append([]cfntypes.Tag(nil), in.Tags...),
		Outputs: outputs,
	}
	return &cloudformation.CreateStackOutput{StackId: aws.String(stackID)}, nil
}

func (f *fakeAWS) DeleteStack(_ context.Context, in *cloudformation.DeleteStackInput, _ ...func(*cloudformation.Options)) (*cloudformation.DeleteStackOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	name := aws.ToString(in.StackName)
	f.recordLocked("cloudformation", "delete_stack", name)
	s := f.stacks[name]
	if s == nil {
		return &cloudformation.DeleteStackOutput{}, nil
	}
	if reason := f.deleteStackResourcesLocked(name); reason != "" {
		s.Status = cfntypes.StackStatusDeleteFailed
		s.StatusReason = reason
		return &cloudformation.DeleteStackOutput{}, nil
	}
	delete(f.stacks, name)
	delete(f.stackResources, name)
	return &cloudformation.DeleteStackOutput{}, nil
}

func (f *fakeAWS) CreateFunction(_ context.Context, in *lambda.CreateFunctionInput, _ ...func(*lambda.Options)) (*lambda.CreateFunctionOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	name := aws.ToString(in.FunctionName)
	f.recordLocked("lambda", "create_function", name)
	if f.rolePropagationFailures > 0 {
		f.rolePropagationFailures--
		return nil, apiErr("InvalidParameterValueException", "The role defined for the function cannot be assumed by Lambda.", "CreateFunction")
	}
	if _, exists := f.lambdas[name]; exists {
		return nil, apiErr("ResourceConflictException", "Function "+name+" exists", "CreateFunction")
	}
	arn := fmt.Sprintf("arn:aws:lambda:%s:%s:function:%s", Region, f.account, name)
	var zipBytes []byte
	if in.Code != nil {
		zipBytes = append([]byte(nil), in.Code.ZipFile...)
	}
	envVars := map[string]string{}
	if in.Environment != nil {
		envVars = cloneStringMap(in.Environment.Variables)
	}
	fn := &fakeLambda{
		Name:             name,
		ARN:              arn,
		Role:             aws.ToString(in.Role),
		Runtime:          in.Runtime,
		Handler:          aws.ToString(in.Handler),
		Architectures:    append([]lambdatypes.Architecture(nil), in.Architectures...),
		Timeout:          aws.ToInt32(in.Timeout),
		MemorySize:       aws.ToInt32(in.MemorySize),
		ZipFile:          zipBytes,
		Env:              envVars,
		Tags:             cloneStringMap(in.Tags),
		State:            lambdatypes.StateActive,
		LastUpdateStatus: lambdatypes.LastUpdateStatusSuccessful,
	}
	f.lambdas[name] = fn
	return &lambda.CreateFunctionOutput{
		FunctionName:     aws.String(fn.Name),
		FunctionArn:      aws.String(fn.ARN),
		Role:             aws.String(fn.Role),
		Runtime:          fn.Runtime,
		Handler:          aws.String(fn.Handler),
		State:            fn.State,
		LastUpdateStatus: fn.LastUpdateStatus,
	}, nil
}

func (f *fakeAWS) UpdateFunctionCode(_ context.Context, in *lambda.UpdateFunctionCodeInput, _ ...func(*lambda.Options)) (*lambda.UpdateFunctionCodeOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	name := aws.ToString(in.FunctionName)
	f.recordLocked("lambda", "update_function_code", name)
	fn := f.lambdas[name]
	if fn == nil {
		return nil, apiErr("ResourceNotFoundException", name, "UpdateFunctionCode")
	}
	fn.ZipFile = append([]byte(nil), in.ZipFile...)
	if len(in.Architectures) > 0 {
		fn.Architectures = append([]lambdatypes.Architecture(nil), in.Architectures...)
	}
	fn.LastUpdateStatus = lambdatypes.LastUpdateStatusSuccessful
	return &lambda.UpdateFunctionCodeOutput{FunctionArn: aws.String(fn.ARN), LastUpdateStatus: fn.LastUpdateStatus}, nil
}

func (f *fakeAWS) UpdateFunctionConfiguration(_ context.Context, in *lambda.UpdateFunctionConfigurationInput, _ ...func(*lambda.Options)) (*lambda.UpdateFunctionConfigurationOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	name := aws.ToString(in.FunctionName)
	f.recordLocked("lambda", "update_function_configuration", name)
	fn := f.lambdas[name]
	if fn == nil {
		return nil, apiErr("ResourceNotFoundException", name, "UpdateFunctionConfiguration")
	}
	if in.Role != nil {
		fn.Role = *in.Role
	}
	if in.Runtime != "" {
		fn.Runtime = in.Runtime
	}
	if in.Handler != nil {
		fn.Handler = *in.Handler
	}
	if in.Timeout != nil {
		fn.Timeout = *in.Timeout
	}
	if in.MemorySize != nil {
		fn.MemorySize = *in.MemorySize
	}
	if in.Environment != nil {
		fn.Env = cloneStringMap(in.Environment.Variables)
	}
	fn.LastUpdateStatus = lambdatypes.LastUpdateStatusSuccessful
	return &lambda.UpdateFunctionConfigurationOutput{FunctionArn: aws.String(fn.ARN), LastUpdateStatus: fn.LastUpdateStatus}, nil
}

func (f *fakeAWS) GetFunctionConfiguration(_ context.Context, in *lambda.GetFunctionConfigurationInput, _ ...func(*lambda.Options)) (*lambda.GetFunctionConfigurationOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	name := aws.ToString(in.FunctionName)
	f.recordLocked("lambda", "get_function_configuration", name)
	fn := f.lambdas[name]
	if fn == nil {
		return nil, apiErr("ResourceNotFoundException", name, "GetFunctionConfiguration")
	}
	return &lambda.GetFunctionConfigurationOutput{
		FunctionName:     aws.String(fn.Name),
		FunctionArn:      aws.String(fn.ARN),
		Role:             aws.String(fn.Role),
		Runtime:          fn.Runtime,
		Handler:          aws.String(fn.Handler),
		Architectures:    append([]lambdatypes.Architecture(nil), fn.Architectures...),
		Environment:      &lambdatypes.EnvironmentResponse{Variables: cloneStringMap(fn.Env)},
		State:            fn.State,
		LastUpdateStatus: fn.LastUpdateStatus,
	}, nil
}

func (f *fakeAWS) TagResource(_ context.Context, in *lambda.TagResourceInput, _ ...func(*lambda.Options)) (*lambda.TagResourceOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	resARN := aws.ToString(in.Resource)
	f.recordLocked("lambda", "tag_resource", resARN)
	for _, fn := range f.lambdas {
		if fn.ARN == resARN {
			for k, v := range in.Tags {
				fn.Tags[k] = v
			}
			return &lambda.TagResourceOutput{}, nil
		}
	}
	return nil, apiErr("ResourceNotFoundException", resARN, "TagResource")
}

func (f *fakeAWS) ListTags(_ context.Context, in *lambda.ListTagsInput, _ ...func(*lambda.Options)) (*lambda.ListTagsOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	resARN := aws.ToString(in.Resource)
	f.recordLocked("lambda", "list_tags", resARN)
	for _, fn := range f.lambdas {
		if fn.ARN == resARN {
			return &lambda.ListTagsOutput{Tags: cloneStringMap(fn.Tags)}, nil
		}
	}
	return nil, apiErr("ResourceNotFoundException", resARN, "ListTags")
}

func (f *fakeAWS) DeleteFunction(_ context.Context, in *lambda.DeleteFunctionInput, _ ...func(*lambda.Options)) (*lambda.DeleteFunctionOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	name := aws.ToString(in.FunctionName)
	f.recordLocked("lambda", "delete_function", name)
	if _, ok := f.lambdas[name]; !ok {
		return nil, apiErr("ResourceNotFoundException", name, "DeleteFunction")
	}
	delete(f.lambdas, name)
	return &lambda.DeleteFunctionOutput{}, nil
}

func (f *fakeAWS) getBucketLocked(name string, expectedOwner *string) (*fakeBucket, error) {
	b := f.buckets[name]
	if b == nil {
		return nil, apiErr("NoSuchBucket", name, "S3")
	}
	if expectedOwner != nil && *expectedOwner != "" && b.Owner != *expectedOwner {
		return nil, apiErr("AccessDenied", "Bucket owner mismatch", "S3")
	}
	return b, nil
}

func (f *fakeAWS) ListBuckets(_ context.Context, _ *s3.ListBucketsInput, _ ...func(*s3.Options)) (*s3.ListBucketsOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.recordLocked("s3", "list_buckets", "")
	var out []s3types.Bucket
	for _, b := range f.buckets {
		if b.Owner == f.account {
			out = append(out, s3types.Bucket{Name: aws.String(b.Name)})
		}
	}
	return &s3.ListBucketsOutput{Buckets: out}, nil
}

func (f *fakeAWS) CreateBucket(_ context.Context, in *s3.CreateBucketInput, _ ...func(*s3.Options)) (*s3.CreateBucketOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	name := aws.ToString(in.Bucket)
	f.recordLocked("s3", "create_bucket", name)
	if in.CreateBucketConfiguration != nil && in.CreateBucketConfiguration.LocationConstraint != "" {
		return nil, apiErr("InvalidLocationConstraint", "us-east-1 does not accept LocationConstraint", "CreateBucket")
	}
	var tags []s3types.Tag
	if in.CreateBucketConfiguration != nil {
		tags = append([]s3types.Tag(nil), in.CreateBucketConfiguration.Tags...)
	}
	f.buckets[name] = &fakeBucket{
		Name:              name,
		Owner:             f.account,
		PublicAccessBlock: &s3types.PublicAccessBlockConfiguration{},
		Versioning:        s3types.BucketVersioningStatusSuspended,
		Tags:              tags,
	}
	return &s3.CreateBucketOutput{Location: aws.String("/" + name)}, nil
}

func (f *fakeAWS) PutPublicAccessBlock(_ context.Context, in *s3.PutPublicAccessBlockInput, _ ...func(*s3.Options)) (*s3.PutPublicAccessBlockOutput, error) {
	f.mu.Lock()
	name := aws.ToString(in.Bucket)
	f.recordLocked("s3", "put_public_access_block", name)
	hook := f.onPutPublicAccessBlock
	f.mu.Unlock()
	if hook != nil {
		if err := hook(name); err != nil {
			return nil, err
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	b, err := f.getBucketLocked(name, in.ExpectedBucketOwner)
	if err != nil {
		return nil, err
	}
	b.PublicAccessBlock = in.PublicAccessBlockConfiguration
	return &s3.PutPublicAccessBlockOutput{}, nil
}

func (f *fakeAWS) GetPublicAccessBlock(_ context.Context, in *s3.GetPublicAccessBlockInput, _ ...func(*s3.Options)) (*s3.GetPublicAccessBlockOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	name := aws.ToString(in.Bucket)
	f.recordLocked("s3", "get_public_access_block", name)
	b, err := f.getBucketLocked(name, in.ExpectedBucketOwner)
	if err != nil {
		return nil, err
	}
	return &s3.GetPublicAccessBlockOutput{PublicAccessBlockConfiguration: b.PublicAccessBlock}, nil
}

func (f *fakeAWS) PutBucketVersioning(_ context.Context, in *s3.PutBucketVersioningInput, _ ...func(*s3.Options)) (*s3.PutBucketVersioningOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	name := aws.ToString(in.Bucket)
	f.recordLocked("s3", "put_bucket_versioning", name)
	b, err := f.getBucketLocked(name, in.ExpectedBucketOwner)
	if err != nil {
		return nil, err
	}
	if in.VersioningConfiguration != nil {
		b.Versioning = in.VersioningConfiguration.Status
	}
	return &s3.PutBucketVersioningOutput{}, nil
}

func (f *fakeAWS) GetBucketTagging(_ context.Context, in *s3.GetBucketTaggingInput, _ ...func(*s3.Options)) (*s3.GetBucketTaggingOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	name := aws.ToString(in.Bucket)
	f.recordLocked("s3", "get_bucket_tagging", name)
	if f.denyBucketTagging[name] {
		return nil, apiErr("AccessDenied", "Access Denied", "GetBucketTagging")
	}
	b, err := f.getBucketLocked(name, in.ExpectedBucketOwner)
	if err != nil {
		return nil, err
	}
	if len(b.Tags) == 0 {
		return nil, apiErr("NoSuchTagSet", "No tags", "GetBucketTagging")
	}
	return &s3.GetBucketTaggingOutput{TagSet: append([]s3types.Tag(nil), b.Tags...)}, nil
}

func (f *fakeAWS) PutObject(_ context.Context, in *s3.PutObjectInput, _ ...func(*s3.Options)) (*s3.PutObjectOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	name := aws.ToString(in.Bucket)
	f.recordLocked("s3", "put_object", name)
	b, err := f.getBucketLocked(name, in.ExpectedBucketOwner)
	if err != nil {
		return nil, err
	}
	var body []byte
	if in.Body != nil {
		body, _ = io.ReadAll(in.Body)
	}
	vid := "null"
	if b.Versioning == s3types.BucketVersioningStatusEnabled {
		vid = f.nextIDLocked("ver")
	}
	b.Versions = append(b.Versions, fakeS3Version{Key: aws.ToString(in.Key), VersionID: vid, Body: body})
	return &s3.PutObjectOutput{VersionId: aws.String(vid)}, nil
}

func (f *fakeAWS) DeleteObject(_ context.Context, in *s3.DeleteObjectInput, _ ...func(*s3.Options)) (*s3.DeleteObjectOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	name := aws.ToString(in.Bucket)
	key := aws.ToString(in.Key)
	f.recordLocked("s3", "delete_object", name+"/"+key)
	b, err := f.getBucketLocked(name, in.ExpectedBucketOwner)
	if err != nil {
		return nil, err
	}
	if b.Versioning == s3types.BucketVersioningStatusEnabled {
		vid := f.nextIDLocked("dm")
		b.DeleteMarkers = append(b.DeleteMarkers, fakeS3Version{Key: key, VersionID: vid})
		return &s3.DeleteObjectOutput{VersionId: aws.String(vid), DeleteMarker: aws.Bool(true)}, nil
	}
	kept := b.Versions[:0]
	for _, v := range b.Versions {
		if v.Key != key {
			kept = append(kept, v)
		}
	}
	b.Versions = kept
	return &s3.DeleteObjectOutput{}, nil
}

func (f *fakeAWS) CreateMultipartUpload(_ context.Context, in *s3.CreateMultipartUploadInput, _ ...func(*s3.Options)) (*s3.CreateMultipartUploadOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	name := aws.ToString(in.Bucket)
	f.recordLocked("s3", "create_multipart_upload", name)
	b, err := f.getBucketLocked(name, in.ExpectedBucketOwner)
	if err != nil {
		return nil, err
	}
	uid := f.nextIDLocked("mpu")
	b.Uploads = append(b.Uploads, fakeS3Upload{Key: aws.ToString(in.Key), UploadID: uid})
	return &s3.CreateMultipartUploadOutput{UploadId: aws.String(uid)}, nil
}

func (f *fakeAWS) ListMultipartUploads(_ context.Context, in *s3.ListMultipartUploadsInput, _ ...func(*s3.Options)) (*s3.ListMultipartUploadsOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	name := aws.ToString(in.Bucket)
	f.recordLocked("s3", "list_multipart_uploads", name)
	b, err := f.getBucketLocked(name, in.ExpectedBucketOwner)
	if err != nil {
		return nil, err
	}
	out := make([]s3types.MultipartUpload, 0, len(b.Uploads))
	for _, u := range b.Uploads {
		out = append(out, s3types.MultipartUpload{Key: aws.String(u.Key), UploadId: aws.String(u.UploadID)})
	}
	return &s3.ListMultipartUploadsOutput{Uploads: out, IsTruncated: aws.Bool(false)}, nil
}

func (f *fakeAWS) AbortMultipartUpload(_ context.Context, in *s3.AbortMultipartUploadInput, _ ...func(*s3.Options)) (*s3.AbortMultipartUploadOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	name := aws.ToString(in.Bucket)
	f.recordLocked("s3", "abort_multipart_upload", name)
	b, err := f.getBucketLocked(name, in.ExpectedBucketOwner)
	if err != nil {
		return nil, err
	}
	kept := b.Uploads[:0]
	for _, u := range b.Uploads {
		if !(u.Key == aws.ToString(in.Key) && u.UploadID == aws.ToString(in.UploadId)) {
			kept = append(kept, u)
		}
	}
	b.Uploads = kept
	return &s3.AbortMultipartUploadOutput{}, nil
}

func (f *fakeAWS) ListObjectVersions(_ context.Context, in *s3.ListObjectVersionsInput, _ ...func(*s3.Options)) (*s3.ListObjectVersionsOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	name := aws.ToString(in.Bucket)
	f.recordLocked("s3", "list_object_versions", name)
	b, err := f.getBucketLocked(name, in.ExpectedBucketOwner)
	if err != nil {
		return nil, err
	}
	vers := make([]s3types.ObjectVersion, 0, len(b.Versions))
	for _, v := range b.Versions {
		vers = append(vers, s3types.ObjectVersion{Key: aws.String(v.Key), VersionId: aws.String(v.VersionID)})
	}
	dms := make([]s3types.DeleteMarkerEntry, 0, len(b.DeleteMarkers))
	for _, d := range b.DeleteMarkers {
		dms = append(dms, s3types.DeleteMarkerEntry{Key: aws.String(d.Key), VersionId: aws.String(d.VersionID)})
	}
	return &s3.ListObjectVersionsOutput{Versions: vers, DeleteMarkers: dms, IsTruncated: aws.Bool(false)}, nil
}

func (f *fakeAWS) ListObjectsV2(_ context.Context, in *s3.ListObjectsV2Input, _ ...func(*s3.Options)) (*s3.ListObjectsV2Output, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	name := aws.ToString(in.Bucket)
	f.recordLocked("s3", "list_objects_v2", name)
	b, err := f.getBucketLocked(name, in.ExpectedBucketOwner)
	if err != nil {
		return nil, err
	}
	out := make([]s3types.Object, 0, len(b.Versions))
	for _, v := range b.Versions {
		out = append(out, s3types.Object{Key: aws.String(v.Key)})
	}
	return &s3.ListObjectsV2Output{Contents: out, IsTruncated: aws.Bool(false)}, nil
}

func (f *fakeAWS) DeleteObjects(_ context.Context, in *s3.DeleteObjectsInput, _ ...func(*s3.Options)) (*s3.DeleteObjectsOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	name := aws.ToString(in.Bucket)
	f.recordLocked("s3", "delete_objects", name)
	b, err := f.getBucketLocked(name, in.ExpectedBucketOwner)
	if err != nil {
		return nil, err
	}
	var errs []s3types.Error
	for _, obj := range in.Delete.Objects {
		key := aws.ToString(obj.Key)
		if f.failS3DeleteKeys[key] {
			errs = append(errs, s3types.Error{Key: aws.String(key), Code: aws.String("AccessDenied"), Message: aws.String("Injected failure")})
			continue
		}
		if obj.VersionId != nil {
			vid := *obj.VersionId
			keptV := b.Versions[:0]
			for _, v := range b.Versions {
				if !(v.Key == key && v.VersionID == vid) {
					keptV = append(keptV, v)
				}
			}
			b.Versions = keptV
			keptD := b.DeleteMarkers[:0]
			for _, d := range b.DeleteMarkers {
				if !(d.Key == key && d.VersionID == vid) {
					keptD = append(keptD, d)
				}
			}
			b.DeleteMarkers = keptD
		} else {
			keptV := b.Versions[:0]
			for _, v := range b.Versions {
				if v.Key != key {
					keptV = append(keptV, v)
				}
			}
			b.Versions = keptV
		}
	}
	return &s3.DeleteObjectsOutput{Errors: errs}, nil
}

func (f *fakeAWS) DeleteBucket(_ context.Context, in *s3.DeleteBucketInput, _ ...func(*s3.Options)) (*s3.DeleteBucketOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	name := aws.ToString(in.Bucket)
	f.recordLocked("s3", "delete_bucket", name)
	b, err := f.getBucketLocked(name, in.ExpectedBucketOwner)
	if err != nil {
		return nil, err
	}
	if len(b.Versions) > 0 || len(b.DeleteMarkers) > 0 || len(b.Uploads) > 0 {
		return nil, apiErr("BucketNotEmpty", "Bucket "+name+" is not empty", "DeleteBucket")
	}
	delete(f.buckets, name)
	return &s3.DeleteBucketOutput{}, nil
}

func matchesEC2Filters(tags map[string]string, vpcID, subnetID string, filters []ec2types.Filter) bool {
	for _, flt := range filters {
		name := aws.ToString(flt.Name)
		if strings.HasPrefix(name, "tag:") {
			actual, ok := tags[name[4:]]
			if !ok {
				return false
			}
			matched := false
			for _, val := range flt.Values {
				if strings.HasSuffix(val, "*") && strings.HasPrefix(actual, val[:len(val)-1]) || actual == val {
					matched = true
					break
				}
			}
			if !matched {
				return false
			}
		} else if name == "vpc-id" {
			if !containsString(flt.Values, vpcID) {
				return false
			}
		} else if name == "subnet-id" {
			if !containsString(flt.Values, subnetID) {
				return false
			}
		}
	}
	return true
}

func containsString(vals []string, target string) bool {
	for _, v := range vals {
		if v == target {
			return true
		}
	}
	return false
}

func (f *fakeAWS) DescribeAvailabilityZones(_ context.Context, _ *ec2.DescribeAvailabilityZonesInput, _ ...func(*ec2.Options)) (*ec2.DescribeAvailabilityZonesOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.recordLocked("ec2", "describe_availability_zones", "")
	out := make([]ec2types.AvailabilityZone, 0, len(f.availabilityZones))
	for _, az := range f.availabilityZones {
		out = append(out, ec2types.AvailabilityZone{ZoneName: aws.String(az), State: ec2types.AvailabilityZoneStateAvailable})
	}
	return &ec2.DescribeAvailabilityZonesOutput{AvailabilityZones: out}, nil
}

func (f *fakeAWS) DescribeVpcs(_ context.Context, in *ec2.DescribeVpcsInput, _ ...func(*ec2.Options)) (*ec2.DescribeVpcsOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.recordLocked("ec2", "describe_vpcs", "")
	var out []ec2types.Vpc
	for id, v := range f.vpcs {
		if len(in.VpcIds) > 0 && !containsString(in.VpcIds, id) {
			continue
		}
		if matchesEC2Filters(tagsFromEC2(v.Tags), id, "", in.Filters) {
			out = append(out, *v)
		}
	}
	return &ec2.DescribeVpcsOutput{Vpcs: out}, nil
}

func (f *fakeAWS) DescribeSubnets(_ context.Context, in *ec2.DescribeSubnetsInput, _ ...func(*ec2.Options)) (*ec2.DescribeSubnetsOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.recordLocked("ec2", "describe_subnets", "")
	var out []ec2types.Subnet
	for id, s := range f.subnets {
		if len(in.SubnetIds) > 0 && !containsString(in.SubnetIds, id) {
			continue
		}
		if matchesEC2Filters(tagsFromEC2(s.Tags), aws.ToString(s.VpcId), id, in.Filters) {
			cp := *s
			cp.AvailableIpAddressCount = aws.Int32(f.computeSubnetFreeIPsLocked(id))
			out = append(out, cp)
		}
	}
	return &ec2.DescribeSubnetsOutput{Subnets: out}, nil
}

func (f *fakeAWS) DescribeSecurityGroups(_ context.Context, in *ec2.DescribeSecurityGroupsInput, _ ...func(*ec2.Options)) (*ec2.DescribeSecurityGroupsOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.recordLocked("ec2", "describe_security_groups", "")
	var out []ec2types.SecurityGroup
	for id, sg := range f.securityGroups {
		if len(in.GroupIds) > 0 && !containsString(in.GroupIds, id) {
			continue
		}
		if matchesEC2Filters(tagsFromEC2(sg.Tags), aws.ToString(sg.VpcId), "", in.Filters) {
			out = append(out, *sg)
		}
	}
	return &ec2.DescribeSecurityGroupsOutput{SecurityGroups: out}, nil
}

func (f *fakeAWS) DescribeNetworkInterfaces(_ context.Context, in *ec2.DescribeNetworkInterfacesInput, _ ...func(*ec2.Options)) (*ec2.DescribeNetworkInterfacesOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.recordLocked("ec2", "describe_network_interfaces", "")
	var out []ec2types.NetworkInterface
	for _, eni := range f.enis {
		if matchesEC2Filters(tagsFromEC2(eni.TagSet), aws.ToString(eni.VpcId), aws.ToString(eni.SubnetId), in.Filters) {
			out = append(out, *eni)
		}
	}
	return &ec2.DescribeNetworkInterfacesOutput{NetworkInterfaces: out}, nil
}

func (f *fakeAWS) CreateNetworkInterface(_ context.Context, in *ec2.CreateNetworkInterfaceInput, _ ...func(*ec2.Options)) (*ec2.CreateNetworkInterfaceOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.recordLocked("ec2", "create_network_interface", aws.ToString(in.SubnetId))
	subID := aws.ToString(in.SubnetId)
	sub := f.subnets[subID]
	eniID := f.nextIDLocked("eni")
	var tags []ec2types.Tag
	for _, spec := range in.TagSpecifications {
		tags = append(tags, spec.Tags...)
	}
	var groups []ec2types.GroupIdentifier
	for _, g := range in.Groups {
		groups = append(groups, ec2types.GroupIdentifier{GroupId: aws.String(g)})
	}
	eni := &ec2types.NetworkInterface{
		NetworkInterfaceId: aws.String(eniID),
		SubnetId:           aws.String(subID),
		VpcId:              sub.VpcId,
		Groups:             groups,
		Status:             ec2types.NetworkInterfaceStatusAvailable,
		TagSet:             tags,
	}
	f.enis[eniID] = eni
	return &ec2.CreateNetworkInterfaceOutput{NetworkInterface: eni}, nil
}

func (f *fakeAWS) DeleteNetworkInterface(_ context.Context, in *ec2.DeleteNetworkInterfaceInput, _ ...func(*ec2.Options)) (*ec2.DeleteNetworkInterfaceOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := aws.ToString(in.NetworkInterfaceId)
	f.recordLocked("ec2", "delete_network_interface", id)
	if _, ok := f.enis[id]; !ok {
		return nil, apiErr("InvalidNetworkInterfaceID.NotFound", id, "DeleteNetworkInterface")
	}
	delete(f.enis, id)
	return &ec2.DeleteNetworkInterfaceOutput{}, nil
}

func (f *fakeAWS) DescribeNatGateways(_ context.Context, in *ec2.DescribeNatGatewaysInput, _ ...func(*ec2.Options)) (*ec2.DescribeNatGatewaysOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.recordLocked("ec2", "describe_nat_gateways", "")
	var out []ec2types.NatGateway
	for id, n := range f.natGateways {
		if len(in.NatGatewayIds) > 0 && !containsString(in.NatGatewayIds, id) {
			continue
		}
		if matchesEC2Filters(tagsFromEC2(n.Tags), aws.ToString(n.VpcId), aws.ToString(n.SubnetId), in.Filter) {
			out = append(out, *n)
		}
	}
	return &ec2.DescribeNatGatewaysOutput{NatGateways: out}, nil
}

func (f *fakeAWS) DeleteNatGateway(_ context.Context, in *ec2.DeleteNatGatewayInput, _ ...func(*ec2.Options)) (*ec2.DeleteNatGatewayOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := aws.ToString(in.NatGatewayId)
	f.recordLocked("ec2", "delete_nat_gateway", id)
	n := f.natGateways[id]
	if n == nil {
		return nil, apiErr("NatGatewayNotFound", id, "DeleteNatGateway")
	}
	n.State = ec2types.NatGatewayStateDeleted
	return &ec2.DeleteNatGatewayOutput{NatGatewayId: aws.String(id)}, nil
}

func (f *fakeAWS) DescribeAddresses(_ context.Context, in *ec2.DescribeAddressesInput, _ ...func(*ec2.Options)) (*ec2.DescribeAddressesOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.recordLocked("ec2", "describe_addresses", "")
	var out []ec2types.Address
	for _, e := range f.eips {
		if matchesEC2Filters(tagsFromEC2(e.Tags), "", "", in.Filters) {
			out = append(out, *e)
		}
	}
	return &ec2.DescribeAddressesOutput{Addresses: out}, nil
}

func (f *fakeAWS) DisassociateAddress(_ context.Context, in *ec2.DisassociateAddressInput, _ ...func(*ec2.Options)) (*ec2.DisassociateAddressOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	assoc := aws.ToString(in.AssociationId)
	f.recordLocked("ec2", "disassociate_address", assoc)
	for _, e := range f.eips {
		if aws.ToString(e.AssociationId) == assoc {
			e.AssociationId = nil
		}
	}
	return &ec2.DisassociateAddressOutput{}, nil
}

func (f *fakeAWS) ReleaseAddress(_ context.Context, in *ec2.ReleaseAddressInput, _ ...func(*ec2.Options)) (*ec2.ReleaseAddressOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := aws.ToString(in.AllocationId)
	f.recordLocked("ec2", "release_address", id)
	if _, ok := f.eips[id]; !ok {
		return nil, apiErr("InvalidAllocationID.NotFound", id, "ReleaseAddress")
	}
	for _, nat := range f.natGateways {
		if nat.State == ec2types.NatGatewayStateDeleted {
			continue
		}
		for _, addr := range nat.NatGatewayAddresses {
			if aws.ToString(addr.AllocationId) == id {
				return nil, apiErr("InvalidIPAddress.InUse", id, "ReleaseAddress")
			}
		}
	}
	delete(f.eips, id)
	return &ec2.ReleaseAddressOutput{}, nil
}

func (f *fakeAWS) DescribeVpcEndpoints(_ context.Context, in *ec2.DescribeVpcEndpointsInput, _ ...func(*ec2.Options)) (*ec2.DescribeVpcEndpointsOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.recordLocked("ec2", "describe_vpc_endpoints", "")
	var out []ec2types.VpcEndpoint
	for id, ep := range f.vpcEndpoints {
		if len(in.VpcEndpointIds) > 0 && !containsString(in.VpcEndpointIds, id) {
			continue
		}
		if matchesEC2Filters(tagsFromEC2(ep.Tags), aws.ToString(ep.VpcId), "", in.Filters) {
			out = append(out, *ep)
		}
	}
	return &ec2.DescribeVpcEndpointsOutput{VpcEndpoints: out}, nil
}

func (f *fakeAWS) DeleteVpcEndpoints(_ context.Context, in *ec2.DeleteVpcEndpointsInput, _ ...func(*ec2.Options)) (*ec2.DeleteVpcEndpointsOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.recordLocked("ec2", "delete_vpc_endpoints", strings.Join(in.VpcEndpointIds, ","))
	for _, id := range in.VpcEndpointIds {
		if ep := f.vpcEndpoints[id]; ep != nil {
			ep.State = ec2types.StateDeleted
		}
	}
	return &ec2.DeleteVpcEndpointsOutput{}, nil
}

func (f *fakeAWS) DescribeInternetGateways(_ context.Context, in *ec2.DescribeInternetGatewaysInput, _ ...func(*ec2.Options)) (*ec2.DescribeInternetGatewaysOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.recordLocked("ec2", "describe_internet_gateways", "")
	var out []ec2types.InternetGateway
	for _, igw := range f.igws {
		if matchesEC2Filters(tagsFromEC2(igw.Tags), "", "", in.Filters) {
			out = append(out, *igw)
		}
	}
	return &ec2.DescribeInternetGatewaysOutput{InternetGateways: out}, nil
}

func (f *fakeAWS) DetachInternetGateway(_ context.Context, in *ec2.DetachInternetGatewayInput, _ ...func(*ec2.Options)) (*ec2.DetachInternetGatewayOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := aws.ToString(in.InternetGatewayId)
	vpcID := aws.ToString(in.VpcId)
	f.recordLocked("ec2", "detach_internet_gateway", id)
	igw := f.igws[id]
	if igw == nil {
		return nil, apiErr("InvalidInternetGatewayID.NotFound", id, "DetachInternetGateway")
	}
	kept := igw.Attachments[:0]
	for _, a := range igw.Attachments {
		if aws.ToString(a.VpcId) != vpcID {
			kept = append(kept, a)
		}
	}
	igw.Attachments = kept
	return &ec2.DetachInternetGatewayOutput{}, nil
}

func (f *fakeAWS) DeleteInternetGateway(_ context.Context, in *ec2.DeleteInternetGatewayInput, _ ...func(*ec2.Options)) (*ec2.DeleteInternetGatewayOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := aws.ToString(in.InternetGatewayId)
	f.recordLocked("ec2", "delete_internet_gateway", id)
	igw := f.igws[id]
	if igw == nil {
		return nil, apiErr("InvalidInternetGatewayID.NotFound", id, "DeleteInternetGateway")
	}
	if len(igw.Attachments) > 0 {
		return nil, apiErr("DependencyViolation", "IGW still attached", "DeleteInternetGateway")
	}
	delete(f.igws, id)
	return &ec2.DeleteInternetGatewayOutput{}, nil
}

func (f *fakeAWS) DescribeRouteTables(_ context.Context, in *ec2.DescribeRouteTablesInput, _ ...func(*ec2.Options)) (*ec2.DescribeRouteTablesOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.recordLocked("ec2", "describe_route_tables", "")
	var out []ec2types.RouteTable
	for _, rt := range f.routeTables {
		if matchesEC2Filters(tagsFromEC2(rt.Tags), aws.ToString(rt.VpcId), "", in.Filters) {
			out = append(out, *rt)
		}
	}
	return &ec2.DescribeRouteTablesOutput{RouteTables: out}, nil
}

func (f *fakeAWS) DisassociateRouteTable(_ context.Context, in *ec2.DisassociateRouteTableInput, _ ...func(*ec2.Options)) (*ec2.DisassociateRouteTableOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	assocID := aws.ToString(in.AssociationId)
	f.recordLocked("ec2", "disassociate_route_table", assocID)
	for _, rt := range f.routeTables {
		kept := rt.Associations[:0]
		for _, a := range rt.Associations {
			if aws.ToString(a.RouteTableAssociationId) != assocID {
				kept = append(kept, a)
			}
		}
		rt.Associations = kept
	}
	return &ec2.DisassociateRouteTableOutput{}, nil
}

func (f *fakeAWS) DeleteRouteTable(_ context.Context, in *ec2.DeleteRouteTableInput, _ ...func(*ec2.Options)) (*ec2.DeleteRouteTableOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := aws.ToString(in.RouteTableId)
	f.recordLocked("ec2", "delete_route_table", id)
	rt := f.routeTables[id]
	if rt == nil {
		return nil, apiErr("InvalidRouteTableID.NotFound", id, "DeleteRouteTable")
	}
	if len(rt.Associations) > 0 {
		return nil, apiErr("DependencyViolation", "Route table still associated", "DeleteRouteTable")
	}
	delete(f.routeTables, id)
	return &ec2.DeleteRouteTableOutput{}, nil
}

func (f *fakeAWS) DeleteSubnet(_ context.Context, in *ec2.DeleteSubnetInput, _ ...func(*ec2.Options)) (*ec2.DeleteSubnetOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := aws.ToString(in.SubnetId)
	f.recordLocked("ec2", "delete_subnet", id)
	if _, ok := f.subnets[id]; !ok {
		return nil, apiErr("InvalidSubnetID.NotFound", id, "DeleteSubnet")
	}
	for _, eni := range f.enis {
		if aws.ToString(eni.SubnetId) == id {
			return nil, apiErr("DependencyViolation", "Subnet has ENIs", "DeleteSubnet")
		}
	}
	delete(f.subnets, id)
	return &ec2.DeleteSubnetOutput{}, nil
}

func (f *fakeAWS) RevokeSecurityGroupIngress(_ context.Context, in *ec2.RevokeSecurityGroupIngressInput, _ ...func(*ec2.Options)) (*ec2.RevokeSecurityGroupIngressOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := aws.ToString(in.GroupId)
	f.recordLocked("ec2", "revoke_security_group_ingress", id)
	if sg := f.securityGroups[id]; sg != nil {
		sg.IpPermissions = nil
	}
	return &ec2.RevokeSecurityGroupIngressOutput{}, nil
}

func (f *fakeAWS) RevokeSecurityGroupEgress(_ context.Context, in *ec2.RevokeSecurityGroupEgressInput, _ ...func(*ec2.Options)) (*ec2.RevokeSecurityGroupEgressOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := aws.ToString(in.GroupId)
	f.recordLocked("ec2", "revoke_security_group_egress", id)
	if sg := f.securityGroups[id]; sg != nil {
		kept := sg.IpPermissionsEgress[:0]
		for _, p := range sg.IpPermissionsEgress {
			if len(p.UserIdGroupPairs) == 0 {
				kept = append(kept, p)
			}
		}
		sg.IpPermissionsEgress = kept
	}
	return &ec2.RevokeSecurityGroupEgressOutput{}, nil
}

func (f *fakeAWS) DeleteSecurityGroup(_ context.Context, in *ec2.DeleteSecurityGroupInput, _ ...func(*ec2.Options)) (*ec2.DeleteSecurityGroupOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := aws.ToString(in.GroupId)
	f.recordLocked("ec2", "delete_security_group", id)
	sg := f.securityGroups[id]
	if sg == nil {
		return nil, apiErr("InvalidGroup.NotFound", id, "DeleteSecurityGroup")
	}
	if aws.ToString(sg.GroupName) == "default" {
		return nil, apiErr("CannotDelete", "Cannot delete default SG", "DeleteSecurityGroup")
	}
	for otherID, other := range f.securityGroups {
		if otherID == id {
			continue
		}
		for _, perm := range append(append([]ec2types.IpPermission{}, other.IpPermissions...), other.IpPermissionsEgress...) {
			for _, pair := range perm.UserIdGroupPairs {
				if aws.ToString(pair.GroupId) == id {
					return nil, apiErr("DependencyViolation", fmt.Sprintf("SG %s still referenced by %s", id, otherID), "DeleteSecurityGroup")
				}
			}
		}
	}
	delete(f.securityGroups, id)
	return &ec2.DeleteSecurityGroupOutput{}, nil
}

func (f *fakeAWS) DeleteVpc(_ context.Context, in *ec2.DeleteVpcInput, _ ...func(*ec2.Options)) (*ec2.DeleteVpcOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := aws.ToString(in.VpcId)
	f.recordLocked("ec2", "delete_vpc", id)
	if _, ok := f.vpcs[id]; !ok {
		return nil, apiErr("InvalidVpcID.NotFound", id, "DeleteVpc")
	}
	for _, s := range f.subnets {
		if aws.ToString(s.VpcId) == id {
			return nil, apiErr("DependencyViolation", "VPC has subnets", "DeleteVpc")
		}
	}
	for _, sg := range f.securityGroups {
		if aws.ToString(sg.VpcId) == id && aws.ToString(sg.GroupName) != "default" {
			return nil, apiErr("DependencyViolation", "VPC has SGs", "DeleteVpc")
		}
	}
	for _, igw := range f.igws {
		for _, a := range igw.Attachments {
			if aws.ToString(a.VpcId) == id {
				return nil, apiErr("DependencyViolation", "VPC has IGW", "DeleteVpc")
			}
		}
	}
	delete(f.vpcs, id)
	return &ec2.DeleteVpcOutput{}, nil
}

func (f *fakeAWS) DescribeTags(_ context.Context, in *ec2.DescribeTagsInput, _ ...func(*ec2.Options)) (*ec2.DescribeTagsOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.recordLocked("ec2", "describe_tags", "")
	if len(in.Filters) != 3 ||
		aws.ToString(in.Filters[0].Name) != "resource-type" || !containsString(in.Filters[0].Values, "fleet") ||
		aws.ToString(in.Filters[1].Name) != "key" || !containsString(in.Filters[1].Values, RunTagKey) ||
		aws.ToString(in.Filters[2].Name) != "value" {
		return nil, apiErr("InvalidFilter", "unexpected DescribeTags filters", "DescribeTags")
	}
	var out []ec2types.TagDescription
	for fleetID := range f.fleets {
		out = append(out, ec2types.TagDescription{ResourceId: aws.String(fleetID)})
	}
	return &ec2.DescribeTagsOutput{Tags: out}, nil
}

func (f *fakeAWS) DescribeFleets(_ context.Context, in *ec2.DescribeFleetsInput, _ ...func(*ec2.Options)) (*ec2.DescribeFleetsOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.recordLocked("ec2", "describe_fleets", strings.Join(in.FleetIds, ","))
	var out []ec2types.FleetData
	for _, id := range in.FleetIds {
		if fl := f.fleets[id]; fl != nil {
			out = append(out, *fl)
		} else {
			return nil, apiErr("InvalidFleetID.NotFound", id, "DescribeFleets")
		}
	}
	return &ec2.DescribeFleetsOutput{Fleets: out}, nil
}

func (f *fakeAWS) DescribeInstances(_ context.Context, in *ec2.DescribeInstancesInput, _ ...func(*ec2.Options)) (*ec2.DescribeInstancesOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.recordLocked("ec2", "describe_instances", "")
	if f.inLam {
		f.deployedEC2Discovery = append(f.deployedEC2Discovery, aws.ToBool(in.IncludeManagedResources))
	}
	var matched []ec2types.Instance
	for _, inst := range f.instances {
		if matchesEC2Filters(tagsFromEC2(inst.Tags), "", "", in.Filters) {
			matched = append(matched, *inst)
		}
	}
	if len(matched) == 0 {
		return &ec2.DescribeInstancesOutput{}, nil
	}
	return &ec2.DescribeInstancesOutput{Reservations: []ec2types.Reservation{{Instances: matched}}}, nil
}

func (f *fakeAWS) TerminateInstances(_ context.Context, in *ec2.TerminateInstancesInput, _ ...func(*ec2.Options)) (*ec2.TerminateInstancesOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.recordLocked("ec2", "terminate_instances", strings.Join(in.InstanceIds, ","))
	f.terminatedEC2IDs = append(f.terminatedEC2IDs, in.InstanceIds...)
	for _, id := range in.InstanceIds {
		inst := f.instances[id]
		if inst == nil {
			return nil, apiErr("InvalidInstanceID.NotFound", id, "TerminateInstances")
		}
		inst.State = &ec2types.InstanceState{Name: ec2types.InstanceStateNameTerminated}
	}
	return &ec2.TerminateInstancesOutput{}, nil
}

func (f *fakeAWS) DescribeLaunchTemplates(_ context.Context, in *ec2.DescribeLaunchTemplatesInput, _ ...func(*ec2.Options)) (*ec2.DescribeLaunchTemplatesOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.recordLocked("ec2", "describe_launch_templates", "")
	var out []ec2types.LaunchTemplate
	for _, lt := range f.launchTemplates {
		if matchesEC2Filters(tagsFromEC2(lt.Tags), "", "", in.Filters) {
			out = append(out, *lt)
		}
	}
	return &ec2.DescribeLaunchTemplatesOutput{LaunchTemplates: out}, nil
}

func (f *fakeAWS) DeleteLaunchTemplate(_ context.Context, in *ec2.DeleteLaunchTemplateInput, _ ...func(*ec2.Options)) (*ec2.DeleteLaunchTemplateOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := aws.ToString(in.LaunchTemplateId)
	f.recordLocked("ec2", "delete_launch_template", id)
	delete(f.launchTemplates, id)
	return &ec2.DeleteLaunchTemplateOutput{}, nil
}

func (f *fakeAWS) DescribeKeyPairs(_ context.Context, in *ec2.DescribeKeyPairsInput, _ ...func(*ec2.Options)) (*ec2.DescribeKeyPairsOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.recordLocked("ec2", "describe_key_pairs", "")
	var out []ec2types.KeyPairInfo
	for _, kp := range f.keyPairs {
		if matchesEC2Filters(tagsFromEC2(kp.Tags), "", "", in.Filters) {
			out = append(out, *kp)
		}
	}
	return &ec2.DescribeKeyPairsOutput{KeyPairs: out}, nil
}

func (f *fakeAWS) DeleteKeyPair(_ context.Context, in *ec2.DeleteKeyPairInput, _ ...func(*ec2.Options)) (*ec2.DeleteKeyPairOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	name := aws.ToString(in.KeyName)
	f.recordLocked("ec2", "delete_key_pair", name)
	delete(f.keyPairs, name)
	return &ec2.DeleteKeyPairOutput{}, nil
}

func (f *fakeAWS) ListClusters(_ context.Context, _ *ecs.ListClustersInput, _ ...func(*ecs.Options)) (*ecs.ListClustersOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.recordLocked("ecs", "list_clusters", "")
	var arns []string
	for _, c := range f.ecsClusters {
		if aws.ToString(c.Status) != "INACTIVE" {
			arns = append(arns, aws.ToString(c.ClusterArn))
		}
	}
	return &ecs.ListClustersOutput{ClusterArns: arns}, nil
}

func (f *fakeAWS) DescribeClusters(_ context.Context, in *ecs.DescribeClustersInput, _ ...func(*ecs.Options)) (*ecs.DescribeClustersOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.recordLocked("ecs", "describe_clusters", "")
	var out []ecstypes.Cluster
	for _, ref := range in.Clusters {
		name := clusterNameFromARN(ref)
		if c := f.ecsClusters[name]; c != nil {
			out = append(out, *c)
		}
	}
	return &ecs.DescribeClustersOutput{Clusters: out}, nil
}

func (f *fakeAWS) ListServices(_ context.Context, in *ecs.ListServicesInput, _ ...func(*ecs.Options)) (*ecs.ListServicesOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	cname := aws.ToString(in.Cluster)
	f.recordLocked("ecs", "list_services", cname)
	var out []string
	for _, s := range f.ecsServices[cname] {
		out = append(out, s.ARN)
	}
	return &ecs.ListServicesOutput{ServiceArns: out}, nil
}

func (f *fakeAWS) UpdateService(_ context.Context, in *ecs.UpdateServiceInput, _ ...func(*ecs.Options)) (*ecs.UpdateServiceOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	cname := aws.ToString(in.Cluster)
	svc := aws.ToString(in.Service)
	f.recordLocked("ecs", "update_service", svc)
	s := f.ecsServices[cname][svc]
	if s == nil {
		return nil, apiErr("ServiceNotFoundException", svc, "UpdateService")
	}
	if in.DesiredCount != nil {
		s.DesiredCount = *in.DesiredCount
	}
	return &ecs.UpdateServiceOutput{}, nil
}

func (f *fakeAWS) DeleteService(_ context.Context, in *ecs.DeleteServiceInput, _ ...func(*ecs.Options)) (*ecs.DeleteServiceOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	cname := aws.ToString(in.Cluster)
	svc := aws.ToString(in.Service)
	f.recordLocked("ecs", "delete_service", svc)
	if f.ecsServices[cname][svc] == nil {
		return nil, apiErr("ServiceNotFoundException", svc, "DeleteService")
	}
	delete(f.ecsServices[cname], svc)
	return &ecs.DeleteServiceOutput{}, nil
}

func (f *fakeAWS) ListTasks(_ context.Context, in *ecs.ListTasksInput, _ ...func(*ecs.Options)) (*ecs.ListTasksOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	cname := aws.ToString(in.Cluster)
	f.recordLocked("ecs", "list_tasks", cname)
	var out []string
	for _, t := range f.ecsTasks[cname] {
		if aws.ToString(t.Task.LastStatus) != "STOPPED" {
			out = append(out, aws.ToString(t.Task.TaskArn))
		}
	}
	return &ecs.ListTasksOutput{TaskArns: out}, nil
}

func (f *fakeAWS) DescribeTasks(_ context.Context, in *ecs.DescribeTasksInput, _ ...func(*ecs.Options)) (*ecs.DescribeTasksOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	cname := aws.ToString(in.Cluster)
	f.recordLocked("ecs", "describe_tasks", cname)
	var out []ecstypes.Task
	var failures []ecstypes.Failure
	for _, arn := range in.Tasks {
		if t := f.ecsTasks[cname][arn]; t != nil {
			out = append(out, t.Task)
		} else {
			failures = append(failures, ecstypes.Failure{Arn: aws.String(arn), Reason: aws.String("MISSING")})
		}
	}
	return &ecs.DescribeTasksOutput{Tasks: out, Failures: failures}, nil
}

func (f *fakeAWS) StopTask(_ context.Context, in *ecs.StopTaskInput, _ ...func(*ecs.Options)) (*ecs.StopTaskOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	cname := aws.ToString(in.Cluster)
	arn := aws.ToString(in.Task)
	f.recordLocked("ecs", "stop_task", arn)
	if f.failStopTaskErr != nil {
		return nil, f.failStopTaskErr
	}
	if t := f.ecsTasks[cname][arn]; t != nil {
		t.Task.LastStatus = aws.String("STOPPED")
		t.Task.DesiredStatus = aws.String("STOPPED")
	}
	return &ecs.StopTaskOutput{}, nil
}

func (f *fakeAWS) ListContainerInstances(_ context.Context, in *ecs.ListContainerInstancesInput, _ ...func(*ecs.Options)) (*ecs.ListContainerInstancesOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	cname := aws.ToString(in.Cluster)
	f.recordLocked("ecs", "list_container_instances", cname)
	if !f.stuckECSManagedRetirement {
		delete(f.ecsContainerInstances, cname)
		for _, inst := range f.instances {
			if tagsFromEC2(inst.Tags)["aws:ecs:clusterName"] == cname {
				inst.State = &ec2types.InstanceState{Name: ec2types.InstanceStateNameTerminated}
			}
		}
	}
	var out []string
	for _, ci := range f.ecsContainerInstances[cname] {
		out = append(out, ci.ARN)
	}
	return &ecs.ListContainerInstancesOutput{ContainerInstanceArns: out}, nil
}

func (f *fakeAWS) DescribeCapacityProviders(_ context.Context, in *ecs.DescribeCapacityProvidersInput, _ ...func(*ecs.Options)) (*ecs.DescribeCapacityProvidersOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.recordLocked("ecs", "describe_capacity_providers", aws.ToString(in.Cluster))
	var out []ecstypes.CapacityProvider
	for _, cp := range f.ecsCapacityProviders {
		if in.Cluster != nil && aws.ToString(cp.Cluster) != *in.Cluster {
			continue
		}
		out = append(out, *cp)
	}
	return &ecs.DescribeCapacityProvidersOutput{CapacityProviders: out}, nil
}

func (f *fakeAWS) DeleteCapacityProvider(_ context.Context, in *ecs.DeleteCapacityProviderInput, _ ...func(*ecs.Options)) (*ecs.DeleteCapacityProviderOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	name := aws.ToString(in.CapacityProvider)
	f.recordLocked("ecs", "delete_capacity_provider", name)
	cp := f.ecsCapacityProviders[name]
	if cp == nil {
		return nil, apiErr("ClientException", "Capacity provider "+name+" not found", "DeleteCapacityProvider")
	}
	if cp.Type == ecstypes.CapacityProviderTypeManagedInstances && aws.ToString(in.Cluster) != aws.ToString(cp.Cluster) {
		return nil, apiErr("InvalidParameterException", "Managed instances capacity provider requires matching cluster parameter", "DeleteCapacityProvider")
	}
	if len(f.ecsContainerInstances[aws.ToString(cp.Cluster)]) > 0 {
		return nil, apiErr("ClientException", "container instances remain", "DeleteCapacityProvider")
	}
	delete(f.ecsCapacityProviders, name)
	return &ecs.DeleteCapacityProviderOutput{}, nil
}

func (f *fakeAWS) DeleteCluster(_ context.Context, in *ecs.DeleteClusterInput, _ ...func(*ecs.Options)) (*ecs.DeleteClusterOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	cname := aws.ToString(in.Cluster)
	f.recordLocked("ecs", "delete_cluster", cname)
	if f.ecsClusters[cname] == nil {
		return nil, apiErr("ClusterNotFoundException", cname, "DeleteCluster")
	}
	if len(f.ecsServices[cname]) > 0 {
		return nil, apiErr("ClusterContainsServicesException", cname, "DeleteCluster")
	}
	for _, t := range f.ecsTasks[cname] {
		if aws.ToString(t.Task.LastStatus) != "STOPPED" {
			return nil, apiErr("ClusterContainsTasksException", cname, "DeleteCluster")
		}
	}
	for _, cp := range f.ecsCapacityProviders {
		if aws.ToString(cp.Cluster) == cname {
			return nil, apiErr("ClusterContainsCapacityProviderException", cname, "DeleteCluster")
		}
	}
	delete(f.ecsClusters, cname)
	return &ecs.DeleteClusterOutput{}, nil
}

func (f *fakeAWS) ListTaskDefinitionFamilies(_ context.Context, in *ecs.ListTaskDefinitionFamiliesInput, _ ...func(*ecs.Options)) (*ecs.ListTaskDefinitionFamiliesOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	prefix := aws.ToString(in.FamilyPrefix)
	f.recordLocked("ecs", "list_task_definition_families", prefix)
	f.ecsTDCalls = append(f.ecsTDCalls, apiCall{Service: "ecs", Op: "list_task_definition_families", Detail: prefix})
	byFamily := map[string]map[ecstypes.TaskDefinitionStatus]bool{}
	for _, td := range f.ecsTaskDefs {
		if byFamily[td.Family] == nil {
			byFamily[td.Family] = map[ecstypes.TaskDefinitionStatus]bool{}
		}
		byFamily[td.Family][td.Status] = true
	}
	var allFams []string
	for fam := range byFamily {
		allFams = append(allFams, fam)
	}
	sort.Strings(allFams)
	var matched []string
	for _, fam := range allFams {
		if prefix != "" && !strings.HasPrefix(fam, prefix) {
			continue
		}
		st := byFamily[fam]
		if f.ecsTDOmitDIPOnlyFamilies && len(st) == 1 && st[ecstypes.TaskDefinitionStatusDeleteInProgress] {
			continue
		}
		if in.Status == ecstypes.TaskDefinitionFamilyStatusActive && !st[ecstypes.TaskDefinitionStatusActive] {
			continue
		}
		if in.Status == ecstypes.TaskDefinitionFamilyStatusInactive && st[ecstypes.TaskDefinitionStatusActive] {
			continue
		}
		matched = append(matched, fam)
	}
	if f.ecsTDPageSize > 0 {
		start, _ := strconv.Atoi(aws.ToString(in.NextToken))
		end := min(start+f.ecsTDPageSize, len(matched))
		var next *string
		if end < len(matched) {
			next = aws.String(strconv.Itoa(end))
		}
		return &ecs.ListTaskDefinitionFamiliesOutput{Families: matched[start:end], NextToken: next}, nil
	}
	return &ecs.ListTaskDefinitionFamiliesOutput{Families: matched}, nil
}

func (f *fakeAWS) ListTaskDefinitions(_ context.Context, in *ecs.ListTaskDefinitionsInput, _ ...func(*ecs.Options)) (*ecs.ListTaskDefinitionsOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	famExact := aws.ToString(in.FamilyPrefix)
	f.recordLocked("ecs", "list_task_definitions", famExact)
	f.ecsTDCalls = append(f.ecsTDCalls, apiCall{Service: "ecs", Op: "list_task_definitions", Detail: famExact})
	status := in.Status
	if status == "" {
		status = ecstypes.TaskDefinitionStatusActive
	}
	if status == ecstypes.TaskDefinitionStatusDeleteInProgress && in.FamilyPrefix == nil && in.NextToken == nil {
		for arn, rem := range f.ecsTDDeleteInProgress {
			if rem <= 0 {
				delete(f.ecsTDDeleteInProgress, arn)
				if td := f.ecsTaskDefs[arn]; td != nil && td.Status == ecstypes.TaskDefinitionStatusDeleteInProgress {
					delete(f.ecsTaskDefs, arn)
				}
			} else {
				f.ecsTDDeleteInProgress[arn] = rem - 1
			}
		}
	}
	var arns []string
	for arn, td := range f.ecsTaskDefs {
		if td.Status == status && (in.FamilyPrefix == nil || td.Family == famExact) {
			arns = append(arns, arn)
		}
	}
	sort.Strings(arns)
	if f.ecsTDPageSize > 0 {
		start, _ := strconv.Atoi(aws.ToString(in.NextToken))
		end := min(start+f.ecsTDPageSize, len(arns))
		var next *string
		if end < len(arns) {
			next = aws.String(strconv.Itoa(end))
		}
		return &ecs.ListTaskDefinitionsOutput{TaskDefinitionArns: arns[start:end], NextToken: next}, nil
	}
	return &ecs.ListTaskDefinitionsOutput{TaskDefinitionArns: arns}, nil
}

func (f *fakeAWS) ListTagsForResource(_ context.Context, in *ecs.ListTagsForResourceInput, _ ...func(*ecs.Options)) (*ecs.ListTagsForResourceOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	arn := aws.ToString(in.ResourceArn)
	f.recordLocked("ecs", "list_tags_for_resource", arn)
	f.ecsTDTagCalls = append(f.ecsTDTagCalls, arn)
	td := f.ecsTaskDefs[arn]
	if td == nil {
		return nil, apiErr("ClientException", fmt.Sprintf("The specified task definition %s was not found.", arn), "ListTagsForResource")
	}
	return &ecs.ListTagsForResourceOutput{Tags: append([]ecstypes.Tag(nil), td.Tags...)}, nil
}

func (f *fakeAWS) DeregisterTaskDefinition(_ context.Context, in *ecs.DeregisterTaskDefinitionInput, _ ...func(*ecs.Options)) (*ecs.DeregisterTaskDefinitionOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	arn := aws.ToString(in.TaskDefinition)
	f.recordLocked("ecs", "deregister_task_definition", arn)
	f.ecsTDCalls = append(f.ecsTDCalls, apiCall{Service: "ecs", Op: "deregister_task_definition", Detail: arn})
	td := f.ecsTaskDefs[arn]
	if td == nil {
		return nil, apiErr("ClientException", fmt.Sprintf("The specified task definition %s was not found.", arn), "DeregisterTaskDefinition")
	}
	td.Status = ecstypes.TaskDefinitionStatusInactive
	return &ecs.DeregisterTaskDefinitionOutput{TaskDefinition: &ecstypes.TaskDefinition{TaskDefinitionArn: aws.String(arn), Status: td.Status}}, nil
}

func (f *fakeAWS) DeleteTaskDefinitions(_ context.Context, in *ecs.DeleteTaskDefinitionsInput, _ ...func(*ecs.Options)) (*ecs.DeleteTaskDefinitionsOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.recordLocked("ecs", "delete_task_definitions", fmt.Sprintf("%d", len(in.TaskDefinitions)))
	f.ecsTDCalls = append(f.ecsTDCalls, apiCall{Service: "ecs", Op: "delete_task_definitions", Detail: strings.Join(in.TaskDefinitions, ",")})
	if len(in.TaskDefinitions) > 10 {
		return nil, apiErr("ClientException", "DeleteTaskDefinitions accepts at most 10 task definitions per call.", "DeleteTaskDefinitions")
	}
	var deleted []ecstypes.TaskDefinition
	var failures []ecstypes.Failure
	for _, arn := range in.TaskDefinitions {
		if fail, ok := f.ecsTDDeleteFailures[arn]; ok {
			failures = append(failures, fail)
			continue
		}
		td := f.ecsTaskDefs[arn]
		if td == nil {
			failures = append(failures, ecstypes.Failure{Arn: aws.String(arn), Reason: aws.String("MISSING"), Detail: aws.String("not found")})
			continue
		}
		if td.Status != ecstypes.TaskDefinitionStatusInactive {
			failures = append(failures, ecstypes.Failure{Arn: aws.String(arn), Reason: aws.String("CLIENT"), Detail: aws.String("must be INACTIVE")})
			continue
		}
		if _, hasPolls := f.ecsTDDeleteInProgress[arn]; hasPolls {
			td.Status = ecstypes.TaskDefinitionStatusDeleteInProgress
		} else {
			delete(f.ecsTaskDefs, arn)
		}
		deleted = append(deleted, ecstypes.TaskDefinition{
			TaskDefinitionArn: aws.String(arn),
			Status:            ecstypes.TaskDefinitionStatusDeleteInProgress,
		})
	}
	return &ecs.DeleteTaskDefinitionsOutput{TaskDefinitions: deleted, Failures: failures}, nil
}

func (f *fakeAWS) DescribeRepositories(_ context.Context, _ *ecr.DescribeRepositoriesInput, _ ...func(*ecr.Options)) (*ecr.DescribeRepositoriesOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.recordLocked("ecr", "describe_repositories", "")
	var out []ecrtypes.Repository
	for _, r := range f.ecrRepos {
		out = append(out, ecrtypes.Repository{RepositoryName: aws.String(r.Name), RepositoryArn: aws.String(r.ARN)})
	}
	return &ecr.DescribeRepositoriesOutput{Repositories: out}, nil
}

func (f *fakeAWS) ListImages(_ context.Context, in *ecr.ListImagesInput, _ ...func(*ecr.Options)) (*ecr.ListImagesOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	name := aws.ToString(in.RepositoryName)
	f.recordLocked("ecr", "list_images", name)
	r := f.ecrRepos[name]
	if r == nil {
		return nil, apiErr("RepositoryNotFoundException", name, "ListImages")
	}
	return &ecr.ListImagesOutput{ImageIds: append([]ecrtypes.ImageIdentifier(nil), r.Images...)}, nil
}

func (f *fakeAWS) BatchDeleteImage(_ context.Context, in *ecr.BatchDeleteImageInput, _ ...func(*ecr.Options)) (*ecr.BatchDeleteImageOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	name := aws.ToString(in.RepositoryName)
	f.recordLocked("ecr", "batch_delete_image", name)
	r := f.ecrRepos[name]
	if r == nil {
		return nil, apiErr("RepositoryNotFoundException", name, "BatchDeleteImage")
	}
	var failures []ecrtypes.ImageFailure
	deleted := map[string]bool{}
	for _, img := range in.ImageIds {
		d := aws.ToString(img.ImageDigest)
		if f.failECRDeleteDigests[d] {
			failures = append(failures, ecrtypes.ImageFailure{
				ImageId:       &img,
				FailureCode:   ecrtypes.ImageFailureCodeKmsError,
				FailureReason: aws.String("Injected ECR failure"),
			})
		} else if d != "" {
			deleted[d] = true
		}
	}
	kept := r.Images[:0]
	for _, img := range r.Images {
		if !deleted[aws.ToString(img.ImageDigest)] {
			kept = append(kept, img)
		}
	}
	r.Images = kept
	return &ecr.BatchDeleteImageOutput{ImageIds: in.ImageIds, Failures: failures}, nil
}

func (f *fakeAWS) DeleteRepository(_ context.Context, in *ecr.DeleteRepositoryInput, _ ...func(*ecr.Options)) (*ecr.DeleteRepositoryOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	name := aws.ToString(in.RepositoryName)
	f.recordLocked("ecr", "delete_repository", name)
	r := f.ecrRepos[name]
	if r == nil {
		return nil, apiErr("RepositoryNotFoundException", name, "DeleteRepository")
	}
	if len(r.Images) > 0 && !in.Force {
		return nil, apiErr("RepositoryNotEmptyException", name, "DeleteRepository")
	}
	delete(f.ecrRepos, name)
	return &ecr.DeleteRepositoryOutput{}, nil
}

func (f *fakeAWS) CreateKey(_ context.Context, in *kms.CreateKeyInput, _ ...func(*kms.Options)) (*kms.CreateKeyOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	kid := f.nextIDLocked("key")
	f.recordLocked("kms", "create_key", kid)
	arn := fmt.Sprintf("arn:aws:kms:%s:%s:key/%s", Region, f.account, kid)
	k := &fakeKMSKey{
		KeyID:       kid,
		ARN:         arn,
		KeyManager:  kmstypes.KeyManagerTypeCustomer,
		KeyState:    kmstypes.KeyStateEnabled,
		Description: aws.ToString(in.Description),
		Tags:        append([]kmstypes.Tag(nil), in.Tags...),
	}
	f.kmsKeys[kid] = k
	return &kms.CreateKeyOutput{
		KeyMetadata: &kmstypes.KeyMetadata{KeyId: aws.String(k.KeyID), Arn: aws.String(k.ARN), KeyManager: k.KeyManager, KeyState: k.KeyState},
	}, nil
}

func (f *fakeAWS) CreateAlias(_ context.Context, in *kms.CreateAliasInput, _ ...func(*kms.Options)) (*kms.CreateAliasOutput, error) {
	f.mu.Lock()
	name := aws.ToString(in.AliasName)
	target := aws.ToString(in.TargetKeyId)
	f.recordLocked("kms", "create_alias", name)
	f.kmsAliases[name] = kmstypes.AliasListEntry{AliasName: aws.String(name), TargetKeyId: aws.String(target)}
	hook := f.onCreateAlias
	f.mu.Unlock()
	if hook != nil {
		hook(name, target)
	}
	return &kms.CreateAliasOutput{}, nil
}

func (f *fakeAWS) ListKeys(_ context.Context, _ *kms.ListKeysInput, _ ...func(*kms.Options)) (*kms.ListKeysOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.recordLocked("kms", "list_keys", "")
	out := make([]kmstypes.KeyListEntry, 0, len(f.kmsKeys))
	for _, k := range f.kmsKeys {
		out = append(out, kmstypes.KeyListEntry{KeyId: aws.String(k.KeyID), KeyArn: aws.String(k.ARN)})
	}
	return &kms.ListKeysOutput{Keys: out}, nil
}

func (f *fakeAWS) ListAliases(_ context.Context, _ *kms.ListAliasesInput, _ ...func(*kms.Options)) (*kms.ListAliasesOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.recordLocked("kms", "list_aliases", "")
	out := make([]kmstypes.AliasListEntry, 0, len(f.kmsAliases))
	for _, a := range f.kmsAliases {
		out = append(out, a)
	}
	return &kms.ListAliasesOutput{Aliases: out}, nil
}

func (f *fakeAWS) DescribeKey(_ context.Context, in *kms.DescribeKeyInput, _ ...func(*kms.Options)) (*kms.DescribeKeyOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	kid := aws.ToString(in.KeyId)
	f.recordLocked("kms", "describe_key", kid)
	k := f.kmsKeys[kid]
	if k == nil {
		return nil, apiErr("NotFoundException", kid, "DescribeKey")
	}
	return &kms.DescribeKeyOutput{
		KeyMetadata: &kmstypes.KeyMetadata{
			KeyId:        aws.String(k.KeyID),
			Arn:          aws.String(k.ARN),
			KeyManager:   k.KeyManager,
			KeyState:     k.KeyState,
			DeletionDate: k.DeletionDate,
		},
	}, nil
}

func (f *fakeAWS) ListResourceTags(_ context.Context, in *kms.ListResourceTagsInput, _ ...func(*kms.Options)) (*kms.ListResourceTagsOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	kid := aws.ToString(in.KeyId)
	f.recordLocked("kms", "list_resource_tags", kid)
	k := f.kmsKeys[kid]
	if k == nil {
		return nil, apiErr("NotFoundException", kid, "ListResourceTags")
	}
	if k.DenyTagRead {
		return nil, apiErr("AccessDeniedException", "Restricted key", "ListResourceTags")
	}
	return &kms.ListResourceTagsOutput{Tags: append([]kmstypes.Tag(nil), k.Tags...)}, nil
}

func (f *fakeAWS) DeleteAlias(_ context.Context, in *kms.DeleteAliasInput, _ ...func(*kms.Options)) (*kms.DeleteAliasOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	name := aws.ToString(in.AliasName)
	f.recordLocked("kms", "delete_alias", name)
	if _, ok := f.kmsAliases[name]; !ok {
		return nil, apiErr("NotFoundException", name, "DeleteAlias")
	}
	delete(f.kmsAliases, name)
	return &kms.DeleteAliasOutput{}, nil
}

func (f *fakeAWS) DisableKey(_ context.Context, in *kms.DisableKeyInput, _ ...func(*kms.Options)) (*kms.DisableKeyOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	kid := aws.ToString(in.KeyId)
	f.recordLocked("kms", "disable_key", kid)
	k := f.kmsKeys[kid]
	if k == nil {
		return nil, apiErr("NotFoundException", kid, "DisableKey")
	}
	if k.KeyManager != kmstypes.KeyManagerTypeCustomer {
		return nil, apiErr("AccessDeniedException", "Cannot disable AWS key", "DisableKey")
	}
	if k.KeyState == kmstypes.KeyStatePendingDeletion {
		return nil, apiErr("KMSInvalidStateException", "Pending deletion", "DisableKey")
	}
	k.KeyState = kmstypes.KeyStateDisabled
	return &kms.DisableKeyOutput{}, nil
}

func (f *fakeAWS) ScheduleKeyDeletion(_ context.Context, in *kms.ScheduleKeyDeletionInput, _ ...func(*kms.Options)) (*kms.ScheduleKeyDeletionOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	kid := aws.ToString(in.KeyId)
	f.recordLocked("kms", "schedule_key_deletion", kid)
	if f.failKMSScheduleKeys[kid] {
		return nil, apiErr("KMSInternalException", "Injected KMS failure for "+kid, "ScheduleKeyDeletion")
	}
	k := f.kmsKeys[kid]
	if k == nil {
		return nil, apiErr("NotFoundException", kid, "ScheduleKeyDeletion")
	}
	days := int32(30)
	if in.PendingWindowInDays != nil {
		days = *in.PendingWindowInDays
	}
	if days < 7 || days > 30 {
		return nil, apiErr("ValidationException", "PendingWindowInDays must be 7..30", "ScheduleKeyDeletion")
	}
	if k.KeyManager != kmstypes.KeyManagerTypeCustomer {
		return nil, apiErr("AccessDeniedException", "Cannot delete AWS key", "ScheduleKeyDeletion")
	}
	delDate := f.now.Add(time.Duration(days) * 24 * time.Hour)
	k.KeyState = kmstypes.KeyStatePendingDeletion
	k.DeletionDate = &delDate
	k.PendingWindowInDays = days
	return &kms.ScheduleKeyDeletionOutput{
		KeyId:               aws.String(kid),
		DeletionDate:        &delDate,
		KeyState:            kmstypes.KeyStatePendingDeletion,
		PendingWindowInDays: aws.Int32(days),
	}, nil
}

func (f *fakeAWS) DescribeLogGroups(_ context.Context, in *cloudwatchlogs.DescribeLogGroupsInput, _ ...func(*cloudwatchlogs.Options)) (*cloudwatchlogs.DescribeLogGroupsOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	prefix := aws.ToString(in.LogGroupNamePrefix)
	f.recordLocked("logs", "describe_log_groups", prefix)
	var out []logstypes.LogGroup
	for _, g := range f.logGroups {
		if prefix == "" || strings.HasPrefix(g.Name, prefix) {
			out = append(out, logstypes.LogGroup{LogGroupName: aws.String(g.Name), Arn: aws.String(g.ARN)})
		}
	}
	return &cloudwatchlogs.DescribeLogGroupsOutput{LogGroups: out}, nil
}

func (f *fakeAWS) DeleteLogGroup(_ context.Context, in *cloudwatchlogs.DeleteLogGroupInput, _ ...func(*cloudwatchlogs.Options)) (*cloudwatchlogs.DeleteLogGroupOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	name := aws.ToString(in.LogGroupName)
	f.recordLocked("logs", "delete_log_group", name)
	if _, ok := f.logGroups[name]; !ok {
		return nil, apiErr("ResourceNotFoundException", name, "DeleteLogGroup")
	}
	delete(f.logGroups, name)
	return &cloudwatchlogs.DeleteLogGroupOutput{}, nil
}

func (f *fakeAWS) ListUserPools(_ context.Context, _ *cognitoidentityprovider.ListUserPoolsInput, _ ...func(*cognitoidentityprovider.Options)) (*cognitoidentityprovider.ListUserPoolsOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.recordLocked("cognito-idp", "list_user_pools", "")
	if f.denyCognitoList {
		return nil, apiErr("AccessDeniedException", "Denied", "ListUserPools")
	}
	out := make([]cognitotypes.UserPoolDescriptionType, 0, len(f.cognitoPools))
	for _, p := range f.cognitoPools {
		out = append(out, cognitotypes.UserPoolDescriptionType{Id: aws.String(p.ID), Name: aws.String(p.Name)})
	}
	return &cognitoidentityprovider.ListUserPoolsOutput{UserPools: out}, nil
}

func (f *fakeAWS) DescribeUserPool(_ context.Context, in *cognitoidentityprovider.DescribeUserPoolInput, _ ...func(*cognitoidentityprovider.Options)) (*cognitoidentityprovider.DescribeUserPoolOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := aws.ToString(in.UserPoolId)
	f.recordLocked("cognito-idp", "describe_user_pool", id)
	p := f.cognitoPools[id]
	if p == nil {
		return nil, apiErr("ResourceNotFoundException", id, "DescribeUserPool")
	}
	return &cognitoidentityprovider.DescribeUserPoolOutput{
		UserPool: &cognitotypes.UserPoolType{
			Id:           aws.String(p.ID),
			Name:         aws.String(p.Name),
			Domain:       aws.String(p.Domain),
			UserPoolTags: cloneStringMap(p.Tags),
		},
	}, nil
}

func (f *fakeAWS) DeleteUserPoolDomain(_ context.Context, in *cognitoidentityprovider.DeleteUserPoolDomainInput, _ ...func(*cognitoidentityprovider.Options)) (*cognitoidentityprovider.DeleteUserPoolDomainOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := aws.ToString(in.UserPoolId)
	dom := aws.ToString(in.Domain)
	f.recordLocked("cognito-idp", "delete_user_pool_domain", dom)
	if p := f.cognitoPools[id]; p != nil && p.Domain == dom {
		p.Domain = ""
	}
	return &cognitoidentityprovider.DeleteUserPoolDomainOutput{}, nil
}

func (f *fakeAWS) DeleteUserPool(_ context.Context, in *cognitoidentityprovider.DeleteUserPoolInput, _ ...func(*cognitoidentityprovider.Options)) (*cognitoidentityprovider.DeleteUserPoolOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := aws.ToString(in.UserPoolId)
	f.recordLocked("cognito-idp", "delete_user_pool", id)
	if p := f.cognitoPools[id]; p != nil && p.Domain != "" {
		return nil, apiErr("InvalidParameterException", "User pool still has an associated domain", "DeleteUserPool")
	}
	delete(f.cognitoPools, id)
	return &cognitoidentityprovider.DeleteUserPoolOutput{}, nil
}

func (f *fakeAWS) ListPolicyStores(_ context.Context, _ *verifiedpermissions.ListPolicyStoresInput, _ ...func(*verifiedpermissions.Options)) (*verifiedpermissions.ListPolicyStoresOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.recordLocked("verifiedpermissions", "list_policy_stores", "")
	if f.denyAVPList {
		return nil, apiErr("AccessDeniedException", "Denied", "ListPolicyStores")
	}
	out := make([]avptypes.PolicyStoreItem, 0, len(f.avpStores))
	for _, s := range f.avpStores {
		out = append(out, avptypes.PolicyStoreItem{PolicyStoreId: aws.String(s.ID), Arn: aws.String(s.ARN)})
	}
	return &verifiedpermissions.ListPolicyStoresOutput{PolicyStores: out}, nil
}

func (f *fakeAWS) DeletePolicyStore(_ context.Context, in *verifiedpermissions.DeletePolicyStoreInput, _ ...func(*verifiedpermissions.Options)) (*verifiedpermissions.DeletePolicyStoreOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := aws.ToString(in.PolicyStoreId)
	f.recordLocked("verifiedpermissions", "delete_policy_store", id)
	delete(f.avpStores, id)
	return &verifiedpermissions.DeletePolicyStoreOutput{}, nil
}

// Separate wrapper types for services that share method name ListTagsForResource.
type fakeECRClient struct{ *fakeAWS }
type fakeLogsClient struct{ *fakeAWS }
type fakeAVPClient struct{ *fakeAWS }

func (w fakeECRClient) ListTagsForResource(_ context.Context, in *ecr.ListTagsForResourceInput, _ ...func(*ecr.Options)) (*ecr.ListTagsForResourceOutput, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	arn := aws.ToString(in.ResourceArn)
	w.recordLocked("ecr", "list_tags_for_resource", arn)
	for _, r := range w.ecrRepos {
		if r.ARN == arn {
			return &ecr.ListTagsForResourceOutput{Tags: append([]ecrtypes.Tag(nil), r.Tags...)}, nil
		}
	}
	return nil, apiErr("RepositoryNotFoundException", arn, "ListTagsForResource")
}

func (w fakeLogsClient) ListTagsForResource(_ context.Context, in *cloudwatchlogs.ListTagsForResourceInput, _ ...func(*cloudwatchlogs.Options)) (*cloudwatchlogs.ListTagsForResourceOutput, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	arn := aws.ToString(in.ResourceArn)
	w.recordLocked("logs", "list_tags_for_resource", arn)
	for _, g := range w.logGroups {
		if strings.TrimSuffix(g.ARN, ":*") == arn {
			return &cloudwatchlogs.ListTagsForResourceOutput{Tags: cloneStringMap(g.Tags)}, nil
		}
	}
	return nil, apiErr("ResourceNotFoundException", arn, "ListTagsForResource")
}

func (w fakeAVPClient) ListTagsForResource(_ context.Context, in *verifiedpermissions.ListTagsForResourceInput, _ ...func(*verifiedpermissions.Options)) (*verifiedpermissions.ListTagsForResourceOutput, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	arn := aws.ToString(in.ResourceArn)
	w.recordLocked("verifiedpermissions", "list_tags_for_resource", arn)
	for _, s := range w.avpStores {
		if s.ARN == arn {
			return &verifiedpermissions.ListTagsForResourceOutput{Tags: cloneStringMap(s.Tags)}, nil
		}
	}
	return nil, apiErr("ResourceNotFoundException", arn, "ListTagsForResource")
}
