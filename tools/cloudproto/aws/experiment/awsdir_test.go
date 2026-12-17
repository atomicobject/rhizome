package experiment

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
)

func writeValidAWSDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "identity-stack.yaml"), []byte("AWSTemplateFormatVersion: \"2010-09-09\"\nResources: {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	authDir := filepath.Join(dir, "authorizer")
	if err := os.Mkdir(authDir, 0o700); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"go.mod":                 "module example.invalid/authorizer\n\ngo 1.25\n",
		"main.go":                "package main\n\nfunc main() {}\n",
		"policy_avp.go":          "//go:build !cloudproto_always_allow\n\npackage main\n",
		"policy_always_allow.go": "//go:build cloudproto_always_allow\n\npackage main\n",
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(authDir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestValidateAWSDirRealAndInvalidLayouts(t *testing.T) {
	realAWSDir, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidateAWSDir(realAWSDir); err != nil {
		t.Fatalf("real tools/cloudproto/aws dir failed ValidateAWSDir(%q): %v", realAWSDir, err)
	}

	valid := writeValidAWSDir(t)
	if err := ValidateAWSDir(valid); err != nil {
		t.Fatalf("synthetic valid awsDir failed: %v", err)
	}

	for _, bad := range []string{"", "relative/aws", filepath.Join(t.TempDir(), "missing"), valid + "\x00"} {
		if err := ValidateAWSDir(bad); !errors.Is(err, ErrSafety) {
			t.Fatalf("ValidateAWSDir(%q) = %v, want ErrSafety", bad, err)
		}
	}

	t.Run("missing_identity_template", func(t *testing.T) {
		dir := writeValidAWSDir(t)
		if err := os.Remove(filepath.Join(dir, "identity-stack.yaml")); err != nil {
			t.Fatal(err)
		}
		if err := ValidateAWSDir(dir); !errors.Is(err, ErrSafety) {
			t.Fatalf("expected ErrSafety, got %v", err)
		}
	})

	t.Run("non_template_identity_file", func(t *testing.T) {
		dir := writeValidAWSDir(t)
		if err := os.WriteFile(filepath.Join(dir, "identity-stack.yaml"), []byte("not a cfn template\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := ValidateAWSDir(dir); !errors.Is(err, ErrSafety) {
			t.Fatalf("expected ErrSafety, got %v", err)
		}
	})

	t.Run("symlink_identity_template", func(t *testing.T) {
		dir := writeValidAWSDir(t)
		tpl := filepath.Join(dir, "identity-stack.yaml")
		outside := filepath.Join(t.TempDir(), "outside.yaml")
		if err := os.WriteFile(outside, []byte("AWSTemplateFormatVersion: \"2010-09-09\"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(tpl); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, tpl); err != nil {
			t.Fatal(err)
		}
		if err := ValidateAWSDir(dir); !errors.Is(err, ErrSafety) {
			t.Fatalf("expected ErrSafety for symlink template, got %v", err)
		}
	})

	for _, missing := range []string{"go.mod", "main.go", "policy_avp.go", "policy_always_allow.go"} {
		t.Run("missing_authorizer_"+missing, func(t *testing.T) {
			dir := writeValidAWSDir(t)
			if err := os.Remove(filepath.Join(dir, "authorizer", missing)); err != nil {
				t.Fatal(err)
			}
			if err := ValidateAWSDir(dir); !errors.Is(err, ErrSafety) {
				t.Fatalf("expected ErrSafety when authorizer/%s missing, got %v", missing, err)
			}
		})
	}

	t.Run("missing_authorizer_dir", func(t *testing.T) {
		dir := writeValidAWSDir(t)
		if err := os.RemoveAll(filepath.Join(dir, "authorizer")); err != nil {
			t.Fatal(err)
		}
		if err := ValidateAWSDir(dir); !errors.Is(err, ErrSafety) {
			t.Fatalf("expected ErrSafety when authorizer dir missing, got %v", err)
		}
	})
}

func TestOperatorRejectsInvalidAWSDirBeforeAnyCloudCallOrJournal(t *testing.T) {
	badTemplateDir := writeValidAWSDir(t)
	if err := os.Remove(filepath.Join(badTemplateDir, "identity-stack.yaml")); err != nil {
		t.Fatal(err)
	}
	badAuthorizerDir := writeValidAWSDir(t)
	if err := os.Remove(filepath.Join(badAuthorizerDir, "authorizer", "policy_always_allow.go")); err != nil {
		t.Fatal(err)
	}

	for _, operation := range []string{"check", "run"} {
		for _, tc := range []struct {
			name   string
			awsDir string
		}{
			{name: "empty", awsDir: ""},
			{name: "relative", awsDir: ".."},
			{name: "missing_template", awsDir: badTemplateDir},
			{name: "missing_authorizer_source", awsDir: badAuthorizerDir},
		} {
			t.Run(operation+"_"+tc.name, func(t *testing.T) {
				cloudCalls := 0
				journalCalls := 0
				cfg := aws.Config{
					Region: Region,
					Credentials: aws.CredentialsProviderFunc(func(context.Context) (aws.Credentials, error) {
						t.Fatal("credentials must not be fetched when AWSDir is invalid")
						return aws.Credentials{}, nil
					}),
					HTTPClient: &http.Client{Transport: mockTransport(func(r *http.Request) (*http.Response, error) {
						cloudCalls++
						t.Fatalf("unexpected cloud call %s %s", r.Method, r.URL)
						return nil, nil
					})},
				}
				op := Operator{
					Config: cfg,
					AWSDir: tc.awsDir,
					Emit:   func(string, map[string]any) { t.Fatal("unexpected emit") },
					Record: func(Event) error {
						journalCalls++
						t.Fatal("unexpected journal record")
						return nil
					},
				}
				err := op.Execute(t.Context(), operation, Options{
					Account:   "000000000000",
					Runtime:   "direct",
					Artifacts: t.TempDir(),
				}, "")
				if !errors.Is(err, ErrSafety) {
					t.Fatalf("Execute(%s, %s) = %v, want ErrSafety", operation, tc.name, err)
				}
				if cloudCalls != 0 || journalCalls != 0 {
					t.Fatalf("unexpected side effects: cloudCalls=%d journalCalls=%d", cloudCalls, journalCalls)
				}
			})
		}
	}
}
