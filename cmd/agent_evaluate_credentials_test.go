package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/internal/testkit"
	"github.com/atomicobject/rhizome/pkg/app/provideraccess"
	vaultconfig "github.com/atomicobject/rhizome/pkg/vault/config"
	"github.com/stretchr/testify/require"
)

func TestAgentEvaluateBatchCheckCredentialsReportsSourceWithoutTheKey(t *testing.T) {
	const syntheticKey = "ts-synthetic-check-credentials-0000"
	const syntheticSecretErr = "keychain-secret-do-not-print"
	expiredAt := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)

	for _, tc := range []struct {
		name           string
		vars           map[string]string
		preference     string
		factory        *provideraccess.Factory
		wantConfigured bool
		wantSource     string
		wantReason     string
		wantHintSubstr []string
	}{
		{
			name:           "not configured",
			vars:           map[string]string{},
			wantConfigured: false,
			wantSource:     "none",
			wantReason:     "not_configured",
			wantHintSubstr: []string{"rzm auth login", "TYPESAFE_API_KEY"},
		},
		{
			name: "not configured with expired session",
			vars: map[string]string{},
			factory: &provideraccess.Factory{
				Status: func() provideraccess.TeamStatus {
					return provideraccess.TeamStatus{SignedIn: false, ExpiresAt: &expiredAt}
				},
			},
			wantConfigured: false,
			wantSource:     "none",
			wantReason:     "not_configured",
			wantHintSubstr: []string{"expired", "rzm auth login"},
		},
		{
			name:       "server preference signed out",
			vars:       map[string]string{},
			preference: "server",
			factory: &provideraccess.Factory{
				Load:   func() (provideraccess.Managed, bool, error) { return nil, false, nil },
				Status: func() provideraccess.TeamStatus { return provideraccess.TeamStatus{} },
			},
			wantConfigured: false,
			wantSource:     "none",
			wantReason:     "server_signed_out",
			wantHintSubstr: []string{"signed out", "rzm auth login"},
		},
		{
			name:       "server preference expired",
			vars:       map[string]string{},
			preference: "server",
			factory: &provideraccess.Factory{
				Load: func() (provideraccess.Managed, bool, error) { return nil, false, nil },
				Status: func() provideraccess.TeamStatus {
					return provideraccess.TeamStatus{SignedIn: false, ExpiresAt: &expiredAt}
				},
			},
			wantConfigured: false,
			wantSource:     "none",
			wantReason:     "server_signed_out",
			wantHintSubstr: []string{"expired", "rzm auth login"},
		},
		{
			name: "session unavailable hides store error text",
			vars: map[string]string{},
			factory: &provideraccess.Factory{
				Load: func() (provideraccess.Managed, bool, error) {
					return nil, false, errors.New(syntheticSecretErr)
				},
			},
			wantConfigured: false,
			wantSource:     "none",
			wantReason:     "session_unavailable",
			wantHintSubstr: []string{"keychain", "rzm auth login"},
		},
		{
			name:           "key preference missing key",
			vars:           map[string]string{},
			preference:     "key",
			wantConfigured: false,
			wantSource:     "none",
			wantReason:     "key_missing",
			wantHintSubstr: []string{"TYPESAFE_API_KEY", "Settings"},
		},
		{
			name:           "direct",
			vars:           map[string]string{"TYPESAFE_API_KEY": syntheticKey},
			wantConfigured: true,
			wantSource:     "direct",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prev := provideraccess.Default()
			t.Cleanup(func() { provideraccess.Install(prev) })
			if tc.factory != nil {
				provideraccess.Install(*tc.factory)
			} else {
				provideraccess.Install(provideraccess.Factory{})
			}

			env := testkit.Env(t)
			env.LookupEnv = func(key string) (string, bool) { v, ok := tc.vars[key]; return v, ok }
			if tc.preference != "" {
				dir, path, err := env.CliPath()
				require.NoError(t, err)
				require.NoError(t, os.MkdirAll(dir, 0o700))
				content, err := json.Marshal(map[string]any{
					"provider_access": map[string]string{"typesafe": tc.preference},
				})
				require.NoError(t, err)
				require.NoError(t, os.WriteFile(path, content, 0o600))
			}

			stdout, _, err := runRootCLIWithInput(t, vaultconfig.WithEnv(context.Background(), env), []string{"agent", "evaluate-batch", "--check-credentials"}, "")
			require.NoError(t, err)
			require.NotContains(t, stdout, syntheticKey)
			require.NotContains(t, stdout, syntheticSecretErr)

			var got map[string]any
			require.NoError(t, json.Unmarshal([]byte(stdout), &got))
			require.Equal(t, tc.wantConfigured, got["configured"])
			require.Equal(t, tc.wantSource, got["source"])
			if tc.wantConfigured {
				require.NotContains(t, got, "reason")
				require.NotContains(t, got, "hint")
				return
			}
			require.Equal(t, tc.wantReason, got["reason"])
			hint, ok := got["hint"].(string)
			require.True(t, ok, "unconfigured output must include string hint")
			require.NotEmpty(t, hint)
			for _, sub := range tc.wantHintSubstr {
				require.Contains(t, hint, sub)
			}
		})
	}
}
