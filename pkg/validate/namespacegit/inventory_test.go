package namespacegit_test

import "testing"

func TestConsecutiveInventoriesWithoutPreparation(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	before := inventory(t, f.root)
	for i := 0; i < 3; i++ {
		assertLiveUnchanged(t, before, inventory(t, f.root))
	}
}
