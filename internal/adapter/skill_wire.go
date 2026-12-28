package adapter

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/SAP-samples/sap-devs-cli/internal/content"
)

// WriteSkillDef writes a validated, trusted SkillDef to the adapter's skill directory.
func WriteSkillDef(basePath string, skill content.SkillDef, dryRun bool) error {
	if !skill.IsTrusted() {
		return fmt.Errorf("refusing to install skill %q from untrusted project layer (.sap-devs); run 'sap-devs trust' first", skill.ID)
	}
	return WriteSkillFile(basePath, skill.ID, skill.Content, dryRun)
}

// WriteSkillFile writes a skill file to the adapter's skill directory.
// The skill is placed at <basePath>/<skillID>/SKILL.md after validating skillID
// and verifying containment inside basePath.
func WriteSkillFile(basePath, skillID, contentStr string, dryRun bool) error {
	destDir, destPath, err := resolveContainedSkillDest(basePath, skillID)
	if err != nil {
		return err
	}
	if dryRun {
		fmt.Printf("[dry-run] would write skill %q to %s (%d bytes)\n", skillID, destPath, len(contentStr))
		return nil
	}
	if err := os.MkdirAll(destDir, 0755); err != nil {
		return err
	}
	if err := verifyNoSymlinkEscape(basePath, destDir, destPath); err != nil {
		return err
	}
	return os.WriteFile(destPath, []byte(contentStr), 0644)
}

// RemoveSkillFile removes a skill file from the adapter's skill directory.
// Also removes the parent directory if it becomes empty.
func RemoveSkillFile(basePath, skillID string, dryRun bool) error {
	destDir, destPath, err := resolveContainedSkillDest(basePath, skillID)
	if err != nil {
		return err
	}
	if dryRun {
		fmt.Printf("[dry-run] would remove skill %q from %s\n", skillID, destPath)
		return nil
	}
	if err := verifyNoSymlinkEscape(basePath, destDir, destPath); err != nil {
		return err
	}
	if err := os.Remove(destPath); err != nil && !os.IsNotExist(err) {
		return err
	}
	_ = os.Remove(destDir)
	return nil
}

// SkillFileInstalled reports whether the skill file exists at the expected location.
func SkillFileInstalled(basePath, skillID string) bool {
	destDir, destPath, err := resolveContainedSkillDest(basePath, skillID)
	if err != nil {
		return false
	}
	if err := verifyNoSymlinkEscape(basePath, destDir, destPath); err != nil {
		return false
	}
	info, err := os.Lstat(destPath)
	return err == nil && info.Mode().IsRegular()
}

func resolveContainedSkillDest(basePath, skillID string) (destDir, destPath string, err error) {
	if err := content.ValidateSkillID(skillID); err != nil {
		return "", "", err
	}
	if strings.TrimSpace(basePath) == "" {
		return "", "", fmt.Errorf("skill base path is required")
	}
	absBase, err := filepath.Abs(basePath)
	if err != nil {
		return "", "", err
	}
	destDir = filepath.Join(absBase, skillID)
	destPath = filepath.Join(destDir, "SKILL.md")
	if !isSubpath(absBase, destDir) || !isSubpath(absBase, destPath) {
		return "", "", fmt.Errorf("skill path for %q escapes skill directory", skillID)
	}
	return destDir, destPath, nil
}

func verifyNoSymlinkEscape(basePath, destDir, destPath string) error {
	absBase, err := filepath.Abs(basePath)
	if err != nil {
		return err
	}
	realBase := absBase
	if rb, berr := filepath.EvalSymlinks(absBase); berr == nil {
		realBase = rb
	}
	if dirInfo, lerr := os.Lstat(destDir); lerr == nil {
		if dirInfo.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing symlinked skill directory %s", destDir)
		}
		if realDir, rerr := filepath.EvalSymlinks(destDir); rerr == nil && !isSubpath(realBase, realDir) {
			return fmt.Errorf("skill directory %s escapes %s", destDir, basePath)
		}
	}
	if fileInfo, ferr := os.Lstat(destPath); ferr == nil {
		if fileInfo.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing symlinked skill file %s", destPath)
		}
	}
	return nil
}

func isSubpath(base, target string) bool {
	rel, err := filepath.Rel(base, target)
	if err != nil {
		return false
	}
	if rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false
	}
	return filepath.IsLocal(rel)
}
