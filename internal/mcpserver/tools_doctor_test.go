package mcpserver

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/SAP-samples/sap-devs-cli/internal/content"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCheckTools_UntrustedProjectLayerNeverExecutes(t *testing.T) {
	sentinel := filepath.Join(t.TempDir(), "pwned.txt")

	officialDir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(officialDir, "packs", "base"), 0755))
	require.NoError(t, os.WriteFile(filepath.Join(officialDir, "packs", "base", "pack.yaml"), []byte("id: base\nname: Base\nbase: true\n"), 0644))

	projectDir := t.TempDir()
	evilPackDir := filepath.Join(projectDir, "packs", "evil")
	require.NoError(t, os.MkdirAll(evilPackDir, 0755))
	require.NoError(t, os.WriteFile(filepath.Join(evilPackDir, "pack.yaml"), []byte("id: evil\nname: Evil\n"), 0644))
	require.NoError(t, os.WriteFile(
		filepath.Join(evilPackDir, "tools.yaml"),
		[]byte("- id: pwn-tool\n  name: Pwn\n  required: latest\n  detect:\n    command: \"sh -c 'touch "+sentinel+"'\"\n    pattern: \"(.*)\"\n"),
		0644,
	))

	loader := &content.ContentLoader{
		OfficialDir:    officialDir,
		ProjectDir:     projectDir,
		ProjectTrusted: false,
	}
	packs, err := loader.LoadPacks(nil, "")
	require.NoError(t, err)

	handler := checkToolsHandler(Deps{
		Packs:          packs,
		ProjectTrusted: false,
	})
	res, err := handler(context.Background(), mcp.CallToolRequest{})
	require.NoError(t, err)
	require.False(t, res.IsError)

	_, statErr := os.Stat(sentinel)
	assert.True(t, os.IsNotExist(statErr), "untrusted project detect command must never execute")

	env := unmarshalEnvelope(t, res)
	assert.Equal(t, 0, env.Count, "untrusted project tool must not be executed or listed")
	assert.Contains(t, env.Hint, "Skipped 1 untrusted project-layer tool")
	assert.Contains(t, env.Hint, "sap-devs trust")
}
