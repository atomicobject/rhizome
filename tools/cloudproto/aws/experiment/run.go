package experiment

import (
	"bytes"
	"context"
	"crypto/rand"
	"debug/elf"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

type Options struct {
	Account, Runtime, Artifacts string
	AllowComputeRole            bool
}

func (o Options) Validate() error {
	if !accountID.MatchString(o.Account) || o.Runtime != "managed" && o.Runtime != "direct" ||
		o.AllowComputeRole && o.Runtime != "managed" || ComparisonCents() >= 2500 {
		return ErrSafety
	}
	return nil
}

var principal = regexp.MustCompile(`^arn:aws:(?:sts::[0-9]{12}:assumed-role|iam::[0-9]{12}:user)/[\w+=,.@/-]+$`)

func VerifyPrincipal(expected, actual, arn, region, endpoint string) error {
	if expected != actual || !accountID.MatchString(expected) || region != Region ||
		endpoint != "https://sts."+Region+".amazonaws.com" || !principal.MatchString(arn) || strings.Split(arn, ":")[4] != expected {
		return ErrSafety
	}
	return nil
}

func ValidateArtifacts(path string) error {
	for _, name := range []string{"cloudguest", "recipient", "relay", "ca-certificates.crt", "cloudpublish", "rzm-cli"} {
		src := filepath.Join(path, name)
		s, err := os.Lstat(src)
		if err != nil || !s.Mode().IsRegular() || s.Size() == 0 || name != "ca-certificates.crt" && s.Mode()&0111 == 0 {
			return ErrSafety
		}
		switch name {
		case "cloudguest", "relay", "recipient":
			f, e := elf.Open(src)
			if e != nil {
				return ErrSafety
			}
			_ = f.Close()
			if f.Machine != elf.EM_AARCH64 || f.Class != elf.ELFCLASS64 || f.Data != elf.ELFDATA2LSB {
				return ErrSafety
			}
			for _, p := range f.Progs {
				if p.Type == elf.PT_INTERP {
					return ErrSafety
				}
			}
		}
	}
	return nil
}

// ValidateAWSDir verifies that path is an absolute directory containing the
// identity CloudFormation template and Go authorizer module sources required
// before any cloud calls or resource creation.
func ValidateAWSDir(path string) error {
	if path == "" || strings.ContainsRune(path, 0) || !filepath.IsAbs(path) {
		return ErrSafety
	}
	dir, err := os.Stat(path)
	if err != nil || !dir.IsDir() {
		return ErrSafety
	}
	templatePath := filepath.Join(path, "identity-stack.yaml")
	templateStat, err := os.Lstat(templatePath)
	if err != nil || !templateStat.Mode().IsRegular() || templateStat.Size() == 0 {
		return ErrSafety
	}
	templateBytes, err := os.ReadFile(templatePath)
	if err != nil || !bytes.Contains(templateBytes, []byte("AWSTemplateFormatVersion")) {
		return ErrSafety
	}
	authDir := filepath.Join(path, "authorizer")
	authStat, err := os.Lstat(authDir)
	if err != nil || !authStat.IsDir() {
		return ErrSafety
	}
	for _, req := range []struct {
		name   string
		marker []byte
	}{
		{name: "go.mod", marker: []byte("module ")},
		{name: "main.go", marker: []byte("package main")},
		{name: "policy_avp.go", marker: []byte("package main")},
		{name: "policy_always_allow.go", marker: []byte("package main")},
	} {
		src := filepath.Join(authDir, req.name)
		st, err := os.Lstat(src)
		if err != nil || !st.Mode().IsRegular() || st.Size() == 0 {
			return ErrSafety
		}
		data, err := os.ReadFile(src)
		if err != nil || !bytes.Contains(data, req.marker) {
			return ErrSafety
		}
	}
	return nil
}

type Inventory struct {
	Removed  bool     `json:"guard_removed"`
	Residual []string `json:"residual,omitempty"`
	Pending  []string `json:"pending_key_dates,omitempty"`
	Errors   int      `json:"errors,omitempty"`
}

type Event struct {
	Run       string     `json:"run"`
	At        time.Time  `json:"time"`
	Phase     string     `json:"phase"`
	Account   string     `json:"account,omitempty"`
	Runtime   string     `json:"runtime,omitempty"`
	Deadline  time.Time  `json:"deadline,omitzero"`
	Usage     Usage      `json:"usage,omitzero"`
	Inventory *Inventory `json:"inventory,omitempty"`
}

type Guard interface {
	Install(context.Context) error
	Rehearse(context.Context) (Inventory, error)
	Create(context.Context) error
	Close(context.Context) (Inventory, error)
}

type Trial struct {
	Preflight func(context.Context, Options, *Budget) error
	Guard     func(string, *Budget) (Guard, error)
	Work      func(context.Context, string, *Budget) error
	Record    func(Event) error
}

func (t Trial) Run(ctx context.Context, o Options) (err error) {
	if o.Validate() != nil || t.Preflight == nil || t.Work == nil || t.Record == nil || t.Guard == nil {
		return ErrSafety
	}
	start := time.Now()
	limit := NewBudget(start)
	work, cancel := context.WithDeadline(ctx, start.Add(WorkWindow))
	defer cancel()
	if err = t.Preflight(work, o, limit); err != nil {
		return err
	}
	var nonce [6]byte
	rand.Read(nonce[:])
	id := "rzm-" + hex.EncodeToString(nonce[:])
	if err = t.Record(Event{Run: id, At: start, Phase: "starting", Account: o.Account, Runtime: o.Runtime, Deadline: start.Add(Lifetime)}); err != nil {
		return err
	}
	guard, err := t.Guard(id, limit)
	if err != nil {
		return err
	}
	defer func() {
		cancel()
		limit.beginCleanup()
		clean, stop := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Minute)
		defer stop()
		inventory, closeErr := guard.Close(clean)
		if !inventory.Removed || len(inventory.Residual) > 0 || inventory.Errors > 0 {
			closeErr = errors.Join(closeErr, ErrSafety)
		}
		err = errors.Join(err, closeErr, t.Record(Event{Run: id, At: time.Now(), Phase: "cleanup", Usage: limit.Usage(), Inventory: &inventory}))
	}()
	if err = guard.Install(work); err != nil {
		return err
	}
	rehearsal, err := guard.Rehearse(work)
	if err != nil || len(rehearsal.Residual) != 0 || rehearsal.Errors > 0 {
		return errors.Join(err, ErrSafety)
	}
	if err = t.Record(Event{Run: id, At: time.Now(), Phase: "rehearsed", Inventory: &rehearsal}); err != nil {
		return err
	}
	if err = guard.Create(work); err != nil {
		return err
	}
	if err = work.Err(); err != nil {
		return err
	}
	return t.Work(work, id, limit)
}

func Journal(dir string) func(Event) error {
	return func(e Event) error {
		if !runID.MatchString(e.Run) {
			return ErrSafety
		}
		if err := os.MkdirAll(dir, 0700); err != nil {
			return err
		}
		fi, err := os.Lstat(dir)
		if err != nil || !fi.IsDir() || fi.Mode().Perm()&0077 != 0 {
			return ErrSafety
		}
		root, err := os.OpenRoot(dir)
		if err != nil {
			return err
		}
		defer root.Close()
		name := e.Run + ".jsonl"
		if s, statErr := root.Lstat(name); !errors.Is(statErr, os.ErrNotExist) && (statErr != nil || !s.Mode().IsRegular() || s.Mode().Perm()&0077 != 0) {
			return ErrSafety
		}
		f, err := root.OpenFile(name, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		return errors.Join(json.NewEncoder(f).Encode(e), f.Sync(), f.Close())
	}
}
