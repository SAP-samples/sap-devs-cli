package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFilterPlatformArgs(t *testing.T) {
	got := filterPlatformArgs([]string{"-psn_0_12345", "init"})
	if len(got) != 1 || got[0] != "init" {
		t.Fatalf("expected [init], got %v", got)
	}

	got = filterPlatformArgs([]string{"-psn_0_12345"})
	if len(got) != 0 {
		t.Fatalf("expected empty slice, got %v", got)
	}
}

func TestIsSameExecutable(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "sap-devs")
	if err := os.WriteFile(bin, []byte("binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(dir, "other")
	if err := os.WriteFile(other, []byte("other"), 0o755); err != nil {
		t.Fatal(err)
	}

	if !isSameExecutable(bin, bin) {
		t.Fatal("expected same path to be detected as same executable")
	}
	if isSameExecutable(bin, other) {
		t.Fatal("expected distinct files not to be detected as same executable")
	}
}
