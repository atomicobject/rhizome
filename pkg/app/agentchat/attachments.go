package agentchat

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/atomicobject/rhizome/pkg/paths"
)

const (
	attachmentDir          = ".rhizome/agent/attachments"
	maxAttachmentNameBytes = 255
)

var ErrInvalidAttachmentName = errors.New("invalid attachment name")

type Attachment struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
	Path string `json:"path"`
}

func validAttachmentName(name string) bool {
	return strings.TrimSpace(name) != "" && name != "." && name != ".." && len(name) <= maxAttachmentNameBytes &&
		utf8.ValidString(name) && !strings.ContainsAny(name, "/\\\x00") && filepath.Base(name) == name
}

func openAttachments(vaultPath string, create bool) (*os.Root, error) {
	vault, err := os.OpenRoot(vaultPath)
	if err != nil {
		return nil, err
	}
	defer vault.Close()
	if create {
		info, err := vault.Stat(".")
		if err != nil {
			return nil, err
		}
		if info.Mode().Perm()&0o222 == 0 {
			return nil, os.ErrPermission
		}
		if err := vault.MkdirAll(attachmentDir, 0o700); err != nil {
			return nil, err
		}
	}
	info, err := vault.Lstat(attachmentDir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, errors.New("invalid attachment directory")
	}
	return vault.OpenRoot(attachmentDir)
}

func (s *Service) SaveAttachment(name string, body io.Reader) (Attachment, error) {
	name = strings.TrimSpace(name)
	if !validAttachmentName(name) {
		return Attachment{}, ErrInvalidAttachmentName
	}
	store, err := openAttachments(s.vaultPath, true)
	if err != nil {
		return Attachment{}, err
	}
	defer store.Close()
	id := newID("")
	if err := store.Mkdir(id, 0o700); err != nil {
		return Attachment{}, err
	}
	path := id + "/" + name
	f, err := store.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		_ = store.Remove(id)
		return Attachment{}, err
	}
	size, copyErr := io.Copy(f, body)
	if err := errors.Join(copyErr, f.Close()); err != nil {
		_ = store.Remove(path)
		_ = store.Remove(id)
		return Attachment{}, err
	}
	return Attachment{Name: name, Size: size, Path: attachmentDir + "/" + path}, nil
}

func validAttachmentPath(path string) bool {
	clean, err := paths.CleanNotePath(path)
	if err != nil || clean.String() != path {
		return false
	}
	rel, ok := strings.CutPrefix(path, attachmentDir+"/")
	id, name, _ := strings.Cut(rel, "/")
	return ok && id != "" && !strings.ContainsRune(id, 0) && validAttachmentName(name)
}

func (s *Store) checkAttachments(citations []Citation) error {
	var store *os.Root
	for _, c := range citations {
		if c.Kind != "file" {
			continue
		}
		unavailable := fmt.Errorf("Attachment %s is no longer available. Attach it again.", c.Label)
		if store == nil {
			var err error
			store, err = openAttachments(s.vaultPath, false)
			if err != nil {
				return unavailable
			}
			defer store.Close()
		}
		// Lstat, so a link to another upload is refused like one leaving the store.
		info, err := store.Lstat(strings.TrimPrefix(c.Source.Path, attachmentDir+"/"))
		if err != nil || !info.Mode().IsRegular() {
			return unavailable
		}
	}
	return nil
}
