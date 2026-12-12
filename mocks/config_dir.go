package mocks

import "testing"

func CreateMockCliConfigDirectories(t *testing.T) (string, string) {
	t.Helper()
	tmpDir := t.TempDir()
	return tmpDir, tmpDir + "/config.yml"
}
