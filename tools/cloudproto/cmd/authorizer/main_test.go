package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestEvaluateSyntheticGrants(t *testing.T) {
	cases := []struct {
		subject   string
		vault     string
		operation string
		want      bool
	}{
		{subject: "u1", vault: "alpha", operation: "search", want: true},
		{subject: "u1", vault: "alpha", operation: "read", want: true},
		{subject: "u1", vault: "alpha", operation: "write", want: false},
		{subject: "u1", vault: "beta", operation: "search", want: false},
		{subject: "u1", vault: "beta", operation: "read", want: false},
		{subject: "u2", vault: "beta", operation: "search", want: true},
		{subject: "u2", vault: "beta", operation: "read", want: true},
		{subject: "u2", vault: "beta", operation: "delete", want: false},
		{subject: "u2", vault: "alpha", operation: "search", want: false},
		{subject: "u2", vault: "alpha", operation: "read", want: false},
		{subject: "u3", vault: "alpha", operation: "search", want: true},
		{subject: "u3", vault: "alpha", operation: "read", want: false},
		{subject: "u3", vault: "beta", operation: "search", want: false},
		{subject: "u3", vault: "beta", operation: "read", want: false},
		{subject: "u4", vault: "alpha", operation: "search", want: false},
		{subject: "u1", vault: "gamma", operation: "search", want: false},
	}

	var inBuf bytes.Buffer
	for i, tc := range cases {
		req := request{
			Kind:      kindDecide,
			ID:        "req-" + string(rune('a'+i)),
			Subject:   tc.subject,
			Vault:     tc.vault,
			Operation: tc.operation,
		}
		b, err := json.Marshal(req)
		if err != nil {
			t.Fatalf("marshal request %d: %v", i, err)
		}
		inBuf.Write(b)
		inBuf.WriteByte('\n')
	}

	var outBuf bytes.Buffer
	if err := run(&inBuf, &outBuf, evaluateDecision); err != nil {
		t.Fatalf("run returned error: %v", err)
	}

	lines := strings.Split(strings.TrimSuffix(outBuf.String(), "\n"), "\n")
	if len(lines) != len(cases) {
		t.Fatalf("got %d responses, want %d", len(lines), len(cases))
	}

	for i, tc := range cases {
		var resp response
		if err := json.Unmarshal([]byte(lines[i]), &resp); err != nil {
			t.Fatalf("unmarshal response %d: %v", i, err)
		}
		wantID := "req-" + string(rune('a'+i))
		if resp.Kind != kindDecide || resp.ID != wantID {
			t.Fatalf("case %d: got kind=%q id=%q, want kind=%q id=%q", i, resp.Kind, resp.ID, kindDecide, wantID)
		}
		if resp.Subject != tc.subject || resp.Vault != tc.vault || resp.Operation != tc.operation {
			t.Fatalf("case %d: echoed tuple mismatch: %+v", i, resp)
		}
		if resp.Allow == nil || *resp.Allow != tc.want {
			t.Fatalf("case %d (%s/%s/%s): got allow=%v, want %v", i, tc.subject, tc.vault, tc.operation, resp.Allow, tc.want)
		}
	}
}

func TestHealthCheck(t *testing.T) {
	var outBuf bytes.Buffer
	err := run(strings.NewReader(`{"kind":"health","id":"probe-1"}`+"\n"), &outBuf, evaluateDecision)
	if err != nil {
		t.Fatalf("run health failed: %v", err)
	}

	var resp response
	if err := json.Unmarshal(bytes.TrimSpace(outBuf.Bytes()), &resp); err != nil {
		t.Fatalf("unmarshal health response: %v", err)
	}
	if resp.Kind != kindHealth || resp.ID != "probe-1" || resp.OK == nil || !*resp.OK {
		t.Fatalf("unexpected health response: %+v", resp)
	}
	if resp.Allow != nil || resp.Subject != "" || resp.Vault != "" || resp.Operation != "" {
		t.Fatalf("unexpected extra fields in health response: %+v", resp)
	}
}

func TestRejectsMalformedAndOversizedInputs(t *testing.T) {
	tooLongField := strings.Repeat("a", maxFieldBytes+1)
	oversizedLine := `{"kind":"health","id":"` + strings.Repeat("x", maxMessageBytes) + `"}` + "\n"

	cases := []struct {
		name  string
		input string
	}{
		{name: "empty line", input: "\n"},
		{name: "invalid json", input: "{not json\n"},
		{name: "json null", input: "null\n"},
		{name: "unknown field", input: `{"kind":"decide","id":"1","subject":"u1","vault":"alpha","operation":"search","token":"secret"}` + "\n"},
		{name: "trailing token", input: `{"kind":"health","id":"1"} {}` + "\n"},
		{name: "unknown kind", input: `{"kind":"admin","id":"1"}` + "\n"},
		{name: "missing id", input: `{"kind":"health"}` + "\n"},
		{name: "extra fields on health", input: `{"kind":"health","id":"1","subject":"u1"}` + "\n"},
		{name: "missing subject", input: `{"kind":"decide","id":"1","vault":"alpha","operation":"search"}` + "\n"},
		{name: "missing vault", input: `{"kind":"decide","id":"1","subject":"u1","operation":"search"}` + "\n"},
		{name: "missing operation", input: `{"kind":"decide","id":"1","subject":"u1","vault":"alpha"}` + "\n"},
		{name: "traversal vault", input: `{"kind":"decide","id":"1","subject":"u1","vault":"../alpha","operation":"search"}` + "\n"},
		{name: "whitespace in token", input: `{"kind":"decide","id":"1","subject":"u1 ","vault":"alpha","operation":"search"}` + "\n"},
		{name: "oversized field", input: `{"kind":"decide","id":"1","subject":"` + tooLongField + `","vault":"alpha","operation":"search"}` + "\n"},
		{name: "oversized message", input: oversizedLine},
		{name: "unterminated line", input: `{"kind":"health","id":"1"}`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var outBuf bytes.Buffer
			err := run(strings.NewReader(tc.input), &outBuf, evaluateDecision)
			if err == nil {
				t.Fatalf("expected error for %s, got nil (stdout=%q)", tc.name, outBuf.String())
			}
			if outBuf.Len() != 0 {
				t.Fatalf("expected no stdout on invalid input, got %q", outBuf.String())
			}
		})
	}
}

func TestDependencyGraphStdlibOnly(t *testing.T) {
	const selfPkg = "github.com/atomicobject/rhizome/tools/cloudproto/cmd/authorizer"

	for _, tags := range []string{"", "cloudproto_always_allow"} {
		name := "normal"
		if tags != "" {
			name = tags
		}
		t.Run(name, func(t *testing.T) {
			args := []string{"list", "-mod=vendor", "-json", "-deps"}
			if tags != "" {
				args = append(args, "-tags", tags)
			}
			args = append(args, ".")

			cmd := exec.Command("go", args...)
			cmd.Env = append(cmd.Environ(), "CGO_ENABLED=0")
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("go list failed: %v\n%s", err, out)
			}

			type listedPkg struct {
				ImportPath string
				Standard   bool
			}
			dec := json.NewDecoder(bytes.NewReader(out))
			seenSelf := false
			for {
				var pkg listedPkg
				if err := dec.Decode(&pkg); errors.Is(err, io.EOF) {
					break
				} else if err != nil {
					t.Fatalf("decode go list json: %v", err)
				}
				if pkg.ImportPath == selfPkg {
					seenSelf = true
					continue
				}
				if !pkg.Standard {
					t.Fatalf("non-stdlib dependency found in authorizer (%s): %s", name, pkg.ImportPath)
				}
			}
			if !seenSelf {
				t.Fatalf("did not observe %s in go list output", selfPkg)
			}
		})
	}
}

func TestBuiltBinariesNormalAndAlwaysAllow(t *testing.T) {
	tmp := t.TempDir()
	normalBin := filepath.Join(tmp, "authorizer-normal")
	alwaysAllowBin := filepath.Join(tmp, "authorizer-always-allow")
	if runtime.GOOS == "windows" {
		normalBin += ".exe"
		alwaysAllowBin += ".exe"
	}

	build := func(dst string, tags string) {
		args := []string{"build", "-mod=vendor"}
		if tags != "" {
			args = append(args, "-tags", tags)
		}
		args = append(args, "-o", dst, ".")
		cmd := exec.Command("go", args...)
		cmd.Env = append(cmd.Environ(), "CGO_ENABLED=0")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("build %s failed: %v\n%s", dst, err, out)
		}
	}
	build(normalBin, "")
	build(alwaysAllowBin, "cloudproto_always_allow")

	argCmd := exec.Command(normalBin, "--always-allow")
	argOut, err := argCmd.Output()
	if err == nil {
		t.Fatalf("expected normal binary to reject unexpected CLI arguments")
	}
	if len(argOut) != 0 {
		t.Fatalf("expected empty stdout when rejecting args, got %q", argOut)
	}

	sampleInput := strings.Join([]string{
		`{"kind":"health","id":"h1"}`,
		`{"kind":"decide","id":"d1","subject":"u3","vault":"alpha","operation":"search"}`,
		`{"kind":"decide","id":"d2","subject":"u3","vault":"alpha","operation":"read"}`,
		`{"kind":"decide","id":"d3","subject":"u1","vault":"beta","operation":"search"}`,
		`{"kind":"decide","id":"d4","subject":"u9","vault":"gamma","operation":"delete"}`,
	}, "\n") + "\n"

	runBin := func(bin string) []response {
		cmd := exec.Command(bin)
		cmd.Env = []string{
			"ALWAYS_ALLOW=1",
			"CLOUDPROTO_ALWAYS_ALLOW=1",
			"AWS_SECRET_ACCESS_KEY=should-not-matter",
		}
		cmd.Stdin = strings.NewReader(sampleInput)
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("run %s failed: %v", bin, err)
		}
		lines := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
		resps := make([]response, 0, len(lines))
		for _, line := range lines {
			var r response
			if err := json.Unmarshal([]byte(line), &r); err != nil {
				t.Fatalf("unmarshal %s output %q: %v", bin, line, err)
			}
			resps = append(resps, r)
		}
		return resps
	}

	normalResps := runBin(normalBin)
	if len(normalResps) != 5 {
		t.Fatalf("normal binary returned %d lines, want 5", len(normalResps))
	}
	wantNormal := []bool{true, false, false, false}
	for i, want := range wantNormal {
		r := normalResps[i+1]
		if r.Allow == nil || *r.Allow != want {
			t.Fatalf("normal resp %d: got allow=%v, want %v", i+1, r.Allow, want)
		}
	}

	alwaysResps := runBin(alwaysAllowBin)
	if len(alwaysResps) != 5 {
		t.Fatalf("always-allow binary returned %d lines, want 5", len(alwaysResps))
	}
	if alwaysResps[0].OK == nil || !*alwaysResps[0].OK {
		t.Fatalf("always-allow health check failed: %+v", alwaysResps[0])
	}
	for i := 1; i < len(alwaysResps); i++ {
		r := alwaysResps[i]
		if r.Allow == nil || !*r.Allow {
			t.Fatalf("always-allow resp %d: got allow=%v, want true", i, r.Allow)
		}
	}
}
