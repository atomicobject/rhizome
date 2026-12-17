package main

import (
	"os"
	"strconv"
	"strings"
	"testing"
)

type yamlLine struct {
	indent int
	text   string
}

func parseSimpleYAML(t *testing.T, raw string) map[string]any {
	t.Helper()
	var lines []yamlLine
	for _, line := range strings.Split(raw, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		indent := len(line) - len(strings.TrimLeft(line, " "))
		lines = append(lines, yamlLine{indent: indent, text: trimmed})
	}
	val, idx := parseYAMLBlock(t, lines, 0, 0)
	if idx != len(lines) {
		t.Fatalf("unparsed trailing YAML at line %d: %q", idx, lines[idx].text)
	}
	m, ok := val.(map[string]any)
	if !ok {
		t.Fatalf("expected top-level YAML map, got %T", val)
	}
	return m
}

func parseYAMLBlock(t *testing.T, lines []yamlLine, idx, indent int) (any, int) {
	t.Helper()
	if idx >= len(lines) {
		return nil, idx
	}
	if strings.HasPrefix(lines[idx].text, "- ") {
		var seq []any
		for idx < len(lines) && lines[idx].indent == indent && strings.HasPrefix(lines[idx].text, "- ") {
			rest := strings.TrimSpace(strings.TrimPrefix(lines[idx].text, "- "))
			if key, val, isKV := splitYAMLKV(rest); isKV {
				item := map[string]any{}
				idx++
				if val == "" {
					child, nextIdx := parseYAMLBlock(t, lines, idx, lines[idx].indent)
					item[key] = child
					idx = nextIdx
				} else {
					item[key] = parseYAMLScalar(val)
				}
				childIndent := indent + 2
				for idx < len(lines) && lines[idx].indent == childIndent && !strings.HasPrefix(lines[idx].text, "- ") {
					k2, v2, ok := splitYAMLKV(lines[idx].text)
					if !ok {
						t.Fatalf("expected mapping entry inside sequence at %q", lines[idx].text)
					}
					idx++
					if v2 == "" {
						child, nextIdx := parseYAMLBlock(t, lines, idx, lines[idx].indent)
						item[k2] = child
						idx = nextIdx
					} else {
						item[k2] = parseYAMLScalar(v2)
					}
				}
				seq = append(seq, item)
			} else {
				seq = append(seq, parseYAMLScalar(rest))
				idx++
			}
		}
		return seq, idx
	}

	m := map[string]any{}
	for idx < len(lines) && lines[idx].indent == indent && !strings.HasPrefix(lines[idx].text, "- ") {
		key, val, ok := splitYAMLKV(lines[idx].text)
		if !ok {
			t.Fatalf("expected key: value at %q", lines[idx].text)
		}
		idx++
		if val == "" {
			if idx < len(lines) && lines[idx].indent > indent {
				child, nextIdx := parseYAMLBlock(t, lines, idx, lines[idx].indent)
				m[key] = child
				idx = nextIdx
			} else {
				m[key] = nil
			}
		} else {
			m[key] = parseYAMLScalar(val)
		}
	}
	return m, idx
}

func splitYAMLKV(text string) (string, string, bool) {
	if strings.HasPrefix(text, "!") {
		return "", "", false
	}
	inQuote := false
	for i := 0; i < len(text); i++ {
		if text[i] == '"' {
			inQuote = !inQuote
		}
		if !inQuote && text[i] == ':' && (i+1 == len(text) || text[i+1] == ' ') {
			return strings.Trim(text[:i], `"`), strings.TrimSpace(text[i+1:]), true
		}
	}
	return "", "", false
}

func parseYAMLScalar(s string) any {
	for _, tag := range []string{"!Ref ", "!Sub ", "!GetAtt "} {
		if strings.HasPrefix(s, tag) {
			return map[string]string{strings.TrimSpace(tag): strings.Trim(strings.TrimSpace(strings.TrimPrefix(s, tag)), `"`)}
		}
	}
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		return s[1 : len(s)-1]
	}
	if s == "true" {
		return true
	}
	if s == "false" {
		return false
	}
	if n, err := strconv.Atoi(s); err == nil {
		return n
	}
	return s
}

func mustMap(t *testing.T, v any, path string) map[string]any {
	t.Helper()
	m, ok := v.(map[string]any)
	if !ok {
		t.Fatalf("%s: expected map, got %T (%v)", path, v, v)
	}
	return m
}

func mustSlice(t *testing.T, v any, path string) []any {
	t.Helper()
	s, ok := v.([]any)
	if !ok {
		t.Fatalf("%s: expected slice, got %T (%v)", path, v, v)
	}
	return s
}

func TestIngressCloudFormationSecurityContract(t *testing.T) {
	raw, err := os.ReadFile("ingress-stack.yaml")
	if err != nil {
		t.Fatalf("read ingress-stack.yaml: %v", err)
	}
	doc := parseSimpleYAML(t, string(raw))
	if doc["AWSTemplateFormatVersion"] != "2010-09-09" {
		t.Fatalf("unexpected AWSTemplateFormatVersion: %v", doc["AWSTemplateFormatVersion"])
	}
	resources := mustMap(t, doc["Resources"], "Resources")

	for _, qName := range []string{"WebhookQueue", "WebhookDeadLetterQueue"} {
		q := mustMap(t, resources[qName], qName)
		if q["DeletionPolicy"] != "Delete" {
			t.Fatalf("%s DeletionPolicy=%v, want Delete", qName, q["DeletionPolicy"])
		}
		props := mustMap(t, q["Properties"], qName+".Properties")
		if props["FifoQueue"] != true || props["ContentBasedDeduplication"] != false || props["SqsManagedSseEnabled"] != true {
			t.Fatalf("%s missing FIFO/SSE properties: %+v", qName, props)
		}
		hasRunID := false
		for _, tag := range mustSlice(t, props["Tags"], qName+".Tags") {
			if mustMap(t, tag, "tag")["Key"] == "RunId" {
				hasRunID = true
			}
		}
		if !hasRunID {
			t.Fatalf("%s missing RunId tag", qName)
		}
	}
	mainQueueProps := mustMap(t, mustMap(t, resources["WebhookQueue"], "WebhookQueue")["Properties"], "WebhookQueue.Properties")
	if _, ok := mainQueueProps["RedrivePolicy"]; !ok {
		t.Fatal("WebhookQueue missing RedrivePolicy")
	}

	qPolicy := mustMap(t, mustMap(t, resources["WebhookQueuePolicy"], "WebhookQueuePolicy")["Properties"], "WebhookQueuePolicy.Properties")
	if len(mustSlice(t, qPolicy["Queues"], "WebhookQueuePolicy.Queues")) != 2 {
		t.Fatal("WebhookQueuePolicy must cover both main queue and DLQ")
	}
	qPolicyDoc := mustMap(t, qPolicy["PolicyDocument"], "WebhookQueuePolicy.PolicyDocument")
	foundDenyTLS := false
	for _, stmt := range mustSlice(t, qPolicyDoc["Statement"], "WebhookQueuePolicy.Statement") {
		sm := mustMap(t, stmt, "stmt")
		if sm["Sid"] == "DenyInsecureTransport" {
			cond := mustMap(t, mustMap(t, sm["Condition"], "Condition")["Bool"], "Bool")
			if sm["Effect"] != "Deny" || cond["aws:SecureTransport"] != "false" {
				t.Fatalf("invalid DenyInsecureTransport statement: %+v", sm)
			}
			foundDenyTLS = true
		}
	}
	if !foundDenyTLS {
		t.Fatal("WebhookQueuePolicy missing DenyInsecureTransport")
	}

	fnProps := mustMap(t, mustMap(t, resources["IngressFunction"], "IngressFunction")["Properties"], "IngressFunction.Properties")
	if fnProps["Runtime"] != "provided.al2023" || fnProps["Handler"] != "bootstrap" {
		t.Fatalf("IngressFunction runtime=%v handler=%v, want provided.al2023 / bootstrap", fnProps["Runtime"], fnProps["Handler"])
	}
	timeout, ok := fnProps["Timeout"].(int)
	if !ok || timeout > 8 || timeout < 1 {
		t.Fatalf("IngressFunction Timeout=%v, want 1..8", fnProps["Timeout"])
	}
	envVars := mustMap(t, mustMap(t, fnProps["Environment"], "Environment")["Variables"], "Environment.Variables")
	if _, ok := envVars["WEBHOOK_SECRET_ARN"]; !ok {
		t.Fatal("IngressFunction missing WEBHOOK_SECRET_ARN")
	}
	if _, leaked := envVars["WEBHOOK_SECRET"]; leaked {
		t.Fatal("IngressFunction must not pass plaintext WEBHOOK_SECRET")
	}

	roleProps := mustMap(t, mustMap(t, resources["IngressRole"], "IngressRole")["Properties"], "IngressRole.Properties")
	if pb, ok := roleProps["PermissionsBoundary"].(map[string]string); !ok || pb["!Ref"] != "IngressBoundaryPolicy" {
		t.Fatalf("IngressRole missing PermissionsBoundary !Ref IngressBoundaryPolicy: %+v", roleProps["PermissionsBoundary"])
	}
	trustStmts := mustSlice(t, mustMap(t, roleProps["AssumeRolePolicyDocument"], "AssumeRolePolicyDocument")["Statement"], "Trust.Statement")
	trustCond := mustMap(t, mustMap(t, mustMap(t, trustStmts[0], "trust[0]")["Condition"], "Condition")["StringEquals"], "StringEquals")
	if sa, ok := trustCond["aws:SourceAccount"].(map[string]string); !ok || sa["!Ref"] != "AWS::AccountId" {
		t.Fatalf("IngressRole trust policy missing aws:SourceAccount: %+v", trustCond)
	}

	boundaryDoc := mustMap(t, mustMap(t, mustMap(t, resources["IngressBoundaryPolicy"], "IngressBoundaryPolicy")["Properties"], "Boundary.Properties")["PolicyDocument"], "Boundary.PolicyDocument")
	hasDenyIAM := false
	for _, stmt := range mustSlice(t, boundaryDoc["Statement"], "Boundary.Statement") {
		sm := mustMap(t, stmt, "boundary stmt")
		if sm["Effect"] == "Allow" && sm["Resource"] == "*" {
			t.Fatalf("boundary Allow statement uses wildcard resource: %+v", sm)
		}
		if sm["Effect"] == "Deny" {
			for _, act := range mustSlice(t, sm["Action"], "Deny.Action") {
				if act == "iam:*" {
					hasDenyIAM = true
				}
			}
		}
	}
	if !hasDenyIAM {
		t.Fatal("IngressBoundaryPolicy missing Deny on iam:*")
	}

	routeProps := mustMap(t, mustMap(t, resources["WebhookRoute"], "WebhookRoute")["Properties"], "WebhookRoute.Properties")
	if routeProps["RouteKey"] != "POST /webhook" {
		t.Fatalf("WebhookRoute RouteKey=%v, want POST /webhook", routeProps["RouteKey"])
	}
	stageDefaults := mustMap(t, mustMap(t, mustMap(t, resources["WebhookStage"], "WebhookStage")["Properties"], "WebhookStage.Properties")["DefaultRouteSettings"], "DefaultRouteSettings")
	if _, ok := stageDefaults["ThrottlingRateLimit"]; !ok {
		t.Fatal("WebhookStage missing ThrottlingRateLimit")
	}
	if _, ok := stageDefaults["ThrottlingBurstLimit"]; !ok {
		t.Fatal("WebhookStage missing ThrottlingBurstLimit")
	}
	permProps := mustMap(t, mustMap(t, resources["WebhookApiInvokePermission"], "WebhookApiInvokePermission")["Properties"], "WebhookApiInvokePermission.Properties")
	if sub, ok := permProps["SourceArn"].(map[string]string); !ok || !strings.Contains(sub["!Sub"], "$default/POST/webhook") {
		t.Fatalf("WebhookApiInvokePermission SourceArn=%+v, want $default/POST/webhook", permProps["SourceArn"])
	}
}
