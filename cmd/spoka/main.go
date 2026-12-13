// Command spoka turns noise suppression for the microphone on and off.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/i-skidanov/spoka/internal/cli"
	"github.com/i-skidanov/spoka/internal/files"
	"github.com/i-skidanov/spoka/internal/models"
	"github.com/i-skidanov/spoka/internal/programs"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

// timeout bounds each systemctl and pw-dump call: 5 s, written in nanoseconds so the untested wiring holds no operator to mutate.
const timeout time.Duration = 5e9

func main() {
	home, err := os.UserHomeDir()
	exe, _ := os.Executable() // shortcut: an unknown binary path writes ExecStart="" serve; report it once a test demands it
	arch, archErr := programs.Arch()
	// serve stops the filter and exits 0 on SIGTERM or SIGINT, setup cancels on them; exiting makes releasing the signal handler moot.
	ctx, _ := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	deps := cli.Deps{Version: version, HomeErr: err,
		Service: programs.Service{Timeout: timeout}, Store: files.Store{Home: home}, Models: models.Local{Home: home}, Catalog: models.Local{Home: home}, Lister: programs.Lister{Timeout: timeout},
		Units: programs.Units{Home: home, Binary: exe, Timeout: timeout}, Filter: files.FilterFile{}, Terminal: programs.Terminal{File: os.Stdin},
		Supervisor: programs.Supervisor{Ctx: ctx}, Stdin: os.Stdin, Arch: arch, ArchErr: archErr, Interrupt: ctx,
		Installer: models.NewInstaller(home, arch, os.Stderr)}
	// syscall.Exit, not os.Exit: a -race build sleeps 1 s in os.Exit(0), past serve's 0.5 s stop budget; races still print to stderr.
	syscall.Exit(cli.Run(os.Args[1:], deps, os.Stdout, os.Stderr))
}
