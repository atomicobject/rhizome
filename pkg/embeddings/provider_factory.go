package embeddings

// Docs: [Embeddings - providers + configuration](docs/reference/guides/Embeddings - providers + configuration.md)

import (
	"errors"
	"fmt"
)

// ErrUnknownProvider means the configured name is wrong, as opposed to a
// provider that lacks a key or is not running.
var ErrUnknownProvider = errors.New("unknown embeddings provider")

// NewProvider instantiates a provider based on configuration.
func NewProvider(cfg ProviderConfig) (Provider, error) {
	switch cfg.Provider {
	case "openai", "":
		return NewOpenAIProvider(cfg)
	case "ollama":
		return NewOllamaProvider(cfg)
	case "voyage":
		return NewVoyageProvider(cfg)
	case "test":
		return NewDeterministicProvider(cfg), nil
	case "none":
		return nil, fmt.Errorf("no embeddings provider configured")
	default:
		return nil, fmt.Errorf("%w %q", ErrUnknownProvider, cfg.Provider)
	}
}
