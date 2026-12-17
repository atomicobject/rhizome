package controller

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"

	_ "github.com/mattn/go-sqlite3"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

type version struct {
	hosted.Status
	fence, lineage int64
	lease, digest  string
}

type journal struct {
	db   *sql.DB
	root *os.Root
	wrap cipher.AEAD
}

const schema = `
CREATE TABLE IF NOT EXISTS binding(
 singleton INTEGER PRIMARY KEY CHECK(singleton=1), identity TEXT NOT NULL,
 desired TEXT DEFAULT '', revision TEXT DEFAULT '', digest TEXT DEFAULT '',
 wrapped_key BLOB, generation INTEGER DEFAULT 0, lineage INTEGER DEFAULT 0,
 lease TEXT DEFAULT '', pending TEXT DEFAULT '', fence INTEGER DEFAULT 0,
 reason TEXT DEFAULT '', dirty INTEGER DEFAULT 1);
CREATE TABLE IF NOT EXISTS recipients(
 lease TEXT PRIMARY KEY, fingerprint TEXT UNIQUE NOT NULL,
 challenge TEXT UNIQUE NOT NULL, lineage INTEGER NOT NULL, revision TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS blocked(subject TEXT PRIMARY KEY);
CREATE TABLE IF NOT EXISTS subjects(subject TEXT PRIMARY KEY, epoch INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS outbox(generation INTEGER PRIMARY KEY, revision TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS deliveries(id TEXT PRIMARY KEY, kind TEXT NOT NULL,
 user_id INTEGER NOT NULL, scope INTEGER NOT NULL);`

func openJournal(dir, identity string, external *[32]byte) (*journal, version, error) {
	var v version
	if !filepath.IsAbs(dir) || identity == "" {
		return nil, v, hosted.ErrDenied
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, v, err
	}
	if err := privateDir(dir); err != nil {
		return nil, v, err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, v, err
	}
	j := &journal{root: root}
	ok := false
	defer func() {
		if !ok {
			_ = j.close()
		}
	}()
	for _, name := range []string{"local-wrapping-key", "journal.sqlite", "journal.sqlite-journal", "journal.sqlite-wal", "journal.sqlite-shm"} {
		f, e := root.Lstat(name)
		if errors.Is(e, os.ErrNotExist) {
			continue
		}
		if e != nil || !f.Mode().IsRegular() || f.Mode().Perm()&0077 != 0 {
			return nil, v, hosted.ErrDenied
		}
	}
	const filename = "journal.sqlite"
	file, err := root.OpenFile(filename, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, v, err
	}
	if err = file.Close(); err != nil {
		return nil, v, err
	}
	u := url.URL{Scheme: "file", Path: filepath.Join(dir, filename), RawQuery: "_busy_timeout=0&_locking_mode=EXCLUSIVE&_synchronous=FULL&_txlock=immediate"}
	j.db, err = sql.Open("sqlite3", u.String())
	if err != nil {
		return nil, v, err
	}
	// The exclusive connection prevents a second controller from reviving a lease.
	j.db.SetMaxOpenConns(1)
	if _, err = j.db.Exec(schema); err != nil {
		return nil, v, err
	}
	err = j.write(func(tx *sql.Tx) error {
		if _, e := tx.Exec("INSERT OR IGNORE INTO binding(singleton,identity) VALUES(1,?)", identity); e != nil {
			return e
		}
		return change(tx, "UPDATE binding SET pending='',lease='',fence=fence+1,dirty=1 WHERE identity=?", identity)
	})
	if err != nil {
		return nil, v, err
	}
	err = j.db.QueryRow("SELECT generation,lineage,revision,digest,fence,reason FROM binding").Scan(&v.Generation, &v.lineage, &v.Revision, &v.digest, &v.fence, &v.Reason)
	if err != nil {
		return nil, v, err
	}
	v.Stale = v.Reason != ""
	const keyName = "local-wrapping-key"
	key, err := root.ReadFile(keyName)
	if external != nil {
		if !errors.Is(err, os.ErrNotExist) || *external == [32]byte{} {
			return nil, v, hosted.ErrDenied
		}
		key = append([]byte(nil), external[:]...)
		err = nil
	} else if errors.Is(err, os.ErrNotExist) && v.digest == "" {
		key = make([]byte, 32)
		rand.Read(key)
		err = j.store(keyName, key)
	}
	if err != nil || len(key) != 32 {
		return nil, v, hosted.ErrDenied
	}
	block, err := aes.NewCipher(key)
	clear(key)
	if err != nil {
		return nil, v, err
	}
	j.wrap, err = cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, v, err
	}
	// Recover interrupted staging under the journal's exclusive lock.
	if err := j.pruneSnapshots(); err != nil {
		return nil, v, err
	}
	ok = true
	return j, v, nil
}

func (j *journal) close() error {
	var err error
	if j.db != nil {
		err = j.db.Close()
	}
	return errors.Join(err, j.root.Close())
}

func (j *journal) store(name string, data []byte) error {
	f, err := j.root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		_ = j.root.Remove(name)
		return err
	}
	d, err := j.root.Open(".")
	if err != nil {
		return err
	}
	return errors.Join(d.Sync(), d.Close())
}

func (j *journal) write(fn func(*sql.Tx) error) error {
	tx, err := j.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err = fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func change(tx *sql.Tx, stmt string, args ...any) error {
	result, err := tx.Exec(stmt, args...)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return hosted.ErrStale
	}
	return nil
}

type artifact struct {
	revision, digest string
	wrapped          []byte
}

const maxObject = 128 << 20
const pendingSnapshot = ".pending-snapshot"

// The build lock admits one writer. Never expose a partial ciphertext under
// a content address. A crash can only strand the reserved staging name.
func (j *journal) storeSnapshot(digest string, data []byte) error {
	if err := j.store(pendingSnapshot, data); err != nil {
		return err
	}
	linkErr := j.root.Link(pendingSnapshot, digest)
	if err := j.root.Remove(pendingSnapshot); err != nil {
		return err
	}
	if linkErr != nil {
		return linkErr
	}
	dir, err := j.root.Open(".")
	if err != nil {
		return err
	}
	return errors.Join(dir.Sync(), dir.Close())
}

var digestPattern = regexp.MustCompile("^[a-f0-9]{64}$")

func (j *journal) stage(s hosted.Snapshot) (artifact, error) {
	if len(s.Ciphertext) == 0 || len(s.Ciphertext) > maxObject {
		return artifact{}, errors.New("invalid sealed object size")
	}
	digest := fmt.Sprintf("%x", sha256.Sum256(s.Ciphertext))
	if err := j.storeSnapshot(digest, s.Ciphertext); err != nil {
		if !errors.Is(err, os.ErrExist) {
			return artifact{}, err
		}
		if _, err = j.readObject(digest); err != nil {
			return artifact{}, err
		}
	}
	manifest, err := json.Marshal(s.Manifest)
	if err != nil {
		return artifact{}, err
	}
	plain := append(s.Key[:], manifest...)
	defer clear(plain)
	return artifact{s.Revision, digest, j.wrap.Seal(nil, nil, plain, []byte(s.Revision+digest))}, nil
}

func (j *journal) readObject(digest string) ([]byte, error) {
	if !digestPattern.MatchString(digest) {
		return nil, hosted.ErrDenied
	}
	f, err := j.root.Open(digest)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxObject+1))
	hash := sha256.Sum256(data)
	if err != nil || len(data) > maxObject || hex.EncodeToString(hash[:]) != digest {
		return nil, hosted.ErrDenied
	}
	return data, nil
}

func (j *journal) load(base version, withObject bool) (hosted.Snapshot, artifact, error) {
	var s hosted.Snapshot
	a := artifact{revision: base.Revision, digest: base.digest}
	if base.digest == "" {
		return s, a, nil
	}
	err := j.db.QueryRow("SELECT wrapped_key FROM binding WHERE generation=? AND digest=?", base.Generation, base.digest).Scan(&a.wrapped)
	if err != nil {
		return s, a, err
	}
	plain, err := j.wrap.Open(nil, nil, a.wrapped, []byte(a.revision+a.digest))
	if err != nil || len(plain) < 32 {
		return s, a, hosted.ErrDenied
	}
	defer clear(plain)
	if err = json.Unmarshal(plain[32:], &s.Manifest); err != nil {
		return s, a, err
	}
	if withObject {
		copy(s.Key[:], plain[:32])
		s.Revision = a.revision
		s.Ciphertext, err = j.readObject(a.digest)
	}
	return s, a, err
}

func (j *journal) register(ctx context.Context, v version, lease, fingerprint, challenge, revision string) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if !digestPattern.MatchString(fingerprint) || !digestPattern.MatchString(challenge) || lease == "" {
		return hosted.ErrDenied
	}
	return j.write(func(tx *sql.Tx) error {
		if err := change(tx, "UPDATE binding SET pending=? WHERE pending='' AND generation=? AND lineage=? AND fence=?", lease, v.Generation, v.lineage, v.fence); err != nil {
			return err
		}
		return change(tx, "INSERT INTO recipients VALUES(?,?,?,?,?)", lease, fingerprint, challenge, v.lineage, revision)
	})
}

func (j *journal) commit(base version, a artifact, lease string, ticket int64) (version, error) {
	next := version{Status: hosted.Status{Generation: base.Generation + 1, Revision: a.revision}, lineage: base.lineage, fence: base.fence, digest: a.digest, lease: lease}
	err := j.write(func(tx *sql.Tx) error {
		if err := change(tx, `UPDATE binding SET revision=?,digest=?,wrapped_key=?,generation=?,lease=?,pending='',reason='',dirty=dirty-?
    WHERE generation=? AND lineage=? AND fence=? AND pending=? AND dirty>=?
    AND (?='' OR EXISTS(SELECT 1 FROM recipients WHERE lease=? AND revision=? AND lineage=?))`,
			a.revision, a.digest, a.wrapped, next.Generation, lease, ticket, base.Generation, base.lineage, base.fence, lease, ticket, lease, lease, a.revision, base.lineage); err != nil {
			return err
		}
		if err := change(tx, "INSERT INTO outbox VALUES(?,?)", next.Generation, next.Revision); err != nil {
			return err
		}
		_, err := tx.Exec("DELETE FROM outbox WHERE generation<=?", next.Generation-64)
		return err
	})
	return next, err
}

// pruneSnapshots runs only with exclusive publication ownership. Ignore
// unrelated files and links even if their names resemble a snapshot.
func (j *journal) pruneSnapshots() error {
	if err := j.root.Remove(pendingSnapshot); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	var keep string
	if err := j.db.QueryRow("SELECT digest FROM binding WHERE singleton=1").Scan(&keep); err != nil {
		return err
	}
	if keep != "" && !digestPattern.MatchString(keep) {
		return hosted.ErrDenied
	}
	entries, err := fs.ReadDir(j.root.FS(), ".")
	if err != nil {
		return err
	}
	for _, e := range entries {
		name := e.Name()
		if name == keep || !digestPattern.MatchString(name) || !e.Type().IsRegular() {
			continue
		}
		info, err := e.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Size() <= 0 || info.Size() > maxObject {
			continue
		}
		// Verify the content address without loading another full snapshot.
		f, err := j.root.Open(name)
		if err != nil {
			return err
		}
		h := sha256.New()
		n, err := io.Copy(h, io.LimitReader(f, maxObject+1))
		if err = errors.Join(err, f.Close()); err != nil {
			return err
		}
		if n != info.Size() || hex.EncodeToString(h.Sum(nil)) != name {
			continue
		}
		if err := j.root.Remove(name); err != nil {
			return err
		}
	}
	return nil
}
