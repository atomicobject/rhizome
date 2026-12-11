package cmd

import (
	"os"
	"testing"

	"github.com/atomicobject/rhizome/internal/testkit"
	"github.com/atomicobject/rhizome/pkg/app/agentapi"
	"github.com/atomicobject/rhizome/pkg/app/oneshotruntime"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
)

func TestRuntimePlanInventoryCoversExecutableAgentCommands(t *testing.T) {
	rootCmd := newRootCommand(commandEnv{Getwd: os.Getwd, Config: testkit.Env(t)})
	agentCmd, _, _ := rootCmd.Find([]string{"agent"})

	registry := oneshotruntime.DefaultRegistry()
	var actual []string
	for _, command := range allCommands(agentCmd) {
		if !command.Runnable() {
			continue
		}
		path := runtimePlanCommandPath(command)
		actual = append(actual, path)
		want, ok := registry.OperationIDForFront(path)
		assert.Truef(t, ok, "missing registry operation for %q", path)
		assert.Equal(t, string(want), command.Annotations[runtimePlanOperationAnnotation])
	}
	assert.ElementsMatch(t, registry.FrontsWithPrefix("agent"), actual)
}

func TestRuntimePlanInventoryCoversAgentCatalogParents(t *testing.T) {
	registry := oneshotruntime.DefaultRegistry()
	for _, descriptor := range agentapi.AgentCLICommandDescriptors() {
		prefix := "agent " + descriptor.AgentCommand
		assert.NotEmptyf(t, registry.FrontsWithPrefix(prefix), "missing catalog command %q", descriptor.AgentCommand)
	}
	_, ok := registry.OperationIDForFront("agent surface")
	assert.True(t, ok)
}

func TestRuntimePlanInventoryRootFrontsResolveToCommands(t *testing.T) {
	rootCmd := newRootCommand(commandEnv{Getwd: os.Getwd, Config: testkit.Env(t)})

	registry := oneshotruntime.DefaultRegistry()
	actual := map[string]struct{}{}
	for _, command := range allCommands(rootCmd.Command) {
		actual[runtimePlanCommandPath(command)] = struct{}{}
	}
	for _, path := range registry.FrontsWithoutPrefix("agent ") {
		assert.Contains(t, actual, path)
	}
}

func allCommands(root *cobra.Command) []*cobra.Command {
	commands := make([]*cobra.Command, 0)
	var walk func(*cobra.Command)
	walk = func(command *cobra.Command) {
		if command != root {
			commands = append(commands, command)
		}
		for _, child := range command.Commands() {
			walk(child)
		}
	}
	walk(root)
	return commands
}
