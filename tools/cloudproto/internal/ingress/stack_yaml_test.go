package ingress_test

import (
	"os"
	"path/filepath"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestIngressStackYAMLValid(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "aws", "github_ingress", "ingress-stack.yaml"))
	if err != nil {
		t.Fatalf("read ingress-stack.yaml: %v", err)
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("parse ingress-stack.yaml: %v", err)
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		t.Fatalf("unexpected YAML root structure: kind=%v", doc.Kind)
	}
}
