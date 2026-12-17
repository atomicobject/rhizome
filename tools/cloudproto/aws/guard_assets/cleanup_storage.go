package guard

import (
	"context"
	"fmt"
	"sort"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudformation"
	cfntypes "github.com/aws/aws-sdk-go-v2/service/cloudformation/types"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
)

func (c *RunCleaner) emptyS3Bucket(ctx context.Context, bucketName string, actions, errs *[]string) {
	var keyMarker, uploadIDMarker *string
	for {
		out, err := c.clients.S3.ListMultipartUploads(ctx, &s3.ListMultipartUploadsInput{
			Bucket:              aws.String(bucketName),
			ExpectedBucketOwner: aws.String(c.account),
			KeyMarker:           keyMarker,
			UploadIdMarker:      uploadIDMarker,
		})
		if err != nil {
			if IsNotFound(err) {
				return
			}
			*errs = append(*errs, fmt.Sprintf("s3:list_multipart_uploads %s: %v", bucketName, err))
			break
		}
		for _, upload := range out.Uploads {
			key := aws.ToString(upload.Key)
			_, err := c.clients.S3.AbortMultipartUpload(ctx, &s3.AbortMultipartUploadInput{
				Bucket:              aws.String(bucketName),
				Key:                 upload.Key,
				UploadId:            upload.UploadId,
				ExpectedBucketOwner: aws.String(c.account),
			})
			if err != nil {
				if !IsNotFound(err) {
					*errs = append(*errs, fmt.Sprintf("s3:abort_multipart_upload %s: %v", bucketName, err))
				}
				continue
			}
			*actions = append(*actions, fmt.Sprintf("s3:abort_multipart_upload %s/%s", bucketName, key))
		}
		if !aws.ToBool(out.IsTruncated) {
			break
		}
		keyMarker = out.NextKeyMarker
		uploadIDMarker = out.NextUploadIdMarker
	}

	keyMarker = nil
	var versionMarker *string
	for {
		out, err := c.clients.S3.ListObjectVersions(ctx, &s3.ListObjectVersionsInput{
			Bucket:              aws.String(bucketName),
			ExpectedBucketOwner: aws.String(c.account),
			KeyMarker:           keyMarker,
			VersionIdMarker:     versionMarker,
		})
		if err != nil {
			if IsNotFound(err) {
				return
			}
			*errs = append(*errs, fmt.Sprintf("s3:list_object_versions %s: %v", bucketName, err))
			break
		}
		toDelete := make([]s3types.ObjectIdentifier, 0, len(out.Versions)+len(out.DeleteMarkers))
		for _, item := range out.Versions {
			entry := s3types.ObjectIdentifier{Key: item.Key}
			if item.VersionId != nil {
				entry.VersionId = item.VersionId
			}
			toDelete = append(toDelete, entry)
		}
		for _, item := range out.DeleteMarkers {
			entry := s3types.ObjectIdentifier{Key: item.Key}
			if item.VersionId != nil {
				entry.VersionId = item.VersionId
			}
			toDelete = append(toDelete, entry)
		}
		for start := 0; start < len(toDelete); start += 1000 {
			end := min(start+1000, len(toDelete))
			batch := toDelete[start:end]
			delOut, err := c.clients.S3.DeleteObjects(ctx, &s3.DeleteObjectsInput{
				Bucket:              aws.String(bucketName),
				Delete:              &s3types.Delete{Objects: batch, Quiet: aws.Bool(true)},
				ExpectedBucketOwner: aws.String(c.account),
			})
			if err != nil {
				if IsNotFound(err) {
					return
				}
				*errs = append(*errs, fmt.Sprintf("s3:list_object_versions %s: %v", bucketName, err))
				break
			}
			*actions = append(*actions, fmt.Sprintf("s3:delete_object_versions %s (%d)", bucketName, len(batch)))
			for _, delErr := range delOut.Errors {
				*errs = append(*errs, fmt.Sprintf("s3:delete_objects %s/%s: %s", bucketName, aws.ToString(delErr.Key), aws.ToString(delErr.Code)))
			}
		}
		if !aws.ToBool(out.IsTruncated) {
			break
		}
		keyMarker = out.NextKeyMarker
		versionMarker = out.NextVersionIdMarker
	}

	var continuation *string
	for {
		out, err := c.clients.S3.ListObjectsV2(ctx, &s3.ListObjectsV2Input{
			Bucket:              aws.String(bucketName),
			ExpectedBucketOwner: aws.String(c.account),
			ContinuationToken:   continuation,
		})
		if err != nil {
			if !IsNotFound(err) {
				*errs = append(*errs, fmt.Sprintf("s3:list_objects_v2 %s: %v", bucketName, err))
			}
			break
		}
		if len(out.Contents) > 0 {
			batch := make([]s3types.ObjectIdentifier, 0, len(out.Contents))
			for _, obj := range out.Contents {
				batch = append(batch, s3types.ObjectIdentifier{Key: obj.Key})
			}
			for start := 0; start < len(batch); start += 1000 {
				end := min(start+1000, len(batch))
				chunk := batch[start:end]
				delOut, err := c.clients.S3.DeleteObjects(ctx, &s3.DeleteObjectsInput{
					Bucket:              aws.String(bucketName),
					Delete:              &s3types.Delete{Objects: chunk, Quiet: aws.Bool(true)},
					ExpectedBucketOwner: aws.String(c.account),
				})
				if err != nil {
					if !IsNotFound(err) {
						*errs = append(*errs, fmt.Sprintf("s3:list_objects_v2 %s: %v", bucketName, err))
					}
					break
				}
				*actions = append(*actions, fmt.Sprintf("s3:delete_objects %s (%d)", bucketName, len(chunk)))
				for _, delErr := range delOut.Errors {
					*errs = append(*errs, fmt.Sprintf("s3:delete_objects %s/%s: %s", bucketName, aws.ToString(delErr.Key), aws.ToString(delErr.Code)))
				}
			}
		}
		if !aws.ToBool(out.IsTruncated) {
			break
		}
		continuation = out.NextContinuationToken
	}
}

func (c *RunCleaner) emptyAllOwnedBuckets(ctx context.Context, actions, errs *[]string, deleteBuckets bool) error {
	buckets, err := c.listOwnedBuckets(ctx, false, "")
	if err != nil {
		return err
	}
	for _, b := range buckets {
		c.emptyS3Bucket(ctx, b, actions, errs)
		if deleteBuckets {
			_, err := c.clients.S3.DeleteBucket(ctx, &s3.DeleteBucketInput{
				Bucket:              aws.String(b),
				ExpectedBucketOwner: aws.String(c.account),
			})
			if err != nil {
				if !IsNotFound(err) {
					*errs = append(*errs, fmt.Sprintf("s3:delete_bucket %s: %v", b, err))
				}
				continue
			}
			*actions = append(*actions, "s3:delete_bucket "+b)
		}
	}
	return nil
}

func (c *RunCleaner) deleteDetachedENIs(ctx context.Context, actions, errs *[]string, includeHostReservations bool) error {
	netRes, err := c.listOwnedNetworkResources(ctx)
	if err != nil {
		return err
	}
	for _, eni := range netRes.NetworkInterfaces {
		tags := tagsFromEC2(eni.TagSet)
		if !includeHostReservations && IsHostReservationENI(tags, c.run) {
			continue
		}
		if eni.Status != ec2types.NetworkInterfaceStatusAvailable {
			continue
		}
		eniID := aws.ToString(eni.NetworkInterfaceId)
		_, err := c.clients.EC2.DeleteNetworkInterface(ctx, &ec2.DeleteNetworkInterfaceInput{
			NetworkInterfaceId: aws.String(eniID),
		})
		if err != nil {
			if !IsNotFound(err) {
				*errs = append(*errs, fmt.Sprintf("ec2:delete_network_interface %s: %v", eniID, err))
			}
			continue
		}
		*actions = append(*actions, "ec2:delete_network_interface "+eniID)
	}
	return nil
}

func (c *RunCleaner) deleteStackAndWait(ctx context.Context, stackName string, actions, errs *[]string) (bool, error) {
	_, err := c.clients.CFN.DeleteStack(ctx, &cloudformation.DeleteStackInput{
		StackName: aws.String(stackName),
	})
	if err != nil {
		if IsNotFound(err) {
			return true, nil
		}
		*errs = append(*errs, fmt.Sprintf("cloudformation:delete_stack %s: %v", stackName, err))
		return false, nil
	}
	*actions = append(*actions, "cloudformation:delete_stack "+stackName)

	var finalStatus cfntypes.StackStatus
	completed, err := c.waitUntil(ctx, func() (bool, error) {
		out, err := c.clients.CFN.DescribeStacks(ctx, &cloudformation.DescribeStacksInput{
			StackName: aws.String(stackName),
		})
		if err != nil {
			if IsNotFound(err) {
				finalStatus = cfntypes.StackStatusDeleteComplete
				return true, nil
			}
			return false, err
		}
		if len(out.Stacks) == 0 {
			finalStatus = cfntypes.StackStatusDeleteComplete
			return true, nil
		}
		finalStatus = out.Stacks[0].StackStatus
		return finalStatus == cfntypes.StackStatusDeleteComplete || finalStatus == cfntypes.StackStatusDeleteFailed, nil
	}, c.waitTimeout)
	if err != nil {
		return false, err
	}
	if !completed {
		*errs = append(*errs, "cloudformation:delete timeout for "+stackName)
		return false, nil
	}
	return finalStatus != cfntypes.StackStatusDeleteFailed, nil
}

func (c *RunCleaner) deleteStackWave(ctx context.Context, stackNames []string, actions, errs *[]string, includeHostReservations bool) error {
	for _, stackName := range stackNames {
		ok, err := c.deleteStackAndWait(ctx, stackName, actions, errs)
		if err != nil {
			return err
		}
		if ok {
			continue
		}
		// Retry once after sweeping ENIs, ECR images, and S3 objects that block CFN teardown.
		if err := c.deleteDetachedENIs(ctx, actions, errs, includeHostReservations); err != nil {
			return err
		}
		if err := c.emptyECRRepositories(ctx, actions, errs, false); err != nil {
			return err
		}
		if err := c.emptyAllOwnedBuckets(ctx, actions, errs, false); err != nil {
			return err
		}
		retryOK, err := c.deleteStackAndWait(ctx, stackName, actions, errs)
		if err != nil {
			return err
		}
		if !retryOK {
			*errs = append(*errs, fmt.Sprintf("cloudformation:stack %s failed deletion", stackName))
		}
	}
	return nil
}

func (c *RunCleaner) deleteWorkloadStacks(ctx context.Context, actions, errs *[]string, retainManaged bool) error {
	owned, err := c.listOwnedStacks(ctx, true)
	if err != nil {
		return err
	}
	names := make(map[string]struct{}, len(owned))
	for _, stack := range owned {
		names[aws.ToString(stack.StackName)] = struct{}{}
	}
	delete(names, NetworkStackName(c.run))
	if retainManaged {
		delete(names, c.run+"-managed")
	}

	var wave1 []string
	for _, suffix := range PrimaryWorkloadSuffixes {
		cand := c.run + "-" + suffix
		if _, ok := names[cand]; ok {
			wave1 = append(wave1, cand)
			delete(names, cand)
		}
	}
	var wave2 []string
	for _, suffix := range SecondaryWorkloadSuffixes {
		cand := c.run + "-" + suffix
		if _, ok := names[cand]; ok {
			wave2 = append(wave2, cand)
			delete(names, cand)
		}
	}
	extra := make([]string, 0, len(names))
	for name := range names {
		extra = append(extra, name)
	}
	sort.Strings(extra)

	if err := c.deleteDetachedENIs(ctx, actions, errs, false); err != nil {
		return err
	}
	if err := c.deleteStackWave(ctx, append(wave1, extra...), actions, errs, false); err != nil {
		return err
	}
	return c.deleteStackWave(ctx, wave2, actions, errs, false)
}

func (c *RunCleaner) deleteNetworkAndStorage(ctx context.Context, actions, errs *[]string) error {
	if err := c.emptyAllOwnedBuckets(ctx, actions, errs, false); err != nil {
		return err
	}
	netStack := NetworkStackName(c.run)
	stacks, err := c.listOwnedStacks(ctx, true)
	if err != nil {
		return err
	}
	hasNetStack := false
	hasOtherStack := false
	for _, s := range stacks {
		name := aws.ToString(s.StackName)
		if name == netStack {
			hasNetStack = true
		} else {
			hasOtherStack = true
		}
	}
	if hasOtherStack || len(*errs) > 0 {
		*errs = append(*errs, "refusing network removal until workload cleanup completes")
		return nil
	}
	if hasNetStack {
		if err := c.deleteStackWave(ctx, []string{netStack}, actions, errs, true); err != nil {
			return err
		}
	}
	if err := c.emptyAllOwnedBuckets(ctx, actions, errs, true); err != nil {
		return err
	}
	return c.sweepOrphanedNetwork(ctx, actions, errs)
}
