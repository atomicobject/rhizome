package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atomicobject/rhizome/tools/cloudproto/aws/experiment"
	"github.com/aws/aws-sdk-go-v2/aws"
)

func TestOfflineDefaultAndIncompleteArguments(t *testing.T) {
	t.Setenv("AWS_CONFIG_FILE", "/nonexistent/no-config")
	t.Setenv("AWS_PROFILE", "nonexistent")
	var out bytes.Buffer
	if err := execute(t.Context(), nil, &out); err != nil || !strings.Contains(out.String(), "forecast") {
		t.Fatal(err, out.String())
	}
	for _, args := range [][]string{
		{"run"},
		{"clean"},
		{"live"},
		{"run", "--allow-ecs-compute-role", "--runtime", "direct", "--account", "000000000000", "--artifacts", "."},
		{"check", "--account", "000000000000", "--runtime", "direct"},
		{"clean", "--run-id", "id"},
		{"clean", "--account", "000000000000", "--run-id", "rzm-1234567890ab", "--aws-dir", "."},
		{"run", "--run-id", "id", "--runtime", "direct"},
	} {
		if err := execute(t.Context(), args, &out); !errors.Is(err, experiment.ErrSafety) {
			t.Fatal(args, err)
		}
	}
}

func makeFakeAWSLayout(t *testing.T) (awsDir, expDir string) {
	t.Helper()
	awsDir = t.TempDir()
	if err := os.WriteFile(filepath.Join(awsDir, "identity-stack.yaml"), []byte("AWSTemplateFormatVersion: \"2010-09-09\"\nResources: {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	authDir := filepath.Join(awsDir, "authorizer")
	if err := os.Mkdir(authDir, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{
		"go.mod":                 "module example.invalid/authorizer\n\ngo 1.25\n",
		"main.go":                "package main\n\nfunc main() {}\n",
		"policy_avp.go":          "//go:build !cloudproto_always_allow\n\npackage main\n",
		"policy_always_allow.go": "//go:build cloudproto_always_allow\n\npackage main\n",
	} {
		if err := os.WriteFile(filepath.Join(authDir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	expDir = filepath.Join(awsDir, "experiment")
	if err := os.Mkdir(expDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(expDir, "go.mod"), []byte(experimentModuleLine+"\n\ngo 1.25\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return awsDir, expDir
}

func TestAWSDirResolutionAndPreCloudValidation(t *testing.T) {
	realExpDir, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	realAWSDir := filepath.Dir(realExpDir)

	t.Run("documented_module_cwd_resolves_real_aws_dir", func(t *testing.T) {
		var gotAWSDir string
		var gotOp string
		loadCalls := 0
		deps := runnerDeps{
			getwd: func() (string, error) { return realExpDir, nil },
			loadConfig: func(context.Context, string) (aws.Config, error) {
				loadCalls++
				return aws.Config{Region: experiment.Region}, nil
			},
			runOp: func(_ context.Context, op experiment.Operator, operation string, _ experiment.Options, _ string) error {
				gotAWSDir = op.AWSDir
				gotOp = operation
				return nil
			},
		}
		var out bytes.Buffer
		args := []string{"check", "--account", "000000000000", "--runtime", "direct", "--artifacts", t.TempDir()}
		if err := executeWithDeps(t.Context(), args, &out, deps); err != nil {
			t.Fatalf("executeWithDeps failed: %v", err)
		}
		if loadCalls != 1 || gotOp != "check" || gotAWSDir != realAWSDir {
			t.Fatalf("loadCalls=%d op=%q awsDir=%q, want 1 check %q", loadCalls, gotOp, gotAWSDir, realAWSDir)
		}
	})

	t.Run("explicit_aws_dir_works_from_unrelated_cwd", func(t *testing.T) {
		awsDir, _ := makeFakeAWSLayout(t)
		unrelatedCWD := t.TempDir()
		var gotAWSDir string
		loadCalls := 0
		deps := runnerDeps{
			getwd: func() (string, error) { return unrelatedCWD, nil },
			loadConfig: func(context.Context, string) (aws.Config, error) {
				loadCalls++
				return aws.Config{Region: experiment.Region}, nil
			},
			runOp: func(_ context.Context, op experiment.Operator, _ string, _ experiment.Options, _ string) error {
				gotAWSDir = op.AWSDir
				return nil
			},
		}
		var out bytes.Buffer
		args := []string{"run", "--account", "000000000000", "--runtime", "direct", "--artifacts", t.TempDir(), "--aws-dir", awsDir}
		if err := executeWithDeps(t.Context(), args, &out, deps); err != nil {
			t.Fatalf("executeWithDeps with explicit --aws-dir failed: %v", err)
		}
		if loadCalls != 1 || gotAWSDir != awsDir {
			t.Fatalf("loadCalls=%d awsDir=%q, want 1 %q", loadCalls, gotAWSDir, awsDir)
		}
	})

	t.Run("unrelated_cwd_without_explicit_aws_dir_fails_before_aws_config", func(t *testing.T) {
		unrelatedCWD := t.TempDir()
		deps := runnerDeps{
			getwd: func() (string, error) { return unrelatedCWD, nil },
			loadConfig: func(context.Context, string) (aws.Config, error) {
				t.Fatal("AWS config must not be loaded when AWSDir cannot be resolved")
				return aws.Config{}, nil
			},
			runOp: func(context.Context, experiment.Operator, string, experiment.Options, string) error {
				t.Fatal("Operator.Execute must not run when AWSDir cannot be resolved")
				return nil
			},
		}
		var out bytes.Buffer
		for _, op := range []string{"check", "run"} {
			args := []string{op, "--account", "000000000000", "--runtime", "direct", "--artifacts", t.TempDir()}
			if err := executeWithDeps(t.Context(), args, &out, deps); !errors.Is(err, experiment.ErrSafety) {
				t.Fatalf("%s from unrelated cwd = %v, want ErrSafety", op, err)
			}
		}
	})

	t.Run("invalid_explicit_aws_dir_fails_before_aws_config", func(t *testing.T) {
		missingTemplate, _ := makeFakeAWSLayout(t)
		if err := os.Remove(filepath.Join(missingTemplate, "identity-stack.yaml")); err != nil {
			t.Fatal(err)
		}
		missingAuthorizer, _ := makeFakeAWSLayout(t)
		if err := os.Remove(filepath.Join(missingAuthorizer, "authorizer", "main.go")); err != nil {
			t.Fatal(err)
		}
		deps := runnerDeps{
			getwd: func() (string, error) { return t.TempDir(), nil },
			loadConfig: func(context.Context, string) (aws.Config, error) {
				t.Fatal("AWS config must not be loaded when AWSDir validation fails")
				return aws.Config{}, nil
			},
			runOp: func(context.Context, experiment.Operator, string, experiment.Options, string) error {
				t.Fatal("Operator.Execute must not run when AWSDir validation fails")
				return nil
			},
		}
		var out bytes.Buffer
		for _, badDir := range []string{missingTemplate, missingAuthorizer, filepath.Join(t.TempDir(), "absent")} {
			for _, op := range []string{"check", "run"} {
				args := []string{op, "--account", "000000000000", "--runtime", "direct", "--artifacts", t.TempDir(), "--aws-dir", badDir}
				if err := executeWithDeps(t.Context(), args, &out, deps); !errors.Is(err, experiment.ErrSafety) {
					t.Fatalf("%s with bad --aws-dir %q = %v, want ErrSafety", op, badDir, err)
				}
			}
		}
	})

	t.Run("clean_succeeds_from_unrelated_cwd_without_aws_dir", func(t *testing.T) {
		var gotAWSDir string
		deps := runnerDeps{
			getwd: func() (string, error) { return t.TempDir(), nil },
			loadConfig: func(context.Context, string) (aws.Config, error) {
				return aws.Config{Region: experiment.Region}, nil
			},
			runOp: func(_ context.Context, op experiment.Operator, operation string, _ experiment.Options, existing string) error {
				if operation != "clean" || existing != "rzm-1234567890ab" {
					t.Fatalf("unexpected op=%q run=%q", operation, existing)
				}
				gotAWSDir = op.AWSDir
				return nil
			},
		}
		var out bytes.Buffer
		args := []string{"clean", "--account", "000000000000", "--run-id", "rzm-1234567890ab"}
		if err := executeWithDeps(t.Context(), args, &out, deps); err != nil {
			t.Fatalf("clean failed: %v", err)
		}
		if gotAWSDir != "" {
			t.Fatalf("clean should not set AWSDir, got %q", gotAWSDir)
		}
	})
}
