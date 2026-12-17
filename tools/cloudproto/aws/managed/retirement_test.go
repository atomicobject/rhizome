package managed

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	ecstypes "github.com/aws/aws-sdk-go-v2/service/ecs/types"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
)

func TestReservationCleanupIsScopedAndRepeatable(t *testing.T) {
	ctx := context.Background()
	prefix := fmt.Sprintf("arn:aws:ecs:%s:%s:", testRegion, testAccountID)
	taskARN := prefix + "task/" + testRunID + "/" + strings.Repeat("b", 32)

	baseTask := func() *ecstypes.Task {
		return &ecstypes.Task{
			TaskArn:           aws.String(taskARN),
			ClusterArn:        aws.String(prefix + "cluster/" + testRunID),
			TaskDefinitionArn: aws.String(prefix + "task-definition/" + testRunID + "-reserve:1"),
			Group:             aws.String(testRunID + ":reserve"),
			StartedBy:         aws.String(testRunID),
			DesiredStatus:     aws.String("RUNNING"),
			Tags: []ecstypes.Tag{
				{Key: aws.String("Role"), Value: aws.String("reservation")},
				{Key: aws.String("RunId"), Value: aws.String(testRunID)},
			},
		}
	}

	a := newFakeAWS()
	if _, err := RetireReservation(ctx, a, testRegion, testRunID, testAccountID, prefix+"task/"+testRunID+"/nothex"); !errors.Is(err, ErrCleanup) {
		t.Fatalf("expected invalid ARN ErrCleanup, got %v", err)
	}
	if _, err := RetireReservation(ctx, a, testRegion, testRunID, testAccountID, taskARN); !errors.Is(err, ErrCleanup) {
		t.Fatalf("expected missing reservation ErrCleanup, got %v", err)
	}

	mutations := []struct {
		name   string
		mutate func(*ecstypes.Task)
	}{
		{"taskArn", func(tk *ecstypes.Task) { tk.TaskArn = aws.String("foreign") }},
		{"clusterArn", func(tk *ecstypes.Task) { tk.ClusterArn = aws.String("foreign") }},
		{"taskDefinitionArn", func(tk *ecstypes.Task) { tk.TaskDefinitionArn = aws.String("foreign") }},
		{"group", func(tk *ecstypes.Task) { tk.Group = aws.String("foreign") }},
		{"startedBy", func(tk *ecstypes.Task) { tk.StartedBy = aws.String("foreign") }},
		{"emptyTags", func(tk *ecstypes.Task) { tk.Tags = nil }},
		{"wrongRunTag", func(tk *ecstypes.Task) {
			tk.Tags = []ecstypes.Tag{{Key: aws.String("Role"), Value: aws.String("reservation")}, {Key: aws.String("RunId"), Value: aws.String("rzm-ffffffffffff")}}
		}},
		{"wrongRoleTag", func(tk *ecstypes.Task) {
			tk.Tags = []ecstypes.Tag{{Key: aws.String("Role"), Value: aws.String("reader")}, {Key: aws.String("RunId"), Value: aws.String(testRunID)}}
		}},
	}
	for _, tc := range mutations {
		t.Run(tc.name, func(t *testing.T) {
			fa := newFakeAWS()
			tk := baseTask()
			tc.mutate(tk)
			fa.tasks[taskARN] = tk
			if _, err := RetireReservation(ctx, fa, testRegion, testRunID, testAccountID, taskARN); !errors.Is(err, ErrCleanup) {
				t.Fatalf("expected ErrCleanup for mutated %s, got %v", tc.name, err)
			}
			for _, c := range fa.calls {
				if c.service == "ecs" && c.op == "StopTask" {
					t.Fatalf("StopTask must not be called for unowned reservation (%s)", tc.name)
				}
			}
		})
	}

	fa := newFakeAWS()
	fa.tasks[taskARN] = baseTask()
	res, err := RetireReservation(ctx, fa, testRegion, testRunID, testAccountID, taskARN)
	if err != nil || res.Retired != taskARN {
		t.Fatalf("expected successful retirement, got %+v err=%v", res, err)
	}
	res2, err := RetireReservation(ctx, fa, testRegion, testRunID, testAccountID, taskARN)
	if err != nil || res2.Retired != taskARN {
		t.Fatalf("expected repeatable retirement, got %+v err=%v", res2, err)
	}
	stopCalls := 0
	for _, c := range fa.calls {
		if c.service == "ecs" && c.op == "StopTask" {
			stopCalls++
		}
	}
	if stopCalls != 1 {
		t.Fatalf("expected exactly 1 StopTask call across repeated retirements, got %d", stopCalls)
	}
}

func TestRehearseRetirementNoLocalStopCanMaskFailedExpiryRole(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	a := newFakeAWS()
	bundleDir, pubKey := makeSignedGenpolicyBundle(t, tmp, bundleOpts{})

	m, err := New(
		testAWSConfig(), testRunID, testAccountID, testBucket, testNetwork(), makeArtifactsDir(t, tmp),
		WithGenpolicyBundleDir(bundleDir),
		WithGenpolicyPubKey(pubKey),
		WithRunner(newFakeRunner(a)),
		WithClock(time.Now, noSleep),
		WithClients(a.clients()),
	)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Create(ctx); err != nil {
		t.Fatal(err)
	}

	var waited []int
	waitHosts := func(ctx context.Context, expected int) error {
		waited = append(waited, expected)
		if expected == 1 && len(a.containerInstances) == 0 {
			a.addManagedHost("i-0rehearsal000001", false)
		}
		if expected == 0 {
			hosts, err := m.Hosts(ctx)
			if err != nil {
				return err
			}
			phys, err := PhysicalHostCount(ctx, a, testNetwork()["HostSubnet"])
			if err != nil {
				return err
			}
			if len(hosts) != 0 || phys != 0 {
				return fmt.Errorf("expected 0 hosts, got ecs=%d phys=%d", len(hosts), phys)
			}
		}
		return nil
	}

	a.lambdaInvokeFn = func(_ context.Context, _ *lambda.InvokeInput) (*lambda.InvokeOutput, error) {
		return &lambda.InvokeOutput{StatusCode: 200, FunctionError: aws.String("Unhandled")}, nil
	}
	_, err = m.RehearseRetirement(ctx, RetirementRehearsalConfig{
		FunctionName: "arn:aws:lambda:us-east-1:111122223333:function:rzm-expiry",
		ReservationEvent: func(taskARN string) ([]byte, error) {
			return json.Marshal(map[string]string{"task": taskARN})
		},
		WaitForHosts: waitHosts,
	})
	if !errors.Is(err, ErrCleanup) || !strings.Contains(err.Error(), "invocation failed") {
		t.Fatalf("expected invocation failed ErrCleanup, got %v", err)
	}
	for _, c := range a.calls {
		if c.service == "ecs" && c.op == "StopTask" {
			t.Fatal("failed rehearsal must not call local StopTask to mask failed expiry Lambda")
		}
	}
	for _, w := range waited {
		if w == 0 {
			t.Fatal("failed rehearsal must not wait for 0 hosts")
		}
	}

	a.lambdaInvokeFn = func(_ context.Context, _ *lambda.InvokeInput) (*lambda.InvokeOutput, error) {
		return &lambda.InvokeOutput{StatusCode: 200, Payload: []byte(`{"retired":"wrong"}`)}, nil
	}
	_, err = m.RehearseRetirement(ctx, RetirementRehearsalConfig{
		FunctionName: "arn:aws:lambda:us-east-1:111122223333:function:rzm-expiry",
		ReservationEvent: func(taskARN string) ([]byte, error) {
			return json.Marshal(map[string]string{"task": taskARN})
		},
		WaitForHosts: waitHosts,
	})
	if !errors.Is(err, ErrCleanup) || !strings.Contains(err.Error(), "mismatch") {
		t.Fatalf("expected payload mismatch ErrCleanup, got %v", err)
	}

	waited = nil
	a.lambdaInvokeFn = func(ctx context.Context, in *lambda.InvokeInput) (*lambda.InvokeOutput, error) {
		var evt struct {
			Task string `json:"task"`
		}
		if err := json.Unmarshal(in.Payload, &evt); err != nil {
			return nil, err
		}
		res, err := RetireReservation(ctx, a, testRegion, testRunID, testAccountID, evt.Task)
		if err != nil {
			return &lambda.InvokeOutput{StatusCode: 200, FunctionError: aws.String("Unhandled")}, nil
		}
		outBytes, _ := json.Marshal(res)
		return &lambda.InvokeOutput{StatusCode: 200, Payload: outBytes}, nil
	}
	retiredARN, err := m.RehearseRetirement(ctx, RetirementRehearsalConfig{
		FunctionName: "arn:aws:lambda:us-east-1:111122223333:function:rzm-expiry",
		ReservationEvent: func(taskARN string) ([]byte, error) {
			return json.Marshal(map[string]string{"task": taskARN})
		},
		WaitForHosts: waitHosts,
	})
	if err != nil {
		t.Fatalf("expected successful RehearseRetirement, got %v", err)
	}
	if !strings.HasPrefix(retiredARN, fmt.Sprintf("arn:aws:ecs:%s:%s:task/%s/", testRegion, testAccountID, testRunID)) {
		t.Fatalf("unexpected retiredARN: %q", retiredARN)
	}
	if len(m.ReservationTasks()) != 0 {
		t.Fatalf("expected cached reservations cleared after rehearsal, got %v", m.ReservationTasks())
	}
	if len(waited) != 2 || waited[0] != 1 || waited[1] != 0 {
		t.Fatalf("expected wait sequence [1 0], got %v", waited)
	}
}
