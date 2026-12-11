package versioncache

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/atomicobject/rhizome/pkg/harness"
	"github.com/stretchr/testify/require"
)

func TestVersionWaiterHonorsOwnDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var cache Cache
		release := make(chan struct{})
		leader := make(chan error, 1)
		go func() {
			_, err := cache.Check(t.Context(), func() (string, error) {
				<-release
				return "installed", nil
			})
			leader <- err
		}()
		synctest.Wait()

		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		unexpected := func() (string, error) { return "extra probe", nil }
		_, err := cache.Check(ctx, unexpected)
		close(release)
		require.ErrorIs(t, err, harness.ErrTimeout)
		require.ErrorIs(t, err, context.DeadlineExceeded)
		require.NoError(t, <-leader)
		got, err := cache.Check(t.Context(), unexpected)
		require.NoError(t, err)
		require.Equal(t, "installed", got)
	})
}

func TestForgetDuringProbeCannotRestoreOldVersion(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var cache Cache
		release := make(chan struct{})
		old := make(chan string, 1)
		go func() {
			version, _ := cache.Check(context.Background(), func() (string, error) {
				<-release
				return "old", nil
			})
			old <- version
		}()
		synctest.Wait()

		cache.Forget()
		check := func(version string) string {
			got, err := cache.Check(t.Context(), func() (string, error) { return version, nil })
			require.NoError(t, err)
			return got
		}
		got := check("upgraded")
		close(release)
		require.Equal(t, "upgraded", got)
		require.Equal(t, "old", <-old)
		require.Equal(t, "upgraded", check("unexpected"))
		time.Sleep(10 * time.Minute)
		require.Equal(t, "newer", check("newer"))
	})
}
