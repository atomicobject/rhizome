//go:build !unix

package readerclient

// Platforms without O_NOFOLLOW still require Lstat and SameFile inside os.Root.
const noFollow = 0
