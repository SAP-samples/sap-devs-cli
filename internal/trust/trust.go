package trust

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
)

const storeFilename = "trusted-dirs.json"

// Entry represents a single trusted project directory record.
type Entry struct {
	Path      string    `json:"path"`
	TrustedAt time.Time `json:"trusted_at"`
}

type storeFile struct {
	Directories []Entry `json:"directories"`
}

func storePath(configDir string) string {
	return filepath.Join(configDir, storeFilename)
}

// Canonicalize resolves dir to a clean absolute path with symlinks evaluated when present.
// If dir points to a ".sap-devs" subdirectory, it normalizes to the parent project root.
func Canonicalize(dir string) (string, error) {
	if strings.TrimSpace(dir) == "" {
		return "", fmt.Errorf("directory path is required")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", fmt.Errorf("resolve path %q: %w", dir, err)
	}
	if filepath.Base(abs) == ".sap-devs" {
		abs = filepath.Dir(abs)
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		abs = filepath.Clean(real)
		if filepath.Base(abs) == ".sap-devs" {
			abs = filepath.Dir(abs)
		}
	} else if !os.IsNotExist(err) {
		return "", fmt.Errorf("resolve symlinks for %q: %w", abs, err)
	}
	return filepath.Clean(abs), nil
}

func samePath(a, b string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
	}
	return filepath.Clean(a) == filepath.Clean(b)
}

// Load reads all trusted project directory entries from <configDir>/trusted-dirs.json.
// Returns an empty slice when the store file does not yet exist.
func Load(configDir string) ([]Entry, error) {
	if strings.TrimSpace(configDir) == "" {
		return nil, nil
	}
	data, err := os.ReadFile(storePath(configDir))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read trusted directories: %w", err)
	}
	var sf storeFile
	if err := json.Unmarshal(data, &sf); err != nil {
		return nil, fmt.Errorf("parse trusted directories: %w", err)
	}
	return sf.Directories, nil
}

func save(configDir string, entries []Entry) error {
	if strings.TrimSpace(configDir) == "" {
		return fmt.Errorf("config directory is required")
	}
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].Path < entries[j].Path
	})
	sf := storeFile{Directories: entries}
	if sf.Directories == nil {
		sf.Directories = []Entry{}
	}
	data, err := json.MarshalIndent(sf, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(configDir, 0700); err != nil {
		return fmt.Errorf("create config directory: %w", err)
	}
	p := storePath(configDir)
	if err := os.WriteFile(p, append(data, '\n'), 0600); err != nil {
		return fmt.Errorf("write trusted directories: %w", err)
	}
	_ = os.Chmod(p, 0600)
	return nil
}

// Trust canonicalizes dir, verifies it is an existing directory, and persists it to
// <configDir>/trusted-dirs.json with mode 0600. Idempotent if already trusted.
func Trust(configDir, dir string) (string, error) {
	canon, err := Canonicalize(dir)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(canon)
	if err != nil {
		return "", fmt.Errorf("stat %q: %w", canon, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%q is not a directory", canon)
	}

	entries, err := Load(configDir)
	if err != nil {
		return "", err
	}
	for _, e := range entries {
		if samePath(e.Path, canon) {
			return e.Path, save(configDir, entries)
		}
	}
	entries = append(entries, Entry{
		Path:      canon,
		TrustedAt: time.Now().UTC().Truncate(time.Second),
	})
	if err := save(configDir, entries); err != nil {
		return "", err
	}
	return canon, nil
}

// Revoke removes dir from <configDir>/trusted-dirs.json. Returns the canonical path and
// whether an entry was removed.
func Revoke(configDir, dir string) (string, bool, error) {
	canon, err := Canonicalize(dir)
	if err != nil {
		return "", false, err
	}
	entries, err := Load(configDir)
	if err != nil {
		return "", false, err
	}
	filtered := make([]Entry, 0, len(entries))
	removed := false
	for _, e := range entries {
		if samePath(e.Path, canon) {
			removed = true
			continue
		}
		filtered = append(filtered, e)
	}
	if removed {
		if err := save(configDir, filtered); err != nil {
			return "", false, err
		}
	}
	return canon, removed, nil
}

// IsTrusted reports whether dir (or its parent project root when dir ends in .sap-devs)
// is explicitly listed in <configDir>/trusted-dirs.json.
func IsTrusted(configDir, dir string) bool {
	if strings.TrimSpace(configDir) == "" || strings.TrimSpace(dir) == "" {
		return false
	}
	canon, err := Canonicalize(dir)
	if err != nil {
		return false
	}
	entries, err := Load(configDir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if ec, cerr := Canonicalize(e.Path); cerr == nil && samePath(ec, canon) {
			return true
		}
		if samePath(e.Path, canon) {
			return true
		}
	}
	return false
}
