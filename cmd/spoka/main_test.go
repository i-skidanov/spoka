package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The test binary re-executes itself as spoka when this variable is set: the child runs main with the given args.
const runMainEnv = "SPOKA_TEST_RUN_MAIN"

func init() {
	if os.Getenv(runMainEnv) != "1" {
		return
	}
	args := []string{"spoka"}
	for i, a := range os.Args {
		if a == "--" {
			args = append(args, os.Args[i+1:]...)
			break
		}
	}
	os.Args = args
	main()
	os.Exit(0)
}

// runSpoka runs main in a child process with args and extra environment and returns its exit code, stdout and stderr.
func runSpoka(t *testing.T, env []string, args ...string) (int, string, string) {
	t.Helper()
	return runSpokaAs(t, "", os.Args[0], env, args...)
}

// runSpokaAs is runSpoka with the binary started as program from the working folder dir.
func runSpokaAs(t *testing.T, dir, program string, env []string, args ...string) (int, string, string) {
	t.Helper()
	cmd := spokaCmd(t, dir, program, env, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	code := 0
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		code = exitErr.ExitCode()
	} else if err != nil {
		t.Fatalf("run spoka %q: %v", args, err)
	}
	return code, stdout.String(), stderr.String()
}

// spokaCmd builds the command that runs main as program from the working folder dir, with no real programs on PATH.
func spokaCmd(t *testing.T, dir, program string, env []string, args ...string) *exec.Cmd {
	t.Helper()
	cmd := exec.Command(program, append([]string{"-test.run=^$", "--"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(childEnv(t), runMainEnv+"=1")
	cmd.Env = append(cmd.Env, env...)
	return cmd
}

// childEnv is the whole environment of a spoka child, built from scratch so no variable of the developer leaks in.
func childEnv(t *testing.T) []string {
	return []string{
		"HOME=" + t.TempDir(),
		"PATH=" + t.TempDir(), // no real systemctl, pw-dump or pipewire
		"XDG_CONFIG_HOME=" + t.TempDir(),
		"XDG_RUNTIME_DIR=" + t.TempDir(),
	}
}

// wantRun fails the test unless spoka args ended with exactly code, stdout and stderr.
func wantRun(t *testing.T, args []string, code int, stdout, stderr string, wantCode int, wantStdout, wantStderr string) {
	t.Helper()
	if code != wantCode || stdout != wantStdout || stderr != wantStderr {
		t.Errorf("spoka %q = exit %d, stdout %q, stderr %q; want exit %d, stdout %q, stderr %q",
			args, code, stdout, stderr, wantCode, wantStdout, wantStderr)
	}
}

func TestSpoka_NoArgs_ExitsTwoWithUsage(t *testing.T) {
	code, stdout, stderr := runSpoka(t, nil)

	wantRun(t, nil, code, stdout, stderr,
		2, "", "spoka: no command given\nUsage: spoka <command> [flags]\nRun 'spoka help' to see the commands.\n")
}

func TestSpoka_VersionWithoutBuildTimeVersion_PrintsDev(t *testing.T) {
	code, stdout, stderr := runSpoka(t, nil, "version")

	wantRun(t, []string{"version"}, code, stdout, stderr, 0, "spoka dev\n", "")
}

func TestSpoka_VersionSetWithLdflags_PrintsThatVersion(t *testing.T) {
	const v = "1.2.3"
	bin := filepath.Join(t.TempDir(), "spoka")
	if out, err := exec.Command("go", "build", "-ldflags", "-X main.version="+v, "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("go build: %v: %s", err, out)
	}
	cmd := exec.Command(bin, "version")
	cmd.Env = childEnv(t)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr

	err := cmd.Run()

	if want := "spoka " + v + "\n"; err != nil || stdout.String() != want || stderr.String() != "" {
		t.Errorf("spoka version = %v, stdout %q, stderr %q; want exit 0, stdout %q, stderr \"\"", err, stdout.String(), stderr.String(), want)
	}
}

func TestSpoka_EmptyHome_ExitsOneWithHomeError(t *testing.T) {
	code, stdout, stderr := runSpoka(t, []string{"HOME="}, "status")

	wantRun(t, []string{"status"}, code, stdout, stderr,
		1, "", "spoka: cannot find the home directory: $HOME is not defined — set HOME\n")
}

func TestSpoka_StatusWithoutConfigWhileOff_ExitsThreeWithOffAndDefaults(t *testing.T) {
	cfgHome := t.TempDir()
	env := []string{"PATH=" + fakeBin(t, map[string]string{"systemctl": "echo inactive\nexit 3\n"}), "XDG_CONFIG_HOME=" + cfgHome}

	code, stdout, stderr := runSpoka(t, env, "status")

	wantRun(t, []string{"status"}, code, stdout, stderr, 3,
		"Spoka: off\nMicrophone: not chosen (the first one found is used)\nAttenuation limit: 100 dB\nConfig file: "+cfgHome+"/spoka/config.json\n", "")
}

func TestSpoka_MicLsWithoutPwDump_ExitsOneWithListError(t *testing.T) {
	code, stdout, stderr := runSpoka(t, nil, "mic", "ls")

	wantRun(t, []string{"mic", "ls"}, code, stdout, stderr, 1, "",
		"spoka: cannot list microphones: pw-dump: exec: \"pw-dump\": executable file not found in $PATH — check that PipeWire is running\n")
}

func TestSpoka_FirstStart_CreatesConfigAndUnitForRunningBinaryAndEnablesService(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name, dir, program string
	}{
		{name: "started by absolute path", program: exe},
		{name: "started as ./ from the binary's folder", dir: filepath.Dir(exe), program: "./" + filepath.Base(exe)},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			home, cfgHome := t.TempDir(), t.TempDir()
			callLog := filepath.Join(t.TempDir(), "systemctl.log")
			bin := fakeBin(t, map[string]string{
				"systemctl": "echo \"$*\" >> " + callLog + "\ncase \"$*\" in *is-active*) echo inactive; exit 3;; esac\nexit 0\n",
				"pw-dump":   "printf '%s\\n' '" + `[{"type": "PipeWire:Interface:Node", "info": {"props": {"media.class": "Audio/Source", "node.name": "alsa_input.a", "node.description": "Mic A"}}}]` + "'\n",
			})
			env := []string{"HOME=" + home, "XDG_CONFIG_HOME=" + cfgHome, "PATH=" + bin}

			code, stdout, stderr := runSpokaAs(t, tt.dir, tt.program, env, "start")

			wantStdout := "Created config file " + cfgHome + "/spoka/config.json\nMicrophone: Mic A (alsa_input.a)\nSpoka is on\n"
			if code != 0 || stdout != wantStdout || stderr != "" {
				t.Errorf("spoka start = exit %d, stdout %q, stderr %q; want exit 0, stdout %q, stderr \"\"", code, stdout, stderr, wantStdout)
			}
			var cfg struct {
				PluginPath string `json:"plugin_path"`
			}
			data, err := os.ReadFile(filepath.Join(cfgHome, "spoka", "config.json"))
			if err == nil {
				err = json.Unmarshal(data, &cfg)
			}
			if wantPlugin := home + "/.ladspa/libdeep_filter_ladspa.so"; err != nil || cfg.PluginPath != wantPlugin {
				t.Errorf("config.json plugin_path = %q, %v; want %q", cfg.PluginPath, err, wantPlugin)
			}
			unit, err := os.ReadFile(filepath.Join(home, ".config", "systemd", "user", "spoka.service"))
			wantExec := `ExecStart="` + exe + `" serve`
			if err != nil || !containsLine(string(unit), wantExec) {
				t.Errorf("spoka.service = %q, %v; want the line %q", unit, err, wantExec)
			}
			calls, _ := os.ReadFile(callLog)
			if want := "--user is-active spoka\n--user daemon-reload\n--user enable --now spoka\n"; string(calls) != want {
				t.Errorf("systemctl calls = %q; want %q", calls, want)
			}
		})
	}
}

// containsLine reports whether text has a line exactly equal to line.
func containsLine(text, line string) bool {
	for _, l := range strings.Split(text, "\n") {
		if l == line {
			return true
		}
	}
	return false
}

// servedSpoka is a running spoka serve whose fake pipewire records into files under rec.
type servedSpoka struct {
	cmd            *exec.Cmd
	exited         chan error
	stdout, stderr bytes.Buffer
	runtime        string
	argvLog        string // one line of pipewire arguments per start
	signals        string // the signals the running fake pipewire got
	fakePid        int    // the pid of the first fake pipewire, which writes it to a FIFO once it is up
}

// serveWithFakePipewire starts spoka serve on the saved mic alsa_input.a with a fake pipewire that records its
// argv, runs script and writes its pid to a FIFO; it returns once that pid is read.
func serveWithFakePipewire(t *testing.T, script string) *servedSpoka {
	t.Helper()
	cfgHome, rec := t.TempDir(), t.TempDir()
	s := &servedSpoka{runtime: t.TempDir(), argvLog: filepath.Join(rec, "argv"), signals: filepath.Join(rec, "signals"), exited: make(chan error, 1)}
	up := filepath.Join(rec, "up")
	if err := syscall.Mkfifo(up, 0o600); err != nil {
		t.Fatal(err)
	}
	// Read-write: the open blocks neither side, and closing it ends a read that serve exiting left pending.
	fifo, err := os.OpenFile(up, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { fifo.Close() })
	saveConfig(t, cfgHome)
	bin := fakeBin(t, map[string]string{
		"pw-dump":  pwDumpMicA,
		"pipewire": "echo \"$*\" >> \"$ARGV\"\n" + script,
	})
	s.cmd = spokaCmd(t, "", os.Args[0], []string{"PATH=" + bin, "XDG_CONFIG_HOME=" + cfgHome, "XDG_RUNTIME_DIR=" + s.runtime,
		"ARGV=" + s.argvLog, "SIGNALS=" + s.signals, "UP=" + up}, "serve")
	s.cmd.Stdout, s.cmd.Stderr = &s.stdout, &s.stderr
	if err := s.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() { s.exited <- s.cmd.Wait() }()
	pid := make(chan int, 1)
	go func() {
		var p int
		if _, err := fmt.Fscan(fifo, &p); err == nil {
			pid <- p
		}
	}()
	select {
	case s.fakePid = <-pid:
	case err := <-s.exited:
		fifo.Close()
		t.Fatalf("spoka serve ended before the filter was up: %v, stdout %q, stderr %q", err, s.stdout.String(), s.stderr.String())
	}
	return s
}

// signalAndWait sends sig to spoka serve and fails the test unless it exits 0 within 0.5 s with nothing on stderr.
func (s *servedSpoka) signalAndWait(t *testing.T, sig syscall.Signal) {
	t.Helper()
	if err := s.cmd.Process.Signal(sig); err != nil {
		t.Fatal(err)
	}
	var err error
	select {
	case err = <-s.exited:
	case <-time.After(500 * time.Millisecond):
		s.cmd.Process.Kill()
		<-s.exited
		t.Fatalf("spoka serve did not exit within 0.5 s of %v; stderr %q", sig, s.stderr.String())
	}
	if err != nil || s.stderr.String() != "" {
		t.Errorf("spoka serve after %v = %v, stderr %q; want exit 0, stderr \"\"", sig, err, s.stderr.String())
	}
}

// wantFilterOnMicA fails the test unless serve wrote the filter config for alsa_input.a and started pipewire on it once.
func (s *servedSpoka) wantFilterOnMicA(t *testing.T) {
	t.Helper()
	conf, err := os.ReadFile(filepath.Join(s.runtime, "spoka", "filter.conf"))
	if want := `target.object = "alsa_input.a"`; err != nil || !containsTrimmedLine(string(conf), want) {
		t.Errorf("filter.conf = %q, %v; want the line %q", conf, err, want)
	}
	argv, _ := os.ReadFile(s.argvLog)
	if want := "-c " + s.runtime + "/spoka/filter.conf\n"; string(argv) != want {
		t.Errorf("pipewire argv record = %q; want %q", argv, want)
	}
}

func TestSpoka_ServeSignalledWhileFilterRuns_StopsFilterAndExitsZero(t *testing.T) {
	sleep, err := exec.LookPath("sleep") // PATH holds only the fakes, so the fake pipewire gets the real sleep by its full path
	if err != nil {
		t.Fatal(err)
	}
	running := "trap 'kill $! 2>/dev/null; echo TERM >> \"$SIGNALS\"; exit 0' TERM\n" + sleep + " 1000 &\necho $$ > \"$UP\"\nwait\n"
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGINT} {
		t.Run(sig.String(), func(t *testing.T) {
			s := serveWithFakePipewire(t, running)

			s.signalAndWait(t, sig)

			s.wantFilterOnMicA(t)
			if got, _ := os.ReadFile(s.signals); string(got) != "TERM\n" {
				t.Errorf("pipewire signal record = %q; want \"TERM\\n\"", got)
			}
		})
	}
}

func TestSpoka_ServeSigtermDuringRestartWait_ExitsZeroWithoutRestart(t *testing.T) {
	s := serveWithFakePipewire(t, "echo $$ > \"$UP\"\nexit 1\n")
	// spoka has seen the crash once it reaped the fake, which removes its /proc entry; the restart then waits 1 s.
	for !reaped(s.fakePid) {
		select {
		case err := <-s.exited:
			t.Fatalf("spoka serve ended before the restart wait: %v, stderr %q", err, s.stderr.String())
		case <-time.After(time.Millisecond):
		}
	}

	s.signalAndWait(t, syscall.SIGTERM)

	s.wantFilterOnMicA(t)
}

// reaped reports whether the process pid is gone from /proc, which happens only once its parent has waited for it.
func reaped(pid int) bool {
	_, err := os.Stat(fmt.Sprintf("/proc/%d", pid))
	return errors.Is(err, os.ErrNotExist)
}

func TestSpoka_ServeWithEmptyRuntimeDir_ExitsOneWithoutStartingPipewire(t *testing.T) {
	cfgHome, argvLog := t.TempDir(), filepath.Join(t.TempDir(), "argv")
	saveConfig(t, cfgHome)
	bin := fakeBin(t, map[string]string{"pw-dump": pwDumpMicA, "pipewire": "echo \"$*\" >> " + argvLog + "\n"})

	code, stdout, stderr := runSpoka(t, []string{"PATH=" + bin, "XDG_CONFIG_HOME=" + cfgHome, "XDG_RUNTIME_DIR="}, "serve")

	wantRun(t, []string{"serve"}, code, stdout, stderr, 1, "",
		"spoka: cannot write the filter config: XDG_RUNTIME_DIR is not set to an absolute path — check that the config folder is writable\n")
	if _, err := os.Stat(argvLog); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("pipewire argv record stat = %v; want it missing (pipewire never started)", err)
	}
}

// pwDumpMicA is a fake pw-dump that lists the one microphone alsa_input.a.
const pwDumpMicA = "printf '%s\\n' '" + `[{"type": "PipeWire:Interface:Node", "info": {"props": {"media.class": "Audio/Source", "node.name": "alsa_input.a", "node.description": "Mic A"}}}]` + "'\n"

// saveConfig writes a config file under cfgHome that chooses the microphone alsa_input.a.
func saveConfig(t *testing.T, cfgHome string) {
	t.Helper()
	dir := filepath.Join(cfgHome, "spoka")
	data := `{"mic": "alsa_input.a", "attenuation_limit_db": 100, "plugin_path": "/opt/ladspa/libdeep_filter_ladspa.so"}`
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

// containsTrimmedLine reports whether text has a line equal to line once its surrounding blanks are removed.
func containsTrimmedLine(text, line string) bool {
	for _, l := range strings.Split(text, "\n") {
		if strings.TrimSpace(l) == line {
			return true
		}
	}
	return false
}
