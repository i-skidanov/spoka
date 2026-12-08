package programs

import (
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// fakeProgram puts an executable shell script named name first on PATH.
// script runs with $D set to dir, a temp folder for its fixtures and records.
func fakeProgram(t *testing.T, name, script string) (dir string) {
	t.Helper()
	bin := t.TempDir()
	dir = t.TempDir()
	text := "#!/bin/sh\nD='" + dir + "'\n" + script
	if err := os.WriteFile(filepath.Join(bin, name), []byte(text), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return dir
}

// readPID reads a pid the fake recorded in dir/file and kills it at cleanup, so a failing test leaves nothing running.
func readPID(t *testing.T, dir, file string) int {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, file))
	if err != nil {
		t.Fatalf("fake did not record %s: %v", file, err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		t.Fatalf("bad pid in %s: %q", file, b)
	}
	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
	return pid
}

// running reports whether pid is a live process (a zombie has already exited).
func running(pid int) bool {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return false
	}
	s := string(b)
	i := strings.LastIndexByte(s, ')')
	return i < 0 || i+2 >= len(s) || s[i+2] != 'Z'
}

// fakePwDump is a pw-dump that records its argv, prints dir/stdout and dir/stderr and exits with code.
func fakePwDump(t *testing.T, stdout []byte, stderr string, code int) (dir string) {
	t.Helper()
	dir = fakeProgram(t, "pw-dump", `for a in "$@"; do printf '%s\n' "$a"; done > "$D/argv"
cat "$D/stdout"
cat "$D/stderr" >&2
exit `+strconv.Itoa(code)+"\n")
	if err := os.WriteFile(filepath.Join(dir, "stdout"), stdout, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "stderr"), []byte(stderr), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// fakeSystemctl is a systemctl that appends its argv as one line to dir/calls, prints stdout and stderr and exits with code.
func fakeSystemctl(t *testing.T, stdout, stderr string, code int) (dir string) {
	t.Helper()
	dir = fakeProgram(t, "systemctl", `printf '%s\n' "$*" >> "$D/calls"
cat "$D/stdout"
cat "$D/stderr" >&2
exit `+strconv.Itoa(code)+"\n")
	if err := os.WriteFile(filepath.Join(dir, "stdout"), []byte(stdout), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "stderr"), []byte(stderr), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// waitForFile waits up to 5 s for the fake to create path (it writes a temp file and renames it) and returns its content.
func waitForFile(t *testing.T, path string) []byte {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		if b, err := os.ReadFile(path); err == nil {
			return b
		}
		select {
		case <-deadline:
			t.Fatalf("%s did not appear within 5 s", path)
		default:
			runtime.Gosched()
		}
	}
}
