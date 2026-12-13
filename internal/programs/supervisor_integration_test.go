//go:build integration

package programs_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"

	"github.com/i-skidanov/spoka/internal/config"
	"github.com/i-skidanov/spoka/internal/programs"
	"github.com/i-skidanov/spoka/internal/pwconf"
	"github.com/i-skidanov/spoka/internal/pwtest"
)

// writeConfig renders s with plugin into a temp spoka.conf and returns its path.
func writeConfig(t *testing.T, s config.Settings, plugin string) string {
	t.Helper()
	text, err := pwconf.Render(s, plugin)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "spoka.conf")
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// hasNode reports whether the real pw-dump lists a node named name.
func hasNode(t *testing.T, name string) bool {
	t.Helper()
	out, err := programs.Lister{Timeout: 5 * time.Second}.Dump()
	if err != nil {
		t.Fatal(err)
	}
	var objs []struct {
		Type string `json:"type"`
		Info struct {
			Props map[string]any `json:"props"`
		} `json:"info"`
	}
	if err := json.Unmarshal(out, &objs); err != nil {
		t.Fatal(err)
	}
	for _, o := range objs {
		if o.Type == "PipeWire:Interface:Node" && o.Info.Props["node.name"] == name {
			return true
		}
	}
	return false
}

// pipewirePids lists the processes in /proc whose argv is exactly `pipewire -c path`.
func pipewirePids(path string) []int {
	want := []byte("pipewire\x00-c\x00" + path + "\x00")
	dirs, _ := filepath.Glob("/proc/[0-9]*/cmdline")
	var pids []int
	for _, f := range dirs {
		b, err := os.ReadFile(f)
		if err != nil || !bytes.Equal(b, want) {
			continue
		}
		if pid, err := strconv.Atoi(filepath.Base(filepath.Dir(f))); err == nil {
			pids = append(pids, pid)
		}
	}
	return pids
}

// within polls cond every 100 ms and reports whether it held before d ran out.
func within(d time.Duration, cond func() bool) bool {
	deadline := time.After(d)
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for !cond() {
		select {
		case <-deadline:
			return cond()
		case <-tick.C:
		}
	}
	return true
}

func TestSupervisor_RealPipeWireFilter_AppearsRestartsAndStopsClean(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	s := config.Settings{AttenuationLimitDB: 100}
	s.Mic = pwtest.TestMic
	plugin := pwtest.Plugin(home)
	if err := pwtest.Ready(plugin); err != nil {
		t.Fatal(err)
	}
	remove, err := pwtest.AddTestMic()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = remove() })

	t.Run("runs, restarts after SIGKILL and stops on cancel", func(t *testing.T) {
		path := writeConfig(t, s, plugin)
		ctx, cancel := context.WithCancel(context.Background())
		var runErr error
		stopped := make(chan struct{})
		go func() { runErr = programs.Supervisor{Ctx: ctx}.Run(path); close(stopped) }()
		t.Cleanup(func() {
			cancel()
			select {
			case <-stopped:
			case <-time.After(10 * time.Second):
			}
			for _, pid := range pipewirePids(path) {
				_ = syscall.Kill(pid, syscall.SIGKILL)
			}
		})

		if !within(5*time.Second, func() bool { return hasNode(t, config.OwnNode) }) {
			t.Fatal("node spoka did not appear in pw-dump within 5 s")
		}

		pids := pipewirePids(path)
		if len(pids) != 1 {
			t.Fatalf("processes running `pipewire -c %s` = %v, want exactly one", path, pids)
		}
		if err := syscall.Kill(pids[0], syscall.SIGKILL); err != nil {
			t.Fatal(err)
		}
		back := within(3*time.Second, func() bool {
			now := pipewirePids(path)
			return len(now) == 1 && now[0] != pids[0] && hasNode(t, config.OwnNode)
		})
		if !back {
			t.Error("node spoka was not back in pw-dump within 3 s of killing the pipewire child")
		}

		cancel()
		select {
		case <-stopped:
			if runErr != nil {
				t.Errorf("Run after cancel = %q, want nil", runErr)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("Run did not return within 5 s of cancel")
		}
		gone := within(5*time.Second, func() bool {
			return !hasNode(t, config.OwnNode) && !hasNode(t, "spoka_in")
		})
		if !gone {
			t.Error("spoka or spoka_in still in pw-dump 5 s after cancel")
		}
		if left := pipewirePids(path); len(left) != 0 {
			t.Errorf("processes still running `pipewire -c %s` after Run returned: %v", path, left)
		}
	})

	t.Run("missing plugin makes the child fail", func(t *testing.T) {
		path := writeConfig(t, s, filepath.Join(t.TempDir(), "libdeep_filter_ladspa.so"))

		c, err := programs.Runner{Config: path}.Start()
		if err != nil {
			t.Fatalf("Start = %q, want nil", err)
		}
		t.Cleanup(func() { _ = c.Kill() })
		exited := make(chan error, 1)
		go func() { exited <- c.Wait() }()

		select {
		case err := <-exited:
			if err == nil {
				t.Error("Wait with a missing plugin = nil, want an error")
			}
		case <-time.After(5 * time.Second):
			t.Error("pipewire with a missing plugin did not exit within 5 s")
		}
		if hasNode(t, config.OwnNode) {
			t.Error("node spoka is in pw-dump with a missing plugin, want none")
		}
	})
}
