//go:build !webui

package web

import "io/fs"

// Assets returns nil when the web UI is omitted.
func Assets() fs.FS { return nil }
