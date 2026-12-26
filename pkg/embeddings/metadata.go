package embeddings

import "errors"

// MetadataForProvider builds index metadata from a provider and its config.
func MetadataForProvider(provider Provider, cfg ProviderConfig) IndexMetadata {
	return IndexMetadata{
		Provider:   cfg.Provider,
		Model:      cfg.Model,
		Dimensions: provider.Dimensions(),
	}
}

// ErrNotEmbedded means an index holds no embeddings yet, as opposed to ones
// that another provider or model made.
var ErrNotEmbedded = errors.New("no embeddings are stored yet")

// MetadataError wraps metadata validation failures.
type MetadataError struct {
	Err error
}

func (e MetadataError) Error() string {
	if e.Err == nil {
		return "metadata error"
	}
	return e.Err.Error()
}

func (e MetadataError) Unwrap() error {
	return e.Err
}
