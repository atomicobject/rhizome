package guard

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ecs"
	ecstypes "github.com/aws/aws-sdk-go-v2/service/ecs/types"
)

func (c *RunCleaner) retireTaskDefinitions(ctx context.Context, actions, errs *[]string, invokedInLambda bool) error {
	activeTDs, err := c.listOwnedTaskDefinitions(ctx, ecstypes.TaskDefinitionStatusActive)
	if err != nil {
		return err
	}
	for _, td := range activeTDs {
		// AWS requires regional wildcard authority to deregister active revisions.
		if invokedInLambda {
			*actions = append(*actions, "ecs:operator_deregistration_required "+td.ARN)
			continue
		}
		_, err := c.clients.ECS.DeregisterTaskDefinition(ctx, &ecs.DeregisterTaskDefinitionInput{
			TaskDefinition: aws.String(td.ARN),
		})
		if err != nil {
			if !IsTaskDefinitionNotFound(err) {
				*errs = append(*errs, fmt.Sprintf("ecs:deregister_task_definition %s: %v", td.ARN, err))
			}
			continue
		}
		*actions = append(*actions, "ecs:deregister_task_definition "+td.ARN)
	}

	inactiveTDs, err := c.listOwnedTaskDefinitions(ctx, ecstypes.TaskDefinitionStatusInactive)
	if err != nil {
		return err
	}
	inactiveARNs := make([]string, 0, len(inactiveTDs))
	for _, td := range inactiveTDs {
		inactiveARNs = append(inactiveARNs, td.ARN)
	}

	recordedDIP := make(map[string]struct{})
	for start := 0; start < len(inactiveARNs); start += 10 {
		end := min(start+10, len(inactiveARNs))
		batch := inactiveARNs[start:end]
		resp, err := c.clients.ECS.DeleteTaskDefinitions(ctx, &ecs.DeleteTaskDefinitionsInput{
			TaskDefinitions: batch,
		})
		if err != nil {
			if !IsTaskDefinitionNotFound(err) {
				*errs = append(*errs, fmt.Sprintf("ecs:delete_task_definitions: %v", err))
			}
			continue
		}
		*actions = append(*actions, fmt.Sprintf("ecs:delete_task_definitions (%d)", len(batch)))
		for _, failure := range resp.Failures {
			failedARN := aws.ToString(failure.Arn)
			reason := aws.ToString(failure.Reason)
			detail := aws.ToString(failure.Detail)
			suffix := ""
			if detail != "" {
				suffix = " (" + detail + ")"
			}
			*errs = append(*errs, fmt.Sprintf("ecs:delete_task_definitions failure %s: %s%s", failedARN, reason, suffix))
		}
		for _, deletedTD := range resp.TaskDefinitions {
			tdARN := aws.ToString(deletedTD.TaskDefinitionArn)
			if deletedTD.Status == ecstypes.TaskDefinitionStatusDeleteInProgress && tdARN != "" {
				if _, seen := recordedDIP[tdARN]; !seen {
					recordedDIP[tdARN] = struct{}{}
					*actions = append(*actions, "ecs:task_definition_delete_in_progress "+tdARN)
				}
			}
		}
	}

	currentDIP := func() ([]string, error) {
		dips, err := c.listOwnedTaskDefinitions(ctx, ecstypes.TaskDefinitionStatusDeleteInProgress)
		if err != nil {
			return nil, err
		}
		arns := make([]string, 0, len(dips))
		for _, td := range dips {
			arns = append(arns, td.ARN)
			if _, seen := recordedDIP[td.ARN]; !seen {
				recordedDIP[td.ARN] = struct{}{}
				*actions = append(*actions, "ecs:task_definition_delete_in_progress "+td.ARN)
			}
		}
		return arns, nil
	}

	remainingDIP, err := currentDIP()
	if err != nil {
		return err
	}
	if len(remainingDIP) > 0 && !invokedInLambda {
		drained, err := c.waitUntil(ctx, func() (bool, error) {
			dips, err := currentDIP()
			if err != nil {
				return false, err
			}
			return len(dips) == 0, nil
		}, c.waitTimeout)
		if err != nil {
			return err
		}
		if !drained {
			stillDIP, err := currentDIP()
			if err != nil {
				return err
			}
			if len(stillDIP) > 0 {
				*errs = append(*errs, "ecs:task_definitions still DELETE_IN_PROGRESS: "+strings.Join(stillDIP, ", "))
			}
		}
	}
	return nil
}

func RetireReservation(ctx context.Context, ecsClient ECSAPI, run, account, taskARN string) (ReservationResult, error) {
	if _, err := ValidateRunID(run); err != nil {
		return ReservationResult{}, err
	}
	if _, err := ValidateAccountID(account); err != nil {
		return ReservationResult{}, err
	}
	prefix := fmt.Sprintf("arn:aws:ecs:%s:%s:", Region, account)
	taskPattern := regexp.MustCompile(`\A` + regexp.QuoteMeta(prefix+"task/"+run+"/") + `[0-9a-f]{32}\z`)
	if !taskPattern.MatchString(taskARN) {
		return ReservationResult{}, newGuardError("invalid reservation ARN")
	}
	out, err := ecsClient.DescribeTasks(ctx, &ecs.DescribeTasksInput{
		Cluster: aws.String(run),
		Tasks:   []string{taskARN},
		Include: []ecstypes.TaskField{ecstypes.TaskFieldTags},
	})
	if err != nil {
		return ReservationResult{}, err
	}
	if len(out.Failures) > 0 || len(out.Tasks) != 1 {
		return ReservationResult{}, newGuardError("missing reservation")
	}
	task := out.Tasks[0]
	tags := tagsFromECS(task.Tags)
	tdPattern := regexp.MustCompile(`\A` + regexp.QuoteMeta(prefix+"task-definition/"+run+"-reserve:") + `[0-9]+\z`)
	if aws.ToString(task.TaskArn) != taskARN ||
		aws.ToString(task.ClusterArn) != prefix+"cluster/"+run ||
		aws.ToString(task.StartedBy) != run ||
		aws.ToString(task.Group) != run+":reserve" ||
		tags[RunTagKey] != run ||
		tags["Role"] != "reservation" ||
		!tdPattern.MatchString(aws.ToString(task.TaskDefinitionArn)) {
		return ReservationResult{}, newGuardError("unowned reservation")
	}
	if aws.ToString(task.DesiredStatus) != "STOPPED" {
		if _, err := ecsClient.StopTask(ctx, &ecs.StopTaskInput{
			Cluster: aws.String(run),
			Task:    aws.String(taskARN),
			Reason:  aws.String("reservation cleanup rehearsal"),
		}); err != nil {
			return ReservationResult{}, err
		}
	}
	return ReservationResult{Retired: taskARN}, nil
}
