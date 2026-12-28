package direct

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/atomicobject/rhizome/tools/cloudproto/aws/direct/hostagent"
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
	return hostagent.ReplaceJSONFile(s.path, ledger)
}

func (s *ledgerStore) Remove() error {
	err := os.Remove(s.path)
	if os.IsNotExist(err) {
		return nil
	}
	return err
}
