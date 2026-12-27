package cmd_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/SAP-samples/sap-devs-cli/cmd"
	"github.com/SAP-samples/sap-devs-cli/internal/trust"
	"github.com/SAP-samples/sap-devs-cli/internal/xdg"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTrustCmd_TrustListAndRevoke(t *testing.T) {
	cfgHome := t.TempDir()
	t.Setenv("HOME", cfgHome)
	t.Setenv("XDG_CONFIG_HOME", cfgHome)
	t.Setenv("APPDATA", cfgHome)
	t.Setenv("LOCALAPPDATA", cfgHome)

	paths, err := xdg.New()
	require.NoError(t, err)

	projDir := filepath.Join(t.TempDir(), "sample-repo")
	require.NoError(t, os.MkdirAll(projDir, 0755))

	root := cmd.RootCmd()

	// Trust directory
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs([]string{"trust", "--list=false", "--revoke=false", projDir})
	require.NoError(t, root.Execute())
	assert.Contains(t, out.String(), "Trusted project directory:")
	assert.True(t, trust.IsTrusted(paths.ConfigDir, projDir))

	// List trusted directories
	out.Reset()
	root.SetArgs([]string{"trust", "--list", "--revoke=false"})
	require.NoError(t, root.Execute())
	canon, _ := trust.Canonicalize(projDir)
	assert.Contains(t, out.String(), canon)

	// Revoke trust
	out.Reset()
	root.SetArgs([]string{"trust", "--list=false", "--revoke", projDir})
	require.NoError(t, root.Execute())
	assert.Contains(t, out.String(), "Revoked trust")
	assert.False(t, trust.IsTrusted(paths.ConfigDir, projDir))

	// Reset flags cleanly
	root.SetArgs([]string{"trust", "--list=false", "--revoke=false"})
}
