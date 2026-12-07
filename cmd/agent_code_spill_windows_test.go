//go:build windows

package cmd

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/atomicobject/rhizome/pkg/app/agentcode"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/windows"
)

func TestAgentCodeSpillRejectsSharedWindowsSpillDir(t *testing.T) {
	isolateTempDir(t)
	_, insecure, ok := fallbackSpillLocation()
	require.True(t, ok)
	require.NoError(t, os.MkdirAll(insecure, 0o700))

	worldSID, err := windows.CreateWellKnownSid(windows.WinWorldSid)
	require.NoError(t, err)
	userSID, systemSID, adminSID, _, err := trustedSpillSIDs()
	require.NoError(t, err)
	var entries []windows.EXPLICIT_ACCESS
	for _, sid := range []*windows.SID{userSID, systemSID, adminSID, worldSID} {
		entries = append(entries, windows.EXPLICIT_ACCESS{
			AccessPermissions: windows.GENERIC_ALL,
			AccessMode:        windows.SET_ACCESS,
			Inheritance:       windows.SUB_CONTAINERS_AND_OBJECTS_INHERIT,
			Trustee: windows.TRUSTEE{
				TrusteeForm:  windows.TRUSTEE_IS_SID,
				TrusteeType:  windows.TRUSTEE_IS_UNKNOWN,
				TrusteeValue: windows.TrusteeValueFromSID(sid),
			},
		})
	}
	acl, err := windows.ACLFromEntries(entries, nil)
	require.NoError(t, err)
	require.NoError(t, windows.SetNamedSecurityInfo(
		insecure,
		windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION,
		nil, nil, acl, nil,
	))

	require.ErrorContains(t, verifyPrivateDir(insecure), "untrusted account")

	blocker := filepath.Join(t.TempDir(), "blocker")
	require.NoError(t, os.WriteFile(blocker, nil, 0o600))
	var stdout bytes.Buffer
	require.NoError(t, writeAgentCodeResult(&stdout, spillTestResult(t, bigSpillValue()), filepath.Join(blocker, "vault"), spillDefaults, spillTestNow))
	var inline agentcode.ExecuteResult
	require.NoError(t, json.Unmarshal(stdout.Bytes(), &inline))
	require.True(t, inline.OK)
	require.NotEmpty(t, inline.Diagnostics)
	require.Contains(t, inline.Diagnostics[len(inline.Diagnostics)-1], "untrusted account")
	dirEntries, err := os.ReadDir(insecure)
	require.NoError(t, err)
	require.Empty(t, dirEntries, "nothing written into shared Windows fallback directory")
}
