package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/i-skidanov/spoka/internal/cli"
	"github.com/i-skidanov/spoka/internal/models"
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
	return runCmd(t, spokaCmd(t, dir, program, env, args...))
}

// runCmd runs the spoka child cmd to its end and returns its exit code, stdout and stderr.
func runCmd(t *testing.T, cmd *exec.Cmd) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	return exitCode(t, cmd.Run()), stdout.String(), stderr.String()
}

// exitCode is the exit code of a spoka child that ended with err; any other failure to run it fails the test.
func exitCode(t *testing.T, err error) int {
	t.Helper()
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode()
	}
	if err != nil {
		t.Fatalf("run spoka: %v", err)
	}
	return 0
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
			bin := fakeBin(t, map[string]string{"systemctl": fakeSystemctl(callLog), "pw-dump": pwDumpMicA})
			// start no longer creates config.json: it needs the model setup saved and installed.
			writeConfig(t, cfgHome)
			env := []string{"HOME=" + home, "XDG_CONFIG_HOME=" + cfgHome, "XDG_DATA_HOME=" + installDfn3(t), "PATH=" + bin}

			code, stdout, stderr := runSpokaAs(t, tt.dir, tt.program, env, "start")

			wantStdout := "Microphone: Mic A (alsa_input.a)\nSpoka is on\n"
			if code != 0 || stdout != wantStdout || stderr != "" {
				t.Errorf("spoka start = exit %d, stdout %q, stderr %q; want exit 0, stdout %q, stderr \"\"", code, stdout, stderr, wantStdout)
			}
			unit, err := os.ReadFile(filepath.Join(home, ".config", "systemd", "user", "spoka.service"))
			wantExec := `ExecStart="` + exe + `" serve`
			if err != nil || !containsLine(string(unit), wantExec) {
				t.Errorf("spoka.service = %q, %v; want the line %q", unit, err, wantExec)
			}
			if calls, want := readLog(t, callLog), "--user is-active spoka\n--user daemon-reload\n--user enable --now spoka\n"; calls != want {
				t.Errorf("systemctl calls = %q; want %q", calls, want)
			}
		})
	}
}

// fakeSystemctl is a systemctl script that appends its arguments to callLog, reports spoka inactive and does the rest.
func fakeSystemctl(callLog string) string {
	return "echo \"$*\" >> " + callLog + "\ncase \"$*\" in *is-active*) echo inactive; exit 3;; esac\nexit 0\n"
}

// readLog is the record a fake program appended to path, empty when it never ran.
func readLog(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	return string(b)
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
	dataHome       string // the XDG_DATA_HOME that holds the installed dfn3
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
	writeConfig(t, cfgHome)
	s.dataHome = installDfn3(t)
	bin := fakeBin(t, map[string]string{
		"pw-dump":  pwDumpMicA,
		"pipewire": "echo \"$*\" >> \"$ARGV\"\n" + script,
	})
	s.cmd = spokaCmd(t, "", os.Args[0], []string{"XDG_DATA_HOME=" + s.dataHome, "PATH=" + bin, "XDG_CONFIG_HOME=" + cfgHome, "XDG_RUNTIME_DIR=" + s.runtime,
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
	if argv, want := readLog(t, s.argvLog), "-c "+s.runtime+"/spoka/filter.conf\n"; argv != want {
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
			if got := readLog(t, s.signals); got != "TERM\n" {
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
	writeConfig(t, cfgHome)
	bin := fakeBin(t, map[string]string{"pw-dump": pwDumpMicA, "pipewire": "echo \"$*\" >> " + argvLog + "\n"})

	code, stdout, stderr := runSpoka(t, []string{"XDG_DATA_HOME=" + installDfn3(t), "PATH=" + bin, "XDG_CONFIG_HOME=" + cfgHome, "XDG_RUNTIME_DIR="}, "serve")

	wantRun(t, []string{"serve"}, code, stdout, stderr, 1, "",
		"spoka: cannot write the filter config: XDG_RUNTIME_DIR is not set to an absolute path — check that the config folder is writable\n")
	if _, err := os.Stat(argvLog); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("pipewire argv record stat = %v; want it missing (pipewire never started)", err)
	}
}

// pwDumpMicA is a fake pw-dump that lists the one microphone alsa_input.a.
const pwDumpMicA = "printf '%s\\n' '" + `[{"type": "PipeWire:Interface:Node", "info": {"props": {"media.class": "Audio/Source", "node.name": "alsa_input.a", "node.description": "Mic A"}}}]` + "'\n"

// writeConfig writes a config file under cfgHome that chooses the microphone alsa_input.a and the model dfn3.
func writeConfig(t *testing.T, cfgHome string) {
	t.Helper()
	mustWrite(t, filepath.Join(cfgHome, "spoka", "config.json"), `{"mic": "alsa_input.a", "attenuation_limit_db": 100, "model": "dfn3"}`)
}

// installDfn3 returns a new data home (XDG_DATA_HOME) where dfn3 is installed.
func installDfn3(t *testing.T) string {
	t.Helper()
	dataHome := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dataHome, "spoka", "models", "dfn3"), 0o755); err != nil {
		t.Fatal(err)
	}
	return dataHome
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

func TestSpoka_SetupWithoutTerminal_ExitsTwoWithTerminalMessage(t *testing.T) {
	cases := []struct {
		name  string
		stdin func(t *testing.T) *os.File
	}{
		{name: "pipe", stdin: func(t *testing.T) *os.File {
			r, w, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { r.Close(); w.Close() })
			return r
		}},
		{name: "/dev/null", stdin: func(t *testing.T) *os.File {
			f, err := os.Open(os.DevNull)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { f.Close() })
			return f
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cmd := spokaCmd(t, "", os.Args[0], nil, "setup")
			cmd.Stdin = c.stdin(t)

			code, _, stderr := runCmd(t, cmd)

			if want := "spoka: setup asks questions — run it in a terminal\n"; code != 2 || stderr != want {
				t.Errorf("spoka setup with stdin from %s = exit %d, stderr %q; want exit 2, stderr %q", c.name, code, stderr, want)
			}
		})
	}
}

// ttySpoka is a spoka child whose standard input is a pseudo-terminal the test types into and whose stdout the test
// reads; every wait on it gives up after 5 s.
type ttySpoka struct {
	args   []string
	cmd    *exec.Cmd
	keys   *os.File      // the master end of the pseudo-terminal: what is written there, the child reads
	chunks <-chan []byte // what the child writes to stdout, closed at its end
	out    []byte        // the stdout read so far
	stderr bytes.Buffer
	exited chan error
	ended  bool // the child's exit has been received from exited
}

// ttyWait is how long a ttySpoka wait lasts before the test fails; it only runs out when the test fails anyway.
const ttyWait = 5 * time.Second

// startInTerminal starts spoka args, with extra environment env, in a child whose stdin is a new pseudo-terminal.
func startInTerminal(t *testing.T, env []string, args ...string) *ttySpoka {
	t.Helper()
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { master.Close() })
	var unlock, n uint32
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, master.Fd(), syscall.TIOCSPTLCK, uintptr(unsafe.Pointer(&unlock))); e != 0 {
		t.Fatal(e)
	}
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, master.Fd(), syscall.TIOCGPTN, uintptr(unsafe.Pointer(&n))); e != 0 {
		t.Fatal(e)
	}
	tty, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	stdout, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stdout.Close() })
	s := &ttySpoka{args: args, cmd: spokaCmd(t, "", os.Args[0], env, args...), keys: master, exited: make(chan error, 1)}
	s.cmd.Stdin, s.cmd.Stdout, s.cmd.Stderr = tty, w, &s.stderr
	err = s.cmd.Start()
	tty.Close() // the child holds its own copies
	w.Close()
	if err != nil {
		t.Fatal(err)
	}
	go func() { s.exited <- s.cmd.Wait() }()
	t.Cleanup(s.stop)
	chunks := make(chan []byte)
	go func() {
		defer close(chunks)
		for {
			buf := make([]byte, 4096)
			n, err := stdout.Read(buf)
			if n > 0 {
				chunks <- buf[:n]
			}
			if err != nil {
				return
			}
		}
	}()
	s.chunks = chunks
	return s
}

// stop kills the child unless it has already ended and waits for it, so its stderr can be read.
func (s *ttySpoka) stop() {
	if !s.ended {
		s.cmd.Process.Kill()
		<-s.exited
		s.ended = true
	}
}

// fail stops the child and fails the test with what went wrong, the stdout read so far and the whole stderr.
func (s *ttySpoka) fail(t *testing.T, what string) {
	t.Helper()
	s.stop()
	t.Fatalf("spoka %q %s; stdout %q, stderr %q", s.args, what, s.out, s.stderr.String())
}

// readUntil reads the child's stdout until what it has read ends with prompt.
func (s *ttySpoka) readUntil(t *testing.T, prompt string) {
	t.Helper()
	for !bytes.HasSuffix(s.out, []byte(prompt)) {
		select {
		case chunk, ok := <-s.chunks:
			if !ok {
				s.fail(t, fmt.Sprintf("stdout ended before the prompt %q", prompt))
			}
			s.out = append(s.out, chunk...)
		case <-time.After(ttyWait):
			s.fail(t, fmt.Sprintf("stdout stalled for %v before the prompt %q", ttyWait, prompt))
		}
	}
}

// answer types line and Enter at the terminal.
func (s *ttySpoka) answer(t *testing.T, line string) {
	t.Helper()
	if _, err := s.keys.WriteString(line + "\n"); err != nil {
		t.Fatal(err)
	}
}

// wait returns the child's exit code once it ends; it fails the test unless that happens within ttyWait of what.
func (s *ttySpoka) wait(t *testing.T, what string) int {
	t.Helper()
	select {
	case err := <-s.exited:
		s.ended = true
		return exitCode(t, err)
	case <-time.After(ttyWait):
		s.fail(t, fmt.Sprintf("did not exit within %v of %s", ttyWait, what))
		return 0
	}
}

func TestSpoka_SetupInterruptedAtModelQuestion_ExitsOneWithCancelLine(t *testing.T) {
	s := startInTerminal(t, []string{"PATH=" + fakeBin(t, map[string]string{"pw-dump": pwDumpMicA})}, "setup")
	s.readUntil(t, "Model number: ")

	if err := s.cmd.Process.Signal(syscall.SIGINT); err != nil {
		t.Fatal(err)
	}

	code := s.wait(t, "SIGINT")
	if want := "spoka: setup cancelled — nothing changed\n"; code != 1 || s.stderr.String() != want {
		t.Errorf("spoka setup interrupted at the model question = exit %d, stderr %q; want exit 1, stderr %q", code, s.stderr.String(), want)
	}
}

// deadProxy is the URL of a local HTTP proxy that refuses every connection: its port is bound for the whole test but
// never listened on, so no other program can take it and the kernel refuses each connect (an accepting listener that
// closes would make the request fail with EOF instead).
func deadProxy(t *testing.T) string {
	t.Helper()
	fd, err := syscall.Socket(syscall.AF_INET, syscall.SOCK_STREAM|syscall.SOCK_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { syscall.Close(fd) })
	if err := syscall.Bind(fd, &syscall.SockaddrInet4{Addr: [4]byte{127, 0, 0, 1}}); err != nil {
		t.Fatal(err)
	}
	sa, err := syscall.Getsockname(fd)
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("http://127.0.0.1:%d", sa.(*syscall.SockaddrInet4).Port)
}

func TestSpoka_SetupInstallsWithoutNetwork_ExitsOneWithCannotConnectToGitHubAndNoConfig(t *testing.T) {
	proxy, cfgHome := deadProxy(t), t.TempDir()
	s := startInTerminal(t, []string{"PATH=" + fakeBin(t, map[string]string{"pw-dump": pwDumpMicA}),
		"XDG_CONFIG_HOME=" + cfgHome, "HTTP_PROXY=" + proxy, "HTTPS_PROXY=" + proxy, "NO_PROXY="}, "setup")
	s.readUntil(t, "Model number: ")
	s.answer(t, "1")
	s.readUntil(t, "Microphone number: ")

	s.answer(t, "1")

	code := s.wait(t, "the microphone answer")
	const want = "spoka: cannot find the latest DeepFilterNet3 version: cannot connect to api.github.com — check the connection and try again\n"
	if code != 1 || s.stderr.String() != want {
		t.Errorf("spoka setup with GitHub unreachable = exit %d, stderr %q; want exit 1, stderr %q", code, s.stderr.String(), want)
	}
	if _, err := os.Stat(filepath.Join(cfgHome, "spoka", "config.json")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("config.json after a failed install: stat error %v; want it absent", err)
	}
}

func TestSpoka_StartWithoutInstalledModel_RefusesWithR10EnablesNothingAndLeavesConfig(t *testing.T) {
	const v1 = `{"mic": "alsa_input.a", "attenuation_limit_db": 100, "plugin_path": "<home>/.ladspa/libdeep_filter_ladspa.so"}`
	cases := []struct {
		name   string
		config string // "" means no config.json
		ladspa bool   // an existing ~/.ladspa/libdeep_filter_ladspa.so
	}{
		{name: "no config.json"},
		{name: "v1 config with the v1 plugin on disk", config: v1, ladspa: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			home, cfgHome := t.TempDir(), t.TempDir()
			callLog := filepath.Join(t.TempDir(), "systemctl.log")
			bin := fakeBin(t, map[string]string{"systemctl": fakeSystemctl(callLog), "pw-dump": pwDumpMicA})
			cfgPath := filepath.Join(cfgHome, "spoka", "config.json")
			cfg := strings.ReplaceAll(c.config, "<home>", home)
			if c.config != "" {
				mustWrite(t, cfgPath, cfg)
			}
			if c.ladspa {
				mustWrite(t, filepath.Join(home, ".ladspa", "libdeep_filter_ladspa.so"), "v1 plugin")
			}
			env := []string{"HOME=" + home, "XDG_CONFIG_HOME=" + cfgHome, "XDG_DATA_HOME=" + t.TempDir(), "PATH=" + bin}

			code, stdout, stderr := runSpoka(t, env, "start")

			wantRun(t, []string{"start"}, code, stdout, stderr, 1, "", "spoka: no model installed — run 'spoka setup'\n")
			if calls := readLog(t, callLog); strings.Contains(calls, "enable") {
				t.Errorf("systemctl calls = %q; want no enable", calls)
			}
			unit := filepath.Join(home, ".config", "systemd", "user", "spoka.service")
			if _, err := os.Stat(unit); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("spoka.service stat = %v; want it missing", err)
			}
			got, err := os.ReadFile(cfgPath)
			if c.config == "" {
				if !errors.Is(err, os.ErrNotExist) {
					t.Errorf("config.json = %q, %v; want it still absent", got, err)
				}
			} else if err != nil || string(got) != cfg {
				t.Errorf("config.json = %q, %v; want it byte for byte unchanged %q", got, err, cfg)
			}
		})
	}
}

func TestSpoka_ServeWithDfn3Installed_WritesDfn3PluginPathIntoFilterConfig(t *testing.T) {
	sleep, err := exec.LookPath("sleep") // PATH holds only the fakes
	if err != nil {
		t.Fatal(err)
	}
	s := serveWithFakePipewire(t, "trap 'kill $! 2>/dev/null; exit 0' TERM\n"+sleep+" 1000 &\necho $$ > \"$UP\"\nwait\n")

	s.signalAndWait(t, syscall.SIGTERM)

	conf, err := os.ReadFile(filepath.Join(s.runtime, "spoka", "filter.conf"))
	if want := `plugin = "` + s.dataHome + `/spoka/models/dfn3/libdeep_filter_ladspa.so"`; err != nil || !containsTrimmedLine(string(conf), want) {
		t.Errorf("filter.conf = %q, %v; want the line %q", conf, err, want)
	}
}

func TestSpoka_ServeWithoutInstalledModel_ExitsOneWithR10WithoutFilterConfigOrPipewire(t *testing.T) {
	for _, dfn3Config := range []bool{false, true} {
		name := "no config.json"
		if dfn3Config {
			name = "dfn3 config without dfn3 installed"
		}
		t.Run(name, func(t *testing.T) {
			cfgHome, runtime, argvLog := t.TempDir(), t.TempDir(), filepath.Join(t.TempDir(), "argv")
			if dfn3Config {
				writeConfig(t, cfgHome)
			}
			// A pipewire that did start ends serve, so a serve that ignores the missing model still exits.
			bin := fakeBin(t, map[string]string{"pw-dump": pwDumpMicA, "pipewire": "echo \"$*\" >> " + argvLog + "\nkill -TERM $PPID\n"})
			env := []string{"PATH=" + bin, "XDG_CONFIG_HOME=" + cfgHome, "XDG_DATA_HOME=" + t.TempDir(), "XDG_RUNTIME_DIR=" + runtime}

			code, stdout, stderr := runSpoka(t, env, "serve")

			wantRun(t, []string{"serve"}, code, stdout, stderr, 1, "", "spoka: no model installed — run 'spoka setup'\n")
			if _, err := os.Stat(filepath.Join(runtime, "spoka", "filter.conf")); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("filter.conf stat = %v; want it missing", err)
			}
			if argv, err := os.ReadFile(argvLog); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("pipewire argv record = %q, %v; want it missing (pipewire never started)", argv, err)
			}
		})
	}
}

// mustWrite writes data to path, creating its parent folders.
func mustWrite(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

// The setup end-to-end tests run cli.Run in this process with the real config store, model directory and installer,
// against a fake GitHub (see adapterDeps).

// x86Plugin is the name of the x86_64 DeepFilterNet LADSPA plugin asset of release v0.5.6.
const x86Plugin = "libdeep_filter_ladspa-0.5.6-x86_64-unknown-linux-gnu.so"

// installFrom is the real installer for x86_64 downloading from the fake GitHub gh and reporting to stderr.
func installFrom(gh *httptest.Server, stderr io.Writer) models.Installer {
	return models.Installer{Arch: "x86_64", API: gh.URL, Client: gh.Client(), Stderr: stderr}
}

func TestSetupEndToEnd_FirstSetupAnswersOneThenTwo_InstallsDfn3AndSavesMicBAndModel(t *testing.T) {
	const tag = "v0.5.6"
	plugin := []byte("\x7fELF dfn3 plugin bytes")
	deps, cfg, dfn3 := adapterDeps(t, "1\n2\n")
	var stdout, stderr bytes.Buffer
	deps.Installer = installFrom(newFakeGitHub(t, tag, x86Plugin, plugin, ""), &stderr)

	code := cli.Run([]string{"setup"}, deps, &stdout, &stderr)

	if code != 0 {
		t.Errorf("spoka setup = exit %d, stdout %q, stderr %q; want exit 0", code, stdout.String(), stderr.String())
	}
	if got, err := os.ReadFile(filepath.Join(dfn3, "libdeep_filter_ladspa.so")); err != nil || !bytes.Equal(got, plugin) {
		t.Errorf("dfn3 plugin = %q, %v; want the served bytes %q", got, err, plugin)
	}
	if got, err := os.ReadFile(filepath.Join(dfn3, "version")); err != nil || string(got) != tag+"\n" {
		t.Errorf("dfn3 version = %q, %v; want %q", got, err, tag+"\n")
	}
	raw, err := os.ReadFile(cfg)
	var saved map[string]any
	if err == nil {
		err = json.Unmarshal(raw, &saved)
	}
	want := map[string]any{"mic": "alsa_input.b", "attenuation_limit_db": float64(100), "model": "dfn3"}
	if err != nil || !reflect.DeepEqual(saved, want) {
		t.Errorf("config.json = %q, %v; want it to decode to exactly %v", raw, err, want)
	}
}

// wantNoModelEntries fails the test unless the models folder that holds dfn3 has no entry: no model, no temporary folder.
func wantNoModelEntries(t *testing.T, dfn3 string) {
	t.Helper()
	if entries, err := os.ReadDir(filepath.Dir(dfn3)); err != nil || len(entries) != 0 {
		t.Errorf("entries of <models>/ = %v, %v; want none (no dfn3, no temporary directory)", entries, err)
	}
}

func TestSetupEndToEnd_ChecksumMismatch_ExitsOneLeavesNoModelAndConfigUnchanged(t *testing.T) {
	served := []byte("\x7fELF other bytes")
	published := sha256.Sum256([]byte("\x7fELF the plugin GitHub published"))
	deps, cfg, dfn3 := adapterDeps(t, "1\n2\n")
	const old = `{"mic": "alsa_input.a", "attenuation_limit_db": 40}`
	mustWrite(t, cfg, old)
	var stdout, stderr bytes.Buffer
	deps.Installer = installFrom(newFakeGitHub(t, "v0.5.6", x86Plugin, served, "sha256:"+hex.EncodeToString(published[:])), &stderr)

	code := cli.Run([]string{"setup"}, deps, &stdout, &stderr)

	const want = "Downloading " + x86Plugin + " v0.5.6 (1 MB)…\n" +
		"spoka: checksum of " + x86Plugin + " does not match the one GitHub publishes — try again; if it repeats, report it\n"
	if code != 1 || stderr.String() != want {
		t.Errorf("spoka setup = exit %d, stderr %q; want exit 1, stderr %q", code, stderr.String(), want)
	}
	wantNoModelEntries(t, dfn3)
	if got, err := os.ReadFile(cfg); err != nil || string(got) != old {
		t.Errorf("config.json = %q, %v; want it byte for byte unchanged %q", got, err, old)
	}
}

func TestSetupEndToEnd_LatestReleaseLacksX86File_ExitsOneLeavesNoModel(t *testing.T) {
	deps, _, dfn3 := adapterDeps(t, "1\n2\n")
	var stdout, stderr bytes.Buffer
	gh := newFakeGitHub(t, "v0.5.6", "libdeep_filter_ladspa-0.5.6-aarch64-unknown-linux-gnu.so", []byte("\x7fELF arm plugin"), "")
	deps.Installer = installFrom(gh, &stderr)

	code := cli.Run([]string{"setup"}, deps, &stdout, &stderr)

	const want = "spoka: DeepFilterNet3 v0.5.6 cannot be installed: no file for x86_64 in the release — choose another model or wait for a newer Spoka\n"
	if code != 1 || stderr.String() != want {
		t.Errorf("spoka setup = exit %d, stderr %q; want exit 1, stderr %q", code, stderr.String(), want)
	}
	wantNoModelEntries(t, dfn3)
}
