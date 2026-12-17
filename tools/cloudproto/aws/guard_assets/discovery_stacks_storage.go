package guard

import (
	"context"
	"sort"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudformation"
	cfntypes "github.com/aws/aws-sdk-go-v2/service/cloudformation/types"
	"github.com/aws/aws-sdk-go-v2/service/ecr"
	ecrtypes "github.com/aws/aws-sdk-go-v2/service/ecr/types"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

func (c *RunCleaner) listOwnedStacks(ctx context.Context, excludeGuard bool) ([]cfntypes.Stack, error) {
	var summaries []cfntypes.StackSummary
	var nextToken *string
	for {
		out, err := c.clients.CFN.ListStacks(ctx, &cloudformation.ListStacksInput{
			StackStatusFilter: ActiveCFNStatuses,
			NextToken:         nextToken,
		})
		if err != nil {
			return nil, err
		}
		summaries = append(summaries, out.StackSummaries...)
		if out.NextToken == nil || *out.NextToken == "" {
			break
		}
		nextToken = out.NextToken
	}

	var owned []cfntypes.Stack
	seen := make(map[string]struct{})
	for _, summary := range summaries {
		name := aws.ToString(summary.StackName)
		if _, ok := seen[name]; ok || !HasRunPrefix(name, c.run, false) {
			continue
		}
		if excludeGuard && IsGuardStack(name, c.run) {
			continue
		}
		desc, err := c.clients.CFN.DescribeStacks(ctx, &cloudformation.DescribeStacksInput{
			StackName: aws.String(name),
		})
		if err != nil {
			if IsNotFound(err) {
				continue
			}
			return nil, err
		}
		for _, stack := range desc.Stacks {
			if stack.StackStatus == cfntypes.StackStatusDeleteComplete {
				continue
			}
			tags := tagsFromCFN(stack.Tags)
			if IsOwnedNamed(name, tags, c.run, false) {
				owned = append(owned, stack)
				seen[name] = struct{}{}
			}
		}
	}
	return owned, nil
}

func (c *RunCleaner) listRehearsalStacks(ctx context.Context, rehearsalID string) ([]cfntypes.Stack, error) {
	rstack := RehearsalStackName(c.run)
	desc, err := c.clients.CFN.DescribeStacks(ctx, &cloudformation.DescribeStacksInput{
		StackName: aws.String(rstack),
	})
	if err != nil {
		if IsNotFound(err) {
			return nil, nil
		}
		return nil, err
	}
	var matched []cfntypes.Stack
	for _, stack := range desc.Stacks {
		if stack.StackStatus == cfntypes.StackStatusDeleteComplete {
			continue
		}
		tags := tagsFromCFN(stack.Tags)
		if tags[RunTagKey] == c.run &&
			tags[PurposeTagKey] == RehearsalPurpose &&
			tags[RehearsalIDTagKey] == rehearsalID {
			matched = append(matched, stack)
		}
	}
	return matched, nil
}

func (c *RunCleaner) listOwnedBuckets(ctx context.Context, rehearsalOnly bool, rehearsalID string) ([]string, error) {
	out, err := c.clients.S3.ListBuckets(ctx, &s3.ListBucketsInput{})
	if err != nil {
		return nil, err
	}
	expectedRehearsalBucket := RehearsalBucketName(c.run, c.account)
	var owned []string
	for _, bucket := range out.Buckets {
		name := aws.ToString(bucket.Name)
		if rehearsalOnly {
			if name != expectedRehearsalBucket {
				continue
			}
		} else if !HasRunPrefix(name, c.run, false) {
			continue
		}
		tagOut, err := c.clients.S3.GetBucketTagging(ctx, &s3.GetBucketTaggingInput{
			Bucket:              aws.String(name),
			ExpectedBucketOwner: aws.String(c.account),
		})
		if err != nil {
			if IsNotFound(err) {
				continue
			}
			return nil, err
		}
		tags := tagsFromS3(tagOut.TagSet)
		if tags[RunTagKey] != c.run {
			continue
		}
		if rehearsalOnly {
			if tags[PurposeTagKey] != RehearsalPurpose {
				continue
			}
			if rehearsalID != "" && tags[RehearsalIDTagKey] != rehearsalID {
				continue
			}
		}
		owned = append(owned, name)
	}
	sort.Strings(owned)
	return owned, nil
}

func (c *RunCleaner) listOwnedECRRepositories(ctx context.Context) ([]ecrtypes.Repository, error) {
	var repos []ecrtypes.Repository
	var nextToken *string
	for {
		out, err := c.clients.ECR.DescribeRepositories(ctx, &ecr.DescribeRepositoriesInput{
			NextToken: nextToken,
		})
		if err != nil {
			if IsNotFound(err) {
				return nil, nil
			}
			return nil, err
		}
		repos = append(repos, out.Repositories...)
		if out.NextToken == nil || *out.NextToken == "" {
			break
		}
		nextToken = out.NextToken
	}
	var owned []ecrtypes.Repository
	for _, repo := range repos {
		name := aws.ToString(repo.RepositoryName)
		if !HasRunPrefix(name, c.run, true) {
			continue
		}
		tagOut, err := c.clients.ECR.ListTagsForResource(ctx, &ecr.ListTagsForResourceInput{
			ResourceArn: repo.RepositoryArn,
		})
		if err != nil {
			if IsNotFound(err) {
				continue
			}
			return nil, err
		}
		if tagsFromECR(tagOut.Tags)[RunTagKey] == c.run {
			owned = append(owned, repo)
		}
	}
	return owned, nil
}
