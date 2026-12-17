package experiment

import (
	"context"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/trials"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs"
)

type logs struct{ *cloudwatchlogs.Client }

func (l logs) FindLogGroup(ctx context.Context, name string) (trials.LogGroupInfo, error) {
	pages := cloudwatchlogs.NewDescribeLogGroupsPaginator(l, &cloudwatchlogs.DescribeLogGroupsInput{LogGroupNamePrefix: &name})
	for pages.HasMorePages() {
		p, err := pages.NextPage(ctx)
		if err != nil {
			return trials.LogGroupInfo{}, err
		}
		for _, g := range p.LogGroups {
			if aws.ToString(g.LogGroupName) == name && g.Arn != nil {
				return trials.LogGroupInfo{Name: name, ARN: *g.Arn}, nil
			}
		}
	}
	return trials.LogGroupInfo{}, ErrSafety
}
func (l logs) LogGroupTags(ctx context.Context, arn string) (map[string]string, error) {
	r, err := l.ListTagsForResource(ctx, &cloudwatchlogs.ListTagsForResourceInput{ResourceArn: &arn})
	if err != nil {
		return nil, err
	}
	return r.Tags, nil
}
func (l logs) ScanLogEvents(ctx context.Context, name string, visit func(string) error) error {
	pages := cloudwatchlogs.NewFilterLogEventsPaginator(l, &cloudwatchlogs.FilterLogEventsInput{LogGroupName: &name})
	for pages.HasMorePages() {
		p, err := pages.NextPage(ctx)
		if err != nil {
			return err
		}
		for _, event := range p.Events {
			if err = visit(aws.ToString(event.Message)); err != nil {
				return err
			}
		}
	}
	return nil
}
