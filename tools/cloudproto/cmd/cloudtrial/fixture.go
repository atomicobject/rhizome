// Command cloudtrial runs the local, synthetic hosted-reader test. It does
// not accept a remote Git URL, real credentials, or production guest image.
package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func random(n int) string {
	data := make([]byte, n)
	rand.Read(data)
	return hex.EncodeToString(data)
}

type origin struct {
	dir, bare string
	ctx       context.Context
}

func (o origin) git(args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(o.ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "-c", "core.hooksPath=/dev/null"}, args...)...)
	cmd.Dir = o.dir
	cmd.Env = []string{"HOME=" + o.dir, "PATH=" + os.Getenv("PATH"), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_ALLOW_PROTOCOL=file"}
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("fixture git %s: %w", args[0], err)
	}
	return strings.TrimSpace(string(out)), nil
}

func (o origin) write(name, text string) error {
	path := filepath.Join(o.dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(text), 0600)
}

const (
	first  = "# Overview\n\norchard firstmarker\n"
	second = "# Overview\n\norchard secondmarker\n"
	draft  = "unpublished privatecanary\n"
)

func (o origin) advance(step string) (string, error) {
	switch step {
	case "initial":
		if err := os.Mkdir(o.dir, 0700); err != nil {
			return "", err
		}
		if _, err := o.git("init", "-b", "main"); err != nil {
			return "", err
		}
		if _, err := o.git("init", "--bare", "-b", "main", o.bare); err != nil {
			return "", err
		}
		for path, text := range map[string]string{"overview.md": first, "research/area.md": "100m²\n", "vendor/ignored.md": "ignoredvendorcanary\n"} {
			if err := o.write(path, text); err != nil {
				return "", err
			}
		}
	case "edited":
		if err := os.Remove(filepath.Join(o.dir, "research", "area.md")); err != nil {
			return "", err
		}
		if err := o.write("overview.md", second); err != nil {
			return "", err
		}
	case "renamed":
		if err := os.Rename(filepath.Join(o.dir, "overview.md"), filepath.Join(o.dir, "renamed.md")); err != nil {
			return "", err
		}
	case "deleted":
		if err := os.Remove(filepath.Join(o.dir, "renamed.md")); err != nil {
			return "", err
		}
	default:
		return "", errors.New("unknown fixture step")
	}
	for _, args := range [][]string{{"add", "--all"}, {"commit", "-m", step}, {"push", o.bare, "main"}} {
		if _, err := o.git(args...); err != nil {
			return "", err
		}
	}
	return o.git("rev-parse", "HEAD")
}

func deliver(ctx context.Context, baseURL string, secret []byte, event string, fields map[string]any) error {
	fields["repository"] = map[string]any{"id": 33, "owner": map[string]int{"id": 22}}
	fields["installation"] = map[string]int{"id": 11}
	body, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	mac := hmac.New(sha256.New, secret)
	mac.Write(body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/webhook", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-GitHub-Event", event)
	req.Header.Set("X-GitHub-Delivery", random(16))
	req.Header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	client := http.Client{Timeout: 8 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		return fmt.Errorf("%s delivery rejected (%d)", event, resp.StatusCode)
	}
	return nil
}

func browser(ctx context.Context, base, token, peer string) (func(string) error, func() error, error) {
	u, err := url.Parse(base)
	if err != nil {
		return nil, nil, err
	}
	payload, err := json.Marshal(map[string]string{"port": u.Port(), "token": token, "peerToken": peer})
	if err != nil {
		return nil, nil, err
	}
	cmd := exec.CommandContext(ctx, "node", "tools/cloudproto/aws/trial_browser.mjs")
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + os.Getenv("HOME"), "TMPDIR=" + os.TempDir(), "RZM_TRIAL_SCREENSHOT=" + os.Getenv("RZM_TRIAL_SCREENSHOT")}
	cmd.Stdin = bytes.NewReader(append(payload, '\n'))
	cmd.Stderr = os.Stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, nil, err
	}
	if err = cmd.Start(); err != nil {
		return nil, nil, err
	}
	lines := bufio.NewScanner(out)
	expect := func(event string) error {
		if !lines.Scan() || lines.Text() != event {
			return fmt.Errorf("browser did not confirm %s", event)
		}
		return nil
	}
	return expect, cmd.Wait, nil
}
