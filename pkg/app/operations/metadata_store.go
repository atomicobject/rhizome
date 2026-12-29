package operations

import (
	"context"
	"os"
	"strings"

	"github.com/atomicobject/rhizome/pkg/indexstore"
	"github.com/atomicobject/rhizome/pkg/notemeta"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
)

func openableVaultBasePath(vaultPath string) string {
	basePath := strings.TrimSpace(vaultPath)
	if basePath == "" {
		return ""
	}
	info, err := os.Stat(basePath)
	if err != nil || !info.IsDir() {
		return ""
	}
	return basePath
}

func openMetadataStore(vaultDef obsidian.VaultDefinition) (*semdb.Store, func(), error) {
	basePath := openableVaultBasePath(vaultDef.BasePath())
	if basePath == "" {
		return nil, nil, nil
	}
	cfg, err := repoconfig.Load(basePath)
	if err != nil {
		return nil, nil, err
	}
	if strings.TrimSpace(repoconfig.UnifiedIndexPath(basePath, cfg.Code.IndexPath)) == "" {
		return nil, nil, nil
	}
	return indexstore.Open(basePath, indexstore.Options{Access: indexstore.ReadWrite, Config: &cfg.Code, Create: true})
}

func metadataStoreReady(ctx context.Context, store *semdb.Store) bool {
	if store == nil {
		return false
	}
	ready, err := notemeta.MetadataStateReady(ctx, store)
	return err == nil && ready
}
