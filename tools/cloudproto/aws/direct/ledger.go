package direct

import (
	"encoding/json"
	"os"
	"path/filepath"
)

type ledgerStore struct {
	path string
}

func newEmptyLedger(run, bucket, region, stackName string) Ledger {
	return Ledger{
		Run:         run,
		Bucket:      bucket,
		Region:      region,
		StackName:   stackName,
		Launches:    make(map[string]*PendingLaunchRecord),
		Prepared:    make(map[string]PreparedVaultRecord),
		Sandboxes:   make(map[string]*SandboxRecord),
		HostRuntime: make(map[string]HostRuntimeInfo),
	}
}

func (s *ledgerStore) Load(run, bucket, region, stackName string) (Ledger, error) {
	raw, err := os.ReadFile(s.path)
	if err != nil {
		if os.IsNotExist(err) {
			return newEmptyLedger(run, bucket, region, stackName), nil
		}
		return Ledger{}, err
	}
	var ledger Ledger
	if err := json.Unmarshal(raw, &ledger); err != nil {
		return Ledger{}, err
	}
	if ledger.Launches == nil {
		ledger.Launches = make(map[string]*PendingLaunchRecord)
	}
	if ledger.Prepared == nil {
		ledger.Prepared = make(map[string]PreparedVaultRecord)
	}
	if ledger.Sandboxes == nil {
		ledger.Sandboxes = make(map[string]*SandboxRecord)
	}
	if ledger.HostRuntime == nil {
		ledger.HostRuntime = make(map[string]HostRuntimeInfo)
	}
	return ledger, nil
}

func (s *ledgerStore) Save(ledger Ledger) error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	payload, err := json.MarshalIndent(ledger, "", "  ")
	if err != nil {
		return err
	}
	payload = append(payload, '\n')
	tmp := s.path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, wErr := f.Write(payload)
	sErr := f.Sync()
	cErr := f.Close()
	if wErr != nil || sErr != nil || cErr != nil {
		_ = os.Remove(tmp)
		if wErr != nil {
			return wErr
		}
		if sErr != nil {
			return sErr
		}
		return cErr
	}
	if err := os.Rename(tmp, s.path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func (s *ledgerStore) Remove() error {
	err := os.Remove(s.path)
	if os.IsNotExist(err) {
		return nil
	}
	return err
}
