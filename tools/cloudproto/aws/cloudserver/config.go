package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/hkdf"
	"crypto/sha256"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/atomicobject/rhizome/tools/cloudproto/aws/attestation"
	"github.com/atomicobject/rhizome/tools/cloudproto/aws/direct"
	"github.com/atomicobject/rhizome/tools/cloudproto/aws/nitropool"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/ghsource"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

type enrollment struct {
	hosted.Binding
	KeyARN string
}

type brokerConfig struct {
	AliasARN, AuthorityTable, SignerFile string
}

// Only the broker's public invocation settings and the issuer seed path
// belong here. The provider credential lives in the Lambda's secret store.
type settings struct {
	Origin, Listen, Certificate, TLSKey                  string
	Root, Artifacts, Assets, MasterKeyFile               string
	GoogleClientID, GoogleClientSecret                   string
	GitHubClientID, GitHubClientSecret, GitHubAppKeyFile string
	GitHubAppID                                          int64
	WebhookSecret                                        string
	Nitro                                                nitropool.Config
	Vaults                                               []enrollment
	Broker                                               *brokerConfig
}

func (settings) String() string     { return "[private settings]" }
func (s settings) GoString() string { return s.String() }

var invalid = errors.New("invalid cloud service configuration")

func privateFile(path string) ([]byte, error) {
	if !filepath.IsAbs(path) {
		return nil, invalid
	}
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0077 != 0 || st.Size() > 1<<20 {
		return nil, invalid
	}
	return os.ReadFile(path)
}

type runtimeConfig struct {
	settings
	cert                           tls.Certificate
	app                            *ghsource.AppCredentials
	issuer                         ed25519.PrivateKey
	authKey, catalogKey, readerKey [32]byte
	prepared                       []hosted.Binding
}

func load(path string) (*runtimeConfig, error) {
	data, err := privateFile(path)
	if err != nil {
		return nil, invalid
	}
	defer clear(data)
	c := new(runtimeConfig)
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if dec.Decode(&c.settings) != nil || dec.Decode(new(any)) != io.EOF {
		return nil, invalid
	}
	origin, err := url.Parse(c.Origin)
	if err != nil || origin.Scheme != "https" || c.Origin != "https://"+origin.Host || origin.Hostname() == "" {
		return nil, invalid
	}
	if _, port, err := net.SplitHostPort(c.Listen); err != nil || port == "" {
		return nil, invalid
	}
	if len(c.WebhookSecret) < 32 || c.GoogleClientID == "" || c.GoogleClientSecret == "" || c.GitHubClientID == "" || c.GitHubClientSecret == "" {
		return nil, invalid
	}
	for _, dir := range []string{c.Root, c.Assets, c.Artifacts, c.Nitro.StateDir} {
		if !filepath.IsAbs(dir) {
			return nil, invalid
		}
		st, err := os.Lstat(dir)
		if err != nil || !st.IsDir() || st.Mode().Perm()&0022 != 0 {
			return nil, invalid
		}
		if (dir == c.Root || dir == c.Nitro.StateDir) && st.Mode().Perm()&0077 != 0 {
			return nil, invalid
		}
	}
	for _, cmd := range []string{"cloudseal", "projectionwatch"} {
		st, err := os.Lstat(filepath.Join(c.Artifacts, cmd))
		if err != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0111 == 0 || st.Mode().Perm()&0022 != 0 {
			return nil, invalid
		}
	}
	if st, err := os.Stat(filepath.Join(c.Assets, "index.html")); err != nil || !st.Mode().IsRegular() {
		return nil, invalid
	}
	for _, file := range []string{c.TLSKey, c.Nitro.KeyFile} {
		b, err := privateFile(file)
		if err != nil {
			return nil, invalid
		}
		clear(b)
	}
	c.cert, err = tls.LoadX509KeyPair(c.Certificate, c.TLSKey)
	if err != nil || c.cert.Leaf == nil || c.cert.Leaf.VerifyHostname(origin.Hostname()) != nil {
		return nil, invalid
	}
	key, err := privateFile(c.GitHubAppKeyFile)
	if err != nil {
		return nil, invalid
	}
	c.app, err = ghsource.NewAppCredentials(c.GitHubAppID, key, 0)
	clear(key)
	if err != nil {
		return nil, invalid
	}
	if err = c.enroll(); err != nil {
		return nil, invalid
	}
	if err = c.keys(); err != nil {
		return nil, invalid
	}
	return c, nil
}

func (c *runtimeConfig) enroll() error {
	if len(c.Vaults) < 1 || len(c.Vaults) > 128 || c.Nitro.VaultKeys != nil || attestation.ValidateRunID(c.Nitro.Run) != nil || attestation.ValidateAccountID(c.Nitro.Account) != nil || attestation.ValidatePCR0(c.Nitro.PCR0) != nil {
		return invalid
	}
	role, err := attestation.ValidateRoleARN(c.Nitro.IssuerRoleARN)
	if err != nil || role.AccountID != c.Nitro.Account || len(c.Nitro.Hosts) == 0 || len(c.Nitro.Hosts) > direct.MaxHosts {
		return invalid
	}
	if _, err = direct.ParseNetworkConfig(c.Nitro.Network); err != nil {
		return invalid
	}
	if _, err = direct.ValidateBucket(c.Nitro.Bucket); err != nil {
		return invalid
	}
	c.Nitro.VaultKeys = make(map[string]string)
	seen := make(map[string]bool)
	for _, v := range c.Vaults {
		b := v.Binding
		if ghsource.ValidateBinding(b) != nil {
			return invalid
		}
		id := ghsource.BindingOpaqueKey(b)
		arn, err := attestation.ValidateKeyARN(v.KeyARN)
		if err != nil || arn.Partition != "aws" || arn.AccountID != c.Nitro.Account || arn.Region != "us-east-1" || seen[v.KeyARN] || c.Nitro.VaultKeys[id] != "" {
			return invalid
		}
		seen[v.KeyARN] = true
		c.prepared = append(c.prepared, b)
		c.Nitro.VaultKeys[id] = v.KeyARN
	}
	return nil
}

func (c *runtimeConfig) keys() error {
	master, err := privateFile(c.MasterKeyFile)
	if err != nil || len(master) != 32 || bytes.Equal(master, make([]byte, 32)) {
		return invalid
	}
	defer clear(master)
	signer, err := privateFile(c.Nitro.SignerFile)
	if err != nil || len(signer) != 32 || bytes.Equal(signer, master) || bytes.Equal(signer, make([]byte, 32)) {
		return invalid
	}
	defer clear(signer)
	for label, dest := range map[string]*[32]byte{"login": &c.authKey, "catalog": &c.catalogKey, "reader": &c.readerKey} {
		key, err := hkdf.Key(sha256.New, master, nil, "rhizome-ao-v1/"+c.Origin+"/"+label, 32)
		if err != nil {
			return err
		}
		copy(dest[:], key)
		clear(key)
	}
	if cfg := c.Broker; cfg != nil {
		if !strings.HasPrefix(cfg.AliasARN, "arn:aws:lambda:us-east-1:"+c.Nitro.Account+":function:") || !strings.HasSuffix(cfg.AliasARN, ":live") || cfg.AuthorityTable == "" {
			return invalid
		}
		seed, err := privateFile(cfg.SignerFile)
		if err != nil || len(seed) != 32 || bytes.Equal(seed, master) || bytes.Equal(seed, signer) || bytes.Equal(seed, make([]byte, 32)) {
			return invalid
		}
		c.issuer = ed25519.NewKeyFromSeed(seed)
		clear(seed)
	}
	return nil
}
