package guard

import (
	"context"
	"fmt"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
)

func (c *RunCleaner) revokeAndDeleteSecurityGroups(ctx context.Context, sgs []ec2types.SecurityGroup, actions, errs *[]string) {
	for _, sg := range sgs {
		sgID := aws.ToString(sg.GroupId)
		if len(sg.IpPermissions) > 0 {
			if _, err := c.clients.EC2.RevokeSecurityGroupIngress(ctx, &ec2.RevokeSecurityGroupIngressInput{
				GroupId:       aws.String(sgID),
				IpPermissions: sg.IpPermissions,
			}); err != nil && !IsNotFound(err) {
				*errs = append(*errs, fmt.Sprintf("ec2:revoke_security_group_ingress %s: %v", sgID, err))
			}
		}
		var sgRefEgress []ec2types.IpPermission
		for _, perm := range sg.IpPermissionsEgress {
			if len(perm.UserIdGroupPairs) > 0 {
				sgRefEgress = append(sgRefEgress, perm)
			}
		}
		if len(sgRefEgress) > 0 {
			if _, err := c.clients.EC2.RevokeSecurityGroupEgress(ctx, &ec2.RevokeSecurityGroupEgressInput{
				GroupId:       aws.String(sgID),
				IpPermissions: sgRefEgress,
			}); err != nil && !IsNotFound(err) {
				*errs = append(*errs, fmt.Sprintf("ec2:revoke_security_group_egress %s: %v", sgID, err))
			}
		}
	}
	for _, sg := range sgs {
		sgID := aws.ToString(sg.GroupId)
		_, err := c.clients.EC2.DeleteSecurityGroup(ctx, &ec2.DeleteSecurityGroupInput{GroupId: aws.String(sgID)})
		if err != nil {
			if !IsNotFound(err) {
				*errs = append(*errs, fmt.Sprintf("ec2:delete_security_group %s: %v", sgID, err))
			}
			continue
		}
		*actions = append(*actions, "ec2:delete_security_group "+sgID)
	}
}

func (c *RunCleaner) sweepRehearsalNetwork(ctx context.Context, rehearsalID string, actions, errs *[]string) error {
	netRes, err := c.listRehearsalNetworkResources(ctx, rehearsalID)
	if err != nil {
		return err
	}
	for _, sub := range netRes.Subnets {
		subID := aws.ToString(sub.SubnetId)
		_, err := c.clients.EC2.DeleteSubnet(ctx, &ec2.DeleteSubnetInput{SubnetId: aws.String(subID)})
		if err != nil {
			if !IsNotFound(err) {
				*errs = append(*errs, fmt.Sprintf("ec2:delete_subnet %s: %v", subID, err))
			}
			continue
		}
		*actions = append(*actions, "ec2:delete_subnet "+subID)
	}

	netRes, err = c.listRehearsalNetworkResources(ctx, rehearsalID)
	if err != nil {
		return err
	}
	c.revokeAndDeleteSecurityGroups(ctx, netRes.SecurityGroups, actions, errs)

	netRes, err = c.listRehearsalNetworkResources(ctx, rehearsalID)
	if err != nil {
		return err
	}
	for _, vpc := range netRes.Vpcs {
		vpcID := aws.ToString(vpc.VpcId)
		_, err := c.clients.EC2.DeleteVpc(ctx, &ec2.DeleteVpcInput{VpcId: aws.String(vpcID)})
		if err != nil {
			if !IsNotFound(err) {
				*errs = append(*errs, fmt.Sprintf("ec2:delete_vpc %s: %v", vpcID, err))
			}
			continue
		}
		*actions = append(*actions, "ec2:delete_vpc "+vpcID)
	}
	return nil
}

func (c *RunCleaner) sweepOrphanedNetwork(ctx context.Context, actions, errs *[]string) error {
	netRes, err := c.listOwnedNetworkResources(ctx)
	if err != nil {
		return err
	}

	for _, nat := range netRes.NatGateways {
		natID := aws.ToString(nat.NatGatewayId)
		_, err := c.clients.EC2.DeleteNatGateway(ctx, &ec2.DeleteNatGatewayInput{NatGatewayId: aws.String(natID)})
		if err != nil {
			if !IsNotFound(err) {
				*errs = append(*errs, fmt.Sprintf("ec2:delete_nat_gateway %s: %v", natID, err))
			}
			continue
		}
		*actions = append(*actions, "ec2:delete_nat_gateway "+natID)
	}
	if len(netRes.NatGateways) > 0 {
		deleted, err := c.waitUntil(ctx, func() (bool, error) {
			cur, err := c.listOwnedNetworkResources(ctx)
			if err != nil {
				return false, err
			}
			return len(cur.NatGateways) == 0, nil
		}, c.waitTimeout)
		if err != nil {
			return err
		}
		if !deleted {
			*errs = append(*errs, "ec2:NAT gateways did not finish deleting")
		}
	}

	if len(netRes.VpcEndpoints) > 0 {
		epIDs := make([]string, 0, len(netRes.VpcEndpoints))
		for _, ep := range netRes.VpcEndpoints {
			epIDs = append(epIDs, aws.ToString(ep.VpcEndpointId))
		}
		resp, err := c.clients.EC2.DeleteVpcEndpoints(ctx, &ec2.DeleteVpcEndpointsInput{VpcEndpointIds: epIDs})
		if err != nil {
			if !IsNotFound(err) {
				*errs = append(*errs, fmt.Sprintf("ec2:delete_vpc_endpoints %v: %v", epIDs, err))
			}
		} else {
			*actions = append(*actions, "ec2:delete_vpc_endpoints "+strings.Join(epIDs, ","))
			for _, item := range resp.Unsuccessful {
				if item.Error != nil {
					code := aws.ToString(item.Error.Code)
					if _, nf := notFoundErrorCodes[code]; !nf {
						*errs = append(*errs, fmt.Sprintf("ec2:delete_vpc_endpoints %s: %s %s", aws.ToString(item.ResourceId), code, aws.ToString(item.Error.Message)))
					}
				}
			}
		}
	}

	netRes, err = c.listOwnedNetworkResources(ctx)
	if err != nil {
		return err
	}
	for _, eni := range netRes.NetworkInterfaces {
		if eni.Status != ec2types.NetworkInterfaceStatusAvailable {
			continue
		}
		eniID := aws.ToString(eni.NetworkInterfaceId)
		_, err := c.clients.EC2.DeleteNetworkInterface(ctx, &ec2.DeleteNetworkInterfaceInput{NetworkInterfaceId: aws.String(eniID)})
		if err != nil {
			if !IsNotFound(err) {
				*errs = append(*errs, fmt.Sprintf("ec2:delete_network_interface %s: %v", eniID, err))
			}
			continue
		}
		*actions = append(*actions, "ec2:delete_network_interface "+eniID)
	}

	netRes, err = c.listOwnedNetworkResources(ctx)
	if err != nil {
		return err
	}
	for _, eip := range netRes.Addresses {
		allocID := aws.ToString(eip.AllocationId)
		if assocID := aws.ToString(eip.AssociationId); assocID != "" {
			_, err := c.clients.EC2.DisassociateAddress(ctx, &ec2.DisassociateAddressInput{AssociationId: aws.String(assocID)})
			if err != nil {
				if !IsNotFound(err) {
					*errs = append(*errs, fmt.Sprintf("ec2:disassociate_address %s: %v", assocID, err))
				}
			} else {
				*actions = append(*actions, "ec2:disassociate_address "+assocID)
			}
		}
		_, err := c.clients.EC2.ReleaseAddress(ctx, &ec2.ReleaseAddressInput{AllocationId: aws.String(allocID)})
		if err != nil {
			if !IsNotFound(err) {
				*errs = append(*errs, fmt.Sprintf("ec2:release_address %s: %v", allocID, err))
			}
			continue
		}
		*actions = append(*actions, "ec2:release_address "+allocID)
	}

	netRes, err = c.listOwnedNetworkResources(ctx)
	if err != nil {
		return err
	}
	for _, igw := range netRes.InternetGateways {
		igwID := aws.ToString(igw.InternetGatewayId)
		for _, att := range igw.Attachments {
			if vpcID := aws.ToString(att.VpcId); vpcID != "" {
				_, err := c.clients.EC2.DetachInternetGateway(ctx, &ec2.DetachInternetGatewayInput{
					InternetGatewayId: aws.String(igwID),
					VpcId:             aws.String(vpcID),
				})
				if err != nil {
					if !IsNotFound(err) {
						*errs = append(*errs, fmt.Sprintf("ec2:detach_internet_gateway %s: %v", igwID, err))
					}
				} else {
					*actions = append(*actions, fmt.Sprintf("ec2:detach_internet_gateway %s %s", igwID, vpcID))
				}
			}
		}
		_, err := c.clients.EC2.DeleteInternetGateway(ctx, &ec2.DeleteInternetGatewayInput{InternetGatewayId: aws.String(igwID)})
		if err != nil {
			if !IsNotFound(err) {
				*errs = append(*errs, fmt.Sprintf("ec2:delete_internet_gateway %s: %v", igwID, err))
			}
			continue
		}
		*actions = append(*actions, "ec2:delete_internet_gateway "+igwID)
	}

	netRes, err = c.listOwnedNetworkResources(ctx)
	if err != nil {
		return err
	}
	for _, rt := range netRes.RouteTables {
		rtID := aws.ToString(rt.RouteTableId)
		for _, assoc := range rt.Associations {
			if aws.ToBool(assoc.Main) {
				continue
			}
			if assocID := aws.ToString(assoc.RouteTableAssociationId); assocID != "" {
				_, err := c.clients.EC2.DisassociateRouteTable(ctx, &ec2.DisassociateRouteTableInput{AssociationId: aws.String(assocID)})
				if err != nil {
					if !IsNotFound(err) {
						*errs = append(*errs, fmt.Sprintf("ec2:disassociate_route_table %s: %v", assocID, err))
					}
				} else {
					*actions = append(*actions, "ec2:disassociate_route_table "+assocID)
				}
			}
		}
		_, err := c.clients.EC2.DeleteRouteTable(ctx, &ec2.DeleteRouteTableInput{RouteTableId: aws.String(rtID)})
		if err != nil {
			if !IsNotFound(err) {
				*errs = append(*errs, fmt.Sprintf("ec2:delete_route_table %s: %v", rtID, err))
			}
			continue
		}
		*actions = append(*actions, "ec2:delete_route_table "+rtID)
	}

	netRes, err = c.listOwnedNetworkResources(ctx)
	if err != nil {
		return err
	}
	for _, sub := range netRes.Subnets {
		subID := aws.ToString(sub.SubnetId)
		_, err := c.clients.EC2.DeleteSubnet(ctx, &ec2.DeleteSubnetInput{SubnetId: aws.String(subID)})
		if err != nil {
			if !IsNotFound(err) {
				*errs = append(*errs, fmt.Sprintf("ec2:delete_subnet %s: %v", subID, err))
			}
			continue
		}
		*actions = append(*actions, "ec2:delete_subnet "+subID)
	}

	netRes, err = c.listOwnedNetworkResources(ctx)
	if err != nil {
		return err
	}
	c.revokeAndDeleteSecurityGroups(ctx, netRes.SecurityGroups, actions, errs)

	netRes, err = c.listOwnedNetworkResources(ctx)
	if err != nil {
		return err
	}
	for _, vpc := range netRes.Vpcs {
		vpcID := aws.ToString(vpc.VpcId)
		_, err := c.clients.EC2.DeleteVpc(ctx, &ec2.DeleteVpcInput{VpcId: aws.String(vpcID)})
		if err != nil {
			if !IsNotFound(err) {
				*errs = append(*errs, fmt.Sprintf("ec2:delete_vpc %s: %v", vpcID, err))
			}
			continue
		}
		*actions = append(*actions, "ec2:delete_vpc "+vpcID)
	}

	netRes, err = c.listOwnedNetworkResources(ctx)
	if err != nil {
		return err
	}
	for _, lt := range netRes.LaunchTemplates {
		ltID := aws.ToString(lt.LaunchTemplateId)
		_, err := c.clients.EC2.DeleteLaunchTemplate(ctx, &ec2.DeleteLaunchTemplateInput{LaunchTemplateId: aws.String(ltID)})
		if err != nil {
			if !IsNotFound(err) {
				*errs = append(*errs, fmt.Sprintf("ec2:delete_launch_template %s: %v", ltID, err))
			}
			continue
		}
		*actions = append(*actions, "ec2:delete_launch_template "+ltID)
	}

	netRes, err = c.listOwnedNetworkResources(ctx)
	if err != nil {
		return err
	}
	for _, kp := range netRes.KeyPairs {
		kpName := aws.ToString(kp.KeyName)
		_, err := c.clients.EC2.DeleteKeyPair(ctx, &ec2.DeleteKeyPairInput{KeyName: aws.String(kpName)})
		if err != nil {
			if !IsNotFound(err) {
				*errs = append(*errs, fmt.Sprintf("ec2:delete_key_pair %s: %v", kpName, err))
			}
			continue
		}
		*actions = append(*actions, "ec2:delete_key_pair "+kpName)
	}
	return nil
}
