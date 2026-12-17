package guard

import (
	"context"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
)

type ownedNetworkResources struct {
	NatGateways       []ec2types.NatGateway
	VpcEndpoints      []ec2types.VpcEndpoint
	NetworkInterfaces []ec2types.NetworkInterface
	Addresses         []ec2types.Address
	InternetGateways  []ec2types.InternetGateway
	RouteTables       []ec2types.RouteTable
	Subnets           []ec2types.Subnet
	SecurityGroups    []ec2types.SecurityGroup
	Vpcs              []ec2types.Vpc
	LaunchTemplates   []ec2types.LaunchTemplate
	KeyPairs          []ec2types.KeyPairInfo
}

type rehearsalNetworkResources struct {
	NetworkInterfaces []ec2types.NetworkInterface
	Subnets           []ec2types.Subnet
	SecurityGroups    []ec2types.SecurityGroup
	Vpcs              []ec2types.Vpc
}

func (c *RunCleaner) matchesRehearsalTags(tags map[string]string, rehearsalID string, requireRehearsalID bool) bool {
	name := tags["Name"]
	if !IsOwnedNamed(name, tags, c.run, false) {
		return false
	}
	if !strings.HasPrefix(name, c.run+"-rehearsal") {
		return false
	}
	if tags[PurposeTagKey] != RehearsalPurpose {
		return false
	}
	if IsHostReservationENI(tags, c.run) {
		return false
	}
	tagRehID, hasRehID := tags[RehearsalIDTagKey]
	if requireRehearsalID {
		return hasRehID && tagRehID == rehearsalID
	}
	return !hasRehID || tagRehID == rehearsalID
}

func (c *RunCleaner) listRehearsalNetworkResources(ctx context.Context, rehearsalID string) (rehearsalNetworkResources, error) {
	tagFilter := []ec2types.Filter{
		{Name: aws.String("tag:" + RunTagKey), Values: []string{c.run}},
		{Name: aws.String("tag:" + PurposeTagKey), Values: []string{RehearsalPurpose}},
	}
	var out rehearsalNetworkResources

	var nextToken *string
	for {
		resp, err := c.clients.EC2.DescribeNetworkInterfaces(ctx, &ec2.DescribeNetworkInterfacesInput{
			Filters:   tagFilter,
			NextToken: nextToken,
		})
		if err != nil {
			return out, err
		}
		for _, eni := range resp.NetworkInterfaces {
			if c.matchesRehearsalTags(tagsFromEC2(eni.TagSet), rehearsalID, true) {
				out.NetworkInterfaces = append(out.NetworkInterfaces, eni)
			}
		}
		if resp.NextToken == nil || *resp.NextToken == "" {
			break
		}
		nextToken = resp.NextToken
	}

	nextToken = nil
	for {
		resp, err := c.clients.EC2.DescribeSubnets(ctx, &ec2.DescribeSubnetsInput{
			Filters:   tagFilter,
			NextToken: nextToken,
		})
		if err != nil {
			return out, err
		}
		for _, sub := range resp.Subnets {
			if c.matchesRehearsalTags(tagsFromEC2(sub.Tags), rehearsalID, false) {
				out.Subnets = append(out.Subnets, sub)
			}
		}
		if resp.NextToken == nil || *resp.NextToken == "" {
			break
		}
		nextToken = resp.NextToken
	}

	nextToken = nil
	for {
		resp, err := c.clients.EC2.DescribeSecurityGroups(ctx, &ec2.DescribeSecurityGroupsInput{
			Filters:   tagFilter,
			NextToken: nextToken,
		})
		if err != nil {
			return out, err
		}
		for _, sg := range resp.SecurityGroups {
			if aws.ToString(sg.GroupName) == "default" {
				continue
			}
			if c.matchesRehearsalTags(tagsFromEC2(sg.Tags), rehearsalID, false) {
				out.SecurityGroups = append(out.SecurityGroups, sg)
			}
		}
		if resp.NextToken == nil || *resp.NextToken == "" {
			break
		}
		nextToken = resp.NextToken
	}

	nextToken = nil
	for {
		resp, err := c.clients.EC2.DescribeVpcs(ctx, &ec2.DescribeVpcsInput{
			Filters:   tagFilter,
			NextToken: nextToken,
		})
		if err != nil {
			return out, err
		}
		for _, vpc := range resp.Vpcs {
			if c.matchesRehearsalTags(tagsFromEC2(vpc.Tags), rehearsalID, false) {
				out.Vpcs = append(out.Vpcs, vpc)
			}
		}
		if resp.NextToken == nil || *resp.NextToken == "" {
			break
		}
		nextToken = resp.NextToken
	}

	return out, nil
}

func (c *RunCleaner) listOwnedNetworkResources(ctx context.Context) (ownedNetworkResources, error) {
	tagFilter := []ec2types.Filter{
		{Name: aws.String("tag:" + RunTagKey), Values: []string{c.run}},
	}
	var out ownedNetworkResources

	var nextToken *string
	for {
		resp, err := c.clients.EC2.DescribeNatGateways(ctx, &ec2.DescribeNatGatewaysInput{
			Filter:    tagFilter,
			NextToken: nextToken,
		})
		if err != nil {
			return out, err
		}
		for _, nat := range resp.NatGateways {
			if nat.State == ec2types.NatGatewayStateDeleted {
				continue
			}
			tags := tagsFromEC2(nat.Tags)
			if IsOwnedNamed(tags["Name"], tags, c.run, false) {
				out.NatGateways = append(out.NatGateways, nat)
			}
		}
		if resp.NextToken == nil || *resp.NextToken == "" {
			break
		}
		nextToken = resp.NextToken
	}

	nextToken = nil
	for {
		resp, err := c.clients.EC2.DescribeVpcEndpoints(ctx, &ec2.DescribeVpcEndpointsInput{
			Filters:   tagFilter,
			NextToken: nextToken,
		})
		if err != nil {
			return out, err
		}
		for _, ep := range resp.VpcEndpoints {
			if ep.State == ec2types.StateDeleted {
				continue
			}
			tags := tagsFromEC2(ep.Tags)
			if IsOwnedNamed(tags["Name"], tags, c.run, false) {
				out.VpcEndpoints = append(out.VpcEndpoints, ep)
			}
		}
		if resp.NextToken == nil || *resp.NextToken == "" {
			break
		}
		nextToken = resp.NextToken
	}

	nextToken = nil
	for {
		resp, err := c.clients.EC2.DescribeNetworkInterfaces(ctx, &ec2.DescribeNetworkInterfacesInput{
			Filters:                 tagFilter,
			IncludeManagedResources: aws.Bool(true),
			NextToken:               nextToken,
		})
		if err != nil {
			return out, err
		}
		for _, eni := range resp.NetworkInterfaces {
			tags := tagsFromEC2(eni.TagSet)
			if IsOwnedNamed(tags["Name"], tags, c.run, false) {
				out.NetworkInterfaces = append(out.NetworkInterfaces, eni)
			}
		}
		if resp.NextToken == nil || *resp.NextToken == "" {
			break
		}
		nextToken = resp.NextToken
	}

	addrResp, err := c.clients.EC2.DescribeAddresses(ctx, &ec2.DescribeAddressesInput{Filters: tagFilter})
	if err != nil {
		return out, err
	}
	for _, eip := range addrResp.Addresses {
		tags := tagsFromEC2(eip.Tags)
		if IsOwnedNamed(tags["Name"], tags, c.run, false) {
			out.Addresses = append(out.Addresses, eip)
		}
	}

	nextToken = nil
	for {
		resp, err := c.clients.EC2.DescribeInternetGateways(ctx, &ec2.DescribeInternetGatewaysInput{
			Filters:   tagFilter,
			NextToken: nextToken,
		})
		if err != nil {
			return out, err
		}
		for _, igw := range resp.InternetGateways {
			tags := tagsFromEC2(igw.Tags)
			if IsOwnedNamed(tags["Name"], tags, c.run, false) {
				out.InternetGateways = append(out.InternetGateways, igw)
			}
		}
		if resp.NextToken == nil || *resp.NextToken == "" {
			break
		}
		nextToken = resp.NextToken
	}

	nextToken = nil
	for {
		resp, err := c.clients.EC2.DescribeRouteTables(ctx, &ec2.DescribeRouteTablesInput{
			Filters:   tagFilter,
			NextToken: nextToken,
		})
		if err != nil {
			return out, err
		}
		for _, rt := range resp.RouteTables {
			isMain := false
			for _, assoc := range rt.Associations {
				if aws.ToBool(assoc.Main) {
					isMain = true
					break
				}
			}
			if isMain {
				continue
			}
			tags := tagsFromEC2(rt.Tags)
			if IsOwnedNamed(tags["Name"], tags, c.run, false) {
				out.RouteTables = append(out.RouteTables, rt)
			}
		}
		if resp.NextToken == nil || *resp.NextToken == "" {
			break
		}
		nextToken = resp.NextToken
	}

	nextToken = nil
	for {
		resp, err := c.clients.EC2.DescribeSubnets(ctx, &ec2.DescribeSubnetsInput{
			Filters:   tagFilter,
			NextToken: nextToken,
		})
		if err != nil {
			return out, err
		}
		for _, sub := range resp.Subnets {
			tags := tagsFromEC2(sub.Tags)
			if IsOwnedNamed(tags["Name"], tags, c.run, false) {
				out.Subnets = append(out.Subnets, sub)
			}
		}
		if resp.NextToken == nil || *resp.NextToken == "" {
			break
		}
		nextToken = resp.NextToken
	}

	nextToken = nil
	for {
		resp, err := c.clients.EC2.DescribeSecurityGroups(ctx, &ec2.DescribeSecurityGroupsInput{
			Filters:   tagFilter,
			NextToken: nextToken,
		})
		if err != nil {
			return out, err
		}
		for _, sg := range resp.SecurityGroups {
			if aws.ToString(sg.GroupName) == "default" {
				continue
			}
			tags := tagsFromEC2(sg.Tags)
			if IsOwnedNamed(tags["Name"], tags, c.run, false) {
				out.SecurityGroups = append(out.SecurityGroups, sg)
			}
		}
		if resp.NextToken == nil || *resp.NextToken == "" {
			break
		}
		nextToken = resp.NextToken
	}

	nextToken = nil
	for {
		resp, err := c.clients.EC2.DescribeVpcs(ctx, &ec2.DescribeVpcsInput{
			Filters:   tagFilter,
			NextToken: nextToken,
		})
		if err != nil {
			return out, err
		}
		for _, vpc := range resp.Vpcs {
			tags := tagsFromEC2(vpc.Tags)
			if IsOwnedNamed(tags["Name"], tags, c.run, false) {
				out.Vpcs = append(out.Vpcs, vpc)
			}
		}
		if resp.NextToken == nil || *resp.NextToken == "" {
			break
		}
		nextToken = resp.NextToken
	}

	nextToken = nil
	for {
		resp, err := c.clients.EC2.DescribeLaunchTemplates(ctx, &ec2.DescribeLaunchTemplatesInput{
			Filters:                 tagFilter,
			IncludeManagedResources: aws.Bool(true),
			NextToken:               nextToken,
		})
		if err != nil {
			return out, err
		}
		for _, lt := range resp.LaunchTemplates {
			tags := tagsFromEC2(lt.Tags)
			if IsOwnedNamed(tags["Name"], tags, c.run, false) {
				out.LaunchTemplates = append(out.LaunchTemplates, lt)
			}
		}
		if resp.NextToken == nil || *resp.NextToken == "" {
			break
		}
		nextToken = resp.NextToken
	}

	kpResp, err := c.clients.EC2.DescribeKeyPairs(ctx, &ec2.DescribeKeyPairsInput{Filters: tagFilter})
	if err != nil {
		return out, err
	}
	for _, kp := range kpResp.KeyPairs {
		tags := tagsFromEC2(kp.Tags)
		if IsOwnedNamed(tags["Name"], tags, c.run, false) {
			out.KeyPairs = append(out.KeyPairs, kp)
		}
	}

	return out, nil
}
