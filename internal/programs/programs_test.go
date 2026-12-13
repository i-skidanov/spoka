package programs

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/i-skidanov/spoka/internal/supervise"
)

// errString returns err's text, or "" for a nil error.
func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func TestLister_Dump_ReturnsStdoutOrExactErrorAndLeavesNoProcess(t *testing.T) {
	mib := make([]byte, 1<<20) // more than a pipe buffer
	for i := range mib {
		mib[i] = byte(i % 251)
	}
	fixture := []byte(`[{"id":30,"type":"PipeWire:Interface:Node","info":{"props":{"node.name":"alsa_input.a"}}}]` + "\n")

	t.Run("output", func(t *testing.T) {
		cases := []struct {
			name    string
			stdout  []byte
			stderr  string
			code    int
			want    []byte
			wantErr string
		}{
			{name: "empty", stdout: []byte{}, want: []byte{}},
			{name: "fixture", stdout: fixture, want: fixture},
			{name: "stderr noise on exit 0", stdout: []byte("[]\n"), stderr: "warning: slow\n", want: []byte("[]\n")},
			{name: "1 MiB", stdout: mib, want: mib},
			{name: "exit 1 with stderr", stdout: []byte("["), stderr: "connection refused\n", code: 1,
				want: nil, wantErr: "pw-dump: exit status 1: connection refused"},
			{name: "exit 1 with whitespace-only stderr", stderr: "\n", code: 1,
				want: nil, wantErr: "pw-dump: exit status 1"},
			{name: "exit 1 with two stderr lines", stderr: "line one\nline two\n", code: 1,
				want: nil, wantErr: "pw-dump: exit status 1: line one\nline two"},
		}
		for _, tt := range cases {
			t.Run(tt.name, func(t *testing.T) {
				dir := fakePwDump(t, tt.stdout, tt.stderr, tt.code)

				got, err := Lister{Timeout: 5 * time.Second}.Dump()

				if errString(err) != tt.wantErr {
					t.Errorf("error = %q, want %q", errString(err), tt.wantErr)
				}
				if !bytes.Equal(got, tt.want) || (tt.want == nil && got != nil) { // a failed run gives nil, not partial output
					t.Errorf("output = %d bytes (nil %v), want %d bytes (nil %v)", len(got), got == nil, len(tt.want), tt.want == nil)
				}
				argv, err := os.ReadFile(filepath.Join(dir, "argv"))
				if err != nil {
					t.Fatal(err)
				}
				if string(argv) != "" {
					t.Errorf("argv = %q, want none", argv)
				}
			})
		}
	})

	t.Run("missing binary", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir())

		got, err := Lister{Timeout: 5 * time.Second}.Dump()

		const want = `pw-dump: exec: "pw-dump": executable file not found in $PATH`
		if errString(err) != want || got != nil {
			t.Errorf("Dump() = %q, %q; want nil, %q", got, errString(err), want)
		}
	})

	hung := []struct {
		name   string
		script string
		pids   []string
	}{
		{name: "never exits", script: "echo $$ > \"$D/fake.pid\"\nexec sleep 60\n", pids: []string{"fake.pid"}},
		{name: "background child holds stdout", script: "echo $$ > \"$D/fake.pid\"\nsleep 60 &\necho $! > \"$D/child.pid\"\nexec sleep 60\n",
			pids: []string{"fake.pid", "child.pid"}},
	}
	for _, tt := range hung {
		t.Run("hung/"+tt.name, func(t *testing.T) {
			dir := fakeProgram(t, "pw-dump", tt.script)
			deadline := time.After(500 * time.Millisecond)
			type result struct {
				out []byte
				err error
			}
			done := make(chan result, 1)

			go func() {
				out, err := Lister{Timeout: 100 * time.Millisecond}.Dump()
				done <- result{out, err}
			}()

			var r result
			select {
			case r = <-done:
			case <-deadline:
				for _, f := range tt.pids {
					readPID(t, dir, f) // kill at cleanup
				}
				t.Fatal("Dump did not return within 0.5 s")
			}
			const want = "pw-dump: no answer within 100ms"
			if errString(r.err) != want || r.out != nil {
				t.Errorf("Dump() = %q, %q; want nil, %q", r.out, errString(r.err), want)
			}
			for _, f := range tt.pids {
				pid := readPID(t, dir, f)
				for running(pid) {
					select {
					case <-deadline:
						t.Fatalf("%s (pid %d) is still running after Dump returned", f, pid)
					default:
						runtime.Gosched()
					}
				}
			}
		})
	}
}

func TestService_Commands_RunExactArgvAndReportStateOrExactError(t *testing.T) {
	type method struct {
		name string
		argv string
		call func(Service) (bool, error) // the bool is IsActive's result; false for the others
	}
	isActive := method{"IsActive", "--user is-active spoka", func(s Service) (bool, error) { return s.IsActive() }}
	enable := method{"EnableNow", "--user enable --now spoka", func(s Service) (bool, error) { return false, s.EnableNow() }}
	disable := method{"DisableNow", "--user disable --now spoka", func(s Service) (bool, error) { return false, s.DisableNow() }}
	restart := method{"Restart", "--user restart spoka", func(s Service) (bool, error) { return false, s.Restart() }}
	all := []method{isActive, enable, disable, restart}

	t.Run("exit", func(t *testing.T) {
		cases := []struct {
			m          method
			stdout     string
			stderr     string
			code       int
			wantActive bool
			wantErr    string
		}{
			{m: isActive, stdout: "active\n", code: 0, wantActive: true}, // state outcomes: TestServiceIsActive_*
			{m: enable, code: 0},
			{m: enable, stderr: "Unit spoka.service not found.\n", code: 1, wantErr: "systemctl --user enable --now spoka: exit status 1: Unit spoka.service not found."},
			{m: enable, code: 3, wantErr: "systemctl --user enable --now spoka: exit status 3"},
			{m: disable, code: 0},
			{m: disable, stderr: "Failed to connect to bus\n", code: 1, wantErr: "systemctl --user disable --now spoka: exit status 1: Failed to connect to bus"},
			{m: disable, code: 3, wantErr: "systemctl --user disable --now spoka: exit status 3"},
			{m: restart, code: 0},
			{m: restart, stderr: "Job failed\n", code: 1, wantErr: "systemctl --user restart spoka: exit status 1: Job failed"},
			{m: restart, code: 3, wantErr: "systemctl --user restart spoka: exit status 3"},
		}
		for _, tt := range cases {
			t.Run(tt.m.name+"/"+strconv.Itoa(tt.code), func(t *testing.T) {
				dir := fakeSystemctl(t, tt.stdout, tt.stderr, tt.code)

				active, err := tt.m.call(Service{Timeout: 5 * time.Second})

				if active != tt.wantActive || errString(err) != tt.wantErr {
					t.Errorf("%s() = %v, %q; want %v, %q", tt.m.name, active, errString(err), tt.wantActive, tt.wantErr)
				}
				calls, err := os.ReadFile(filepath.Join(dir, "calls"))
				if err != nil {
					t.Fatal(err)
				}
				if want := tt.m.argv + "\n"; string(calls) != want {
					t.Errorf("calls = %q, want %q", calls, want)
				}
			})
		}
	})

	for _, m := range all {
		t.Run("missing binary/"+m.name, func(t *testing.T) {
			t.Setenv("PATH", t.TempDir())

			active, err := m.call(Service{Timeout: 5 * time.Second})

			want := "systemctl " + m.argv + `: exec: "systemctl": executable file not found in $PATH`
			if active || errString(err) != want {
				t.Errorf("%s() = %v, %q; want false, %q", m.name, active, errString(err), want)
			}
		})
	}

	for _, m := range all {
		t.Run("hung/"+m.name, func(t *testing.T) {
			dir := fakeProgram(t, "systemctl", "echo $$ > \"$D/fake.pid\"\nexec sleep 60\n")
			deadline := time.After(500 * time.Millisecond)
			type result struct {
				active bool
				err    error
			}
			done := make(chan result, 1)

			go func() {
				active, err := m.call(Service{Timeout: 100 * time.Millisecond})
				done <- result{active, err}
			}()

			var r result
			select {
			case r = <-done:
			case <-deadline:
				readPID(t, dir, "fake.pid") // kill at cleanup
				t.Fatalf("%s did not return within 0.5 s", m.name)
			}
			want := "systemctl " + m.argv + ": no answer within 100ms"
			if r.active || errString(r.err) != want {
				t.Errorf("%s() = %v, %q; want false, %q", m.name, r.active, errString(r.err), want)
			}
			readPID(t, dir, "fake.pid")
		})
	}
}

func TestServiceIsActive_PrintedState_DecidesOnOrOffWhateverExitCode(t *testing.T) {
	cases := []struct {
		stdout     string
		code       int
		wantActive bool
	}{
		{stdout: "active\n", code: 0, wantActive: true},
		{stdout: "activating\n", code: 3, wantActive: true},
		{stdout: "reloading\n", code: 0, wantActive: true},
		{stdout: "reloading\n", code: 3, wantActive: true},
		{stdout: "inactive\n", code: 0, wantActive: false},
		{stdout: "inactive\n", code: 3, wantActive: false},
		{stdout: "inactive\n", code: 4, wantActive: false}, // systemd 255, unit not installed yet
		{stdout: "failed\n", code: 3, wantActive: false},
		{stdout: "deactivating\n", code: 3, wantActive: false},
		{stdout: "maintenance\n", code: 4, wantActive: false},
	}
	for _, tt := range cases {
		t.Run(strings.TrimSpace(tt.stdout)+" exit "+strconv.Itoa(tt.code), func(t *testing.T) {
			fakeSystemctl(t, tt.stdout, "", tt.code)

			active, err := Service{Timeout: 5 * time.Second}.IsActive()

			if active != tt.wantActive || err != nil {
				t.Errorf("IsActive() = %v, %q; want %v, \"\"", active, errString(err), tt.wantActive)
			}
		})
	}
}

func TestServiceIsActive_EmptyStdoutNonZeroExit_ReturnsExitError(t *testing.T) {
	cases := []struct {
		name    string
		stderr  string
		code    int
		wantErr string
	}{
		{name: "exit 1", code: 1, wantErr: "systemctl --user is-active spoka: exit status 1"},
		{name: "exit 3", code: 3, wantErr: "systemctl --user is-active spoka: exit status 3"},
		{name: "exit 4 with stderr", stderr: "Failed to connect to bus\n", code: 4,
			wantErr: "systemctl --user is-active spoka: exit status 4: Failed to connect to bus"},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			fakeSystemctl(t, "", tt.stderr, tt.code)

			active, err := Service{Timeout: 5 * time.Second}.IsActive()

			if active || errString(err) != tt.wantErr {
				t.Errorf("IsActive() = %v, %q; want false, %q", active, errString(err), tt.wantErr)
			}
		})
	}
}

func TestServiceIsActive_StateWithStderrWarningNonZeroExit_StateDecidesWithoutError(t *testing.T) {
	const warning = "Warning: unit file changed on disk\n"
	cases := []struct {
		name       string
		stdout     string
		code       int
		wantActive bool
	}{
		{name: "inactive exit 3 is off", stdout: "inactive\n", code: 3, wantActive: false},
		{name: "active exit 1 is on", stdout: "active\n", code: 1, wantActive: true},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			fakeSystemctl(t, tt.stdout, warning, tt.code)

			active, err := Service{Timeout: 5 * time.Second}.IsActive()

			if active != tt.wantActive || err != nil {
				t.Errorf("IsActive() = %v, %q; want %v, \"\"", active, errString(err), tt.wantActive)
			}
		})
	}
}

func TestUnits_Install_WritesExactUnitThenReloadsOrReturnsExactError(t *testing.T) {
	unit := func(execStart string) string {
		return "[Unit]\nDescription=Spoka noise suppression\n\n[Service]\n" + execStart +
			"\nRestart=on-failure\n\n[Install]\nWantedBy=default.target\n"
	}
	unitPath := func(home string) string { return filepath.Join(home, ".config", "systemd", "user", "spoka.service") }

	t.Run("unit text", func(t *testing.T) {
		cases := []struct {
			binary    string
			execStart string
		}{
			{"/opt/spoka/bin/spoka", `ExecStart="/opt/spoka/bin/spoka" serve`},
			{"/opt/my apps/spoka", `ExecStart="/opt/my apps/spoka" serve`},
			{"/opt/100%/spoka", `ExecStart="/opt/100%%/spoka" serve`},
			{"/opt/$HOME/spoka", `ExecStart="/opt/$$HOME/spoka" serve`},
			{`/opt/a\b/spoka`, `ExecStart="/opt/a\\b/spoka" serve`},
			{`/opt/a"b/spoka`, `ExecStart="/opt/a\"b/spoka" serve`},
		}
		for _, tt := range cases {
			t.Run(tt.binary, func(t *testing.T) {
				dir := fakeSystemctl(t, "", "", 0)
				home := t.TempDir() // no .config yet

				err := Units{Home: home, Binary: tt.binary, Timeout: 5 * time.Second}.Install()

				if err != nil {
					t.Fatalf("Install() = %q, want nil", errString(err))
				}
				got, err := os.ReadFile(unitPath(home))
				if err != nil {
					t.Fatal(err)
				}
				if want := unit(tt.execStart); string(got) != want {
					t.Errorf("unit = %q, want %q", got, want)
				}
				calls, err := os.ReadFile(filepath.Join(dir, "calls"))
				if err != nil {
					t.Fatal(err)
				}
				if string(calls) != "--user daemon-reload\n" {
					t.Errorf("calls = %q, want %q", calls, "--user daemon-reload\n")
				}
			})
		}
	})

	t.Run("replaces stale unit", func(t *testing.T) {
		fakeSystemctl(t, "", "", 0)
		home := t.TempDir()
		if err := os.MkdirAll(filepath.Dir(unitPath(home)), 0o755); err != nil {
			t.Fatal(err)
		}
		stale := unit(`ExecStart="/a/much/longer/and/different/path/to/an/old/spoka/binary" serve --verbose`)
		if err := os.WriteFile(unitPath(home), []byte(stale), 0o644); err != nil {
			t.Fatal(err)
		}

		err := Units{Home: home, Binary: "/opt/spoka/bin/spoka", Timeout: 5 * time.Second}.Install()

		got, rerr := os.ReadFile(unitPath(home))
		if rerr != nil {
			t.Fatal(rerr)
		}
		if want := unit(`ExecStart="/opt/spoka/bin/spoka" serve`); err != nil || string(got) != want {
			t.Errorf("Install() = %q, unit = %q; want nil, %q", errString(err), got, want)
		}
	})

	reloadFailures := []struct {
		name    string
		setup   func(t *testing.T)
		wantErr string
	}{
		{name: "exit 1", setup: func(t *testing.T) { fakeSystemctl(t, "", "Failed to connect to bus\n", 1) },
			wantErr: "systemctl --user daemon-reload: exit status 1: Failed to connect to bus"},
		{name: "missing systemctl", setup: func(t *testing.T) { t.Setenv("PATH", t.TempDir()) },
			wantErr: `systemctl --user daemon-reload: exec: "systemctl": executable file not found in $PATH`},
	}
	for _, tt := range reloadFailures {
		t.Run("reload fails/"+tt.name, func(t *testing.T) {
			tt.setup(t)
			home := t.TempDir()

			err := Units{Home: home, Binary: "/opt/spoka/bin/spoka", Timeout: 5 * time.Second}.Install()

			if errString(err) != tt.wantErr {
				t.Errorf("Install() = %q, want %q", errString(err), tt.wantErr)
			}
			got, rerr := os.ReadFile(unitPath(home))
			if want := unit(`ExecStart="/opt/spoka/bin/spoka" serve`); rerr != nil || string(got) != want {
				t.Errorf("unit after failed reload = %q (%v), want %q", got, rerr, want)
			}
		})
	}

	t.Run("write fails", func(t *testing.T) {
		dir := fakeSystemctl(t, "", "", 0)
		home := t.TempDir()
		if err := os.MkdirAll(filepath.Join(home, ".config"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(home, ".config", "systemd"), nil, 0o644); err != nil {
			t.Fatal(err)
		}

		err := Units{Home: home, Binary: "/opt/spoka/bin/spoka", Timeout: 5 * time.Second}.Install()

		if want := "mkdir " + filepath.Join(home, ".config", "systemd") + ": not a directory"; errString(err) != want {
			t.Errorf("Install() = %q, want %q", errString(err), want)
		}
		if _, err := os.Stat(filepath.Join(dir, "calls")); !os.IsNotExist(err) {
			t.Errorf("systemctl was run after a failed write (stat calls: %v)", err)
		}
	})
}

func TestRunner_Start_RunsPipewireWithConfigAndPassesOutputOrReturnsExactError(t *testing.T) {
	var _ supervise.Runner = Runner{} // plugs into the supervisor

	t.Run("stays running with exact argv", func(t *testing.T) {
		dir := fakeProgram(t, "pipewire", `for a in "$@"; do printf '%s\n' "$a"; done > "$D/argv"
echo $$ > "$D/pid.tmp" && mv "$D/pid.tmp" "$D/fake.pid"
exec sleep 60
`)

		child, err := Runner{Config: "/f/filter.conf", Stdout: io.Discard, Stderr: io.Discard}.Start()

		if child == nil || err != nil {
			t.Fatalf("Start() = %v, %q; want a child, nil", child, errString(err))
		}
		deadline := time.After(5 * time.Second)
		for {
			if _, err := os.Stat(filepath.Join(dir, "fake.pid")); err == nil {
				break
			}
			select {
			case <-deadline:
				t.Fatal("the fake pipewire did not start within 5 s")
			default:
				runtime.Gosched()
			}
		}
		if pid := readPID(t, dir, "fake.pid"); !running(pid) {
			t.Errorf("the fake pipewire (pid %d) is not running after Start", pid)
		}
		argv, err := os.ReadFile(filepath.Join(dir, "argv"))
		if err != nil {
			t.Fatal(err)
		}
		if string(argv) != "-c\n/f/filter.conf\n" {
			t.Errorf("argv = %q, want %q", argv, "-c\n/f/filter.conf\n")
		}
	})

	t.Run("passes stdout and stderr through", func(t *testing.T) {
		fakeProgram(t, "pipewire", "printf 'up\\n'\nprintf 'boom\\n' >&2\n")
		var stdout, stderr bytes.Buffer

		child, err := Runner{Config: "/f/filter.conf", Stdout: &stdout, Stderr: &stderr}.Start()

		if child == nil || err != nil {
			t.Fatalf("Start() = %v, %q; want a child, nil", child, errString(err))
		}
		_ = child.Wait() // the output is complete once the process is reaped
		if stdout.String() != "up\n" {
			t.Errorf("stdout = %q, want %q", stdout.String(), "up\n")
		}
		if stderr.String() != "boom\n" {
			t.Errorf("stderr = %q, want %q", stderr.String(), "boom\n")
		}
	})

	t.Run("missing pipewire", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir())

		child, err := Runner{Config: "/f/filter.conf", Stdout: io.Discard, Stderr: io.Discard}.Start()

		const want = `pipewire -c /f/filter.conf: exec: "pipewire": executable file not found in $PATH`
		if child != nil || errString(err) != want {
			t.Errorf("Start() = %v, %q; want nil, %q", child, errString(err), want)
		}
	})
}

// childHelperEnv makes the test binary, re-executed by the orphan subtest, start the fake pipewire and wait on it.
const childHelperEnv = "SPOKA_PROGRAMS_CHILD_HELPER"

func TestChild_WaitTerminateKill_ReportExactExitSignalOrNilAndLeaveNoOrphan(t *testing.T) {
	if os.Getenv(childHelperEnv) != "" {
		child, err := Runner{Config: "/f/filter.conf"}.Start()
		if err != nil {
			os.Exit(3)
		}
		_ = child.Wait() // blocks until the parent test SIGKILLs this process
		os.Exit(0)
	}
	// up records the fake's pid once its signal handling is set up; record holds TERM once it got SIGTERM.
	const up = `echo $$ > "$D/pid.tmp" && mv "$D/pid.tmp" "$D/fake.pid"` + "\n"
	const trapTERM = `trap 'printf TERM > "$D/rec.tmp" && mv "$D/rec.tmp" "$D/record"; kill $!; exit 0' TERM
sleep 60 &
` + up + "wait\n"
	start := func(t *testing.T, script string) (supervise.Child, string) {
		t.Helper()
		dir := fakeProgram(t, "pipewire", script)
		child, err := Runner{Config: "/f/filter.conf"}.Start()
		if child == nil || err != nil {
			t.Fatalf("Start() = %v, %q; want a child, nil", child, errString(err))
		}
		return child, dir
	}
	started := func(t *testing.T, dir string) {
		t.Helper()
		waitForFile(t, filepath.Join(dir, "fake.pid"))
		readPID(t, dir, "fake.pid")
	}

	t.Run("exit 0 waits nil", func(t *testing.T) {
		child, _ := start(t, "exit 0\n")

		err := child.Wait()

		if err != nil {
			t.Errorf("Wait() = %q, want nil", errString(err))
		}
	})

	t.Run("exit 2 reports the exact exit", func(t *testing.T) {
		child, _ := start(t, "exit 2\n")

		err := child.Wait()

		const want = "pipewire -c /f/filter.conf: exit status 2"
		if errString(err) != want {
			t.Errorf("Wait() = %q, want %q", errString(err), want)
		}
	})

	t.Run("Terminate sends TERM to a trapping child that then exits 0", func(t *testing.T) {
		child, dir := start(t, trapTERM)
		started(t, dir)

		termErr := child.Terminate()
		waitErr := child.Wait()

		if termErr != nil || waitErr != nil {
			t.Errorf("Terminate(), Wait() = %q, %q; want nil, nil", errString(termErr), errString(waitErr))
		}
		if rec := waitForFile(t, filepath.Join(dir, "record")); string(rec) != "TERM" {
			t.Errorf("record = %q, want %q", rec, "TERM")
		}
	})

	t.Run("Terminate without trap reports signal terminated", func(t *testing.T) {
		child, dir := start(t, up+"exec sleep 60\n")
		started(t, dir)

		termErr := child.Terminate()
		err := child.Wait()

		const want = "pipewire -c /f/filter.conf: signal: terminated"
		if termErr != nil || errString(err) != want {
			t.Errorf("Terminate(), Wait() = %q, %q; want nil, %q", errString(termErr), errString(err), want)
		}
	})

	t.Run("Kill after an ignored TERM reports signal killed", func(t *testing.T) {
		child, dir := start(t, "trap '' TERM\n"+up+"exec sleep 60\n")
		started(t, dir)

		termErr := child.Terminate()
		killErr := child.Kill()
		err := child.Wait()

		const want = "pipewire -c /f/filter.conf: signal: killed"
		if termErr != nil || killErr != nil || errString(err) != want {
			t.Errorf("Terminate(), Kill(), Wait() = %q, %q, %q; want nil, nil, %q",
				errString(termErr), errString(killErr), errString(err), want)
		}
	})

	t.Run("Kill and Terminate on an exited child return nil", func(t *testing.T) {
		child, _ := start(t, "exit 0\n")
		_ = child.Wait()

		killErr := child.Kill()
		termErr := child.Terminate()

		if killErr != nil || termErr != nil {
			t.Errorf("Kill(), Terminate() = %q, %q; want nil, nil", errString(killErr), errString(termErr))
		}
	})

	t.Run("SIGKILLed parent leaves no orphan", func(t *testing.T) {
		dir := fakeProgram(t, "pipewire", trapTERM)
		helper := exec.Command(os.Args[0], "-test.run=^"+t.Name()[:strings.IndexByte(t.Name(), '/')]+"$", "-test.timeout=60s")
		helper.Env = append(os.Environ(), childHelperEnv+"=1")
		if err := helper.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = helper.Process.Kill(); _ = helper.Wait() })
		started(t, dir)

		if err := helper.Process.Kill(); err != nil {
			t.Fatal(err)
		}
		_ = helper.Wait()

		if rec := waitForFile(t, filepath.Join(dir, "record")); string(rec) != "TERM" {
			t.Errorf("record = %q, want %q", rec, "TERM")
		}
	})
}

func TestSupervisor_Run_CancelledStartsNothingRunningGetsTermThenReturnsNil(t *testing.T) {
	// The fake pipewire records its argv, traps TERM into record, then reports up via fake.pid.
	const fake = `for a in "$@"; do printf '%s\n' "$a"; done > "$D/argv"
trap 'printf TERM > "$D/rec.tmp" && mv "$D/rec.tmp" "$D/record"; kill $!; exit 0' TERM
sleep 60 &
echo $$ > "$D/pid.tmp" && mv "$D/pid.tmp" "$D/fake.pid"
wait
`

	t.Run("cancelled before Run starts nothing and returns nil", func(t *testing.T) {
		dir := fakeProgram(t, "pipewire", fake)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		err := Supervisor{Ctx: ctx}.Run("/r/spoka/filter.conf")

		if err != nil {
			t.Errorf("Run() = %q, want nil", errString(err))
		}
		if _, statErr := os.Stat(filepath.Join(dir, "argv")); !errors.Is(statErr, fs.ErrNotExist) {
			t.Errorf("the fake pipewire left an argv record (stat: %v); want it never started", statErr)
		}
	})

	t.Run("cancel while running sends TERM and returns nil after exit", func(t *testing.T) {
		dir := fakeProgram(t, "pipewire", fake)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		done := make(chan error, 1)
		go func() { done <- Supervisor{Ctx: ctx}.Run("/r/spoka/filter.conf") }()
		waitForFile(t, filepath.Join(dir, "fake.pid"))
		readPID(t, dir, "fake.pid")
		argv, err := os.ReadFile(filepath.Join(dir, "argv"))
		if err != nil {
			t.Fatal(err)
		}
		if string(argv) != "-c\n/r/spoka/filter.conf\n" {
			t.Errorf("argv = %q, want %q", argv, "-c\n/r/spoka/filter.conf\n")
		}

		cancel()

		select {
		case err := <-done:
			if err != nil {
				t.Errorf("Run() = %q, want nil", errString(err))
			}
		case <-time.After(5 * time.Second):
			t.Fatal("Run did not return within 5 s of cancel")
		}
		// Read right after Run returned, without waiting: TERM must have reached the fake before.
		if rec, err := os.ReadFile(filepath.Join(dir, "record")); err != nil || string(rec) != "TERM" {
			t.Errorf("record = %q, %v; want %q", rec, err, "TERM")
		}
	})
}

func TestArch_OnThisMachine_ReturnsUnameMWithoutTrailingNewline(t *testing.T) {
	out, err := exec.Command("uname", "-m").Output()
	if err != nil {
		t.Fatalf("uname -m: %v", err)
	}
	want := strings.TrimSuffix(string(out), "\n")

	got, err := Arch()

	if got != want || err != nil {
		t.Errorf("Arch() = %q, %v; want %q, nil", got, err, want)
	}
}

// openPTY opens a pseudo-terminal pair and returns its slave end, the side a shell's standard input is.
func openPTY(t *testing.T) *os.File {
	t.Helper()
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		t.Fatalf("open /dev/ptmx: %v", err)
	}
	t.Cleanup(func() { master.Close() })
	var unlock, n int32
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, master.Fd(), syscall.TIOCSPTLCK, uintptr(unsafe.Pointer(&unlock))); e != 0 {
		t.Fatalf("unlock pty: %v", e)
	}
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, master.Fd(), syscall.TIOCGPTN, uintptr(unsafe.Pointer(&n))); e != 0 {
		t.Fatalf("pty number: %v", e)
	}
	slave, err := os.OpenFile("/dev/pts/"+strconv.Itoa(int(n)), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatalf("open pty slave: %v", err)
	}
	t.Cleanup(func() { slave.Close() })
	return slave
}

func TestIsTerminal_PipeDevNullRegularFileOrPTY_TrueOnlyForPTY(t *testing.T) {
	tests := []struct {
		name  string
		stdin func(t *testing.T) *os.File
		want  bool
	}{
		{"pipe", func(t *testing.T) *os.File {
			r, w, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { r.Close(); w.Close() })
			return r
		}, false},
		{"/dev/null", func(t *testing.T) *os.File {
			f, err := os.Open(os.DevNull)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { f.Close() })
			return f
		}, false},
		{"regular file", func(t *testing.T) *os.File {
			path := filepath.Join(t.TempDir(), "answers")
			if err := os.WriteFile(path, []byte("1\n2\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			f, err := os.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { f.Close() })
			return f
		}, false},
		{"pseudo-terminal", openPTY, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stdin := tt.stdin(t)

			got := IsTerminal(stdin)

			if got != tt.want {
				t.Errorf("IsTerminal(%s) = %v, want %v", tt.name, got, tt.want)
			}
		})
	}
}
