package cloudsplit_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atomicobject/rhizome/tools/cloudproto/aws/attestation"
	"gopkg.in/yaml.v3"
)

const (
	testAccount   = "111122223333"
	testRegion    = "us-east-1"
	testRunID     = "rzm-0123456789ab"
	testStackName = "rhizome-cloud"

	arnPolicyStateTable   = "arn:aws:dynamodb:us-east-1:111122223333:table/policy-state"
	arnAssignmentsTable   = "arn:aws:dynamodb:us-east-1:111122223333:table/assignments"
	arnPolicyStateKey     = "arn:aws:kms:us-east-1:111122223333:key/policy-state-key"
	arnVaultKMSKey        = "arn:aws:kms:us-east-1:111122223333:key/vault-data-key"
	arnAssetsBucket       = "arn:aws:s3:::rhizome-cloud-assets"
	arnObjectsBucket      = "arn:aws:s3:::rhizome-cloud-objects"
	arnOriginVerifySecret = "arn:aws:secretsmanager:us-east-1:111122223333:secret:origin-verify"
	arnPolicySecrets      = "arn:aws:secretsmanager:us-east-1:111122223333:secret:policy"
	arnRouterSecrets      = "arn:aws:secretsmanager:us-east-1:111122223333:secret:router"
	arnPublisherSecrets   = "arn:aws:secretsmanager:us-east-1:111122223333:secret:publisher"
	arnPolicyRepo         = "arn:aws:ecr:us-east-1:111122223333:repository/policy"
	arnRouterRepo         = "arn:aws:ecr:us-east-1:111122223333:repository/router"
	arnPublisherRepo      = "arn:aws:ecr:us-east-1:111122223333:repository/publisher"
	arnPublisherKeyRole   = "arn:aws:iam::111122223333:role/publisher-key-issuer"
	arnPublisherIssuer    = "arn:aws:iam::111122223333:role/publisher-issuer"
	arnPolicyExecRole     = "arn:aws:iam::111122223333:role/policy-exec"
	arnPolicyGateRole     = "arn:aws:iam::111122223333:role/policy-gate"
	arnRouterExecRole     = "arn:aws:iam::111122223333:role/router-exec"
	arnRouterRole         = "arn:aws:iam::111122223333:role/router"
	arnBrokerAlias        = "arn:aws:lambda:us-east-1:111122223333:function:model-broker:live"
	arnAuthorityTable     = "arn:aws:dynamodb:us-east-1:111122223333:table/model-authority"
	arnSSMDocShell        = "arn:aws:ssm:us-east-1::document/AWS-RunShellScript"
	arnAnyEC2Instance     = "arn:aws:ec2:us-east-1:111122223333:instance/i-0123456789abcdef0"
)

var refMap = map[string]string{
	"AWS::Partition":         "aws",
	"AWS::Region":            testRegion,
	"AWS::AccountId":         testAccount,
	"AWS::StackName":         testStackName,
	"RunId":                  testRunID,
	"OriginVerifySecret":     arnOriginVerifySecret,
	"PolicySecrets":          arnPolicySecrets,
	"RouterSecrets":          arnRouterSecrets,
	"PublisherSecrets":       arnPublisherSecrets,
	"PolicyConfigParam":      "rhizome-cloud-policy-cfg",
	"RouterConfigParam":      "rhizome-cloud-router-cfg",
	"PublisherConfigParam":   "rhizome-cloud-publisher-cfg",
	"Distribution":           "E1234567890",
	"ModelBrokerAliasArn":    arnBrokerAlias,
	"ModelAuthorityTableArn": arnAuthorityTable,
}

var getAttMap = map[string]string{
	"PolicyStateTable.Arn":       arnPolicyStateTable,
	"AssignmentsTable.Arn":       arnAssignmentsTable,
	"PolicyStateKey.Arn":         arnPolicyStateKey,
	"AssetsBucket.Arn":           arnAssetsBucket,
	"ObjectsBucket.Arn":          arnObjectsBucket,
	"PolicyRepository.Arn":       arnPolicyRepo,
	"RouterRepository.Arn":       arnRouterRepo,
	"PublisherRepository.Arn":    arnPublisherRepo,
	"PublisherKeyIssuerRole.Arn": arnPublisherKeyRole,
	"PublisherIssuerRole.Arn":    arnPublisherIssuer,
	"PolicyExecutionRole.Arn":    arnPolicyExecRole,
	"PolicyGateRole.Arn":         arnPolicyGateRole,
	"RouterExecutionRole.Arn":    arnRouterExecRole,
	"RouterRole.Arn":             arnRouterRole,
}

type noValueSentinel struct{}

func renderCFN(node *yaml.Node, condTrue map[string]bool) any {
	switch node.Kind {
	case yaml.DocumentNode:
		if len(node.Content) == 0 {
			return nil
		}
		return renderCFN(node.Content[0], condTrue)
	case yaml.MappingNode:
		m := make(map[string]any, len(node.Content)/2)
		for i := 0; i+1 < len(node.Content); i += 2 {
			v := renderCFN(node.Content[i+1], condTrue)
			if _, skip := v.(noValueSentinel); !skip {
				m[node.Content[i].Value] = v
			}
		}
		return m
	case yaml.SequenceNode:
		switch node.Tag {
		case "!If":
			condName := node.Content[0].Value
			if condTrue[condName] {
				return renderCFN(node.Content[1], condTrue)
			}
			return renderCFN(node.Content[2], condTrue)
		case "!Join":
			sep := node.Content[0].Value
			parts := make([]string, 0, len(node.Content[1].Content))
			for _, child := range node.Content[1].Content {
				parts = append(parts, fmt.Sprint(renderCFN(child, condTrue)))
			}
			return strings.Join(parts, sep)
		}
		s := make([]any, 0, len(node.Content))
		for _, child := range node.Content {
			v := renderCFN(child, condTrue)
			if _, skip := v.(noValueSentinel); !skip {
				s = append(s, v)
			}
		}
		return s
	case yaml.ScalarNode:
		switch node.Tag {
		case "!Ref":
			if node.Value == "AWS::NoValue" {
				return noValueSentinel{}
			}
			if v, ok := refMap[node.Value]; ok {
				return v
			}
			return "ref:" + node.Value
		case "!GetAtt":
			if v, ok := getAttMap[node.Value]; ok {
				return v
			}
			return "getatt:" + node.Value
		case "!Sub":
			out := node.Value
			for k, v := range refMap {
				out = strings.ReplaceAll(out, "${"+k+"}", v)
			}
			for k, v := range getAttMap {
				out = strings.ReplaceAll(out, "${"+k+"}", v)
			}
			return out
		case "!!bool":
			return node.Value == "true"
		default:
			return node.Value
		}
	default:
		return node.Value
	}
}

func extractPolicyDoc(t *testing.T, resources map[string]any, roleName string) attestation.PolicyDocument {
	t.Helper()
	role := resources[roleName].(map[string]any)
	props := role["Properties"].(map[string]any)
	policies := props["Policies"].([]any)
	merged := attestation.PolicyDocument{Version: "2012-10-17"}
	for _, p := range policies {
		pm := p.(map[string]any)
		raw, err := json.Marshal(pm["PolicyDocument"])
		if err != nil {
			t.Fatalf("marshal %s policy: %v", roleName, err)
		}
		var doc attestation.PolicyDocument
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatalf("unmarshal %s policy: %v", roleName, err)
		}
		merged.Statement = append(merged.Statement, doc.Statement...)
	}
	return merged
}

func TestCloudFormationStackIAMAndSecurityInvariants(t *testing.T) {
	stackPath := filepath.Join("..", "..", "..", "..", "services", "rhizome-cloud", "deploy", "stack.yml")
	raw, err := os.ReadFile(stackPath)
	if err != nil {
		t.Fatalf("read stack.yml: %v", err)
	}
	if len(raw) > 51200 {
		t.Fatalf("stack.yml is %d bytes, exceeding CloudFormation 51200-byte inline limit", len(raw))
	}
	var root yaml.Node
	if err := yaml.Unmarshal(raw, &root); err != nil {
		t.Fatalf("parse stack.yml: %v", err)
	}
	doc := renderCFN(&root, map[string]bool{"Serving": true, "HasModelBroker": false}).(map[string]any)

	// 1. AWS CloudFormation toolkit attribution marker.
	meta := doc["Metadata"].(map[string]any)
	metrics := meta["AWSToolsMetrics"].(map[string]any)
	if metrics["AWSAgentToolkit"] != "aws-cloudformation@3" {
		t.Fatalf("unexpected AWSToolsMetrics.AWSAgentToolkit: %v", metrics["AWSAgentToolkit"])
	}

	resources := doc["Resources"].(map[string]any)

	// 2. Stateful resources MUST set DeletionPolicy: Retain and UpdateReplacePolicy: Retain.
	for _, name := range []string{
		"Vpc", "NitroHostSubnet", "PolicyStateKey", "AssetsBucket", "ObjectsBucket",
		"PolicyStateTable", "AssignmentsTable", "PolicyRepository", "RouterRepository",
		"PublisherRepository", "OriginVerifySecret", "PolicySecrets", "RouterSecrets",
		"PublisherSecrets", "PublisherInstance", "Distribution",
	} {
		res, ok := resources[name].(map[string]any)
		if !ok {
			t.Fatalf("missing required resource %s", name)
		}
		if res["DeletionPolicy"] != "Retain" || res["UpdateReplacePolicy"] != "Retain" {
			t.Fatalf("resource %s must retain on delete/replace", name)
		}
	}

	// 3. Direct 2-host IP cap: /28 NitroHostSubnet reserves 9 ENIs -> 2 free IPs.
	for i := 1; i <= 9; i++ {
		name := fmt.Sprintf("NitroHostReserve%d", i)
		res, ok := resources[name].(map[string]any)
		if !ok || res["Type"] != "AWS::EC2::NetworkInterface" {
			t.Fatalf("missing NitroHostSubnet IP reservation %s", name)
		}
	}

	// 4. Zero 0.0.0.0/0 or ::/0 ingress on any security group.
	for name, val := range resources {
		res := val.(map[string]any)
		if res["Type"] != "AWS::EC2::SecurityGroup" {
			continue
		}
		props := res["Properties"].(map[string]any)
		if ingress, ok := props["SecurityGroupIngress"].([]any); ok {
			for _, rule := range ingress {
				rm := rule.(map[string]any)
				if rm["CidrIp"] == "0.0.0.0/0" || rm["CidrIpv6"] == "::/0" {
					t.Fatalf("security group %s allows public ingress: %v", name, rm)
				}
			}
		}
	}

	// 5. CloudFront RouterOrigin & PublisherOrigin MUST strip cookies (CookieBehavior: none).
	cfPolicy := resources["CookieFreeOriginRequestPolicy"].(map[string]any)["Properties"].(map[string]any)["OriginRequestPolicyConfig"].(map[string]any)
	if cfPolicy["CookiesConfig"].(map[string]any)["CookieBehavior"] != "none" {
		t.Fatalf("CookieFreeOriginRequestPolicy must strip all cookies")
	}
	distCfg := resources["Distribution"].(map[string]any)["Properties"].(map[string]any)["DistributionConfig"].(map[string]any)
	for _, b := range distCfg["CacheBehaviors"].([]any) {
		bm := b.(map[string]any)
		if bm["TargetOriginId"] == "RouterOrigin" && bm["OriginRequestPolicyId"] != "ref:CookieFreeOriginRequestPolicy" {
			t.Fatalf("RouterOrigin cache behavior must use CookieFreeOriginRequestPolicy, got %v", bm["OriginRequestPolicyId"])
		}
	}
	// Static origins must resolve OriginVerifySecret directly (never empty).
	for _, o := range distCfg["Origins"].([]any) {
		om := o.(map[string]any)
		if om["Id"] == "StaticAssets" {
			continue
		}
		hdrs := om["OriginCustomHeaders"].([]any)
		if len(hdrs) != 1 || !strings.Contains(fmt.Sprint(hdrs[0].(map[string]any)["HeaderValue"]), arnOriginVerifySecret) {
			t.Fatalf("origin %v missing OriginVerifySecret custom header: %v", om["Id"], hdrs)
		}
	}

	// 6. Deterministic IAM evaluation against concrete ARNs and conditions (S14, S20, S22).
	evalCheck := func(roleName string, doc attestation.PolicyDocument, action, resource string, ctx map[string]any, want attestation.PolicyDecision) {
		t.Helper()
		got, err := attestation.EvaluatePolicy(doc, attestation.EvaluationRequest{
			Action:    action,
			Resource:  resource,
			Context:   ctx,
			AccountID: testAccount,
		})
		if err != nil {
			t.Fatalf("%s EvaluatePolicy(%s, %s): %v", roleName, action, resource, err)
		}
		if got != want {
			t.Fatalf("%s %s on %s (ctx=%v): got %s, want %s", roleName, action, resource, ctx, got, want)
		}
	}

	policyDoc := extractPolicyDoc(t, resources, "PolicyGateRole")
	evalCheck("PolicyGateRole", policyDoc, "dynamodb:PutItem", arnPolicyStateTable, nil, attestation.PolicyDecisionAllow)
	evalCheck("PolicyGateRole", policyDoc, "dynamodb:GetItem", arnAssignmentsTable, nil, attestation.PolicyDecisionAllow)
	evalCheck("PolicyGateRole", policyDoc, "dynamodb:PutItem", arnAssignmentsTable, nil, attestation.PolicyDecisionExplicitDeny)
	evalCheck("PolicyGateRole", policyDoc, "kms:Decrypt", arnPolicyStateKey, nil, attestation.PolicyDecisionAllow)
	evalCheck("PolicyGateRole", policyDoc, "kms:Decrypt", arnVaultKMSKey, nil, attestation.PolicyDecisionImplicitDeny)
	evalCheck("PolicyGateRole", policyDoc, "ec2:RunInstances", arnAnyEC2Instance, nil, attestation.PolicyDecisionExplicitDeny)
	evalCheck("PolicyGateRole", policyDoc, "ssm:SendCommand", arnAnyEC2Instance, nil, attestation.PolicyDecisionExplicitDeny)
	evalCheck("PolicyGateRole", policyDoc, "secretsmanager:GetSecretValue", arnPolicySecrets, nil, attestation.PolicyDecisionAllow)
	evalCheck("PolicyGateRole", policyDoc, "secretsmanager:GetSecretValue", arnPublisherSecrets, nil, attestation.PolicyDecisionExplicitDeny)
	evalCheck("PolicyGateRole", policyDoc, "secretsmanager:GetSecretValue", arnRouterSecrets, nil, attestation.PolicyDecisionExplicitDeny)
	evalCheck("PolicyGateRole", policyDoc, "lambda:InvokeFunction", arnBrokerAlias, nil, attestation.PolicyDecisionImplicitDeny)

	// When HasModelBroker=true, PolicyGateRole gains strictly scoped broker invoke + authority table grants.
	docWithBroker := renderCFN(&root, map[string]bool{"Serving": true, "HasModelBroker": true}).(map[string]any)
	policyBrokerDoc := extractPolicyDoc(t, docWithBroker["Resources"].(map[string]any), "PolicyGateRole")
	evalCheck("PolicyGateRole(+broker)", policyBrokerDoc, "lambda:InvokeFunction", arnBrokerAlias, nil, attestation.PolicyDecisionAllow)
	evalCheck("PolicyGateRole(+broker)", policyBrokerDoc, "dynamodb:PutItem", arnAuthorityTable, nil, attestation.PolicyDecisionAllow)

	routerDoc := extractPolicyDoc(t, resources, "RouterRole")
	evalCheck("RouterRole", routerDoc, "dynamodb:GetItem", arnAssignmentsTable, nil, attestation.PolicyDecisionAllow)
	evalCheck("RouterRole", routerDoc, "dynamodb:PutItem", arnAssignmentsTable, nil, attestation.PolicyDecisionExplicitDeny)
	evalCheck("RouterRole", routerDoc, "dynamodb:GetItem", arnPolicyStateTable, nil, attestation.PolicyDecisionExplicitDeny)
	evalCheck("RouterRole", routerDoc, "kms:Decrypt", arnVaultKMSKey, nil, attestation.PolicyDecisionExplicitDeny)
	evalCheck("RouterRole", routerDoc, "kms:Sign", arnVaultKMSKey, nil, attestation.PolicyDecisionExplicitDeny)
	evalCheck("RouterRole", routerDoc, "sts:AssumeRole", arnPublisherKeyRole, nil, attestation.PolicyDecisionExplicitDeny)
	evalCheck("RouterRole", routerDoc, "secretsmanager:GetSecretValue", arnPolicySecrets, nil, attestation.PolicyDecisionExplicitDeny)
	evalCheck("RouterRole", routerDoc, "secretsmanager:GetSecretValue", arnPublisherSecrets, nil, attestation.PolicyDecisionExplicitDeny)
	evalCheck("RouterRole", routerDoc, "secretsmanager:GetSecretValue", arnRouterSecrets, nil, attestation.PolicyDecisionAllow)
	evalCheck("RouterRole", routerDoc, "s3:GetObject", arnObjectsBucket+"/objects/v1/rev1.sealed", nil, attestation.PolicyDecisionAllow)
	evalCheck("RouterRole", routerDoc, "s3:GetObject", arnObjectsBucket+"/state/direct-ledger.json", nil, attestation.PolicyDecisionAllow)
	// S14: SSM document allowed without instance tags; instances require BOTH RunId AND RhizomeComponent=direct-host.
	evalCheck("RouterRole", routerDoc, "ssm:SendCommand", arnSSMDocShell, nil, attestation.PolicyDecisionAllow)
	evalCheck("RouterRole", routerDoc, "ssm:SendCommand", arnAnyEC2Instance,
		map[string]any{"ssm:resourceTag/RunId": testRunID, "ssm:resourceTag/RhizomeComponent": "direct-host"},
		attestation.PolicyDecisionAllow)
	evalCheck("RouterRole", routerDoc, "ssm:SendCommand", arnAnyEC2Instance,
		map[string]any{"ssm:resourceTag/RunId": testRunID, "ssm:resourceTag/RhizomeComponent": "cloudpublisher"},
		attestation.PolicyDecisionImplicitDeny)

	pubDoc := extractPolicyDoc(t, resources, "PublisherIssuerRole")
	evalCheck("PublisherIssuerRole", pubDoc, "dynamodb:PutItem", arnAssignmentsTable, nil, attestation.PolicyDecisionAllow)
	evalCheck("PublisherIssuerRole", pubDoc, "dynamodb:GetItem", arnPolicyStateTable, nil, attestation.PolicyDecisionExplicitDeny)
	evalCheck("PublisherIssuerRole", pubDoc, "secretsmanager:GetSecretValue", arnPolicySecrets, nil, attestation.PolicyDecisionExplicitDeny)
	evalCheck("PublisherIssuerRole", pubDoc, "secretsmanager:GetSecretValue", arnPublisherSecrets, nil, attestation.PolicyDecisionAllow)
	evalCheck("PublisherIssuerRole", pubDoc, "sts:AssumeRole", arnPublisherKeyRole, nil, attestation.PolicyDecisionAllow)
	evalCheck("PublisherIssuerRole", pubDoc, "ecr:BatchGetImage", arnPublisherRepo, nil, attestation.PolicyDecisionAllow)
	evalCheck("PublisherIssuerRole", pubDoc, "kms:Decrypt", arnVaultKMSKey, nil, attestation.PolicyDecisionExplicitDeny)
	evalCheck("PublisherIssuerRole", pubDoc, "ec2:RunInstances", arnAnyEC2Instance, nil, attestation.PolicyDecisionExplicitDeny)

	hostDoc := extractPolicyDoc(t, resources, "NitroHostRole")
	evalCheck("NitroHostRole", hostDoc, "s3:GetObject", arnObjectsBucket+"/direct/run/eif", nil, attestation.PolicyDecisionAllow)
	evalCheck("NitroHostRole", hostDoc, "kms:Decrypt", arnVaultKMSKey, nil, attestation.PolicyDecisionExplicitDeny)
	evalCheck("NitroHostRole", hostDoc, "secretsmanager:GetSecretValue", arnPolicySecrets, nil, attestation.PolicyDecisionExplicitDeny)
	evalCheck("NitroHostRole", hostDoc, "dynamodb:GetItem", arnAssignmentsTable, nil, attestation.PolicyDecisionExplicitDeny)

	deployDoc := extractPolicyDoc(t, resources, "DeployRole")
	evalCheck("DeployRole", deployDoc, "secretsmanager:GetSecretValue", arnOriginVerifySecret, nil, attestation.PolicyDecisionAllow)
	evalCheck("DeployRole", deployDoc, "secretsmanager:GetSecretValue", arnPolicySecrets, nil, attestation.PolicyDecisionExplicitDeny)
	evalCheck("DeployRole", deployDoc, "secretsmanager:GetSecretValue", arnRouterSecrets, nil, attestation.PolicyDecisionExplicitDeny)
	evalCheck("DeployRole", deployDoc, "secretsmanager:GetSecretValue", arnPublisherSecrets, nil, attestation.PolicyDecisionExplicitDeny)
	evalCheck("DeployRole", deployDoc, "kms:Decrypt", arnVaultKMSKey, nil, attestation.PolicyDecisionExplicitDeny)
	evalCheck("DeployRole", deployDoc, "ssm:SendCommand", arnAnyEC2Instance,
		map[string]any{"ssm:resourceTag/RunId": testRunID, "ssm:resourceTag/RhizomeComponent": "cloudpublisher"},
		attestation.PolicyDecisionAllow)
	evalCheck("DeployRole", deployDoc, "ssm:SendCommand", arnAnyEC2Instance,
		map[string]any{"ssm:resourceTag/RunId": testRunID, "ssm:resourceTag/RhizomeComponent": "direct-host"},
		attestation.PolicyDecisionImplicitDeny)
}
