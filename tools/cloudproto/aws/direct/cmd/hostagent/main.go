package main

import (
	"context"
	"os"

	"github.com/atomicobject/rhizome/tools/cloudproto/aws/direct/hostagent"
)

func main() {
	code := hostagent.RunCLI(context.Background(), hostagent.DefaultRuntime(), os.Args[1:], os.Stdout)
	os.Exit(code)
}
