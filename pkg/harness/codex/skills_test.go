package codex

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/atomicobject/rhizome/pkg/harness"
	"github.com/atomicobject/rhizome/pkg/harness/harnesstest"
	"github.com/atomicobject/rhizome/pkg/harness/internal/command"
	"github.com/atomicobject/rhizome/pkg/harness/internal/commandtest"
	"github.com/stretchr/testify/require"
)

func TestListSkills(t *testing.T) {
	t.Run("not installed", func(t *testing.T) {
		_, err := (&Driver{binary: "codex", runner: notInstalledRunner()}).ListSkills(context.Background(), "/tmp/vault")
		require.ErrorIs(t, err, harness.ErrNotInstalled)
	})

	t.Run("queries skills/list for dir and filters disabled", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			server := newSkillsServer(`[{"name":"rhizome","description":"Vault context.","scope":"repo","enabled":true},{"name":"disabled-skill","description":"Off.","scope":"user","enabled":false},{"name":"impeccable","description":"","interface":{"shortDescription":"Polish UI."},"scope":"user","enabled":true},{"name":"ao-kb:curate","description":"Curate KB.","scope":"user","pluginId":"ao-kb@ao-toolkit","enabled":true},{"name":"system-skill","description":"","shortDescription":"Built in.","scope":"system","enabled":true}]`)
			server.beforeInitialized = server.finishPluginSync
			var gotDir string
			driver := server.driver()
			start := driver.start
			driver.start = func(ctx context.Context, binary string, args []string, dir string, env []string) (transport, error) {
				gotDir = dir
				return start(ctx, binary, args, dir, env)
			}
			skills, err := driver.ListSkills(t.Context(), "/tmp/vault")
			require.NoError(t, err)
			require.Equal(t, "/tmp/vault", gotDir)
			require.Equal(t, []harness.Skill{
				{Name: "ao-kb:curate", Description: "Curate KB.", Scope: "plugin"},
				{Name: "impeccable", Description: "Polish UI.", Scope: "user"},
				{Name: "rhizome", Description: "Vault context.", Scope: "project"},
				{Name: "system-skill", Description: "Built in.", Scope: "system"},
			}, skills)
			require.Equal(t, []string{"initialize", "initialized", "skills/list"}, server.methods())

			var request struct {
				Params struct {
					Cwds        []string `json:"cwds"`
					ForceReload bool     `json:"forceReload"`
				} `json:"params"`
			}
			writes := server.Writes()
			require.NoError(t, json.Unmarshal([]byte(writes[len(writes)-1]), &request))
			require.Equal(t, []string{"/tmp/vault"}, request.Params.Cwds)
			require.True(t, request.Params.ForceReload)
		})
	})
}

const (
	localSkills  = `[{"name":"rhizome","scope":"repo","enabled":true}]`
	syncedSkills = `[{"name":"rhizome","scope":"repo","enabled":true},{"name":"ao-kb:curate","scope":"user","pluginId":"ao-kb@ao-toolkit","enabled":true}]`
)

var (
	localListing  = []harness.Skill{{Name: "rhizome", Scope: "project"}}
	syncedListing = []harness.Skill{{Name: "ao-kb:curate", Scope: "plugin"}, {Name: "rhizome", Scope: "project"}}
)

func TestListSkillsPluginSync(t *testing.T) {
	const skillsChanged = `{"jsonrpc":"2.0","method":"skills/changed","params":{}}`
	const unrelated = `{"jsonrpc":"2.0","method":"mcpServer/startupStatus/updated","params":{"name":"docs","status":"ready"}}`

	t.Run("waits for skills/changed without requesting the plugin catalog", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			server := newSkillsServer(syncedSkills)
			listing := startListSkills(t.Context(), server)
			time.Sleep(time.Second)
			synctest.Wait()
			require.Equal(t, []string{"initialize", "initialized"}, server.methods())

			server.finishPluginSync()
			result := <-listing
			require.NoError(t, result.err)
			require.Equal(t, syncedListing, result.skills)
			require.Equal(t, time.Second, result.elapsed)
			require.Equal(t, []string{"initialize", "initialized", "skills/list"}, server.methods())
			require.True(t, server.Closed())
		})
	})

	t.Run("keeps a notification that precedes the initialize response", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			server := newSkillsServer(syncedSkills)
			server.beforeInitialized = server.finishPluginSync
			result := <-startListSkills(t.Context(), server)
			require.NoError(t, result.err)
			require.Equal(t, syncedListing, result.skills)
			require.Zero(t, result.elapsed)
		})
	})

	t.Run("lists once for repeated notifications", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			server := newSkillsServer(syncedSkills)
			server.beforeInitialized = func() {
				server.finishPluginSync()
				server.Push(skillsChanged)
				server.Push(skillsChanged)
			}
			server.beforeSkills = func() { server.Push(skillsChanged) }
			result := <-startListSkills(t.Context(), server)
			require.NoError(t, result.err)
			require.Equal(t, syncedListing, result.skills)
			require.Equal(t, []string{"initialize", "initialized", "skills/list"}, server.methods())
		})
	})

	t.Run("ignores unrelated notifications", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			server := newSkillsServer(syncedSkills)
			server.beforeInitialized = func() { server.Push(unrelated) }
			listing := startListSkills(t.Context(), server)
			synctest.Wait()
			server.Push(unrelated)
			synctest.Wait()
			require.Equal(t, []string{"initialize", "initialized"}, server.methods())

			server.finishPluginSync()
			result := <-listing
			require.NoError(t, result.err)
			require.Equal(t, syncedListing, result.skills)
		})
	})

	t.Run("lists what is available when no notification arrives", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			server := newSkillsServer(syncedSkills)
			result := <-startListSkills(t.Context(), server)
			require.NoError(t, result.err)
			require.Equal(t, localListing, result.skills)
			require.Equal(t, 4*time.Second, result.elapsed)
			require.Equal(t, []string{"initialize", "initialized", "skills/list"}, server.methods())
		})
	})

	t.Run("stops waiting when the caller cancels", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			server := newSkillsServer(syncedSkills)
			ctx, cancel := context.WithCancel(t.Context())
			listing := startListSkills(ctx, server)
			synctest.Wait()
			cancel()
			result := <-listing
			require.ErrorIs(t, result.err, harness.ErrTimeout)
			require.ErrorIs(t, result.err, context.Canceled)
			require.Zero(t, result.elapsed)
			require.Equal(t, []string{"initialize", "initialized"}, server.methods())
			require.True(t, server.Closed())
		})
	})

	t.Run("stops waiting when codex exits", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			server := newSkillsServer(syncedSkills)
			listing := startListSkills(t.Context(), server)
			synctest.Wait()
			require.NoError(t, server.Close())
			result := <-listing
			require.ErrorIs(t, result.err, harness.ErrTransportClosed)
			require.ErrorIs(t, result.err, io.EOF)
			require.Zero(t, result.elapsed)
			require.Equal(t, []string{"initialize", "initialized"}, server.methods())
		})
	})
}

// skillsServer answers like codex app-server: skills/list omits remote plugin
// skills until the background plugin sync finishes.
type skillsServer struct {
	*harnesstest.ScriptedIO
	synced            atomic.Bool
	syncedSkills      string
	beforeInitialized func()
	beforeSkills      func()
}

func newSkillsServer(syncedSkills string) *skillsServer {
	return &skillsServer{ScriptedIO: harnesstest.NewScriptedIO(), syncedSkills: syncedSkills, beforeInitialized: func() {}, beforeSkills: func() {}}
}

func (s *skillsServer) driver() *Driver {
	return &Driver{
		binary: "codex",
		runner: &commandtest.Runner{Results: []command.Result{{Stdout: "codex-cli 0.179.0"}}},
		start: func(context.Context, string, []string, string, []string) (transport, error) {
			return newJSONTransport(s, s, s), nil
		},
	}
}

func (s *skillsServer) finishPluginSync() {
	s.synced.Store(true)
	s.Push(`{"jsonrpc":"2.0","method":"skills/changed","params":{}}`)
}

func (s *skillsServer) Write(p []byte) (int, error) {
	n, err := s.ScriptedIO.Write(p)
	if err != nil {
		return n, err
	}
	var request rpcMessage
	if err := json.Unmarshal(p, &request); err != nil {
		return n, err
	}
	reply := func(result string) {
		s.Push(fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"result":%s}`, request.ID, result))
	}
	switch request.Method {
	case "initialize":
		s.beforeInitialized()
		reply(`{"userAgent":"codex-cli/0.179.0"}`)
	case "skills/list":
		s.beforeSkills()
		skills := localSkills
		if s.synced.Load() {
			skills = s.syncedSkills
		}
		reply(`{"data":[{"cwd":"/tmp/vault","errors":[],"skills":` + skills + `}]}`)
	}
	return n, nil
}

func (s *skillsServer) methods() []string {
	var methods []string
	for _, line := range s.Writes() {
		var request rpcMessage
		if json.Unmarshal([]byte(line), &request) == nil {
			methods = append(methods, request.Method)
		}
	}
	return methods
}

type skillsResult struct {
	skills  []harness.Skill
	err     error
	elapsed time.Duration
}

func startListSkills(ctx context.Context, server *skillsServer) <-chan skillsResult {
	result := make(chan skillsResult, 1)
	go func() {
		started := time.Now()
		skills, err := server.driver().ListSkills(ctx, "/tmp/vault")
		result <- skillsResult{skills: skills, err: err, elapsed: time.Since(started)}
	}()
	return result
}

func TestLiveListSkills(t *testing.T) {
	if os.Getenv("RHIZOME_HARNESS_LIVE") == "" {
		t.Skip("set RHIZOME_HARNESS_LIVE=1")
	}
	cwd, err := os.Getwd()
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	skills, err := New().ListSkills(ctx, cwd)
	require.NoError(t, err)
	require.NotEmpty(t, skills)
	t.Logf("codex listed %d skills", len(skills))
}
