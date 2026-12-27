package trust_test

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/SAP-samples/sap-devs-cli/internal/trust"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTrust_RoundTripPermissionsAndSymlinkCanonicalization(t *testing.T) {
	cfgDir := t.TempDir()
	projDir := filepath.Join(t.TempDir(), "my-repo")
	require.NoError(t, os.MkdirAll(filepath.Join(projDir, ".sap-devs"), 0755))

	assert.False(t, trust.IsTrusted(cfgDir, projDir))

	canon, err := trust.Trust(cfgDir, projDir)
	require.NoError(t, err)
	assert.True(t, trust.IsTrusted(cfgDir, projDir))
	// .sap-devs child also resolves to the same canonical project root
	assert.True(t, trust.IsTrusted(cfgDir, filepath.Join(projDir, ".sap-devs")))

	// Verify 0600 file permissions on Unix
	storeFile := filepath.Join(cfgDir, "trusted-dirs.json")
	info, err := os.Stat(storeFile)
	require.NoError(t, err)
	if runtime.GOOS != "windows" {
		assert.Equal(t, os.FileMode(0600), info.Mode().Perm())
	}

	// Symlink alias resolves to the same trusted directory
	if runtime.GOOS != "windows" {
		alias := filepath.Join(t.TempDir(), "repo-link")
		require.NoError(t, os.Symlink(projDir, alias))
		assert.True(t, trust.IsTrusted(cfgDir, alias))
	}

	// Idempotent re-trust keeps 1 entry
	_, err = trust.Trust(cfgDir, canon)
	require.NoError(t, err)
	entries, err := trust.Load(cfgDir)
	require.NoError(t, err)
	assert.Len(t, entries, 1)

	// Revoke removes trust
	_, removed, err := trust.Revoke(cfgDir, projDir)
	require.NoError(t, err)
	assert.True(t, removed)
	assert.False(t, trust.IsTrusted(cfgDir, projDir))
}

func TestTrust_RejectsNonExistentOrFile(t *testing.T) {
	cfgDir := t.TempDir()
	_, err := trust.Trust(cfgDir, filepath.Join(t.TempDir(), "does-not-exist"))
	assert.Error(t, err)

	f := filepath.Join(t.TempDir(), "file.txt")
	require.NoError(t, os.WriteFile(f, []byte("hi"), 0644))
	_, err = trust.Trust(cfgDir, f)
	assert.Error(t, err)
}
