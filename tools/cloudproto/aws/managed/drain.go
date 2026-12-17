package managed

import (
	"context"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ecs"
	ecstypes "github.com/aws/aws-sdk-go-v2/service/ecs/types"
)

func (m *Managed) listActiveReservationTasks(ctx context.Context) ([]string, error) {
	seen := make(map[string]struct{})
	var nextToken *string
	for {
		resp, err := m.ecs.ListTasks(ctx, &ecs.ListTasksInput{
			Cluster:       aws.String(m.clusterName),
			Family:        aws.String(m.reserveFamily),
			DesiredStatus: ecstypes.DesiredStatusRunning,
			NextToken:     nextToken,
		})
		if err != nil {
			if clientErrorCode(err) == "ClusterNotFoundException" {
				return []string{}, nil
			}
			return nil, wrapf(ErrManaged, err, "list reservation tasks")
		}
		for _, arn := range resp.TaskArns {
			seen[arn] = struct{}{}
		}
		if aws.ToString(resp.NextToken) == "" {
			break
		}
		nextToken = resp.NextToken
	}
	return sortedKeys(seen), nil
}

func (m *Managed) listClusterContainerInstanceARNs(ctx context.Context) ([]string, error) {
	seen := make(map[string]struct{})
	statuses := []ecstypes.ContainerInstanceStatus{
		ecstypes.ContainerInstanceStatusActive,
		ecstypes.ContainerInstanceStatusRegistering,
		ecstypes.ContainerInstanceStatusDraining,
		ecstypes.ContainerInstanceStatusDeregistering,
	}
	for _, st := range statuses {
		var nextToken *string
		for {
			resp, err := m.ecs.ListContainerInstances(ctx, &ecs.ListContainerInstancesInput{
				Cluster:   aws.String(m.clusterName),
				Status:    st,
				NextToken: nextToken,
			})
			if err != nil {
				if clientErrorCode(err) == "ClusterNotFoundException" {
					return []string{}, nil
				}
				return nil, wrapf(ErrManaged, err, "list container instances")
			}
			for _, arn := range resp.ContainerInstanceArns {
				seen[arn] = struct{}{}
			}
			if aws.ToString(resp.NextToken) == "" {
				break
			}
			nextToken = resp.NextToken
		}
	}
	return sortedKeys(seen), nil
}

func (m *Managed) stopAllClusterTasks(ctx context.Context) error {
	deadline := m.now().Add(m.drainTimeout)
	stoppedOnce := make(map[string]struct{})
	for {
		active := make(map[string]struct{})
		for _, desired := range []ecstypes.DesiredStatus{ecstypes.DesiredStatusRunning, ecstypes.DesiredStatusPending} {
			var nextToken *string
			for {
				resp, err := m.ecs.ListTasks(ctx, &ecs.ListTasksInput{
					Cluster:       aws.String(m.clusterName),
					DesiredStatus: desired,
					NextToken:     nextToken,
				})
				if err != nil {
					if clientErrorCode(err) == "ClusterNotFoundException" {
						return nil
					}
					return wrapf(ErrCleanup, err, "list tasks during close")
				}
				for _, arn := range resp.TaskArns {
					active[arn] = struct{}{}
				}
				if aws.ToString(resp.NextToken) == "" {
					break
				}
				nextToken = resp.NextToken
			}
		}
		if len(active) == 0 {
			return nil
		}
		stoppedNow := false
		for _, arn := range sortedKeys(active) {
			if _, ok := stoppedOnce[arn]; !ok {
				if err := m.Stop(ctx, arn); err != nil {
					return err
				}
				stoppedOnce[arn] = struct{}{}
				stoppedNow = true
			}
		}
		if stoppedNow && !m.now().Before(deadline) {
			continue
		}
		if !m.now().Before(deadline) {
			return errf(ErrCleanup, "timed out stopping tasks in cluster %s: %v", m.clusterName, sortedKeys(active))
		}
		if err := m.sleep(ctx, m.pollInterval); err != nil {
			return wrapf(ErrCleanup, err, "wait stopping tasks")
		}
	}
}

func (m *Managed) waitForZeroHosts(ctx context.Context) error {
	deadline := m.now().Add(m.drainTimeout)
	for {
		remaining, err := m.Hosts(ctx)
		if err != nil {
			return err
		}
		physical, err := PhysicalHostCount(ctx, m.ec2, m.network.HostSubnet)
		if err != nil {
			return err
		}
		if len(remaining) == 0 && physical == 0 {
			return nil
		}
		if !m.now().Before(deadline) {
			return errf(
				ErrCleanup,
				"timed out waiting for ECS Managed Instances retirement in %s: %v, physical=%d",
				m.clusterName, remaining, physical,
			)
		}
		if err := m.sleep(ctx, m.pollInterval); err != nil {
			return wrapf(ErrCleanup, err, "wait for zero hosts")
		}
	}
}

func (m *Managed) waitForHostCount(ctx context.Context, expected int) error {
	deadline := m.now().Add(m.drainTimeout)
	for {
		hosts, err := m.Hosts(ctx)
		if err != nil {
			return err
		}
		if len(hosts) > HostCapMaxHosts {
			return errf(ErrHostCap, "host limit exceeded: %d", len(hosts))
		}
		physical, err := PhysicalHostCount(ctx, m.ec2, m.network.HostSubnet)
		if err != nil {
			return err
		}
		if physical > HostCapMaxHosts {
			return errf(ErrHostCap, "physical host limit exceeded: %d", physical)
		}
		reservations := m.ReservationTasks()
		allHealthy := true
		for _, arn := range reservations {
			ok, err := m.Healthy(ctx, arn)
			if err != nil {
				return err
			}
			if !ok {
				allHealthy = false
				break
			}
		}
		if len(hosts) == expected && physical == expected && allHealthy {
			return nil
		}
		if !m.now().Before(deadline) {
			return errf(ErrCleanup, "host transition timeout: expected=%d hosts=%d physical=%d", expected, len(hosts), physical)
		}
		if err := m.sleep(ctx, m.pollInterval); err != nil {
			return wrapf(ErrCleanup, err, "wait for host count %d", expected)
		}
	}
}
