package managed

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ecr"
	ecrtypes "github.com/aws/aws-sdk-go-v2/service/ecr/types"
)

type namedContent struct {
	name string
	data []byte
}

func hashContents(items []namedContent) string {
	sorted := append([]namedContent(nil), items...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].name < sorted[j].name })
	h := sha256.New()
	for _, item := range sorted {
		h.Write([]byte(item.name))
		h.Write([]byte{0})
		h.Write(item.data)
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))[:12]
}

func (m *Managed) ecrAuth(ctx context.Context, accountID string) (string, error) {
	resp, err := m.ecr.GetAuthorizationToken(ctx, &ecr.GetAuthorizationTokenInput{
		RegistryIds: []string{accountID},
	})
	if err != nil {
		return "", wrapf(ErrManaged, err, "ECR GetAuthorizationToken failed")
	}
	if len(resp.AuthorizationData) == 0 || aws.ToString(resp.AuthorizationData[0].AuthorizationToken) == "" {
		return "", errf(ErrManaged, "ECR GetAuthorizationToken returned no token")
	}
	return aws.ToString(resp.AuthorizationData[0].AuthorizationToken), nil
}

func (m *Managed) dockerLoginECR(ctx context.Context, accountID, repoURI string) error {
	token, err := m.ecrAuth(ctx, accountID)
	if err != nil {
		return err
	}
	decoded, err := base64.StdEncoding.DecodeString(token)
	if err != nil {
		return wrapf(ErrManaged, err, "decode ECR authorization token")
	}
	username, password, ok := strings.Cut(string(decoded), ":")
	if !ok || username == "" || password == "" {
		return errf(ErrManaged, "malformed ECR authorization token")
	}
	registry, _, _ := strings.Cut(repoURI, "/")
	res, err := m.runner.Run(ctx, CommandSpec{
		Argv:  []string{"docker", "login", "--username", username, "--password-stdin", registry},
		Stdin: password + "\n",
	})
	if err != nil {
		return wrapf(ErrManaged, err, "docker login to %s failed", registry)
	}
	if res.ExitCode != 0 {
		return errf(ErrManaged, "docker login to %s failed: %s", registry, strings.TrimSpace(res.Stderr))
	}
	return nil
}

func (m *Managed) lookupECRImageDigest(ctx context.Context, tag string) (string, error) {
	resp, err := m.ecr.DescribeImages(ctx, &ecr.DescribeImagesInput{
		RepositoryName: aws.String(m.repositoryName),
		ImageIds:       []ecrtypes.ImageIdentifier{{ImageTag: aws.String(tag)}},
	})
	if err != nil {
		code := clientErrorCode(err)
		if code == "ImageNotFoundException" || code == "RepositoryNotFoundException" {
			return "", nil
		}
		return "", wrapf(ErrManaged, err, "describe ECR image %q", tag)
	}
	if len(resp.ImageDetails) == 0 {
		return "", nil
	}
	digest := aws.ToString(resp.ImageDetails[0].ImageDigest)
	if !digestRE.MatchString(digest) {
		return "", errf(ErrManaged, "unexpected ECR imageDigest for tag %q: %q", tag, digest)
	}
	return digest, nil
}

func (m *Managed) buildAndPushReaderImage(ctx context.Context, artifactPaths map[string]string, repoURI string) (string, error) {
	items := make([]namedContent, 0, len(artifactPaths)+1)
	artifactBytes := make(map[string][]byte, len(artifactPaths))
	for _, name := range RequiredArtifacts {
		data, err := os.ReadFile(artifactPaths[name])
		if err != nil {
			return "", wrapf(ErrValidation, err, "read artifact %q", name)
		}
		artifactBytes[name] = data
		items = append(items, namedContent{name: name, data: data})
	}
	dockerfile := ReaderDockerfile()
	items = append(items, namedContent{name: "Dockerfile.reader", data: dockerfile})

	tag := "reader-" + hashContents(items)
	if existing, err := m.lookupECRImageDigest(ctx, tag); err != nil {
		return "", err
	} else if existing != "" {
		return repoURI + "@" + existing, nil
	}

	tmpDir, err := os.MkdirTemp("", m.run+"-reader-ctx-")
	if err != nil {
		return "", wrapf(ErrManaged, err, "create reader build context")
	}
	defer os.RemoveAll(tmpDir)

	elfSet := make(map[string]struct{}, len(RequiredELFBins))
	for _, name := range RequiredELFBins {
		elfSet[name] = struct{}{}
	}
	for _, name := range RequiredArtifacts {
		mode := os.FileMode(0o444)
		if _, isBin := elfSet[name]; isBin {
			mode = 0o555
		}
		dst := filepath.Join(tmpDir, name)
		if err := os.WriteFile(dst, artifactBytes[name], mode); err != nil {
			return "", wrapf(ErrManaged, err, "write reader artifact %q", name)
		}
		if err := os.Chmod(dst, mode); err != nil {
			return "", wrapf(ErrManaged, err, "chmod reader artifact %q", name)
		}
	}
	tmpMount := filepath.Join(tmpDir, "tmp")
	if err := os.Mkdir(tmpMount, 0o755); err != nil {
		return "", wrapf(ErrManaged, err, "create reader tmp mount dir")
	}
	if err := os.Chmod(tmpMount, os.ModeSticky|0o777); err != nil {
		return "", wrapf(ErrManaged, err, "chmod reader tmp mount dir")
	}
	if err := os.WriteFile(filepath.Join(tmpDir, "Dockerfile"), dockerfile, 0o444); err != nil {
		return "", wrapf(ErrManaged, err, "write reader Dockerfile")
	}

	if err := m.dockerBuildAndPush(ctx, tmpDir, repoURI+":"+tag); err != nil {
		return "", err
	}
	digest, err := m.lookupECRImageDigest(ctx, tag)
	if err != nil {
		return "", err
	}
	if digest == "" {
		return "", errf(ErrManaged, "pushed reader image %s:%s not found via ecr.DescribeImages", repoURI, tag)
	}
	return repoURI + "@" + digest, nil
}

func (m *Managed) buildAndPushPauseImage(ctx context.Context, repoURI string) (string, error) {
	pauseSrc := PauseSource()
	pauseDF := PauseDockerfile()
	tag := "pause-" + hashContents([]namedContent{
		{name: "pause.go", data: pauseSrc},
		{name: "Dockerfile.pause", data: pauseDF},
	})
	if existing, err := m.lookupECRImageDigest(ctx, tag); err != nil {
		return "", err
	} else if existing != "" {
		return repoURI + "@" + existing, nil
	}

	srcDir, err := os.MkdirTemp("", m.run+"-pause-src-")
	if err != nil {
		return "", wrapf(ErrManaged, err, "create pause source dir")
	}
	defer os.RemoveAll(srcDir)
	pauseSrcPath := filepath.Join(srcDir, "pause.go")
	if err := os.WriteFile(pauseSrcPath, pauseSrc, 0o444); err != nil {
		return "", wrapf(ErrManaged, err, "write pause.go")
	}

	ctxDir, err := os.MkdirTemp("", m.run+"-pause-ctx-")
	if err != nil {
		return "", wrapf(ErrManaged, err, "create pause build context")
	}
	defer os.RemoveAll(ctxDir)

	pauseBin := filepath.Join(ctxDir, "pause")
	goRes, err := m.runner.Run(ctx, CommandSpec{
		Argv: []string{"go", "build", "-trimpath", "-ldflags=-s -w", "-o", pauseBin, pauseSrcPath},
		Dir:  srcDir,
		Env:  map[string]string{"CGO_ENABLED": "0", "GOOS": "linux", "GOARCH": "arm64"},
	})
	if err != nil {
		return "", wrapf(ErrManaged, err, "cross-build static ARM64 pause binary")
	}
	if goRes.ExitCode != 0 {
		return "", errf(ErrManaged, "failed to cross-build static ARM64 pause binary: %s", strings.TrimSpace(goRes.Stderr))
	}
	eMachine, isStatic, err := InspectELFHeader(pauseBin)
	if err != nil {
		return "", err
	}
	if eMachine != EMAArch64 || !isStatic {
		return "", errf(ErrManaged, "pause binary must be a static Linux ARM64 ELF executable")
	}
	if err := os.Chmod(pauseBin, 0o555); err != nil {
		return "", wrapf(ErrManaged, err, "chmod pause binary")
	}
	if err := os.WriteFile(filepath.Join(ctxDir, "Dockerfile"), pauseDF, 0o444); err != nil {
		return "", wrapf(ErrManaged, err, "write pause Dockerfile")
	}

	if err := m.dockerBuildAndPush(ctx, ctxDir, repoURI+":"+tag); err != nil {
		return "", err
	}
	digest, err := m.lookupECRImageDigest(ctx, tag)
	if err != nil {
		return "", err
	}
	if digest == "" {
		return "", errf(ErrManaged, "pushed pause image %s:%s not found via ecr.DescribeImages", repoURI, tag)
	}
	return repoURI + "@" + digest, nil
}

func (m *Managed) dockerBuildAndPush(ctx context.Context, contextDir, imageTag string) error {
	res, err := m.runner.Run(ctx, CommandSpec{
		Argv: []string{
			"docker", "buildx", "build",
			"--platform", "linux/arm64",
			"--provenance=false",
			"--sbom=false",
			"--push",
			"-t", imageTag,
			contextDir,
		},
	})
	if err != nil {
		return wrapf(ErrManaged, err, "docker buildx build/push failed for %s", imageTag)
	}
	if res.ExitCode != 0 {
		return errf(ErrManaged, "docker buildx build/push failed for %s: %s", imageTag, strings.TrimSpace(res.Stderr))
	}
	return nil
}

func (m *Managed) resolveECRImage(ctx context.Context, repoURI, tagPrefix, label string) (string, error) {
	var matches []ecrtypes.ImageDetail
	var nextToken *string
	for {
		resp, err := m.ecr.DescribeImages(ctx, &ecr.DescribeImagesInput{
			RepositoryName: aws.String(m.repositoryName),
			NextToken:      nextToken,
		})
		if err != nil {
			return "", wrapf(ErrLaunch, err, "describe ECR images for %s", label)
		}
		for _, d := range resp.ImageDetails {
			for _, t := range d.ImageTags {
				if strings.HasPrefix(t, tagPrefix) {
					matches = append(matches, d)
					break
				}
			}
		}
		if aws.ToString(resp.NextToken) == "" {
			break
		}
		nextToken = resp.NextToken
	}
	if len(matches) == 0 {
		return "", errf(ErrLaunch, "%s image not found in ECR; call Create() first", label)
	}
	sort.Slice(matches, func(i, j int) bool {
		ti, tj := imagePushedTime(matches[i]), imagePushedTime(matches[j])
		if !ti.Equal(tj) {
			return ti.After(tj)
		}
		return aws.ToString(matches[i].ImageDigest) > aws.ToString(matches[j].ImageDigest)
	})
	digest := aws.ToString(matches[0].ImageDigest)
	if !digestRE.MatchString(digest) {
		return "", errf(ErrLaunch, "invalid %s image digest in ECR: %q", label, digest)
	}
	return repoURI + "@" + digest, nil
}

func imagePushedTime(d ecrtypes.ImageDetail) time.Time {
	if d.ImagePushedAt == nil {
		return time.Time{}
	}
	return *d.ImagePushedAt
}

func (m *Managed) resolveReaderImage(ctx context.Context, repoURI string) (string, error) {
	m.mu.Lock()
	ref := m.readerImageRef
	m.mu.Unlock()
	if ref != "" {
		return ref, nil
	}
	ref, err := m.resolveECRImage(ctx, repoURI, "reader-", "reader")
	if err != nil {
		return "", err
	}
	m.mu.Lock()
	m.readerImageRef = ref
	m.mu.Unlock()
	return ref, nil
}

func (m *Managed) resolvePauseImage(ctx context.Context, repoURI string) (string, error) {
	m.mu.Lock()
	ref := m.pauseImageRef
	m.mu.Unlock()
	if ref != "" {
		return ref, nil
	}
	ref, err := m.resolveECRImage(ctx, repoURI, "pause-", "pause")
	if err != nil {
		return "", err
	}
	m.mu.Lock()
	m.pauseImageRef = ref
	m.mu.Unlock()
	return ref, nil
}

func (m *Managed) emptyECRRepository(ctx context.Context) error {
	var imageIDs []ecrtypes.ImageIdentifier
	var nextToken *string
	for {
		resp, err := m.ecr.ListImages(ctx, &ecr.ListImagesInput{
			RepositoryName: aws.String(m.repositoryName),
			NextToken:      nextToken,
		})
		if err != nil {
			if clientErrorCode(err) == "RepositoryNotFoundException" {
				return nil
			}
			return wrapf(ErrCleanup, err, "list ECR images in %s", m.repositoryName)
		}
		for _, item := range resp.ImageIds {
			if aws.ToString(item.ImageDigest) != "" {
				imageIDs = append(imageIDs, ecrtypes.ImageIdentifier{ImageDigest: item.ImageDigest})
			} else if aws.ToString(item.ImageTag) != "" {
				imageIDs = append(imageIDs, ecrtypes.ImageIdentifier{ImageTag: item.ImageTag})
			}
		}
		if aws.ToString(resp.NextToken) == "" {
			break
		}
		nextToken = resp.NextToken
	}

	for start := 0; start < len(imageIDs); start += 100 {
		end := start + 100
		if end > len(imageIDs) {
			end = len(imageIDs)
		}
		resp, err := m.ecr.BatchDeleteImage(ctx, &ecr.BatchDeleteImageInput{
			RepositoryName: aws.String(m.repositoryName),
			ImageIds:       imageIDs[start:end],
		})
		if err != nil {
			return wrapf(ErrCleanup, err, "ECR BatchDeleteImage failed")
		}
		if len(resp.Failures) > 0 {
			return errf(ErrCleanup, "ECR BatchDeleteImage failures: %v", resp.Failures)
		}
	}
	return nil
}
