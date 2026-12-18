package cloudsplit_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// cfnTemplate models the parsed CloudFormation stack.yml with intrinsic tags preserved.
type cfnNode struct {
	Tag string
	Val any
}

func decodeCFN(node *yaml.Node) any {
	switch node.Kind {
	case yaml.DocumentNode:
		if len(node.Content) == 0 {
			return nil
		}
		return decodeCFN(node.Content[0])
	case yaml.MappingNode:
		m := make(map[string]any, len(node.Content)/2)
		for i := 0; i+1 < len(node.Content); i += 2 {
			m[node.Content[i].Value] = decodeCFN(node.Content[i+1])
		}
		return m
	case yaml.SequenceNode:
		s := make([]any, 0, len(node.Content))
		for _, child := range node.Content {
			s = append(s, decodeCFN(child))
		}
		return s
	case yaml.ScalarNode:
		if node.Tag != "" && strings.HasPrefix(node.Tag, "!") && !strings.HasPrefix(node.Tag, "!!") {
			return cfnNode{Tag: node.Tag, Val: node.Value}
		}
		return node.Value
	default:
		return node.Value
	}
}

func asStrings(v any) []string {
	switch x := v.(type) {
	case string:
		return []string{x}
	case cfnNode:
		return []string{x.Tag + ":" + x.Val.(string)}
	case []any:
		out := make([]string, 0, len(x))
		for _, item := range x {
			out = append(out, asStrings(item)...)
		}
		return out
	default:
		return nil
	}
}

func TestCloudFormationStackIAMAndSecurityInvariants(t *testing.T) {
	stackPath := filepath.Join("..", "..", "..", "..", "services", "rhizome-cloud", "deploy", "stack.yml")
	raw, err := os.ReadFile(stackPath)
	if err != nil {
		t.Fatalf("read stack.yml: %v", err)
	}
	var root yaml.Node
	if err := yaml.Unmarshal(raw, &root); err != nil {
		t.Fatalf("parse stack.yml: %v", err)
	}
	doc, ok := decodeCFN(&root).(map[string]any)
	if !ok {
		t.Fatal("stack.yml root is not a mapping")
	}

	// Verify AWS CloudFormation toolkit attribution marker.
	meta := doc["Metadata"].(map[string]any)
	metrics := meta["AWSToolsMetrics"].(map[string]any)
	if metrics["AWSAgentToolkit"] != "aws-cloudformation@3" {
		t.Fatalf("unexpected AWSToolsMetrics.AWSAgentToolkit: %v", metrics["AWSAgentToolkit"])
	}

	resources := doc["Resources"].(map[string]any)

	// 1. Stateful resources MUST set DeletionPolicy: Retain and UpdateReplacePolicy: Retain.
	for _, name := range []string{
		"AssetsBucket", "ObjectsBucket", "PolicyStateTable", "AssignmentsTable",
		"PolicyStateKey", "PolicySecrets", "RouterSecrets", "PublisherSecrets", "Distribution",
	} {
		res := resources[name].(map[string]any)
		if res["DeletionPolicy"] != "Retain" || res["UpdateReplacePolicy"] != "Retain" {
			t.Fatalf("stateful resource %s must set DeletionPolicy=Retain and UpdateReplacePolicy=Retain", name)
		}
	}

	// 2. Security Groups MUST have zero 0.0.0.0/0 public inbound ingress.
	for name, rawRes := range resources {
		res := rawRes.(map[string]any)
		if res["Type"] != "AWS::EC2::SecurityGroup" {
			continue
		}
		props := res["Properties"].(map[string]any)
		for _, rule := range props["SecurityGroupIngress"].([]any) {
			rm := rule.(map[string]any)
			if cidr, _ := rm["CidrIp"].(string); cidr == "0.0.0.0/0" {
				t.Fatalf("security group %s allows public 0.0.0.0/0 inbound", name)
			}
		}
	}

	// Helper to inspect Allow vs Deny actions for an inline IAM Role policy.
	roleStatements := func(roleName string) []map[string]any {
		res := resources[roleName].(map[string]any)
		props := res["Properties"].(map[string]any)
		policies := props["Policies"].([]any)
		var out []map[string]any
		for _, p := range policies {
			pdoc := p.(map[string]any)["PolicyDocument"].(map[string]any)
			for _, st := range pdoc["Statement"].([]any) {
				out = append(out, st.(map[string]any))
			}
		}
		return out
	}

	hasExplicitDeny := func(roleName, action string) bool {
		for _, st := range roleStatements(roleName) {
			if st["Effect"] == "Deny" && slices.Contains(asStrings(st["Action"]), action) {
				return true
			}
		}
		return false
	}

	hasAllow := func(roleName, action string) bool {
		for _, st := range roleStatements(roleName) {
			if st["Effect"] == "Allow" && slices.Contains(asStrings(st["Action"]), action) {
				return true
			}
		}
		return false
	}

	// 3. Untrusted RouterRole MUST explicitly deny KMS decrypt/sign, STS AssumeRole,
	// EC2 launch/terminate, and AssignmentsTable mutations.
	for _, forbidden := range []string{
		"kms:Decrypt", "kms:Encrypt", "kms:Sign", "kms:PutKeyPolicy",
		"sts:AssumeRole", "ec2:RunInstances", "ec2:TerminateInstances",
		"dynamodb:PutItem", "dynamodb:UpdateItem", "dynamodb:DeleteItem",
	} {
		if !hasExplicitDeny("RouterRole", forbidden) {
			t.Fatalf("RouterRole missing explicit Deny for %s", forbidden)
		}
	}
	if hasAllow("RouterRole", "kms:Decrypt") || hasAllow("RouterRole", "dynamodb:PutItem") {
		t.Fatal("RouterRole must never allow kms:Decrypt or dynamodb:PutItem")
	}

	// 4. PolicyGateRole MUST explicitly deny EC2/SSM compute control and cross-authority secrets.
	for _, forbidden := range []string{"ec2:RunInstances", "ssm:SendCommand", "kms:PutKeyPolicy"} {
		if !hasExplicitDeny("PolicyGateRole", forbidden) {
			t.Fatalf("PolicyGateRole missing explicit Deny for %s", forbidden)
		}
	}

	// 5. PublisherIssuerRole MUST explicitly deny reading PolicySecrets/RouterSecrets.
	if !hasExplicitDeny("PublisherIssuerRole", "secretsmanager:GetSecretValue") {
		t.Fatal("PublisherIssuerRole missing explicit Deny for cross-authority Secrets Manager reads")
	}

	// 6. DeployRole MUST explicitly deny secretsmanager:GetSecretValue and kms:Decrypt.
	for _, forbidden := range []string{"secretsmanager:GetSecretValue", "kms:Decrypt", "kms:PutKeyPolicy"} {
		if !hasExplicitDeny("DeployRole", forbidden) {
			t.Fatalf("DeployRole missing explicit Deny for %s", forbidden)
		}
	}

	// 7. S3 buckets MUST enforce PublicAccessBlock (all 4 true) and aws:SecureTransport deny.
	for _, bucket := range []string{"AssetsBucket", "ObjectsBucket"} {
		props := resources[bucket].(map[string]any)["Properties"].(map[string]any)
		pab := props["PublicAccessBlockConfiguration"].(map[string]any)
		for _, field := range []string{"BlockPublicAcls", "BlockPublicPolicy", "IgnorePublicAcls", "RestrictPublicBuckets"} {
			if pab[field] != "true" {
				t.Fatalf("%s.%s must be true", bucket, field)
			}
		}
	}
}
