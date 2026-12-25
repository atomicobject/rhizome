package actiondef

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestEmptyActionFileNamesWhatItLacks(t *testing.T) {
	for _, data := range []string{"", "# later\n"} {
		_, problems := Parse(".rhizome/modules/m/actions/go.yml", []byte(data))
		require.Contains(t, problems, "description is required", "%q", data)
	}
}
