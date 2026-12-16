//go:build !linux

package main

import (
	"fmt"
	"os"
)

func main() {
	fmt.Fprintln(os.Stderr, "guestinit runs only inside Linux ARM64 Nitro Sandboxes")
	os.Exit(1)
}
