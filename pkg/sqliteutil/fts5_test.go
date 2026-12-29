package sqliteutil

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestFTS5QueryFromTextRetainsContextualSingleDigitsOnly(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		query string
		want  string
	}{
		{query: "plain text 7", want: `(("plain" OR "text") NOT ("7")) OR (("plain" OR "text") AND ("7"))`},
		{query: "Phase 2", want: `(("phase") NOT ("2")) OR (("phase") AND ("2"))`},
		{query: "Sprint 7", want: `(("sprint") NOT ("7")) OR (("sprint") AND ("7"))`},
		{query: "how does Phase 2 work?", want: `(("phase" OR "work") NOT ("2")) OR (("phase" OR "work") AND ("2"))`},
		{query: "Section 3.1", want: `(("section") NOT ("3" OR "1")) OR (("section") AND ("3" OR "1"))`},
		{query: "7 plain text", want: `(("plain" OR "text") NOT ("7")) OR (("plain" OR "text") AND ("7"))`},

		// Existing multi-char and non-digit queries stay unchanged.
		{query: "plain text 77", want: `"plain" OR "text" OR "77"`},
		{query: "plain text", want: `"plain" OR "text"`},
		{query: "alpha zebra", want: `"alpha" OR "zebra"`},

		// Bare numbers, numeric-only queries, stopword-only queries, and
		// single-letter noise must not emit bare single-digit SQL.
		{query: "7", want: ""},
		{query: "1 2 3", want: ""},
		{query: "10 7", want: `"10"`},
		{query: "the 7", want: `"the"`},
		{query: "how is 2", want: `"how" OR "is"`},
		{query: "a 7", want: ""},
		{query: "plain text a", want: `"plain" OR "text"`},
		{query: "plain text x", want: `"plain" OR "text"`},
		{query: "x 7", want: ""},
		// Single digits must not displace real base words from the 12-word cap.
		{
			query: "1 alpha 2 beta 3 gamma 4 delta 5 epsilon 6 zeta 7 eta 8 theta 9 iota 0 kappa lambda mu nu",
			want:  `(("alpha" OR "beta" OR "gamma" OR "delta" OR "epsilon" OR "zeta" OR "eta" OR "theta" OR "iota" OR "kappa" OR "lambda" OR "mu") NOT ("1" OR "2" OR "3" OR "4" OR "5" OR "6" OR "7" OR "8" OR "9" OR "0")) OR (("alpha" OR "beta" OR "gamma" OR "delta" OR "epsilon" OR "zeta" OR "eta" OR "theta" OR "iota" OR "kappa" OR "lambda" OR "mu") AND ("1" OR "2" OR "3" OR "4" OR "5" OR "6" OR "7" OR "8" OR "9" OR "0"))`,
		},
	} {
		t.Run(tc.query, func(t *testing.T) {
			require.Equal(t, tc.want, FTS5QueryFromText(tc.query))
		})
	}
}
