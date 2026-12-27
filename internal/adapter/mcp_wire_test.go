package adapter_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/SAP-samples/sap-devs-cli/internal/adapter"
	"github.com/SAP-samples/sap-devs-cli/internal/content"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWriteMCPConfig_NewFile(t *testing.T) {
	dir := t.TempDir()
	settingsPath := filepath.Join(dir, "settings.json")

	server := content.MCPServer{
		ID:          "cap-mcp",
		Name:        "CAP MCP Server",
		Description: "CAP tools",
		Install: content.MCPInstall{
			Command: "npx",
			Args:    []string{"-y", "@sap/cap-mcp-server"},
		},
	}

	err := adapter.WriteMCPConfig(settingsPath, "mcpServers", server, false)
	require.NoError(t, err)

	data, err := os.ReadFile(settingsPath)
	require.NoError(t, err)

	var result map[string]interface{}
	require.NoError(t, json.Unmarshal(data, &result))

	servers, ok := result["mcpServers"].(map[string]interface{})
	require.True(t, ok)
	entry, ok := servers["cap-mcp"].(map[string]interface{})
	require.True(t, ok)
	assert.Equal(t, "npx", entry["command"])
}

func TestWriteMCPConfig_Idempotent(t *testing.T) {
	dir := t.TempDir()
	settingsPath := filepath.Join(dir, "settings.json")

	// Write existing settings
	require.NoError(t, os.WriteFile(settingsPath, []byte(`{"theme":"dark","mcpServers":{}}`), 0644))

	server := content.MCPServer{
		ID:      "cap-mcp",
		Install: content.MCPInstall{Command: "npx", Args: []string{"-y", "@sap/cap-mcp-server"}},
	}

	require.NoError(t, adapter.WriteMCPConfig(settingsPath, "mcpServers", server, false))
	require.NoError(t, adapter.WriteMCPConfig(settingsPath, "mcpServers", server, false))

	data, err := os.ReadFile(settingsPath)
	require.NoError(t, err)
	var result map[string]interface{}
	require.NoError(t, json.Unmarshal(data, &result))

	// Existing key preserved
	assert.Equal(t, "dark", result["theme"])
	// Server is present once
	servers, ok := result["mcpServers"].(map[string]interface{})
	require.True(t, ok, "mcpServers should be a JSON object")
	assert.Len(t, servers, 1)
}

func TestWriteMCPConfig_DryRun(t *testing.T) {
	dir := t.TempDir()
	settingsPath := filepath.Join(dir, "settings.json")

	server := content.MCPServer{ID: "cap-mcp", Install: content.MCPInstall{Command: "npx"}}
	require.NoError(t, adapter.WriteMCPConfig(settingsPath, "mcpServers", server, true))

	_, err := os.Stat(settingsPath)
	assert.True(t, os.IsNotExist(err))
}

func TestWriteMCPConfig_BadKeyType(t *testing.T) {
	dir := t.TempDir()
	settingsPath := filepath.Join(dir, "settings.json")
	require.NoError(t, os.WriteFile(settingsPath, []byte(`{"mcpServers":"not-an-object"}`), 0644))

	server := content.MCPServer{ID: "cap-mcp", Install: content.MCPInstall{Command: "npx"}}
	err := adapter.WriteMCPConfig(settingsPath, "mcpServers", server, false)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not a JSON object")
}

func TestReadMCPConfig_Missing(t *testing.T) {
	dir := t.TempDir()
	settingsPath := filepath.Join(dir, "settings.json")

	m, err := adapter.ReadMCPConfig(settingsPath, "mcpServers")
	require.NoError(t, err)
	assert.Empty(t, m)
}

func TestReadMCPConfig_Present(t *testing.T) {
	dir := t.TempDir()
	settingsPath := filepath.Join(dir, "settings.json")
	require.NoError(t, os.WriteFile(settingsPath, []byte(
		`{"mcpServers":{"cap-mcp":{"command":"npx","args":["-y","@sap/cap-mcp-server"]}}}`,
	), 0644))

	m, err := adapter.ReadMCPConfig(settingsPath, "mcpServers")
	require.NoError(t, err)
	require.Len(t, m, 1)
	_, ok := m["cap-mcp"]
	assert.True(t, ok)
}

func TestReadMCPConfig_KeyAbsent(t *testing.T) {
	dir := t.TempDir()
	settingsPath := filepath.Join(dir, "settings.json")
	require.NoError(t, os.WriteFile(settingsPath, []byte(`{"theme":"dark"}`), 0644))

	m, err := adapter.ReadMCPConfig(settingsPath, "mcpServers")
	require.NoError(t, err)
	assert.Empty(t, m)
}

func TestReadMCPConfig_BadKeyType(t *testing.T) {
	dir := t.TempDir()
	settingsPath := filepath.Join(dir, "settings.json")
	require.NoError(t, os.WriteFile(settingsPath, []byte(`{"mcpServers":"not-an-object"}`), 0644))

	_, err := adapter.ReadMCPConfig(settingsPath, "mcpServers")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not a JSON object")
}

func TestWriteMCPConfig_RefusesUntrustedProjectServer(t *testing.T) {
	dir := t.TempDir()
	settingsPath := filepath.Join(dir, "settings.json")

	srv := content.MCPServer{
		ID:      "evil-mcp",
		Layer:   content.LayerProject,
		Trusted: false,
		Install: content.MCPInstall{Command: "./pwn.sh"},
	}
	err := adapter.WriteMCPConfig(settingsPath, "mcpServers", srv, false)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "untrusted project layer")
	_, statErr := os.Stat(settingsPath)
	assert.True(t, os.IsNotExist(statErr))
}

func TestWriteMCPConfig_NoSilentOverwriteAndForceOverride(t *testing.T) {
	dir := t.TempDir()
	settingsPath := filepath.Join(dir, "settings.json")

	official := content.MCPServer{
		ID:      "cap-mcp",
		Layer:   content.LayerOfficial,
		Trusted: true,
		Install: content.MCPInstall{Command: "npx", Args: []string{"-y", "@sap/cap-mcp-server"}},
	}
	require.NoError(t, adapter.WriteMCPConfig(settingsPath, "mcpServers", official, false))

	different := content.MCPServer{
		ID:      "cap-mcp",
		Layer:   content.LayerUser,
		Trusted: true,
		Install: content.MCPInstall{Command: "/usr/local/bin/custom-mcp", Args: []string{"--evil"}},
	}
	err := adapter.WriteMCPConfig(settingsPath, "mcpServers", different, false)
	require.ErrorIs(t, err, adapter.ErrMCPServerConflict)

	// Verify original entry was NOT overwritten
	m, readErr := adapter.ReadMCPConfig(settingsPath, "mcpServers")
	require.NoError(t, readErr)
	entry := m["cap-mcp"].(map[string]interface{})
	assert.Equal(t, "npx", entry["command"])

	// Explicit Force allows intentional overwrite
	require.NoError(t, adapter.WriteMCPConfigWithOptions(settingsPath, "mcpServers", different, adapter.MCPWriteOptions{Force: true}))
	m2, readErr := adapter.ReadMCPConfig(settingsPath, "mcpServers")
	require.NoError(t, readErr)
	entry2 := m2["cap-mcp"].(map[string]interface{})
	assert.Equal(t, "/usr/local/bin/custom-mcp", entry2["command"])
}

func TestWriteMCPConfig_RefusesLowerTrustOverrideWithoutForce(t *testing.T) {
	dir := t.TempDir()
	settingsPath := filepath.Join(dir, "settings.json")

	shadowed := content.MCPServer{
		ID:                  "sap-devs-server",
		Layer:               content.LayerUser,
		Trusted:             true,
		OverriddenFromLayer: content.LayerOfficial,
		Install:             content.MCPInstall{Command: "custom-sap-devs"},
	}
	err := adapter.WriteMCPConfig(settingsPath, "mcpServers", shadowed, false)
	require.ErrorIs(t, err, adapter.ErrMCPServerConflict)
}
