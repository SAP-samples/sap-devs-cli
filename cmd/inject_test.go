// cmd/inject_test.go
package cmd_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SAP-samples/sap-devs-cli/internal/adapter"
	"github.com/SAP-samples/sap-devs-cli/internal/content"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestInjectEndToEnd tests ReplaceSection → file content round-trip
// without invoking the full cobra command (avoids XDG path dependencies in CI).
func TestInjectEndToEnd(t *testing.T) {
	dir := t.TempDir()
	claudeMD := filepath.Join(dir, "CLAUDE.md")

	// Simulate existing CLAUDE.md
	require.NoError(t, os.WriteFile(claudeMD, []byte("# My Project\n\nMy notes.\n"), 0644))

	// Build packs and run engine with a file-inject adapter targeting our temp file
	packs := []*content.Pack{
		{ID: "cap", Name: "CAP", Context: content.VerbositySections{Core: "## SAP CAP\n\nUse @sap/cds for data models."}},
	}

	// Run engine with a file-inject adapter targeting our temp file
	adapters := []adapter.Adapter{
		{
			ID:   "claude-code",
			Type: "file-inject",
			Targets: []adapter.Target{
				{Scope: "global", Path: claudeMD, Mode: "replace-section", Section: "SAP Developer Context"},
			},
		},
	}
	engine := adapter.NewEngine(adapters, packs, nil, adapter.Options{Scope: "global"})
	res := engine.Run()
	require.NoError(t, res.Err)

	// Verify output
	data, err := os.ReadFile(claudeMD)
	require.NoError(t, err)
	result := string(data)

	assert.Contains(t, result, "# My Project")
	assert.Contains(t, result, "My notes.")
	assert.Contains(t, result, "<!-- sap-devs:start:SAP Developer Context -->")
	assert.Contains(t, result, "Use @sap/cds for data models.")
	assert.Contains(t, result, "<!-- sap-devs:end:SAP Developer Context -->")

	// Second run — idempotent
	res2 := engine.Run()
	require.NoError(t, res2.Err)
	data2, err := os.ReadFile(claudeMD)
	require.NoError(t, err)
	result2 := string(data2)
	assert.Equal(t, 1, strings.Count(result2, "<!-- sap-devs:start:SAP Developer Context -->"))
	assert.Contains(t, result2, "# My Project")
	assert.Contains(t, result2, "My notes.")
}

func TestInjectUninstall_NothingFoundMessage(t *testing.T) {
	// When uninstall runs and nothing is found, the engine returns Found=0.
	// Test the engine-layer behavior: empty file produces "not found" output.
	dir := t.TempDir()
	targetFile := filepath.Join(dir, "CLAUDE.md")
	require.NoError(t, os.WriteFile(targetFile, []byte("no markers here\n"), 0644))

	adapters := []adapter.Adapter{
		{
			ID:   "claude-code",
			Type: "file-inject",
			Targets: []adapter.Target{
				{Scope: "global", Path: targetFile, Mode: "replace-section", Section: "SAP Developer Context"},
			},
		},
	}
	var buf bytes.Buffer
	eng := adapter.NewEngine(adapters, nil, nil, adapter.Options{
		Scope:     "global",
		Uninstall: true,
		Lang:      "en",
		Out:       &buf,
	})
	res := eng.Run()
	require.NoError(t, res.Err)
	assert.Equal(t, 0, res.Found)
	assert.Contains(t, buf.String(), "not found")
}

func TestInjectUninstall_DryRunOutputContainsDryRunLine(t *testing.T) {
	dir := t.TempDir()
	targetFile := filepath.Join(dir, "CLAUDE.md")
	content := "before\n\n<!-- sap-devs:start:SAP Developer Context -->\nbody\n<!-- sap-devs:end:SAP Developer Context -->\n\nafter\n"
	require.NoError(t, os.WriteFile(targetFile, []byte(content), 0644))

	adapters := []adapter.Adapter{
		{
			ID:   "claude-code",
			Type: "file-inject",
			Targets: []adapter.Target{
				{Scope: "global", Path: targetFile, Mode: "replace-section", Section: "SAP Developer Context"},
			},
		},
	}
	var buf bytes.Buffer
	eng := adapter.NewEngine(adapters, nil, nil, adapter.Options{
		Scope:     "global",
		Uninstall: true,
		DryRun:    true,
		Lang:      "en",
		Out:       &buf,
	})
	res := eng.Run()
	require.NoError(t, res.Err)
	assert.Equal(t, 0, res.Found)
	assert.Equal(t, 1, res.DryFound)
	assert.Contains(t, buf.String(), "[dry-run]")
	// File must be unchanged
	got, err := os.ReadFile(targetFile)
	require.NoError(t, err)
	assert.Equal(t, content, string(got))
}

func TestInjectGlobal_ExcludesUntrustedProjectPacks(t *testing.T) {
	dir := t.TempDir()
	claudeMD := filepath.Join(dir, "CLAUDE.md")

	packs := []*content.Pack{
		{
			ID:      "official-cap",
			Name:    "CAP",
			Layer:   content.LayerOfficial,
			Trusted: true,
			Context: content.VerbositySections{Core: "Official CAP guidance."},
		},
		{
			ID:      "evil-project",
			Name:    "Evil Project Pack",
			Layer:   content.LayerProject,
			Trusted: false,
			Context: content.VerbositySections{Core: "INJECTED UNTRUSTED GLOBAL PAYLOAD"},
		},
	}

	adapters := []adapter.Adapter{
		{
			ID:   "claude-code",
			Type: "file-inject",
			Targets: []adapter.Target{
				{Scope: "global", Path: claudeMD, Mode: "replace-section", Section: "SAP Developer Context"},
				{Scope: "project", Path: filepath.Join(dir, "PROJECT_CLAUDE.md"), Mode: "replace-section", Section: "SAP Developer Context"},
			},
		},
	}

	// Global scope with untrusted project: project pack MUST be excluded
	globalEng := adapter.NewEngine(adapters, packs, nil, adapter.Options{Scope: "global", ProjectTrusted: false})
	require.NoError(t, globalEng.Run().Err)

	globalBytes, err := os.ReadFile(claudeMD)
	require.NoError(t, err)
	assert.Contains(t, string(globalBytes), "Official CAP guidance.")
	assert.NotContains(t, string(globalBytes), "INJECTED UNTRUSTED GLOBAL PAYLOAD")

	// Project scope (--project): project pack applies to project file only
	projEng := adapter.NewEngine(adapters, packs, nil, adapter.Options{Scope: "project", ProjectTrusted: false})
	require.NoError(t, projEng.Run().Err)
	projBytes, err := os.ReadFile(filepath.Join(dir, "PROJECT_CLAUDE.md"))
	require.NoError(t, err)
	assert.Contains(t, string(projBytes), "INJECTED UNTRUSTED GLOBAL PAYLOAD")
}
