package guard

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ecr"
	ecrtypes "github.com/aws/aws-sdk-go-v2/service/ecr/types"
	"github.com/aws/aws-sdk-go-v2/service/ecs"
	ecstypes "github.com/aws/aws-sdk-go-v2/service/ecs/types"
)

func (c *RunCleaner) drainAndDeleteECS(ctx context.Context, actions, errs *[]string) error {
	ownedClusters, err := c.listOwnedECSClusters(ctx)
	if err != nil {
		return err
	}
	clusterNames := make([]string, 0, len(ownedClusters))
	for _, cluster := range ownedClusters {
		clusterNames = append(clusterNames, aws.ToString(cluster.ClusterName))
	}

	for _, cname := range clusterNames {
		services, err := c.listClusterServices(ctx, cname)
		if err != nil {
			return err
		}
		for _, svcARN := range services {
			_, err := c.clients.ECS.UpdateService(ctx, &ecs.UpdateServiceInput{
				Cluster:      aws.String(cname),
				Service:      aws.String(svcARN),
				DesiredCount: aws.Int32(0),
			})
			if err != nil {
				if !IsNotFound(err) {
					*errs = append(*errs, fmt.Sprintf("ecs:update_service %s: %v", svcARN, err))
				}
				continue
			}
			*actions = append(*actions, "ecs:update_service desired=0 "+svcARN)
		}

		tasks, err := c.listClusterTasks(ctx, cname)
		if err != nil {
			return err
		}
		for _, taskARN := range tasks {
			_, err := c.clients.ECS.StopTask(ctx, &ecs.StopTaskInput{
				Cluster: aws.String(cname),
				Task:    aws.String(taskARN),
				Reason:  aws.String("rhizome guard cleanup " + c.run),
			})
			if err != nil {
				if !IsNotFound(err) {
					*errs = append(*errs, fmt.Sprintf("ecs:stop_task %s: %v", taskARN, err))
				}
				continue
			}
			*actions = append(*actions, "ecs:stop_task "+taskARN)
		}

		if len(*errs) > 0 {
			return nil
		}
		if len(tasks) > 0 || len(services) > 0 {
			drained, err := c.waitUntil(ctx, func() (bool, error) {
				rem, err := c.listClusterTasks(ctx, cname)
				if err != nil {
					return false, err
				}
				return len(rem) == 0, nil
			}, c.waitTimeout)
			if err != nil {
				return err
			}
			if !drained {
				*errs = append(*errs, fmt.Sprintf("ecs:tasks did not drain in cluster %s", cname))
				return nil
			}
		}

		for _, svcARN := range services {
			_, err := c.clients.ECS.DeleteService(ctx, &ecs.DeleteServiceInput{
				Cluster: aws.String(cname),
				Service: aws.String(svcARN),
				Force:   aws.Bool(true),
			})
			if err != nil {
				if !IsNotFound(err) {
					*errs = append(*errs, fmt.Sprintf("ecs:delete_service %s: %v", svcARN, err))
				}
				continue
			}
			*actions = append(*actions, "ecs:delete_service "+svcARN)
		}
	}

	if len(*errs) > 0 {
		return nil
	}

	ciStatuses := []ecstypes.ContainerInstanceStatus{
		ecstypes.ContainerInstanceStatusActive,
		ecstypes.ContainerInstanceStatusDraining,
		ecstypes.ContainerInstanceStatusRegistering,
		ecstypes.ContainerInstanceStatusDeregistering,
	}
	hostsRetired, err := c.waitUntil(ctx, func() (bool, error) {
		for _, cname := range clusterNames {
			for _, st := range ciStatuses {
				out, err := c.clients.ECS.ListContainerInstances(ctx, &ecs.ListContainerInstancesInput{
					Cluster: aws.String(cname),
					Status:  st,
				})
				if err != nil {
					return false, err
				}
				if len(out.ContainerInstanceArns) > 0 {
					return false, nil
				}
			}
		}
		_, managed, err := c.listOwnedEC2Instances(ctx)
		if err != nil {
			return false, err
		}
		return len(managed) == 0, nil
	}, c.waitTimeout)
	if err != nil {
		return err
	}
	if !hostsRetired {
		*errs = append(*errs, "ecs:hosts still present, retaining capacity provider")
		return nil
	}

	capacityProviders, err := c.listOwnedCapacityProviders(ctx, clusterNames)
	if err != nil {
		return err
	}
	for _, cp := range capacityProviders {
		cpName := aws.ToString(cp.Provider.Name)
		cpCluster := aws.ToString(cp.Provider.Cluster)
		if cpCluster == "" && (cp.Provider.ManagedInstancesProvider != nil || cp.Provider.Type == ecstypes.CapacityProviderTypeManagedInstances) {
			cpCluster = cp.InferredCluster
		}
		in := &ecs.DeleteCapacityProviderInput{CapacityProvider: aws.String(cpName)}
		if cpCluster != "" {
			in.Cluster = aws.String(cpCluster)
		}
		_, err := c.clients.ECS.DeleteCapacityProvider(ctx, in)
		if err != nil {
			if !IsNotFound(err) {
				*errs = append(*errs, fmt.Sprintf("ecs:delete_capacity_provider %s: %v", cpName, err))
			}
			continue
		}
		*actions = append(*actions, "ecs:delete_capacity_provider "+cpName)
	}

	if len(capacityProviders) > 0 {
		retired, err := c.waitUntil(ctx, func() (bool, error) {
			rem, err := c.listOwnedCapacityProviders(ctx, clusterNames)
			if err != nil {
				return false, err
			}
			return len(rem) == 0, nil
		}, c.waitTimeout)
		if err != nil {
			return err
		}
		if !retired {
			*errs = append(*errs, "ecs:capacity_providers did not finish deleting")
		}
	}

	if len(*errs) > 0 {
		return nil
	}

	for _, cname := range clusterNames {
		_, err := c.clients.ECS.DeleteCluster(ctx, &ecs.DeleteClusterInput{
			Cluster: aws.String(cname),
		})
		if err != nil {
			if !IsNotFound(err) {
				*errs = append(*errs, fmt.Sprintf("ecs:delete_cluster %s: %v", cname, err))
			}
			continue
		}
		*actions = append(*actions, "ecs:delete_cluster "+cname)
	}
	return nil
}

func (c *RunCleaner) terminateDirectEC2Instances(ctx context.Context, actions, errs *[]string) error {
	direct, _, err := c.listOwnedEC2Instances(ctx)
	if err != nil {
		return err
	}
	if len(direct) == 0 {
		return nil
	}
	ids := make([]string, 0, len(direct))
	for _, inst := range direct {
		ids = append(ids, aws.ToString(inst.InstanceId))
	}
	sort.Strings(ids)
	_, err = c.clients.EC2.TerminateInstances(ctx, &ec2.TerminateInstancesInput{
		InstanceIds: ids,
	})
	if err != nil {
		if !IsNotFound(err) {
			*errs = append(*errs, fmt.Sprintf("ec2:terminate_instances %v: %v", ids, err))
		}
		return nil
	}
	*actions = append(*actions, "ec2:terminate_instances "+strings.Join(ids, ","))

	terminated, err := c.waitUntil(ctx, func() (bool, error) {
		rem, _, err := c.listOwnedEC2Instances(ctx)
		if err != nil {
			return false, err
		}
		return len(rem) == 0, nil
	}, c.waitTimeout)
	if err != nil {
		return err
	}
	if !terminated {
		*errs = append(*errs, fmt.Sprintf("ec2:direct instances did not terminate: %v", ids))
	}
	return nil
}

func (c *RunCleaner) emptyECRRepositories(ctx context.Context, actions, errs *[]string, deleteRepos bool) error {
	repos, err := c.listOwnedECRRepositories(ctx)
	if err != nil {
		return err
	}
	for _, repo := range repos {
		name := aws.ToString(repo.RepositoryName)
		var images []ecrtypes.ImageIdentifier
		var nextToken *string
		listFailed := false
		for {
			out, err := c.clients.ECR.ListImages(ctx, &ecr.ListImagesInput{
				RepositoryName: aws.String(name),
				NextToken:      nextToken,
			})
			if err != nil {
				if !IsNotFound(err) {
					*errs = append(*errs, fmt.Sprintf("ecr:list_images %s: %v", name, err))
				}
				listFailed = true
				break
			}
			images = append(images, out.ImageIds...)
			if out.NextToken == nil || *out.NextToken == "" {
				break
			}
			nextToken = out.NextToken
		}
		if listFailed {
			continue
		}

		for start := 0; start < len(images); start += 100 {
			end := min(start+100, len(images))
			batch := images[start:end]
			resp, err := c.clients.ECR.BatchDeleteImage(ctx, &ecr.BatchDeleteImageInput{
				RepositoryName: aws.String(name),
				ImageIds:       batch,
			})
			if err != nil {
				if !IsNotFound(err) {
					*errs = append(*errs, fmt.Sprintf("ecr:batch_delete_image %s: %v", name, err))
				}
				continue
			}
			*actions = append(*actions, fmt.Sprintf("ecr:batch_delete_image %s (%d)", name, len(batch)))
			for _, failure := range resp.Failures {
				code := string(failure.FailureCode)
				if code != string(ecrtypes.ImageFailureCodeImageNotFound) {
					*errs = append(*errs, fmt.Sprintf("ecr:batch_delete_image %s: %s %s", name, code, aws.ToString(failure.FailureReason)))
				}
			}
		}

		if deleteRepos {
			_, err := c.clients.ECR.DeleteRepository(ctx, &ecr.DeleteRepositoryInput{
				RepositoryName: aws.String(name),
				Force:          true,
			})
			if err != nil {
				if !IsNotFound(err) {
					*errs = append(*errs, fmt.Sprintf("ecr:delete_repository %s: %v", name, err))
				}
				continue
			}
			*actions = append(*actions, "ecr:delete_repository "+name)
		}
	}
	return nil
}
