package cloudauth

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"

	"github.com/atomicobject/rhizome/pkg/fileio"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/ghsource"
)

type account struct {
	ghsource.UserLink
	Login string
}

type store struct {
	dir      *os.File
	path     string
	cipher   cipher.AEAD
	binding  []byte
	accounts map[string]account
}

func openStore(cfg Config) (*store, error) {
	if err := os.MkdirAll(cfg.Dir, 0700); err != nil {
		return nil, err
	}
	info, err := os.Lstat(cfg.Dir)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0022 != 0 {
		return nil, errors.New("auth requires a directory writable only by its owner")
	}
	dir, err := os.Open(cfg.Dir)
	if err != nil {
		return nil, err
	}
	if err = lock(dir); err != nil {
		dir.Close()
		return nil, err
	}
	block, err := aes.NewCipher(cfg.Key[:])
	if err != nil {
		dir.Close()
		return nil, err
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		dir.Close()
		return nil, err
	}
	scope := []string{"cloud-auth-v1", cfg.Origin, cfg.GoogleClientID, cfg.GitHubClientID}
	if cfg.SAML != nil {
		scope = []string{"cloud-auth-saml-v1", cfg.Origin, cfg.SAML.Issuer(), cfg.GitHubClientID}
	}
	binding, _ := json.Marshal(scope)
	s := &store{dir: dir, path: filepath.Join(cfg.Dir, "links.enc"), cipher: aead, binding: binding, accounts: make(map[string]account)}
	data, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		dir.Close()
		return nil, err
	}
	plain, err := aead.Open(nil, nil, data, binding)
	if err != nil || json.Unmarshal(plain, &s.accounts) != nil || s.accounts == nil {
		dir.Close()
		return nil, errors.New("cannot open encrypted account links")
	}
	return s, nil
}

func (s *store) save(link account) error {
	for subject, old := range s.accounts {
		if subject != link.Subject && old.GitHubUserID == link.GitHubUserID {
			return errDenied
		}
	}
	next := maps.Clone(s.accounts)
	next[link.Subject] = link
	data, err := json.Marshal(next)
	if err != nil {
		return err
	}
	if err = fileio.WriteFileAtomic(s.path, s.cipher.Seal(nil, nil, data, s.binding), 0600); err != nil {
		return err
	}
	s.accounts = next
	return nil
}
