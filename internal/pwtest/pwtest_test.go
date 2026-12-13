//go:build integration

package pwtest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// pwNodes returns a pw-dump array of nodes with the given names.
func pwNodes(names ...string) string {
	var objs []string
	for _, n := range names {
		objs = append(objs, `{"type": "PipeWire:Interface:Node", "info": {"props": {"media.class": "Audio/Source", "node.name": "`+n+`"}}}`)
	}
	return "[" + strings.Join(objs, ",") + "]"
}

// countNodes counts the nodes named name in the real pw-dump output.
func countNodes(t *testing.T, name string) int {
	t.Helper()
	names, err := nodeNames()
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, got := range names {
		if got == name {
			n++
		}
	}
	return n
}

// plugin returns the path of an existing empty plugin file.
func plugin(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "libdeep_filter_ladspa.so")
	if err := os.WriteFile(p, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// addTestMic adds the test mic and destroys it when the test ends.
func addTestMic(t *testing.T) (remove func() error) {
	t.Helper()
	remove, err := AddTestMic()
	if err != nil {
		t.Fatalf("AddTestMic: %v", err)
	}
	t.Cleanup(func() { _ = remove() })
	return remove
}

func errText(err error) string {
	if err == nil {
		return "<nil>"
	}
	return err.Error()
}

func TestReady_RealPipeWireAndPluginPresent_ReturnsNil(t *testing.T) {
	p := plugin(t)

	if err := Ready(p); err != nil {
		t.Errorf("Ready(%q) = %q, want nil", p, err)
	}
}

func TestReady_PwDumpFails_ReportsPipeWireNotReachableWithItsError(t *testing.T) {
	const stderr = "Error: failed to connect: Host is down"
	fakePwDumpScript(t, "echo '"+stderr+"' >&2\nexit 1\n")

	got := errText(Ready(plugin(t)))

	if want := "PipeWire is not reachable: pw-dump: exit status 1: " + stderr; got != want {
		t.Errorf("Ready = %q, want %q", got, want)
	}
}

func TestReady_SpokaNodeRunning_ReportsSpokaAlreadyRunning(t *testing.T) {
	fakePwDump(t, pwNodes("alsa_input.a", "spoka"))

	got := errText(Ready(plugin(t)))

	if want := "a spoka node is already running; stop it with spoka stop"; got != want {
		t.Errorf("Ready = %q, want %q", got, want)
	}
}

func TestReady_PluginMissing_ReportsPluginPath(t *testing.T) {
	fakePwDump(t, pwNodes("alsa_input.a")) // a running Spoka on this machine must not change the answer
	missing := filepath.Join(t.TempDir(), "libdeep_filter_ladspa.so")

	got := errText(Ready(missing))

	if want := "DeepFilterNet3 plugin not found at " + missing; got != want {
		t.Errorf("Ready = %q, want %q", got, want)
	}
}

func TestReady_PluginMissingFromModelDir_ReportsModelDirPath(t *testing.T) {
	data, home := t.TempDir(), t.TempDir()
	for _, tc := range []struct{ name, xdg, dir string }{
		{"XDG_DATA_HOME set", data, data},
		{"XDG_DATA_HOME empty", "", filepath.Join(home, ".local", "share")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fakePwDump(t, pwNodes("alsa_input.a")) // a running Spoka on this machine must not change the answer
			t.Setenv("XDG_DATA_HOME", tc.xdg)

			got := errText(Ready(Plugin(home)))

			want := "DeepFilterNet3 plugin not found at " + filepath.Join(tc.dir, "spoka", "models", "dfn3", "libdeep_filter_ladspa.so")
			if got != want {
				t.Errorf("Ready(Plugin(%q)) = %q, want %q", home, got, want)
			}
		})
	}
}

func TestLeftovers_TestNodesInPwDump_ReportsTheirNamesJoined(t *testing.T) {
	fakePwDump(t, pwNodes("alsa_input.a", "spoka", "spoka_in", "spoka_test_mic"))

	got := errText(Leftovers())

	if want := "leftover nodes after integration tests: spoka, spoka_in, spoka_test_mic"; got != want {
		t.Errorf("Leftovers = %q, want %q", got, want)
	}
}

func TestLeftovers_TestMicNeverRemoved_ReportsTestMic(t *testing.T) {
	addTestMic(t) // its remove is not called before Leftovers, as after a crash

	got := errText(Leftovers())

	if want := "leftover nodes after integration tests: spoka_test_mic"; got != want {
		t.Errorf("Leftovers = %q, want %q", got, want)
	}
}

func TestAddTestMic_TestMicLeftByCrashedRun_ReplacesItWithOne(t *testing.T) {
	addTestMic(t) // the crashed run

	addTestMic(t)

	if n := countNodes(t, TestMic); n != 1 {
		t.Errorf("pw-dump lists %d %s nodes after setup, want 1", n, TestMic)
	}
}

func TestAddTestMic_Remove_LeavesNoLeftovers(t *testing.T) {
	remove := addTestMic(t)

	if err := remove(); err != nil {
		t.Errorf("remove = %q, want nil", err)
	}
	if err := Leftovers(); err != nil {
		t.Errorf("Leftovers after remove = %q, want nil", err)
	}
}
