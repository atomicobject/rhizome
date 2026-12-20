package main

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atomicobject/rhizome/tools/cloudproto/aws/nitropool"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/ghsource"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

func localSettings(t *testing.T) settings {
	t.Helper()
	root := t.TempDir()
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	file := func(name string, body []byte) string {
		path := filepath.Join(root, name)
		if err := os.WriteFile(path, body, 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	app, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	private := func(key any) []byte {
		raw, err := x509.MarshalPKCS8PrivateKey(key)
		if err != nil {
			t.Fatal(err)
		}
		return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: raw})
	}
	tls := httptest.NewTLSServer(nil)
	defer tls.Close()
	cert := tls.TLS.Certificates[0]
	public := file("cert", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Certificate[0]}))
	key := file("key", private(cert.PrivateKey))
	for _, cmd := range []string{"cloudseal", "projectionwatch"} {
		if err := os.Chmod(file(cmd, nil), 0700); err != nil {
			t.Fatal(err)
		}
	}
	assets := filepath.Join(root, "web")
	if err := os.Mkdir(assets, 0700); err != nil {
		t.Fatal(err)
	}
	file("web/index.html", []byte("reader"))
	seed := func(name string) string { b := make([]byte, 32); rand.Read(b); return file(name, b) }
	return settings{
		Origin: "https://127.0.0.1", Listen: "127.0.0.1:8443", Certificate: public, TLSKey: key, Root: root, Artifacts: root, Assets: assets, MasterKeyFile: seed("master"),
		GoogleClientID: "oidc", GoogleClientSecret: "google-fixture", GitHubClientID: "app", GitHubClientSecret: "github-fixture", GitHubAppKeyFile: file("app", private(app)), GitHubAppID: 31,
		WebhookSecret: strings.Repeat("w", 32),
		Nitro: nitropool.Config{Bucket: "rzm-123456abcdef-artifacts",
			Network: map[string]string{"VpcId": "vpc-123", "HostSubnet": "subnet-345", "TaskSubnet": "subnet-456", "SecurityGroup": "sg-789"},
			Run:     "rzm-123456abcdef", Account: "123456789012", StateDir: root, PCR0: strings.Repeat("1", 96), SignerFile: seed("reader"), KeyFile: key, CertFile: public, CAFile: public, Hosts: map[string]string{"i-12345678901234567": "10.0.0.1:8443"}, IssuerRoleARN: "arn:aws:iam::123456789012:role/issuer"},
		Broker: &brokerConfig{AliasARN: "arn:aws:lambda:us-east-1:123456789012:function:test:live", AuthorityTable: "authority", SignerFile: seed("model")},
		Vaults: []enrollment{{hosted.Binding{InstallationID: 1, OwnerID: 2, RepoID: 3, Branch: "private"}, "arn:aws:kms:us-east-1:123456789012:key/11223344-1122-3344-5566-aabbccddeeff"}},
	}
}

func TestPrivateSettings(t *testing.T) {
	t.Parallel()
	s := localSettings(t)
	path := filepath.Join(s.Root, "service.json")
	write := func(cfg settings) {
		data, err := json.Marshal(cfg)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(s)
	cfg, err := load(path)
	if err != nil {
		t.Fatal(err)
	}
	vault := s.Vaults[0]
	if cfg.Nitro.VaultKeys[ghsource.BindingOpaqueKey(vault.Binding)] != vault.KeyARN || len(cfg.issuer) == 0 || cfg.authKey == cfg.readerKey || cfg.catalogKey == cfg.readerKey || cfg.catalogKey == cfg.authKey {
		t.Fatal("wrong enrollment or shared keys")
	}
	if strings.Contains(fmt.Sprintf("%#v", cfg), s.GoogleClientSecret) {
		t.Fatal("secret in diagnostics")
	}
	for name, change := range map[string]func(*settings){
		"debug":              func(c *settings) { c.Nitro.PCR0 = strings.Repeat("0", 96) },
		"duplicate":          func(c *settings) { c.Vaults = append(c.Vaults, c.Vaults[0]) },
		"unbound":            func(c *settings) { c.Nitro.VaultKeys = map[string]string{"other": "key"} },
		"bad host":           func(c *settings) { c.Origin = "https://unrelated.invalid" },
		"key reuse":          func(c *settings) { c.MasterKeyFile = c.Nitro.SignerFile },
		"no signer":          func(c *settings) { c.Broker = &brokerConfig{} },
		"no prepared vault":  func(c *settings) { c.Vaults = nil },
		"untrusted artifact": func(c *settings) { c.Artifacts = "." },
	} {
		t.Run(name, func(t *testing.T) {
			candidate := s
			change(&candidate)
			write(candidate)
			if _, err := load(path); err == nil {
				t.Fatal("accepted invalid settings")
			}
		})
	}
	s.Broker = nil
	write(s)
	if c, err := load(path); err != nil || len(c.issuer) != 0 {
		t.Fatal("chat should be disabled")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, bytes.Replace(raw, []byte("{"), []byte(`{"providerToken":"forbidden",`), 1), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := load(path); err == nil {
		t.Fatal("accepted provider secret")
	}
	write(s)
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := load(path); err == nil {
		t.Fatal("public config accepted")
	}
}
