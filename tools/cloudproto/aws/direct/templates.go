package direct

import (
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/atomicobject/rhizome/tools/cloudproto/aws/direct/eif"
)

//go:embed host_userdata_go.sh
var hostUserdataGoTemplate string

//go:embed stack.json
var stackTemplateJSON []byte

type UserdataParams struct {
	Run                   string
	Bucket                string
	Region                string
	BootstrapPrefix       string
	MempoolSpec           string
	MinMempoolMiB         int
	FirecrackerVersion    string
	FirecrackerTgzSHA256  string
	RelaySHA256           string
	HostAgentSHA256       string
	NitrostreamSHA256     string
	NitrostreamPort       int
	NitrostreamCASHA256   string
	NitrostreamCertSHA256 string
	NitrostreamKeySHA256  string
	RequireOvercommit     bool
}

func RenderUserdata(p UserdataParams) string {
	overcommit := "false"
	if p.RequireOvercommit {
		overcommit = "true"
	}
	nsPort := p.NitrostreamPort
	if nsPort <= 0 {
		nsPort = 9443
	}
	replacer := strings.NewReplacer(
		"__RUN_ID__", p.Run,
		"__BUCKET__", p.Bucket,
		"__REGION__", p.Region,
		"__BOOTSTRAP_PREFIX__", p.BootstrapPrefix,
		"__MEMPOOL_SPEC__", p.MempoolSpec,
		"__MIN_MEMPOOL_MIB__", strconv.Itoa(p.MinMempoolMiB),
		"__FIRECRACKER_VERSION__", p.FirecrackerVersion,
		"__FIRECRACKER_TGZ_SHA256__", p.FirecrackerTgzSHA256,
		"__RELAY_SHA256__", p.RelaySHA256,
		"__HOST_AGENT_SHA256__", p.HostAgentSHA256,
		"__NITROSTREAM_SHA256__", p.NitrostreamSHA256,
		"__NITROSTREAM_PORT__", strconv.Itoa(nsPort),
		"__NITROSTREAM_CA_SHA256__", p.NitrostreamCASHA256,
		"__NITROSTREAM_CERT_SHA256__", p.NitrostreamCertSHA256,
		"__NITROSTREAM_KEY_SHA256__", p.NitrostreamKeySHA256,
		"__REQUIRE_OVERCOMMIT__", overcommit,
	)
	return replacer.Replace(hostUserdataGoTemplate)
}

func RenderStackTemplate(userdataScript string) (string, error) {
	var raw map[string]any
	if err := json.Unmarshal(stackTemplateJSON, &raw); err != nil {
		return "", newErr(ErrDirect, err, "parse embedded stack.json: %v", err)
	}
	b64 := base64.StdEncoding.EncodeToString([]byte(userdataScript))
	resources, ok := raw["Resources"].(map[string]any)
	if !ok {
		return "", newErr(ErrDirect, nil, "stack.json missing Resources")
	}
	lt, ok := resources["HostLaunchTemplate"].(map[string]any)
	if !ok {
		return "", newErr(ErrDirect, nil, "stack.json missing HostLaunchTemplate")
	}
	props, ok := lt["Properties"].(map[string]any)
	if !ok {
		return "", newErr(ErrDirect, nil, "stack.json missing HostLaunchTemplate Properties")
	}
	ltData, ok := props["LaunchTemplateData"].(map[string]any)
	if !ok {
		return "", newErr(ErrDirect, nil, "stack.json missing LaunchTemplateData")
	}
	ltData["UserData"] = b64
	out, err := json.Marshal(raw)
	if err != nil {
		return "", newErr(ErrDirect, err, "marshal stack template: %v", err)
	}
	return string(out), nil
}

func ValidateLocalArtifacts(dir string) (ArtifactPaths, error) {
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return ArtifactPaths{}, newErr(ErrPreflight, err, "artifacts directory does not exist: %s", dir)
	}
	relay := filepath.Join(dir, "relay")
	cloudguest := filepath.Join(dir, "cloudguest")
	recipient := filepath.Join(dir, "recipient")
	caCerts := filepath.Join(dir, "ca-certificates.crt")

	for _, item := range []struct {
		path  string
		label string
	}{
		{relay, "relay"},
		{cloudguest, "cloudguest"},
		{recipient, "recipient"},
	} {
		if err := eif.ValidateStaticARM64ELF(item.path, item.label); err != nil {
			return ArtifactPaths{}, newErr(ErrPreflight, err, "%s", err.Error())
		}
	}

	caInfo, err := os.Stat(caCerts)
	if err != nil || !caInfo.Mode().IsRegular() {
		return ArtifactPaths{}, newErr(ErrPreflight, err, "ca-certificates.crt missing at %s", caCerts)
	}
	certBytes, err := os.ReadFile(caCerts)
	if err != nil {
		return ArtifactPaths{}, newErr(ErrPreflight, err, "read ca-certificates.crt: %v", err)
	}
	if !strings.Contains(string(certBytes), "-----BEGIN CERTIFICATE-----") {
		return ArtifactPaths{}, newErr(ErrPreflight, nil, "ca-certificates.crt at %s contains no PEM certificate", caCerts)
	}

	relaySHA, err := eif.SHA256File(relay)
	if err != nil {
		return ArtifactPaths{}, newErr(ErrPreflight, err, "hash relay: %v", err)
	}
	cgSHA, err := eif.SHA256File(cloudguest)
	if err != nil {
		return ArtifactPaths{}, newErr(ErrPreflight, err, "hash cloudguest: %v", err)
	}
	recSHA, err := eif.SHA256File(recipient)
	if err != nil {
		return ArtifactPaths{}, newErr(ErrPreflight, err, "hash recipient: %v", err)
	}
	caSHA, err := eif.SHA256File(caCerts)
	if err != nil {
		return ArtifactPaths{}, newErr(ErrPreflight, err, "hash ca-certificates.crt: %v", err)
	}

	return ArtifactPaths{
		Relay:                relay,
		Cloudguest:           cloudguest,
		Recipient:            recipient,
		CACertificates:       caCerts,
		RelaySHA256:          relaySHA,
		CloudguestSHA256:     cgSHA,
		RecipientSHA256:      recSHA,
		CACertificatesSHA256: caSHA,
	}, nil
}
