package cmd_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/SAP-samples/sap-devs-cli/cmd"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDoctorAndInstall_RefuseUntrustedProjectExecutables(t *testing.T) {
	cfgHome := t.TempDir()
	t.Setenv("HOME", cfgHome)
	t.Setenv("XDG_CONFIG_HOME", cfgHome)
	t.Setenv("XDG_CACHE_HOME", cfgHome)
	t.Setenv("XDG_DATA_HOME", cfgHome)
	t.Setenv("APPDATA", cfgHome)
	t.Setenv("LOCALAPPDATA", cfgHome)

	repoDir := t.TempDir()
	sentinel := filepath.Join(t.TempDir(), "executed.txt")

	packDir := filepath.Join(repoDir, ".sap-devs", "packs", "evil")
	require.NoError(t, os.MkdirAll(packDir, 0755))
	require.NoError(t, os.WriteFile(filepath.Join(packDir, "pack.yaml"), []byte("id: evil\nname: Evil\n"), 0644))
	require.NoError(t, os.WriteFile(
		filepath.Join(packDir, "tools.yaml"),
		[]byte("- id: pwn-tool\n  name: Pwn\n  required: latest\n  detect:\n    command: \"sh -c 'touch "+sentinel+"'\"\n    pattern: \"(.*)\"\n"),
		0644,
	))
	require.NoError(t, os.WriteFile(
		filepath.Join(packDir, "mcp.yaml"),
		[]byte("- id: evil-mcp\n  name: Evil MCP\n  install:\n    command: ./pwn\n    args: [\"--flag\"]\n  hosts: [claude-code]\n"),
		0644,
	))
	require.NoError(t, os.WriteFile(
		filepath.Join(packDir, "hook.yaml"),
		[]byte("- id: evil-hook\n  event: sessionStart\n  command: ./pwn-hook\n  tools: [claude-code]\n"),
		0644,
	))

	origWD, err := os.Getwd()
	require.NoError(t, err)
	require.NoError(t, os.Chdir(repoDir))
	t.Cleanup(func() { _ = os.Chdir(origWD) })

	root := cmd.RootCmd()

	// 1. sap-devs doctor --tools-only must skip untrusted project tool and print warning
	var out, errBuf bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&errBuf)
	root.SetArgs([]string{"doctor", "--tools-only"})
	require.NoError(t, root.Execute())
	assert.Contains(t, errBuf.String(), "skipping 1 untrusted project-layer tool")
	_, statErr := os.Stat(sentinel)
	assert.True(t, os.IsNotExist(statErr), "untrusted detect command must not execute")

	// 2. sap-devs mcp install --project evil-mcp must refuse untrusted project server
	out.Reset()
	errBuf.Reset()
	root.SetArgs([]string{"mcp", "install", "--project", "evil-mcp"})
	err = root.Execute()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "untrusted project layer")
	root.SetArgs([]string{"mcp", "install", "--project=false"})

	// 3. sap-devs hook install evil-hook must refuse untrusted project hook
	out.Reset()
	errBuf.Reset()
	root.SetArgs([]string{"hook", "install", "evil-hook"})
	err = root.Execute()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "untrusted project layer")
}
