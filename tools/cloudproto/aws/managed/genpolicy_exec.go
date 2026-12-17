package managed

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func (m *Managed) resolveVerifiedGenpolicy() (string, string, error) {
	m.mu.Lock()
	cachedPath, cachedSHA := m.verifiedGenpolicyPath, m.verifiedGenpolicySHA
	m.mu.Unlock()
	if cachedPath != "" && cachedSHA != "" {
		if actual, err := sha256File(cachedPath); err == nil && actual == cachedSHA {
			return cachedPath, cachedSHA, nil
		}
	}

	bundleDir := m.genpolicyBundleDir
	if bundleDir == "" {
		bundleDir = os.Getenv("RZM_GENPOLICY_DIR")
	}
	if strings.TrimSpace(bundleDir) == "" {
		return "", "", errf(
			ErrGenpolicy,
			"genpolicy_bundle_dir or RZM_GENPOLICY_DIR must point to a downloaded AWS "+
				"nitro-sandboxes-runtime bundle (nitro-sandboxes-runtime.tar.gz, SHA256SUM, SHA256SUM.sig)",
		)
	}
	binPath, binSHA, err := VerifyGenpolicyBundle(bundleDir, m.genpolicyPubKey)
	if err != nil {
		return "", "", err
	}
	m.mu.Lock()
	m.verifiedGenpolicyPath = binPath
	m.verifiedGenpolicySHA = binSHA
	m.mu.Unlock()
	return binPath, binSHA, nil
}

func (m *Managed) ensureGenpolicyDockerImage(ctx context.Context, binPath, binSHA string, eMachine uint16) (string, error) {
	dockerPlatform := "linux/amd64"
	archLabel := "amd64"
	if eMachine == EMAArch64 {
		dockerPlatform = "linux/arm64"
		archLabel = "arm64"
	}
	tag := fmt.Sprintf("rzm-genpolicy:%s-%s", binSHA[:12], archLabel)

	m.mu.Lock()
	if m.genpolicyDockerImage == tag {
		m.mu.Unlock()
		return tag, nil
	}
	m.mu.Unlock()

	tmpDir, err := os.MkdirTemp("", m.run+"-genpolicy-img-")
	if err != nil {
		return "", wrapf(ErrGenpolicy, err, "create genpolicy image build dir")
	}
	defer os.RemoveAll(tmpDir)

	binBytes, err := os.ReadFile(binPath)
	if err != nil {
		return "", wrapf(ErrGenpolicy, err, "read verified genpolicy binary")
	}
	dstBin := filepath.Join(tmpDir, "ecs-nitro-sandbox-genpolicy")
	if err := os.WriteFile(dstBin, binBytes, 0o555); err != nil {
		return "", wrapf(ErrGenpolicy, err, "stage genpolicy binary")
	}
	if err := os.Chmod(dstBin, 0o555); err != nil {
		return "", wrapf(ErrGenpolicy, err, "chmod staged genpolicy binary")
	}
	if err := os.WriteFile(filepath.Join(tmpDir, "Dockerfile"), GenpolicyDockerfile(), 0o444); err != nil {
		return "", wrapf(ErrGenpolicy, err, "write genpolicy Dockerfile")
	}

	res, err := m.runner.Run(ctx, CommandSpec{
		Argv: []string{"docker", "build", "--platform", dockerPlatform, "-t", tag, tmpDir},
	})
	if err != nil {
		return "", wrapf(ErrGenpolicy, err, "build genpolicy runner image")
	}
	if res.ExitCode != 0 {
		return "", errf(ErrGenpolicy, "failed to build genpolicy runner image: %s", strings.TrimSpace(res.Stderr))
	}

	m.mu.Lock()
	m.genpolicyDockerImage = tag
	m.mu.Unlock()
	return tag, nil
}

func (m *Managed) generateAttestation(ctx context.Context, unsignedTDJSON []byte) (string, string, error) {
	binPath, binSHA, err := m.resolveVerifiedGenpolicy()
	if err != nil {
		return "", "", err
	}
	eMachine, _, err := InspectELFHeader(binPath)
	if err != nil {
		return "", "", wrapf(ErrGenpolicy, err, "inspect genpolicy binary")
	}
	imageTag, err := m.ensureGenpolicyDockerImage(ctx, binPath, binSHA, eMachine)
	if err != nil {
		return "", "", err
	}
	outputs, err := m.ensureStackOutputs(ctx)
	if err != nil {
		return "", "", err
	}
	registry, _, _ := strings.Cut(outputs["RepositoryUri"], "/")
	accountID, err := m.getAccountID(ctx)
	if err != nil {
		return "", "", err
	}
	if registry != fmt.Sprintf("%s.dkr.ecr.%s.amazonaws.com", accountID, m.region) {
		return "", "", errf(ErrGenpolicy, "unexpected ECR registry")
	}

	authToken, err := m.ecrAuth(ctx, accountID)
	if err != nil {
		return "", "", err
	}

	tmpDir, err := os.MkdirTemp("", m.run+"-genpolicy-")
	if err != nil {
		return "", "", wrapf(ErrGenpolicy, err, "create genpolicy work dir")
	}
	defer os.RemoveAll(tmpDir)

	tdPath := filepath.Join(tmpDir, "task-def.json")
	if err := os.WriteFile(tdPath, unsignedTDJSON, 0o600); err != nil {
		return "", "", wrapf(ErrGenpolicy, err, "write genpolicy task-def.json")
	}
	authPath := filepath.Join(tmpDir, "config.json")
	authPayload, err := json.Marshal(map[string]any{
		"auths": map[string]any{
			registry: map[string]string{"auth": authToken},
		},
	})
	if err != nil {
		return "", "", wrapf(ErrGenpolicy, err, "marshal docker auth config")
	}
	authFile, err := os.OpenFile(authPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return "", "", wrapf(ErrGenpolicy, err, "create docker auth config")
	}
	_, writeErr := authFile.Write(authPayload)
	closeErr := authFile.Close()
	if writeErr != nil {
		return "", "", wrapf(ErrGenpolicy, writeErr, "write docker auth config")
	}
	if closeErr != nil {
		return "", "", wrapf(ErrGenpolicy, closeErr, "close docker auth config")
	}
	if err := os.Chmod(authPath, 0o600); err != nil {
		return "", "", wrapf(ErrGenpolicy, err, "chmod docker auth config")
	}

	dockerPlatform := "linux/amd64"
	if eMachine == EMAArch64 {
		dockerPlatform = "linux/arm64"
	}
	baseCmd := []string{
		"docker", "run", "--rm", "--pull=never",
		"--platform", dockerPlatform,
		"--read-only", "--cap-drop", "ALL", "--security-opt", "no-new-privileges",
		"--tmpfs", "/tmp:rw,noexec,nosuid,nodev,size=64m",
		"--user", fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid()),
		"--env", "HOME=/work",
		"-v", authPath + ":/work/.docker/config.json:ro",
		"-v", tdPath + ":/work/task-def.json:ro",
		imageTag, "--task-definition", "/work/task-def.json",
	}
	envRes, err := m.runner.Run(ctx, CommandSpec{Argv: baseCmd})
	if err != nil {
		return "", "", wrapf(ErrGenpolicy, err, "run ecs-nitro-sandbox-genpolicy")
	}
	if envRes.ExitCode != 0 {
		return "", "", errf(ErrGenpolicy, "ecs-nitro-sandbox-genpolicy failed: %s", strings.TrimSpace(envRes.Stderr))
	}

	pcrCmd := append(append([]string(nil), baseCmd...), "--output", "pcrs")
	pcrRes, err := m.runner.Run(ctx, CommandSpec{Argv: pcrCmd})
	if err != nil {
		return "", "", wrapf(ErrGenpolicy, err, "run ecs-nitro-sandbox-genpolicy --output pcrs")
	}
	if pcrRes.ExitCode != 0 {
		return "", "", errf(ErrGenpolicy, "ecs-nitro-sandbox-genpolicy --output pcrs failed: %s", strings.TrimSpace(pcrRes.Stderr))
	}

	attestationB64, err := ParseGenpolicyEnvelope(envRes.Stdout)
	if err != nil {
		return "", "", err
	}
	pcr17, err := ParseGenpolicyPCRs(pcrRes.Stdout)
	if err != nil {
		return "", "", err
	}
	return attestationB64, pcr17, nil
}
