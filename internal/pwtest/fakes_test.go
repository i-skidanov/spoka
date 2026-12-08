//go:build integration

package pwtest

import (
	"os"
	"path/filepath"
	"testing"
)

// fakePwDump puts first on PATH a pw-dump that prints stdout and exits 0.
func fakePwDump(t *testing.T, stdout string) {
	t.Helper()
	out := filepath.Join(t.TempDir(), "stdout")
	if err := os.WriteFile(out, []byte(stdout), 0o644); err != nil {
		t.Fatal(err)
	}
	fakePwDumpScript(t, "cat '"+out+"'\n")
}

// fakePwDumpScript puts first on PATH a pw-dump that runs the shell script.
func fakePwDumpScript(t *testing.T, script string) {
	t.Helper()
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "pw-dump"), []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}
