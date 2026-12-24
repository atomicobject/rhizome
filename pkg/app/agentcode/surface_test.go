package agentcode

import (
	"testing"

	"github.com/atomicobject/rhizome/pkg/app/agentapi"
	"github.com/stretchr/testify/require"
)

func TestDescribeReturnsIndependentContracts(t *testing.T) {
	names := supportedOperationNames()
	before, err := Describe(names)
	require.NoError(t, err)
	modified, err := Describe(names)
	require.NoError(t, err)
	for _, op := range modified.Operations {
		op.Effects[0] = "changed"
		op.InputSchema[0] = '['
		op.OutputSchema[0] = '['
		if op.Example != nil {
			op.Example["changed"] = true
		}
	}
	after, err := Describe(names)
	require.NoError(t, err)
	require.Equal(t, before, after)
}

func BenchmarkDescribeForExecution(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		if _, err := Describe(supportedOperationNames()); err != nil {
			b.Fatal(err)
		}
	}
}

func TestOperationDiscoveryRepairsWithoutDispatching(t *testing.T) {
	for _, spelling := range []string{"rzm.ontologyQuerySchema", "ontology-query-schema"} {
		_, err := Describe([]string{spelling})
		require.ErrorContains(t, err, "rzm agent code describe --operation ontologyQuerySchema")
	}
	// Other operations mention files in their summaries.
	files, err := Surface().ForTopic("files")
	require.NoError(t, err)
	require.Equal(t, []string{"rzm agent code describe --schema input --operation files"}, files.Examples)
}

func TestOperationTopicSpellings(t *testing.T) {
	for _, tc := range []struct{ term, method string }{{"file-context", "fileContext"}, {"ontology-query-schema", "ontologyQuerySchema"}, {"rzm.files", "files"}, {"trusted rzm.actionRun", "actionRun"}} {
		filtered, err := Surface().ForTopic(tc.term)
		require.NoError(t, err)
		require.Contains(t, filtered.Examples[0], "--operation "+tc.method)
	}
}

func TestEvidenceCoversRegisteredMutations(t *testing.T) {
	// These operations can mutate through other transports. Their managed
	// code contracts accept only reads and plans.
	want := []string{"node_link", "note_rename_heading"}
	var got []string
	for _, item := range agentapi.CodeOperationDescriptors() {
		if item.Mutation != agentapi.MutationNever {
			got = append(got, item.Name)
		}
	}
	for _, rule := range trackedWriteRules {
		want = append(want, rule.Operation)
	}
	require.ElementsMatch(t, want, got, "each write-capable operation must declare when and how it reports outcomes")
}
