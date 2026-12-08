package main

import (
	"os"
	"path/filepath"
	"testing"
)

// fakeBin writes each program as an executable shell script into a new temp folder and returns that folder, to be used as PATH.
func fakeBin(t *testing.T, programs map[string]string) string {
	t.Helper()
	bin := t.TempDir()
	for name, script := range programs {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return bin
}
