// Package programs runs the PipeWire command-line tools Spoka depends on.
package programs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/i-skidanov/spoka/internal/supervise"
)

// Lister reads the PipeWire object graph with pw-dump.
type Lister struct {
	Timeout time.Duration
}

// Dump runs pw-dump and returns its stdout; on timeout it kills pw-dump and everything it started.
func (l Lister) Dump() ([]byte, error) {
	out, err := run(l.Timeout, "pw-dump")
	if err != nil {
		return nil, err
	}
	return out, nil
}

// Service controls the spoka user unit with systemctl.
type Service struct {
	Timeout time.Duration
}

// IsActive reports whether the unit is running from the state systemctl is-active prints;
// its exit code varies across systemd versions (255 exits 4 for a unit not installed yet).
func (s Service) IsActive() (bool, error) {
	out, err := run(s.Timeout, "systemctl", "--user", "is-active", "spoka")
	switch strings.TrimSpace(string(out)) {
	case "active", "activating", "reloading":
		return true, nil
	case "":
		return false, err
	}
	return false, nil
}

// EnableNow enables and starts the unit.
func (s Service) EnableNow() error {
	return systemctl(s.Timeout, "enable", "--now", "spoka")
}

// DisableNow disables and stops the unit.
func (s Service) DisableNow() error {
	return systemctl(s.Timeout, "disable", "--now", "spoka")
}

// Restart restarts the unit.
func (s Service) Restart() error {
	return systemctl(s.Timeout, "restart", "spoka")
}

// run runs name with args and returns its stdout; on timeout it kills the program and everything it started.
// Errors start with the command line and wrap the *exec.ExitError of a failed run; a failed run still returns its stdout.
func run(timeout time.Duration, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	out, err := cmd.Output()
	line := strings.Join(cmd.Args, " ")
	if ctx.Err() != nil {
		return nil, fmt.Errorf("%s: no answer within %v", line, timeout)
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		if msg := strings.TrimSpace(string(exit.Stderr)); msg != "" {
			return out, fmt.Errorf("%s: %w: %s", line, err, msg)
		}
	}
	if err != nil {
		return out, fmt.Errorf("%s: %w", line, err)
	}
	return out, nil
}

// Units writes the spoka systemd user unit under Home and makes systemd reread it.
type Units struct {
	Home    string
	Binary  string
	Timeout time.Duration
}

// unitQuote escapes a path for a double-quoted ExecStart word: C escapes, then systemd's % and $ expansions.
var unitQuote = strings.NewReplacer(`\`, `\\`, `"`, `\"`, `%`, `%%`, `$`, `$$`)

// Install writes ~/.config/systemd/user/spoka.service, then runs systemctl --user daemon-reload.
func (u Units) Install() error {
	dir := filepath.Join(u.Home, ".config", "systemd", "user")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	text := "[Unit]\nDescription=Spoka noise suppression\n\n[Service]\nExecStart=\"" + unitQuote.Replace(u.Binary) +
		"\" serve\nRestart=on-failure\n\n[Install]\nWantedBy=default.target\n"
	if err := os.WriteFile(filepath.Join(dir, "spoka.service"), []byte(text), 0o644); err != nil {
		return err
	}
	return systemctl(u.Timeout, "daemon-reload")
}

// systemctl runs systemctl --user with args, discarding its stdout.
func systemctl(timeout time.Duration, args ...string) error {
	_, err := run(timeout, "systemctl", append([]string{"--user"}, args...)...)
	return err
}

// Runner starts pipewire with the filter-chain Config, passing its output to Stdout and Stderr.
type Runner struct {
	Config string
	Stdout io.Writer
	Stderr io.Writer
}

// Start starts pipewire -c Config; the error starts with the command line.
func (r Runner) Start() (supervise.Child, error) {
	cmd := exec.Command("pipewire", "-c", r.Config)
	cmd.Stdout, cmd.Stderr = r.Stdout, r.Stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGTERM} // a killed spoka must not leave pipewire behind
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("%s: %w", strings.Join(cmd.Args, " "), err)
	}
	return child{cmd}, nil
}

// child is a started pipewire process.
type child struct{ *exec.Cmd }

// Wait waits for the process to exit; the error starts with the command line.
func (c child) Wait() error {
	if err := c.Cmd.Wait(); err != nil {
		return fmt.Errorf("%s: %w", strings.Join(c.Args, " "), err)
	}
	return nil
}

// Terminate asks the process to exit; an exited process is not an error.
func (c child) Terminate() error { return c.signal(syscall.SIGTERM) }

// Kill kills the process; an exited process is not an error.
func (c child) Kill() error { return c.signal(syscall.SIGKILL) }

func (c child) signal(sig os.Signal) error {
	if err := c.Process.Signal(sig); !errors.Is(err, os.ErrProcessDone) {
		return err
	}
	return nil
}

// Supervisor keeps pipewire running a filter config until Ctx is cancelled.
type Supervisor struct {
	Ctx context.Context
}

// Run supervises pipewire -c path with supervise.Run.
func (s Supervisor) Run(path string) error {
	return supervise.Run(s.Ctx, Runner{Config: path})
}
