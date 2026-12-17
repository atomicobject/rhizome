package managed

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ecs"
	ecstypes "github.com/aws/aws-sdk-go-v2/service/ecs/types"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	lambdatypes "github.com/aws/aws-sdk-go-v2/service/lambda/types"
)

const maxRetirementPayloadBytes = 2048

func RetireReservation(
	ctx context.Context,
	ecsClient ECSAPI,
	region, run, account, taskARN string,
) (ReservationRetirementResult, error) {
	if ecsClient == nil {
		return ReservationRetirementResult{}, errf(ErrValidation, "ECS client is required")
	}
	if strings.TrimSpace(region) == "" {
		return ReservationRetirementResult{}, errf(ErrValidation, "region is required")
	}
	if _, err := ValidateRunID(run); err != nil {
		return ReservationRetirementResult{}, err
	}
	if _, err := ValidateAccountID(account); err != nil {
		return ReservationRetirementResult{}, err
	}
	prefix := fmt.Sprintf("arn:aws:ecs:%s:%s:", region, account)
	taskPattern := regexp.MustCompile("^" + regexp.QuoteMeta(prefix+"task/"+run+"/") + "[0-9a-f]{32}$")
	if !taskPattern.MatchString(taskARN) {
		return ReservationRetirementResult{}, errf(ErrCleanup, "invalid reservation ARN")
	}
	tdPattern := regexp.MustCompile("^" + regexp.QuoteMeta(prefix+"task-definition/"+run+"-reserve:") + "[0-9]+$")

	resp, err := ecsClient.DescribeTasks(ctx, &ecs.DescribeTasksInput{
		Cluster: aws.String(run),
		Tasks:   []string{taskARN},
		Include: []ecstypes.TaskField{ecstypes.TaskFieldTags},
	})
	if err != nil {
		return ReservationRetirementResult{}, wrapf(ErrCleanup, err, "describe reservation task %s", taskARN)
	}
	if len(resp.Failures) > 0 || len(resp.Tasks) != 1 {
		return ReservationRetirementResult{}, errf(ErrCleanup, "missing reservation")
	}
	task := resp.Tasks[0]
	tags := ecsTagsToMap(task.Tags)
	owned := aws.ToString(task.TaskArn) == taskARN &&
		aws.ToString(task.ClusterArn) == prefix+"cluster/"+run &&
		aws.ToString(task.StartedBy) == run &&
		aws.ToString(task.Group) == run+":reserve" &&
		tags["RunId"] == run &&
		tags["Role"] == "reservation" &&
		tdPattern.MatchString(aws.ToString(task.TaskDefinitionArn))
	if !owned {
		return ReservationRetirementResult{}, errf(ErrCleanup, "unowned reservation")
	}
	if aws.ToString(task.DesiredStatus) != string(ecstypes.DesiredStatusStopped) {
		if _, err := ecsClient.StopTask(ctx, &ecs.StopTaskInput{
			Cluster: aws.String(run),
			Task:    aws.String(taskARN),
			Reason:  aws.String("reservation cleanup rehearsal"),
		}); err != nil {
			return ReservationRetirementResult{}, wrapf(ErrCleanup, err, "stop reservation task %s", taskARN)
		}
	}
	return ReservationRetirementResult{Retired: taskARN}, nil
}

func (m *Managed) RehearseRetirement(ctx context.Context, cfg RetirementRehearsalConfig) (string, error) {
	lambdaClient := cfg.LambdaClient
	if lambdaClient == nil {
		lambdaClient = m.lambda
	}
	if lambdaClient == nil {
		return "", errf(ErrValidation, "lambda client is required for retirement rehearsal")
	}
	if strings.TrimSpace(cfg.FunctionName) == "" {
		return "", errf(ErrValidation, "function name is required for retirement rehearsal")
	}
	if cfg.ReservationEvent == nil {
		return "", errf(ErrValidation, "reservation event builder is required for retirement rehearsal")
	}
	waitHosts := cfg.WaitForHosts
	if waitHosts == nil {
		waitHosts = func(ctx context.Context, expected int) error {
			if expected == 0 {
				return m.waitForZeroHosts(ctx)
			}
			return m.waitForHostCount(ctx, expected)
		}
	}

	if err := m.Floor(ctx, 1); err != nil {
		return "", err
	}
	if err := waitHosts(ctx, 1); err != nil {
		return "", err
	}
	reservations := m.ReservationTasks()
	if len(reservations) == 0 {
		var err error
		reservations, err = m.Reservations(ctx)
		if err != nil {
			return "", err
		}
	}
	if len(reservations) != 1 {
		return "", errf(ErrCleanup, "expected exactly 1 reservation task for rehearsal, got %d", len(reservations))
	}
	taskARN := reservations[0]

	payload, err := cfg.ReservationEvent(taskARN)
	if err != nil {
		return "", wrapf(ErrCleanup, err, "build reservation rehearsal event")
	}
	invokeOut, err := lambdaClient.Invoke(ctx, &lambda.InvokeInput{
		FunctionName:   aws.String(cfg.FunctionName),
		InvocationType: lambdatypes.InvocationTypeRequestResponse,
		Payload:        payload,
	})
	if err != nil {
		return "", wrapf(ErrCleanup, err, "reservation cleanup invocation failed")
	}
	if invokeOut == nil || invokeOut.StatusCode != 200 || aws.ToString(invokeOut.FunctionError) != "" {
		return "", errf(ErrCleanup, "reservation cleanup invocation failed")
	}
	if len(invokeOut.Payload) > maxRetirementPayloadBytes {
		return "", errf(ErrCleanup, "reservation cleanup payload exceeds %d bytes", maxRetirementPayloadBytes)
	}
	var res ReservationRetirementResult
	if err := json.Unmarshal(invokeOut.Payload, &res); err != nil || res.Retired != taskARN {
		return "", errf(ErrCleanup, "reservation cleanup mismatch")
	}

	m.mu.Lock()
	m.reservations = nil
	m.mu.Unlock()
	if err := waitHosts(ctx, 0); err != nil {
		return "", err
	}
	return taskARN, nil
}
