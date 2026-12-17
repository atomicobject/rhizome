package guard

import (
	"github.com/aws/aws-sdk-go-v2/aws"
	cfntypes "github.com/aws/aws-sdk-go-v2/service/cloudformation/types"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	ecrtypes "github.com/aws/aws-sdk-go-v2/service/ecr/types"
	ecstypes "github.com/aws/aws-sdk-go-v2/service/ecs/types"
	iamtypes "github.com/aws/aws-sdk-go-v2/service/iam/types"
	kmstypes "github.com/aws/aws-sdk-go-v2/service/kms/types"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
)

func tagsFromCFN(tags []cfntypes.Tag) map[string]string {
	out := make(map[string]string, len(tags))
	for _, t := range tags {
		if t.Key != nil {
			out[*t.Key] = aws.ToString(t.Value)
		}
	}
	return out
}

func tagsFromEC2(tags []ec2types.Tag) map[string]string {
	out := make(map[string]string, len(tags))
	for _, t := range tags {
		if t.Key != nil {
			out[*t.Key] = aws.ToString(t.Value)
		}
	}
	return out
}

func tagsFromECS(tags []ecstypes.Tag) map[string]string {
	out := make(map[string]string, len(tags))
	for _, t := range tags {
		if t.Key != nil {
			out[*t.Key] = aws.ToString(t.Value)
		}
	}
	return out
}

func tagsFromECR(tags []ecrtypes.Tag) map[string]string {
	out := make(map[string]string, len(tags))
	for _, t := range tags {
		if t.Key != nil {
			out[*t.Key] = aws.ToString(t.Value)
		}
	}
	return out
}

func tagsFromIAM(tags []iamtypes.Tag) map[string]string {
	out := make(map[string]string, len(tags))
	for _, t := range tags {
		if t.Key != nil {
			out[*t.Key] = aws.ToString(t.Value)
		}
	}
	return out
}

func tagsFromKMS(tags []kmstypes.Tag) map[string]string {
	out := make(map[string]string, len(tags))
	for _, t := range tags {
		if t.TagKey != nil {
			out[*t.TagKey] = aws.ToString(t.TagValue)
		}
	}
	return out
}

func tagsFromS3(tags []s3types.Tag) map[string]string {
	out := make(map[string]string, len(tags))
	for _, t := range tags {
		if t.Key != nil {
			out[*t.Key] = aws.ToString(t.Value)
		}
	}
	return out
}

type tagPair struct{ key, value string }

func baseTagPairs(run, name, expiresAt, purpose, rehearsalID string) []tagPair {
	pairs := []tagPair{
		{RunTagKey, run},
		{"Name", name},
		{ManagedByTagKey, ManagedByTagValue},
		{ExpiresAtTagKey, expiresAt},
	}
	if purpose != "" {
		pairs = append(pairs, tagPair{PurposeTagKey, purpose})
	}
	if rehearsalID != "" {
		pairs = append(pairs, tagPair{RehearsalIDTagKey, rehearsalID})
	}
	return pairs
}

func baseCFNTags(run, name, expiresAt, purpose, rehearsalID string) []cfntypes.Tag {
	pairs := baseTagPairs(run, name, expiresAt, purpose, rehearsalID)
	out := make([]cfntypes.Tag, len(pairs))
	for i, p := range pairs {
		out[i] = cfntypes.Tag{Key: aws.String(p.key), Value: aws.String(p.value)}
	}
	return out
}

func baseEC2Tags(run, name, expiresAt, purpose, rehearsalID string) []ec2types.Tag {
	pairs := baseTagPairs(run, name, expiresAt, purpose, rehearsalID)
	out := make([]ec2types.Tag, len(pairs))
	for i, p := range pairs {
		out[i] = ec2types.Tag{Key: aws.String(p.key), Value: aws.String(p.value)}
	}
	return out
}

func baseS3Tags(run, name, expiresAt, purpose, rehearsalID string) []s3types.Tag {
	pairs := baseTagPairs(run, name, expiresAt, purpose, rehearsalID)
	out := make([]s3types.Tag, len(pairs))
	for i, p := range pairs {
		out[i] = s3types.Tag{Key: aws.String(p.key), Value: aws.String(p.value)}
	}
	return out
}
