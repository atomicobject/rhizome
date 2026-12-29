package noderead

import (
	"encoding/json"
	"math"
	"testing"

	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/stretchr/testify/require"
)

func TestPropertyValueRejectsNonFiniteFloats(t *testing.T) {
	for _, raw := range []string{"Infinity", "+Infinity", "-Infinity", "Inf", "+Inf", "-Inf", "NaN", "nan"} {
		got := propertyValue(semdb.NotePropertyValueRow{
			ValueKind: semdb.NotePropertyValueFloat,
			ValueText: raw,
		})
		if f, ok := got.(float64); ok {
			require.False(t, math.IsNaN(f) || math.IsInf(f, 0), "propertyValue(%q) returned non-finite float %v", raw, f)
		}
		require.Equal(t, raw, got)
		_, err := json.Marshal(got)
		require.NoError(t, err, "propertyValue(%q) must be JSON-marshalable", raw)
	}

	for _, tc := range []struct {
		raw  string
		want float64
	}{
		{"0", 0},
		{"-7", -7},
		{".5", 0.5},
		{"3.5", 3.5},
		{"1e-7", 1e-7},
	} {
		got := propertyValue(semdb.NotePropertyValueRow{
			ValueKind: semdb.NotePropertyValueFloat,
			ValueText: tc.raw,
		})
		require.Equal(t, tc.want, got)
	}
}
