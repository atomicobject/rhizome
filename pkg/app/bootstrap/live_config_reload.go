package bootstrap

import (
	"errors"
	"fmt"

	"github.com/atomicobject/rhizome/pkg/embeddings"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
)

// ErrRestartRequired marks a configuration edit the running runtime cannot apply.
var ErrRestartRequired = errors.New("restart the vault runtime")

func validateLiveResourceConfiguration(current, next repoconfig.Resolved) error {
	currentCodeEmb, _ := current.CodeEmbeddingsFor(current.NoteEmbeddings)
	nextCodeEmb, _ := next.CodeEmbeddingsFor(next.NoteEmbeddings)
	if current.Code.IndexPath != next.Code.IndexPath || current.NoteEmbeddings.IndexPath != next.NoteEmbeddings.IndexPath || currentCodeEmb.IndexPath != nextCodeEmb.IndexPath {
		return fmt.Errorf("indexPath changed; %w to use the new index", ErrRestartRequired)
	}
	sameProvider := func(a, b embeddings.Config) bool {
		return a.Enabled == b.Enabled && a.Provider == b.Provider && a.Model == b.Model && a.Endpoint == b.Endpoint && a.Dimensions == b.Dimensions
	}
	if !sameProvider(current.NoteEmbeddings, next.NoteEmbeddings) || !sameProvider(currentCodeEmb, nextCodeEmb) {
		return fmt.Errorf("embedding provider, model, endpoint, dimensions or enablement changed; %w to use the new provider configuration", ErrRestartRequired)
	}
	return nil
}
