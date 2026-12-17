package vaultcatalog

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"

	_ "github.com/mattn/go-sqlite3"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/ghsource"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

const schema = `
CREATE TABLE IF NOT EXISTS catalog (
 singleton INTEGER PRIMARY KEY CHECK (singleton=1),
 verifier BLOB NOT NULL,
 epoch INTEGER NOT NULL CHECK (typeof(epoch)='integer' AND epoch>=0)
);
CREATE TABLE IF NOT EXISTS enrollment (
 repository BLOB PRIMARY KEY NOT NULL,
 installation BLOB NOT NULL
);
CREATE TABLE IF NOT EXISTS memberships (
 principal BLOB PRIMARY KEY NOT NULL,
 sealed BLOB NOT NULL
);`

type record struct {
	Name, Path string
	Binding    hosted.Binding
	Chat       bool
	Epoch      int64
}

func mac(key, data []byte) []byte {
	h := hmac.New(sha256.New, key)
	h.Write(data)
	return h.Sum(nil)
}

func (c *Catalog) initStore(dir string, key [32]byte) error {
	if !filepath.IsAbs(dir) {
		return hosted.ErrDenied
	}
	dir = filepath.Clean(dir)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return hosted.ErrStale
	}
	if info, err := os.Lstat(dir); err != nil || !info.IsDir() || !private(info) {
		return hosted.ErrDenied
	}
	path := filepath.Join(dir, "catalog.sqlite")
	for _, suffix := range []string{"", "-journal", "-wal", "-shm"} {
		info, err := os.Lstat(path + suffix)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil || !info.Mode().IsRegular() || !private(info) {
			return hosted.ErrDenied
		}
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return hosted.ErrStale
	}
	if err = f.Close(); err != nil {
		return hosted.ErrStale
	}
	block, err := aes.NewCipher(mac(key[:], []byte("vaultcatalog/encryption/v1")))
	if err != nil {
		return hosted.ErrDenied
	}
	c.aead, err = cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return hosted.ErrDenied
	}
	c.indexKey = mac(key[:], []byte("vaultcatalog/principal/v1"))
	c.pinKey = mac(key[:], []byte("vaultcatalog/enrollment/v1"))
	verifier := mac(key[:], []byte("vaultcatalog/verifier/v1"))
	u := url.URL{Scheme: "file", Path: path, RawQuery: "_synchronous=FULL&_txlock=immediate&_busy_timeout=5000"}
	db, err := sql.Open("sqlite3", u.String())
	if err != nil {
		return hosted.ErrStale
	}
	db.SetMaxOpenConns(1)
	defer func() {
		if c.db == nil {
			_ = db.Close()
		}
	}()
	tx, err := db.Begin()
	if err != nil {
		return hosted.ErrStale
	}
	defer tx.Rollback()
	if _, err = tx.Exec(schema); err != nil {
		return hosted.ErrStale
	}
	if _, err = tx.Exec("INSERT OR IGNORE INTO catalog VALUES(1,?,0)", verifier); err != nil {
		return hosted.ErrStale
	}
	var stored []byte
	if err = tx.QueryRow("SELECT verifier FROM catalog WHERE singleton=1").Scan(&stored); err != nil || !hmac.Equal(stored, verifier) {
		return hosted.ErrDenied
	}
	if err = tx.Commit(); err != nil {
		return hosted.ErrStale
	}
	c.db = db
	return nil
}

// Token rotation preserves private membership. A different GitHub account or
// AO subject gets a different lookup key and authenticated encryption context.
func (c *Catalog) principal(subject string, link hosted.Link) []byte {
	return mac(c.indexKey, append(binary.BigEndian.AppendUint64(nil, uint64(link.UserID)), subject...))
}

type queryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// GitHub keeps repository IDs across transfers. Pin the first verified
// installation independently of the users who still have saved memberships.
func (c *Catalog) checkEnrollment(ctx context.Context, tx *sql.Tx, b hosted.Binding) error {
	repo := mac(c.pinKey, binary.BigEndian.AppendUint64(nil, uint64(b.RepoID)))
	want := mac(c.pinKey, fmt.Appendf(nil, "%d:%d:%d", b.RepoID, b.OwnerID, b.InstallationID))
	var q queryer = c.db
	if tx != nil {
		q = tx
		if _, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO enrollment VALUES(?,?)", repo, want); err != nil {
			return hosted.ErrStale
		}
	}
	var got []byte
	err := q.QueryRowContext(ctx, "SELECT installation FROM enrollment WHERE repository=?", repo).Scan(&got)
	if tx == nil && errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return hosted.ErrStale
	}
	if !hmac.Equal(got, want) {
		return hosted.ErrDenied
	}
	return nil
}

func (c *Catalog) read(ctx context.Context, q queryer, subject string, link hosted.Link) (map[string]Vault, error) {
	principal := c.principal(subject, link)
	var sealed []byte
	err := q.QueryRowContext(ctx, "SELECT sealed FROM memberships WHERE principal=?", principal).Scan(&sealed)
	if errors.Is(err, sql.ErrNoRows) {
		return make(map[string]Vault), nil
	}
	if err != nil {
		return nil, hosted.ErrStale
	}
	plain, err := c.aead.Open(nil, nil, sealed, principal)
	var rows []record
	if err != nil || json.Unmarshal(plain, &rows) != nil {
		return nil, hosted.ErrDenied
	}
	saved := make(map[string]Vault, len(rows))
	for _, r := range rows {
		id := ghsource.BindingOpaqueKey(r.Binding)
		if r.Epoch <= 0 || ghsource.ValidateBinding(r.Binding) != nil || saved[id].ID != "" {
			return nil, hosted.ErrDenied
		}
		saved[id] = Vault{ID: id, Name: r.Name, Path: r.Path, Branch: r.Binding.Branch, Chat: r.Chat, Binding: r.Binding, Epoch: r.Epoch}
	}
	return saved, nil
}

func (c *Catalog) change(ctx context.Context, subject string, link hosted.Link, id string, edit func(Vault) (Vault, error)) (Vault, error) {
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return Vault{}, hosted.ErrStale
	}
	defer tx.Rollback()
	saved, err := c.read(ctx, tx, subject, link)
	if err != nil {
		return Vault{}, err
	}
	old := saved[id]
	v, err := edit(old)
	if err != nil {
		return Vault{}, err
	}
	if v != old {
		if old.ID == "" {
			if err = c.checkEnrollment(ctx, tx, v.Binding); err != nil {
				return Vault{}, err
			}
		}
		var epoch int64
		if err = tx.QueryRowContext(ctx, "UPDATE catalog SET epoch=epoch+1 WHERE singleton=1 RETURNING epoch").Scan(&epoch); err != nil {
			return Vault{}, hosted.ErrStale
		}
		if v.ID == "" {
			delete(saved, id)
		} else {
			v.Epoch = epoch
			saved[id] = v
		}
		rows := make([]record, 0, len(saved))
		for _, entry := range saved {
			rows = append(rows, record{Name: entry.Name, Path: entry.Path, Binding: entry.Binding, Chat: entry.Chat, Epoch: entry.Epoch})
		}
		data, err := json.Marshal(rows)
		if err != nil {
			return Vault{}, hosted.ErrStale
		}
		principal := c.principal(subject, link)
		sealed := c.aead.Seal(nil, nil, data, principal)
		if _, err = tx.ExecContext(ctx, "INSERT OR REPLACE INTO memberships(principal,sealed) VALUES(?,?)", principal, sealed); err != nil {
			return Vault{}, hosted.ErrStale
		}
	}
	if !c.current(subject, link) {
		return Vault{}, hosted.ErrDenied
	}
	if err = tx.Commit(); err != nil {
		return Vault{}, hosted.ErrStale
	}
	return v, nil
}
