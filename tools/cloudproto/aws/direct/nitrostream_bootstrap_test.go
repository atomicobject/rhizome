package direct

import (
	"strings"
	"testing"
)

func TestRenderUserdataWithNitrostream(t *testing.T) {
	sha := strings.Repeat("f", 64)
	script := RenderUserdata(UserdataParams{
		Run:                  "rzm-0123456789ab",
		Bucket:               "rzm-0123456789ab-work",
		Region:               "us-east-1",
		BootstrapPrefix:      "direct/rzm-0123456789ab/bootstrap",
		MempoolSpec:          "1042M@0",
		MinMempoolMiB:        1042,
		FirecrackerVersion:   "v1.18.0",
		FirecrackerTgzSHA256: strings.Repeat("1", 64),
		RelaySHA256:          strings.Repeat("2", 64),
		HostAgentSHA256:      strings.Repeat("3", 64),
		NitrostreamSHA256:    sha,
		NitrostreamPort:      9443,
	})
	for _, want := range []string{
		`NITROSTREAM_SHA256="` + sha + `"`,
		`NITROSTREAM_PORT="9443"`,
		`rhizome-nitrostream.service`,
		`/usr/local/bin/nitrostream`,
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("rendered userdata missing %q", want)
		}
	}
	if strings.Contains(script, "__NITROSTREAM_") {
		t.Fatal("unreplaced nitrostream template placeholder")
	}
}
