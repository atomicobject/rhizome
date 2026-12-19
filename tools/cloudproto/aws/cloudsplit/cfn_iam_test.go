package cloudsplit_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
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
	testPCR0      = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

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
	arnPolicyLogs         = "arn:aws:logs:us-east-1:111122223333:log-group:/ecs/rhizome-cloud/policy:*"
	arnRouterLogs         = "arn:aws:logs:us-east-1:111122223333:log-group:/ecs/rhizome-cloud/router:*"
	arnPublisherKeyRole   = "arn:aws:iam::111122223333:role/publisher-key-issuer"
	arnPublisherIssuer    = "arn:aws:iam::111122223333:role/publisher-issuer"
	arnPolicyExecRole     = "arn:aws:iam::111122223333:role/policy-exec"
	arnPolicyGateRole     = "arn:aws:iam::111122223333:role/policy-gate"
	arnRouterExecRole     = "arn:aws:iam::111122223333:role/router-exec"
	arnRouterRole         = "arn:aws:iam::111122223333:role/router"
	arnBrokerAlias        = "arn:aws:lambda:us-east-1:111122223333:function:model-broker:live"
	arnAuthorityTable     = "arn:aws:dynamodb:us-east-1:111122223333:table/model-authority"
	arnSSMDocShell        = "arn:aws:ssm:us-east-1::document/AWS-RunShellScript"
	arnSSMDocRollout      = "arn:aws:ssm:us-east-1:111122223333:document/rhizome-publisher-rollout"
	arnAnyEC2Instance     = "arn:aws:ec2:us-east-1:111122223333:instance/i-0123456789abcdef0"
	arnPolicyParam        = "arn:aws:ssm:us-east-1:111122223333:parameter/rhizome-cloud-policy-cfg"
	arnRouterParam        = "arn:aws:ssm:us-east-1:111122223333:parameter/rhizome-cloud-router-cfg"
	arnPublisherParam     = "arn:aws:ssm:us-east-1:111122223333:parameter/rhizome-cloud-publisher-cfg"
)

var refMap = map[string]string{
	"AWS::Partition":           "aws",
	"AWS::Region":              testRegion,
	"AWS::AccountId":           testAccount,
	"AWS::StackName":           testStackName,
	"RunId":                    testRunID,
	"PinnedPCR0":               testPCR0,
	"OriginVerifySecret":       arnOriginVerifySecret,
	"PolicySecrets":            arnPolicySecrets,
	"RouterSecrets":            arnRouterSecrets,
	"PublisherSecrets":         arnPublisherSecrets,
	"PolicyConfigParam":        "rhizome-cloud-policy-cfg",
	"RouterConfigParam":        "rhizome-cloud-router-cfg",
	"PublisherConfigParam":     "rhizome-cloud-publisher-cfg",
	"PublisherRolloutDocument": "rhizome-publisher-rollout",
	"PublisherIssuerRole":      "PublisherIssuerRole",
	"Distribution":             "E1234567890",
	"ModelBrokerAliasArn":      arnBrokerAlias,
	"ModelAuthorityTableArn":   arnAuthorityTable,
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
	"PolicyLogs.Arn":             arnPolicyLogs,
	"RouterLogs.Arn":             arnRouterLogs,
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
	merged := attestation.PolicyDocument{Version: "2012-10-17"}
	if policies, ok := props["Policies"].([]any); ok {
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
	}
	// Merge standalone AWS::IAM::Policy resources attached to roleName (e.g., S23).
	for resName, val := range resources {
		rm := val.(map[string]any)
		if rm["Type"] != "AWS::IAM::Policy" {
			continue
		}
		rp := rm["Properties"].(map[string]any)
		roles, _ := rp["Roles"].([]any)
		attached := false
		for _, r := range roles {
			if rs := fmt.Sprint(r); rs == roleName || rs == "ref:"+roleName {
				attached = true
				break
			}
		}
		if !attached {
			continue
		}
		raw, err := json.Marshal(rp["PolicyDocument"])
		if err != nil {
			t.Fatalf("marshal standalone policy %s: %v", resName, err)
		}
		var doc attestation.PolicyDocument
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatalf("unmarshal standalone policy %s: %v", resName, err)
		}
		merged.Statement = append(merged.Statement, doc.Statement...)
	}
	return merged
}

var subExprRe = regexp.MustCompile(`\$\{([^}]+)\}`)

// verifyNoCFNCyclesAndValidSubs checks S23 (no circular dependencies between
// CloudFormation resources) and S24 (every unescaped ${...} inside !Sub resolves
// to a declared Parameter, Resource, Resource.Attr, or AWS:: pseudo-parameter).
func verifyNoCFNCyclesAndValidSubs(t *testing.T, root *yaml.Node) {
	t.Helper()
	docNode := root.Content[0]
	params := make(map[string]bool)
	resNodes := make(map[string]*yaml.Node)
	for i := 0; i+1 < len(docNode.Content); i += 2 {
		key := docNode.Content[i].Value
		val := docNode.Content[i+1]
		switch key {
		case "Parameters":
			for j := 0; j+1 < len(val.Content); j += 2 {
				params[val.Content[j].Value] = true
			}
		case "Resources":
			for j := 0; j+1 < len(val.Content); j += 2 {
				resNodes[val.Content[j].Value] = val.Content[j+1]
			}
		}
	}

	pseudo := map[string]bool{
		"AWS::Partition": true, "AWS::Region": true, "AWS::AccountId": true,
		"AWS::StackName": true, "AWS::StackId": true, "AWS::URLSuffix": true, "AWS::NoValue": true,
	}

	deps := make(map[string]map[string]bool, len(resNodes))
	var walk func(owner string, n *yaml.Node)
	walk = func(owner string, n *yaml.Node) {
		switch n.Kind {
		case yaml.ScalarNode:
			switch n.Tag {
			case "!Ref":
				if owner != "" && resNodes[n.Value] != nil {
					deps[owner][n.Value] = true
				}
			case "!GetAtt":
				target, _, _ := strings.Cut(n.Value, ".")
				if owner != "" && resNodes[target] != nil {
					deps[owner][target] = true
				}
			case "!Sub":
				for _, m := range subExprRe.FindAllStringSubmatch(n.Value, -1) {
					expr := m[1]
					if strings.HasPrefix(expr, "!") {
						continue // CFN escaped literal ${!...}
					}
					if pseudo[expr] || params[expr] {
						continue
					}
					base, _, _ := strings.Cut(expr, ".")
					if resNodes[base] != nil {
						if owner != "" {
							deps[owner][base] = true
						}
						continue
					}
					t.Fatalf("S24 violated: unresolved !Sub expression ${%s} in resource %s", expr, owner)
				}
			}
		case yaml.MappingNode:
			for i := 0; i+1 < len(n.Content); i += 2 {
				kNode := n.Content[i]
				// S27: YAML 1.1 parsers (including CloudFormation) interpret unquoted
				// Null/null/~/Yes/No/On/Off/True/False mapping keys as non-string scalars.
				if kNode.Tag == "!!null" || (kNode.Style == 0 && (kNode.Value == "Null" || kNode.Value == "null" || kNode.Value == "~" || kNode.Value == "Yes" || kNode.Value == "No" || kNode.Value == "On" || kNode.Value == "Off")) {
					t.Fatalf("S27 violated: unquoted YAML 1.1 keyword mapping key %q (tag=%s) in resource %s; quote it", kNode.Value, kNode.Tag, owner)
				}
				k := kNode.Value
				v := n.Content[i+1]
				if k == "DependsOn" && owner != "" {
					if v.Kind == yaml.ScalarNode && resNodes[v.Value] != nil {
						deps[owner][v.Value] = true
					} else if v.Kind == yaml.SequenceNode {
						for _, item := range v.Content {
							if resNodes[item.Value] != nil {
								deps[owner][item.Value] = true
							}
						}
					}
				}
				walk(owner, v)
			}
		case yaml.SequenceNode:
			for _, child := range n.Content {
				walk(owner, child)
			}
		}
	}

	for name, node := range resNodes {
		deps[name] = make(map[string]bool)
		walk(name, node)
	}
	// Also validate !Sub expressions inside Outputs.
	for i := 0; i+1 < len(docNode.Content); i += 2 {
		if docNode.Content[i].Value == "Outputs" {
			walk("", docNode.Content[i+1])
		}
	}

	// DFS cycle detection across all resources (S23).
	const (
		unvisited = 0
		visiting  = 1
		done      = 2
	)
	state := make(map[string]int, len(resNodes))
	var dfs func(u string, stack []string)
	dfs = func(u string, stack []string) {
		state[u] = visiting
		for v := range deps[u] {
			if state[v] == visiting {
				t.Fatalf("S23 violated: CloudFormation dependency cycle detected: %v -> %s", append(stack, u), v)
			}
			if state[v] == unvisited {
				dfs(v, append(stack, u))
			}
		}
		state[u] = done
	}
	for name := range resNodes {
		if state[name] == unvisited {
			dfs(name, nil)
		}
	}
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
	// S23 & S24: Verify zero CFN dependency cycles and zero unresolved !Sub expressions.
	verifyNoCFNCyclesAndValidSubs(t, &root)
	t.Run("WorkspaceAuth", func(t *testing.T) { checkWorkspaceAuth(t, &root) })

	doc := renderCFN(&root, map[string]bool{"Serving": true, "HasModelBroker": false, "HasPinnedPCR0": false}).(map[string]any)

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

	// 5. S26 & S28: PublisherInstance UserData uses --network host (IMDSv2 hop limit 1)
	// and never embeds mutable ImageTag or DeploymentId.
	pubProps := resources["PublisherInstance"].(map[string]any)["Properties"].(map[string]any)
	userData := fmt.Sprint(pubProps["UserData"])
	if !strings.Contains(userData, "--network host") {
		t.Fatal("S26 violated: PublisherInstance container must use --network host with HttpPutResponseHopLimit=1")
	}
	if strings.Contains(userData, "ImageTag") || strings.Contains(userData, "DeploymentId") {
		t.Fatal("S28 violated: PublisherInstance UserData must not reference mutable ImageTag or DeploymentId")
	}

	// 6. S29: Fargate task definitions initialize /tmp ownership for UID 65532 before main container starts.
	for _, tdName := range []string{"PolicyTaskDefinition", "RouterTaskDefinition"} {
		tdProps := resources[tdName].(map[string]any)["Properties"].(map[string]any)
		defs := tdProps["ContainerDefinitions"].([]any)
		if len(defs) < 2 {
			t.Fatalf("S29 violated: %s missing init-tmp container", tdName)
		}
		initC := defs[0].(map[string]any)
		mainC := defs[1].(map[string]any)
		if initC["Name"] != "init-tmp" || initC["User"] != "0:0" || mainC["User"] != "65532:65532" {
			t.Fatalf("S29 violated: %s invalid init-tmp ownership handoff", tdName)
		}
	}

	// 7. CloudFront RouterOrigin & PublisherOrigin MUST strip cookies (CookieBehavior: none).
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

	// 8. Deterministic IAM evaluation against concrete ARNs and conditions (S14, S20, S22, S27, S34).
	evalCheck := func(roleName string, doc attestation.PolicyDocument, action, resource string, ctx map[string]any, want attestation.PolicyDecision) {
		t.Helper()
		got, err := attestation.EvaluatePolicy(doc, attestation.EvaluationRequest{
			Action: action, Resource: resource, Context: ctx, AccountID: testAccount,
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

	docWithBroker := renderCFN(&root, map[string]bool{"Serving": true, "HasModelBroker": true, "HasPinnedPCR0": true}).(map[string]any)
	policyBrokerDoc := extractPolicyDoc(t, docWithBroker["Resources"].(map[string]any), "PolicyGateRole")
	evalCheck("PolicyGateRole(+broker)", policyBrokerDoc, "lambda:InvokeFunction", arnBrokerAlias, nil, attestation.PolicyDecisionAllow)
	evalCheck("PolicyGateRole(+broker)", policyBrokerDoc, "dynamodb:PutItem", arnAuthorityTable, nil, attestation.PolicyDecisionAllow)

	// S38: Verify BROKER_SEED_B64 is injected from PolicySecrets when HasModelBroker=true.
	polTDWithBroker := docWithBroker["Resources"].(map[string]any)["PolicyTaskDefinition"].(map[string]any)["Properties"].(map[string]any)
	polMain := polTDWithBroker["ContainerDefinitions"].([]any)[1].(map[string]any)
	foundBrokerSeed := false
	for _, s := range polMain["Secrets"].([]any) {
		sm := s.(map[string]any)
		if sm["Name"] == "BROKER_SEED_B64" && strings.Contains(fmt.Sprint(sm["ValueFrom"]), arnPolicySecrets) {
			foundBrokerSeed = true
		}
	}
	if !foundBrokerSeed {
		t.Fatal("S38 violated: PolicyTaskDefinition missing BROKER_SEED_B64 from PolicySecrets when HasModelBroker=true")
	}

	routerDoc := extractPolicyDoc(t, resources, "RouterRole")
	evalCheck("RouterRole", routerDoc, "dynamodb:GetItem", arnAssignmentsTable, nil, attestation.PolicyDecisionAllow)
	evalCheck("RouterRole", routerDoc, "dynamodb:PutItem", arnAssignmentsTable, nil, attestation.PolicyDecisionExplicitDeny)
	evalCheck("RouterRole", routerDoc, "dynamodb:GetItem", arnPolicyStateTable, nil, attestation.PolicyDecisionExplicitDeny)
	evalCheck("RouterRole", routerDoc, "kms:Decrypt", arnVaultKMSKey, nil, attestation.PolicyDecisionExplicitDeny)
	evalCheck("RouterRole", routerDoc, "sts:AssumeRole", arnPublisherKeyRole, nil, attestation.PolicyDecisionExplicitDeny)
	evalCheck("RouterRole", routerDoc, "secretsmanager:GetSecretValue", arnPolicySecrets, nil, attestation.PolicyDecisionExplicitDeny)
	evalCheck("RouterRole", routerDoc, "secretsmanager:GetSecretValue", arnPublisherSecrets, nil, attestation.PolicyDecisionExplicitDeny)
	evalCheck("RouterRole", routerDoc, "secretsmanager:GetSecretValue", arnRouterSecrets, nil, attestation.PolicyDecisionAllow)
	evalCheck("RouterRole", routerDoc, "ssm:SendCommand", arnSSMDocShell, nil, attestation.PolicyDecisionAllow)
	evalCheck("RouterRole", routerDoc, "ssm:SendCommand", arnAnyEC2Instance,
		map[string]any{"ssm:resourceTag/RunId": testRunID, "ssm:resourceTag/RhizomeComponent": "direct-host"},
		attestation.PolicyDecisionAllow)
	evalCheck("RouterRole", routerDoc, "ssm:SendCommand", arnAnyEC2Instance,
		map[string]any{"ssm:resourceTag/RunId": testRunID, "ssm:resourceTag/RhizomeComponent": "cloudpublisher"},
		attestation.PolicyDecisionImplicitDeny)

	// S22 & S27: Evaluate PublisherKeyIssuerRole thoroughly (unattested, PolicyStateKey, wrong run, pinned PCR0).
	keyIssuerDoc := extractPolicyDoc(t, resources, "PublisherKeyIssuerRole")
	attestedCtx := map[string]any{
		"kms:EncryptionContext:run":            testRunID,
		"kms:EncryptionContext:vault":          "vault-a",
		"kms:EncryptionContext:revision":       "rev-1",
		"kms:RecipientAttestation:ImageSha384": testPCR0,
		"kms:RecipientAttestation:PCR16":       testPCR0,
	}
	evalCheck("PublisherKeyIssuerRole", keyIssuerDoc, "kms:Decrypt", arnVaultKMSKey, attestedCtx, attestation.PolicyDecisionAllow)
	evalCheck("PublisherKeyIssuerRole", keyIssuerDoc, "kms:Decrypt", arnPolicyStateKey, attestedCtx, attestation.PolicyDecisionExplicitDeny)
	evalCheck("PublisherKeyIssuerRole", keyIssuerDoc, "kms:Decrypt", arnVaultKMSKey, nil, attestation.PolicyDecisionExplicitDeny)
	evalCheck("PublisherKeyIssuerRole", keyIssuerDoc, "kms:Decrypt", arnVaultKMSKey,
		map[string]any{"kms:EncryptionContext:run": "rzm-wrongrun0000", "kms:EncryptionContext:vault": "v", "kms:EncryptionContext:revision": "r", "kms:RecipientAttestation:ImageSha384": testPCR0, "kms:RecipientAttestation:PCR16": testPCR0},
		attestation.PolicyDecisionExplicitDeny)
	evalCheck("PublisherKeyIssuerRole", keyIssuerDoc, "secretsmanager:GetSecretValue", arnPolicySecrets, nil, attestation.PolicyDecisionExplicitDeny)

	keyIssuerPinnedDoc := extractPolicyDoc(t, docWithBroker["Resources"].(map[string]any), "PublisherKeyIssuerRole")
	evalCheck("PublisherKeyIssuerRole(+PCR0)", keyIssuerPinnedDoc, "kms:Decrypt", arnVaultKMSKey, attestedCtx, attestation.PolicyDecisionAllow)
	wrongPCR0Ctx := map[string]any{
		"kms:EncryptionContext:run": testRunID, "kms:EncryptionContext:vault": "vault-a", "kms:EncryptionContext:revision": "rev-1",
		"kms:RecipientAttestation:ImageSha384": strings.Repeat("f", 96), "kms:RecipientAttestation:PCR16": testPCR0,
	}
	evalCheck("PublisherKeyIssuerRole(+PCR0)", keyIssuerPinnedDoc, "kms:Decrypt", arnVaultKMSKey, wrongPCR0Ctx, attestation.PolicyDecisionExplicitDeny)

	pubDoc := extractPolicyDoc(t, resources, "PublisherIssuerRole")
	evalCheck("PublisherIssuerRole", pubDoc, "dynamodb:PutItem", arnAssignmentsTable, nil, attestation.PolicyDecisionAllow)
	evalCheck("PublisherIssuerRole", pubDoc, "dynamodb:GetItem", arnPolicyStateTable, nil, attestation.PolicyDecisionExplicitDeny)
	evalCheck("PublisherIssuerRole", pubDoc, "secretsmanager:GetSecretValue", arnPolicySecrets, nil, attestation.PolicyDecisionExplicitDeny)
	evalCheck("PublisherIssuerRole", pubDoc, "secretsmanager:GetSecretValue", arnPublisherSecrets, nil, attestation.PolicyDecisionAllow)
	evalCheck("PublisherIssuerRole", pubDoc, "sts:AssumeRole", arnPublisherKeyRole, nil, attestation.PolicyDecisionAllow)
	evalCheck("PublisherIssuerRole", pubDoc, "ecr:BatchGetImage", arnPublisherRepo, nil, attestation.PolicyDecisionAllow)
	evalCheck("PublisherIssuerRole", pubDoc, "kms:Decrypt", arnVaultKMSKey, nil, attestation.PolicyDecisionExplicitDeny)
	evalCheck("PublisherIssuerRole", pubDoc, "kms:Encrypt", arnPolicyStateKey, nil, attestation.PolicyDecisionExplicitDeny)
	evalCheck("PublisherIssuerRole", pubDoc, "ec2:RunInstances", arnAnyEC2Instance, nil, attestation.PolicyDecisionExplicitDeny)

	// S22: Evaluate PolicyExecutionRole and RouterExecutionRole isolation.
	polExecDoc := extractPolicyDoc(t, resources, "PolicyExecutionRole")
	evalCheck("PolicyExecutionRole", polExecDoc, "ecr:BatchGetImage", arnPolicyRepo, nil, attestation.PolicyDecisionAllow)
	evalCheck("PolicyExecutionRole", polExecDoc, "ecr:BatchGetImage", arnRouterRepo, nil, attestation.PolicyDecisionImplicitDeny)
	evalCheck("PolicyExecutionRole", polExecDoc, "secretsmanager:GetSecretValue", arnPolicySecrets, nil, attestation.PolicyDecisionAllow)
	evalCheck("PolicyExecutionRole", polExecDoc, "secretsmanager:GetSecretValue", arnRouterSecrets, nil, attestation.PolicyDecisionImplicitDeny)
	evalCheck("PolicyExecutionRole", polExecDoc, "kms:Decrypt", arnPolicyStateKey, nil, attestation.PolicyDecisionAllow)
	evalCheck("PolicyExecutionRole", polExecDoc, "kms:Decrypt", arnVaultKMSKey, nil, attestation.PolicyDecisionImplicitDeny)

	rtrExecDoc := extractPolicyDoc(t, resources, "RouterExecutionRole")
	evalCheck("RouterExecutionRole", rtrExecDoc, "ecr:BatchGetImage", arnRouterRepo, nil, attestation.PolicyDecisionAllow)
	evalCheck("RouterExecutionRole", rtrExecDoc, "ecr:BatchGetImage", arnPolicyRepo, nil, attestation.PolicyDecisionImplicitDeny)
	evalCheck("RouterExecutionRole", rtrExecDoc, "secretsmanager:GetSecretValue", arnRouterSecrets, nil, attestation.PolicyDecisionAllow)
	evalCheck("RouterExecutionRole", rtrExecDoc, "secretsmanager:GetSecretValue", arnPolicySecrets, nil, attestation.PolicyDecisionImplicitDeny)
	evalCheck("RouterExecutionRole", rtrExecDoc, "kms:Decrypt", arnPolicyStateKey, nil, attestation.PolicyDecisionImplicitDeny)

	hostDoc := extractPolicyDoc(t, resources, "NitroHostRole")
	evalCheck("NitroHostRole", hostDoc, "s3:GetObject", arnObjectsBucket+"/direct/run/eif", nil, attestation.PolicyDecisionAllow)
	evalCheck("NitroHostRole", hostDoc, "kms:Decrypt", arnVaultKMSKey, nil, attestation.PolicyDecisionExplicitDeny)
	evalCheck("NitroHostRole", hostDoc, "secretsmanager:GetSecretValue", arnPolicySecrets, nil, attestation.PolicyDecisionExplicitDeny)
	evalCheck("NitroHostRole", hostDoc, "dynamodb:GetItem", arnAssignmentsTable, nil, attestation.PolicyDecisionExplicitDeny)

	// S34: DeployRole MUST explicitly deny AWS-RunShellScript and allow ONLY PublisherRolloutDocument.
	deployDoc := extractPolicyDoc(t, resources, "DeployRole")
	evalCheck("DeployRole", deployDoc, "secretsmanager:GetSecretValue", arnOriginVerifySecret, nil, attestation.PolicyDecisionAllow)
	evalCheck("DeployRole", deployDoc, "secretsmanager:GetSecretValue", arnPolicySecrets, nil, attestation.PolicyDecisionExplicitDeny)
	evalCheck("DeployRole", deployDoc, "secretsmanager:GetSecretValue", arnRouterSecrets, nil, attestation.PolicyDecisionExplicitDeny)
	evalCheck("DeployRole", deployDoc, "secretsmanager:GetSecretValue", arnPublisherSecrets, nil, attestation.PolicyDecisionExplicitDeny)
	evalCheck("DeployRole", deployDoc, "kms:Decrypt", arnVaultKMSKey, nil, attestation.PolicyDecisionExplicitDeny)
	evalCheck("DeployRole", deployDoc, "ssm:SendCommand", arnSSMDocShell, nil, attestation.PolicyDecisionExplicitDeny)
	evalCheck("DeployRole", deployDoc, "ssm:SendCommand", arnSSMDocRollout, nil, attestation.PolicyDecisionAllow)
	evalCheck("DeployRole", deployDoc, "ssm:GetParameter", arnPolicyParam, nil, attestation.PolicyDecisionAllow)
	evalCheck("DeployRole", deployDoc, "ssm:GetParameter", arnRouterParam, nil, attestation.PolicyDecisionAllow)
	evalCheck("DeployRole", deployDoc, "ssm:GetParameter", arnPublisherParam, nil, attestation.PolicyDecisionAllow)
	evalCheck("DeployRole", deployDoc, "ssm:SendCommand", arnAnyEC2Instance,
		map[string]any{"ssm:resourceTag/RunId": testRunID, "ssm:resourceTag/RhizomeComponent": "cloudpublisher"},
		attestation.PolicyDecisionAllow)
	evalCheck("DeployRole", deployDoc, "ssm:SendCommand", arnAnyEC2Instance,
		map[string]any{"ssm:resourceTag/RunId": testRunID, "ssm:resourceTag/RhizomeComponent": "direct-host"},
		attestation.PolicyDecisionImplicitDeny)
}

func checkWorkspaceAuth(t *testing.T, root *yaml.Node) {
	for _, saml := range []bool{true, false} {
		doc := renderCFN(root, map[string]bool{"Serving": true, "Saml": saml}).(map[string]any)
		outputs := doc["Outputs"].(map[string]any)
		origin := outputs["CloudFrontOrigin"].(map[string]any)["Value"].(string)
		if outputs["SamlAcsUrl"].(map[string]any)["Value"] != origin+"/auth/saml/acs" {
			t.Fatal("Workspace ACS must be on the application origin")
		}
		resources := doc["Resources"].(map[string]any)
		task := resources["PolicyTaskDefinition"].(map[string]any)["Properties"].(map[string]any)
		main := task["ContainerDefinitions"].([]any)[1].(map[string]any)
		secrets := map[string]any{}
		for _, item := range main["Secrets"].([]any) {
			entry := item.(map[string]any)
			secrets[entry["Name"].(string)] = entry["ValueFrom"]
		}
		want, absent, key := "GOOGLE_CLIENT_SECRET", "RHIZOME_CLOUD_SAML_METADATA_XML", "google_client_secret"
		if saml {
			want, absent, key = absent, want, "saml_metadata_xml"
		}
		if secrets[want] != arnPolicySecrets+":"+key+"::" || secrets[absent] != nil {
			t.Errorf("Saml=%v: expected only %s as Workspace credential", saml, want)
		}
	}
}
