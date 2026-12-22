package fileio

import (
	"runtime"
	"sync"
	"sync/atomic"
)

// Each calls do for every index below count from a few goroutines, for file
// reads the kernel can serve side by side. More than four only contend for
// kernel locks. It stops early and returns an error once a call fails.
func Each(count int, do func(int) error) error {
	var (
		next atomic.Int64
		once sync.Once
		stop atomic.Bool
		fail error
		wg   sync.WaitGroup
	)
	for range min(count, runtime.GOMAXPROCS(0), 4) {
		wg.Go(func() {
			for !stop.Load() {
				i := int(next.Add(1)) - 1
				if i >= count {
					return
				}
				if err := do(i); err != nil {
					once.Do(func() { fail = err })
					stop.Store(true)
				}
			}
		})
	}
	wg.Wait()
	return fail
}
