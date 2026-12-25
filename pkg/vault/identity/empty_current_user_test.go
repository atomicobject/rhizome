package identity

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestEmptyCurrentUserFileActsAsMissing(t *testing.T) {
	for _, data := range []string{"", "# keep\n"} {
		root := t.TempDir()
		require.NoError(t, os.MkdirAll(filepath.Dir(CurrentUserPath(root)), 0o755))
		require.NoError(t, os.WriteFile(CurrentUserPath(root), []byte(data), 0o644))
		_, found, err := ReadCurrentUser(root)
		require.NoError(t, err)
		require.False(t, found, "%q", data)
	}
}
