package serve

import (
	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
)

// indexDatabasePath resolves the unified SQLite database this runtime opens.
func indexDatabasePath(vaultPath string) string {
	cfg, err := repoconfig.Load(vaultPath)
	if err != nil {
		cfg.Code = codeanchor.DefaultConfig(vaultPath)
	}
	return repoconfig.UnifiedIndexPath(vaultPath, cfg.Code.IndexPath)
}
