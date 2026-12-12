package cmd

import (
	"github.com/atomicobject/rhizome/internal/testkit"
	"os"
	"testing"
)

func newRuntimeOptionsForTest(t *testing.T) *vaultCommandOptions {
	return &vaultCommandOptions{root: newRootCommand(commandEnv{Getwd: os.Getwd, Config: testkit.Env(t)}).Command}
}

func newIndexOptionsForTest(t *testing.T) *indexInvocationOptions {
	options := &indexInvocationOptions{vaultCommandOptions: newRuntimeOptionsForTest(t)}
	options.newWorktreeRunIndex = options.runNewWorktreeIndexThroughRuntime
	return options
}
