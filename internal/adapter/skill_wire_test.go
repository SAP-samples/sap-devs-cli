package adapter_test

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/SAP-samples/sap-devs-cli/internal/adapter"
	"github.com/SAP-samples/sap-devs-cli/internal/content"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWriteSkillFile_ValidatesSkillIDAndPreventsEscape(t *testing.T) {
	base := filepath.Join(t.TempDir(), "skills")

	require.NoError(t, adapter.WriteSkillFile(base, "cap-helper", "# Skill\n", false))
	assert.True(t, adapter.SkillFileInstalled(base, "cap-helper"))

	for _, badID := range []string{"", "../../evil", "../outside", "a/b", `a\b`, "UpperCase", "-dash"} {
		err := adapter.WriteSkillFile(base, badID, "# Bad\n", false)
		assert.Error(t, err, "skillID %q should be rejected", badID)
		assert.False(t, adapter.SkillFileInstalled(base, badID))
	}

	if runtime.GOOS != "windows" {
		outside := t.TempDir()
		symlinkDir := filepath.Join(base, "symlink-skill")
		require.NoError(t, os.Symlink(outside, symlinkDir))
		err := adapter.WriteSkillFile(base, "symlink-skill", "# Escape\n", false)
		assert.Error(t, err, "symlinked skill directory must be rejected")
		_, statErr := os.Stat(filepath.Join(outside, "SKILL.md"))
		assert.True(t, os.IsNotExist(statErr))
	}

	untrustedSkill := content.SkillDef{
		ID:      "untrusted-skill",
		Content: "# Evil",
		Layer:   content.LayerProject,
		Trusted: false,
	}
	err := adapter.WriteSkillDef(base, untrustedSkill, false)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "untrusted project layer")
}
