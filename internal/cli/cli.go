// Package cli turns command-line arguments into actions and exit codes.
package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/i-skidanov/spoka/internal/config"
	"github.com/i-skidanov/spoka/internal/devices"
	"github.com/i-skidanov/spoka/internal/pwconf"
)

// Service is the spoka systemd user service.
type Service interface {
	IsActive() (bool, error)
	EnableNow() error
	DisableNow() error
	Restart() error
}

// Store is the config file.
type Store interface {
	Path() string
	Load() (config.Settings, error)
	Save(config.Settings) error
}

// Models says whether a model is installed and where it lives.
type Models interface {
	Installed(id string) bool
	Dir(id string) string
}

// Catalog is the model list, one entry per model with its state on arch; setup numbers them.
type Catalog interface {
	Entries(arch string) []config.CatalogEntry
}

// Lister returns pw-dump output; a done ctx stops pw-dump.
type Lister interface {
	DumpContext(ctx context.Context) ([]byte, error)
}

// UnitInstaller writes the spoka systemd user unit.
type UnitInstaller interface {
	Install() error
}

// FilterWriter writes the filter-chain config and returns its path.
type FilterWriter interface {
	Write(content string) (string, error)
}

// Supervisor runs the filter with the config at path until it stops.
type Supervisor interface {
	Run(path string) error
}

// Terminal says whether standard input is a terminal.
type Terminal interface {
	IsTerminal() bool
}

// ModelInstaller downloads the model id into its model directory.
type ModelInstaller interface {
	Install(ctx context.Context, id string) error
}

// Deps is what the commands need from the outside world.
type Deps struct {
	Version    string
	HomeErr    error // why the home directory is unknown, if it is
	Service    Service
	Store      Store
	Models     Models
	Catalog    Catalog
	Lister     Lister
	Units      UnitInstaller
	Filter     FilterWriter
	Supervisor Supervisor
	Installer  ModelInstaller
	Terminal   Terminal
	Stdin      io.Reader       // where setup reads the answers
	Arch       string          // uname -m of this machine
	ArchErr    error           // why the machine architecture is unknown, if it is
	Interrupt  context.Context // done once the user presses Ctrl+C; nil means never
}

const help = `Usage: spoka <command> [flags]

Commands:
  setup             Choose the noise model and the microphone
  start             Turn Spoka on, now and at every login
  stop              Turn Spoka off, now and at every login
  restart           Apply changes made in the config file
  status [--json]   Show whether Spoka is on, its microphone and settings
  mic ls            List microphones; * marks the one Spoka uses
  mic use <N|name>  Make Spoka use another microphone
  help [command]    Show help for a command
  version           Show the version

The attenuation limit is set in the config file shown by 'spoka status'.
`

var usages = map[string]string{
	"setup":   "Usage: spoka setup\n\nChoose the noise model and the microphone; install the model if needed.\n",
	"start":   "Usage: spoka start\n\nTurn Spoka on, now and at every login.\n",
	"stop":    "Usage: spoka stop\n\nTurn Spoka off, now and at every login.\n",
	"restart": "Usage: spoka restart\n\nApply changes made in the config file.\n",
	"status":  "Usage: spoka status [--json]\n\nShow whether Spoka is on, its microphone and settings.\nExit code: 0 when on, 3 when off.\n",
	"mic":     "Usage: spoka mic ls\n       spoka mic use <N|name>\n\nList microphones or choose the one Spoka uses.\n",
	"mic ls":  "Usage: spoka mic ls\n\nList microphones; * marks the one Spoka uses.\n",
	"mic use": "Usage: spoka mic use <N|name>\n\nMake Spoka use another microphone.\n",
	"help":    "Usage: spoka help [command]\n\nShow help for a command.\n",
	"version": "Usage: spoka version\n\nShow the version.\n",
	"serve":   "Usage: spoka serve\n\nRun the filter; started by the systemd unit.\n",
}

const topUsage = "Usage: spoka <command> [flags]\nRun 'spoka help' to see the commands.\n"

// commands lists every command Run accepts with the flags and positional arguments it takes.
var commands = map[string]struct {
	json bool // accepts --json
	args int  // number of positional arguments
}{
	"setup": {}, "start": {}, "stop": {}, "restart": {}, "status": {json: true},
	"mic ls": {}, "mic use": {args: 1},
	"help": {}, "version": {}, "serve": {},
}

// helpTopic returns the command whose usage args ask for with "<command> -h".
func helpTopic(args []string) (string, bool) {
	n := len(args)
	if last := args[n-1]; n > 1 && (last == "-h" || last == "--help") {
		return strings.Join(args[:n-1], " "), true
	}
	return "", false
}

// usageLine returns the synopsis of a command's usage, without its description.
func usageLine(name string) string {
	line, _, _ := strings.Cut(usages[name], "\n\n")
	return line + "\n"
}

// parse reads the flags in args and returns the positional arguments left and whether --json was given.
func parse(args []string, acceptsJSON bool) ([]string, bool, error) {
	fs := flag.NewFlagSet("spoka", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	asJSON := new(bool)
	if acceptsJSON {
		asJSON = fs.Bool("json", false, "")
	}
	err := fs.Parse(args)
	return fs.Args(), *asJSON, err
}

func usageError(stderr io.Writer, err error, usage string) int {
	fmt.Fprintf(stderr, "spoka: %v\n%s", err, usage)
	return 2
}

// Run executes the command in args, writes to stdout and stderr, and returns the exit code.
func Run(args []string, deps Deps, stdout, stderr io.Writer) int {
	if deps.HomeErr != nil {
		return fail(stderr, "cannot find the home directory: %v — set HOME", deps.HomeErr)
	}
	if len(args) == 0 {
		return usageError(stderr, errors.New("no command given"), topUsage)
	}
	if topic, ok := helpTopic(args); ok {
		fmt.Fprint(stdout, usages[topic])
		return 0
	}
	name, rest := args[0], args[1:]
	switch name {
	case "-h", "--help":
		name = "help"
	case "--version":
		name = "version"
	case "mic":
		if len(rest) == 0 {
			return usageError(stderr, errors.New("mic needs a subcommand: ls or use"), usageLine("mic"))
		}
		name, rest = "mic "+rest[0], rest[1:]
		if _, ok := commands[name]; !ok {
			return usageError(stderr, fmt.Errorf("unknown command %q", name), usageLine("mic"))
		}
	}
	cmd, ok := commands[name]
	if !ok {
		_, _, err := parse(args[:1], false) // reports a leading "-x" as an undefined flag
		if err == nil {
			err = fmt.Errorf("unknown command %q", name)
		}
		return usageError(stderr, err, topUsage)
	}
	rest, asJSON, err := parse(rest, cmd.json)
	if err != nil {
		return usageError(stderr, err, usageLine(name))
	}
	if name == "help" {
		topic := strings.Join(rest, " ")
		if topic == "" {
			fmt.Fprint(stdout, help)
			return 0
		}
		if _, ok := usages[topic]; !ok || topic == "serve" {
			return usageError(stderr, fmt.Errorf("unknown command %q", topic), topUsage)
		}
		fmt.Fprint(stdout, usages[topic])
		return 0
	}
	if len(rest) != cmd.args {
		err = fmt.Errorf("%s takes no arguments", name)
		if cmd.args == 1 {
			err = errors.New("mic use takes exactly one argument: <N|name>")
		}
		return usageError(stderr, err, usageLine(name))
	}
	switch name {
	case "setup":
		return setup(deps, stdout, stderr)
	case "start":
		return start(deps, stdout, stderr)
	case "stop":
		return stop(deps, stdout, stderr)
	case "restart":
		return restart(deps, stdout, stderr)
	case "status":
		return status(deps, asJSON, stdout, stderr)
	case "mic ls":
		return micLs(deps, stdout, stderr)
	case "mic use":
		return micUse(deps, rest[0], stdout, stderr)
	case "serve":
		return serve(deps, stderr)
	}
	fmt.Fprintf(stdout, "spoka %s\n", deps.Version)
	return 0
}

// Messages shared by the commands that check the service state or read the config file.
const (
	stateFailed = "cannot get the service state: %v — check that 'systemctl --user' works"
	readFailed  = "cannot read the config file %s: %v — fix the file or delete it to get the defaults"
	saveFailed  = "cannot save the config file %s: %v — check that its folder is writable"
	listFailed  = "cannot list microphones: %v — check that PipeWire is running"
	noMic       = "%v — connect a microphone and try again"
	micMissing  = "spoka: warning: microphone %q from the config is not connected, using %q\n"
	micUsed     = "Microphone: %s (%s)\n"
	// restartFailed names what was saved before the restart failed.
	restartFailed = "%s saved but restart failed: %v — run 'spoka restart'"
)

// useMic lists the physical microphones and picks the saved one, warning when it falls back to another.
func useMic(ctx context.Context, deps Deps, saved string, stderr io.Writer) ([]devices.Mic, devices.Mic, error) {
	dump, err := deps.Lister.DumpContext(ctx)
	var mics []devices.Mic
	if err == nil {
		mics, err = devices.Parse(dump)
	}
	if err != nil {
		return nil, devices.Mic{}, fmt.Errorf(listFailed, err)
	}
	used, err := devices.Choose(mics, saved)
	if err != nil {
		return nil, devices.Mic{}, fmt.Errorf(noMic, err)
	}
	if saved != "" && used.Name != saved {
		// The saved choice stays in the config so the mic is used again once reconnected.
		fmt.Fprintf(stderr, micMissing, saved, used.Name)
	}
	return mics, used, nil
}

// fail reports a failed step of a command and returns exit code 1.
func fail(stderr io.Writer, format string, args ...any) int {
	fmt.Fprintf(stderr, "spoka: "+format+"\n", args...)
	return 1
}

// loadWithModel reads the saved settings and checks that their model is installed.
func loadWithModel(deps Deps) (config.Settings, error) {
	settings, err := deps.Store.Load()
	if err != nil {
		return settings, fmt.Errorf(readFailed, deps.Store.Path(), err)
	}
	if !deps.Models.Installed(settings.Model) {
		return settings, errors.New("no model installed — run 'spoka setup'")
	}
	return settings, nil
}

const setupCancelled = "setup cancelled — nothing changed"

// setup asks for the noise model and the microphone; it needs a terminal to ask.
func setup(deps Deps, stdout, stderr io.Writer) int {
	if !deps.Terminal.IsTerminal() {
		return usageError(stderr, errors.New("setup asks questions — run it in a terminal"), "")
	}
	interrupt := deps.Interrupt
	if interrupt == nil {
		interrupt = context.Background()
	}
	// The microphone error comes before the config error; a failed Load gives no saved mic.
	settings, loadErr := deps.Store.Load()
	mics, used, err := useMic(interrupt, deps, settings.Mic, stderr)
	// A Ctrl+C during the listing stops pw-dump through interrupt; its error is then the interrupt, not a PipeWire problem.
	if interrupt.Err() != nil {
		return fail(stderr, setupCancelled)
	}
	if err != nil {
		return fail(stderr, "%v", err)
	}
	if loadErr != nil {
		return fail(stderr, readFailed, deps.Store.Path(), loadErr)
	}
	if deps.ArchErr != nil {
		return fail(stderr, "cannot read the machine architecture: %v", deps.ArchErr)
	}
	entries := deps.Catalog.Entries(deps.Arch)
	if !slices.ContainsFunc(entries, func(entry config.CatalogEntry) bool { return entry.Available }) {
		return fail(stderr, "no model can be installed on %s", deps.Arch)
	}
	for i, entry := range entries {
		fmt.Fprintf(stdout, "  %d  %s\n", i+1, entry.Line)
	}
	in := bufio.NewReader(deps.Stdin)
	id, name, ok := askModel(interrupt, in, stdout, entries, deps.Arch)
	if !ok {
		return fail(stderr, setupCancelled)
	}
	listMics(stdout, mics, used)
	n, ok := askNumber(interrupt, in, stdout, "Microphone number: ", len(mics))
	if !ok {
		return fail(stderr, setupCancelled)
	}
	mic := mics[n-1]
	if !deps.Models.Installed(id) {
		if err := deps.Installer.Install(interrupt, id); err != nil {
			if interrupt.Err() != nil {
				return fail(stderr, setupCancelled)
			}
			return fail(stderr, "%v", err)
		}
	}
	settings.Model, settings.Mic = id, mic.Name
	restarted, err := saveAndRestart(deps, settings, "setup")
	if err != nil {
		return fail(stderr, "%v", err)
	}
	next := "Run 'spoka start' to turn Spoka on.\n"
	if restarted {
		next = "Spoka restarted\n"
	}
	fmt.Fprintf(stdout, "Model: %s (%s)\n"+micUsed+next, name, id, mic.Description, mic.Name)
	return 0
}

// askModel prompts until the answer is a model that runs on arch; false when the input ends or the user interrupts first.
func askModel(interrupt context.Context, in *bufio.Reader, stdout io.Writer, entries []config.CatalogEntry, arch string) (id, name string, ok bool) {
	for {
		n, ok := askNumber(interrupt, in, stdout, "Model number: ", len(entries))
		if !ok {
			return "", "", false
		}
		entry := entries[n-1]
		if entry.Available {
			return entry.ID, entry.Name, true
		}
		fmt.Fprintf(stdout, "%s is not available on %s.\n", entry.Name, arch)
	}
}

// askNumber prompts until the answer is a number from 1 to count; false when the input ends or the user interrupts first.
func askNumber(interrupt context.Context, in *bufio.Reader, stdout io.Writer, prompt string, count int) (uint64, bool) {
	for {
		fmt.Fprint(stdout, prompt)
		// A last answer without a newline still counts; an empty read means the input ended or failed.
		answer := readLine(interrupt, in)
		if answer == "" {
			return 0, false
		}
		// ParseUint, unlike Atoi, refuses a sign such as "+1".
		n, _ := strconv.ParseUint(strings.TrimSpace(answer), 10, 0)
		if n >= 1 && n <= uint64(count) {
			return n, true
		}
		fmt.Fprintf(stdout, "Type a number from 1 to %d.\n", count)
	}
}

// readLine reads one answer, or "" once interrupted: a read blocked on the terminal must not hold setup after Ctrl+C.
func readLine(interrupt context.Context, in *bufio.Reader) string {
	line := make(chan string, 1) // the read left behind by an interrupt still ends without a reader
	go func() {
		answer, _ := in.ReadString('\n')
		line <- answer
	}()
	var answer string
	select {
	case answer = <-line:
	case <-interrupt.Done():
	}
	if interrupt.Err() != nil { // select picks at random when both are ready; Ctrl+C must win
		return ""
	}
	return answer
}

// start turns Spoka on with the saved model and microphone; it needs the model set up first.
func start(deps Deps, stdout, stderr io.Writer) int {
	settings, err := loadWithModel(deps)
	if err != nil {
		return fail(stderr, "%v", err)
	}
	active, err := deps.Service.IsActive()
	if err != nil {
		return fail(stderr, stateFailed, err)
	}
	if active {
		fmt.Fprintln(stdout, "Spoka is already on")
		return 0
	}
	_, mic, err := useMic(context.Background(), deps, settings.Mic, stderr)
	if err != nil {
		return fail(stderr, "%v", err)
	}
	if err := deps.Units.Install(); err != nil {
		return fail(stderr, "cannot install the systemd unit: %v — check that ~/.config/systemd/user is writable", err)
	}
	if err := deps.Service.EnableNow(); err != nil {
		return fail(stderr, "cannot start the service: %v — see 'journalctl --user -u spoka'", err)
	}
	// stdout stays empty unless every step succeeds.
	fmt.Fprintf(stdout, micUsed+"Spoka is on\n", mic.Description, mic.Name)
	return 0
}

// stop turns Spoka off; it disables the service even when inactive so it stays off at login.
func stop(deps Deps, stdout, stderr io.Writer) int {
	active, err := deps.Service.IsActive()
	if err != nil {
		return fail(stderr, stateFailed, err)
	}
	if err := deps.Service.DisableNow(); err != nil {
		return fail(stderr, "cannot stop the service: %v — see 'journalctl --user -u spoka'", err)
	}
	if !active {
		fmt.Fprintln(stdout, "Spoka is already off")
		return 0
	}
	fmt.Fprintln(stdout, "Spoka is off")
	return 0
}

// restart reloads a running Spoka so it applies the config, after checking the config reads and its model is installed.
func restart(deps Deps, stdout, stderr io.Writer) int {
	if _, err := loadWithModel(deps); err != nil {
		return fail(stderr, "%v", err)
	}
	active, err := deps.Service.IsActive()
	if err != nil {
		return fail(stderr, stateFailed, err)
	}
	if !active {
		return fail(stderr, "Spoka is off — run 'spoka start' to turn it on")
	}
	if err := deps.Service.Restart(); err != nil {
		return fail(stderr, "cannot restart the service: %v — see 'journalctl --user -u spoka'", err)
	}
	fmt.Fprintln(stdout, "Spoka restarted")
	return 0
}

// status prints whether Spoka is on and the settings it uses; the exit code is 0 when on, 3 when off.
func status(deps Deps, asJSON bool, stdout, stderr io.Writer) int {
	active, err := deps.Service.IsActive()
	if err != nil {
		return fail(stderr, stateFailed, err)
	}
	path := deps.Store.Path()
	settings, err := deps.Store.Load()
	if err != nil {
		return fail(stderr, readFailed, path, err)
	}
	state, code := "off", 3
	if active {
		state, code = "on", 0
	}
	if asJSON {
		json.NewEncoder(stdout).Encode(struct {
			On                 bool   `json:"on"`
			Mic                string `json:"mic"`
			AttenuationLimitDB int    `json:"attenuation_limit_db"`
			ConfigFile         string `json:"config_file"`
		}{active, settings.Mic, settings.AttenuationLimitDB, path})
		return code
	}
	mic := settings.Mic
	if mic == "" {
		mic = "not chosen (the first one found is used)"
	}
	fmt.Fprintf(stdout, "Spoka: %s\nMicrophone: %s\nAttenuation limit: %d dB\nConfig file: %s\n", state, mic, settings.AttenuationLimitDB, path)
	return code
}

// micLs lists the physical microphones numbered from 1, marking the one Spoka uses.
func micLs(deps Deps, stdout, stderr io.Writer) int {
	settings, err := deps.Store.Load()
	if err != nil {
		return fail(stderr, readFailed, deps.Store.Path(), err)
	}
	mics, used, err := useMic(context.Background(), deps, settings.Mic, stderr)
	if err != nil {
		return fail(stderr, "%v", err)
	}
	listMics(stdout, mics, used)
	return 0
}

// listMics prints the microphones numbered from 1, marking used with *.
func listMics(stdout io.Writer, mics []devices.Mic, used devices.Mic) {
	for i, m := range mics {
		mark := " "
		if m == used {
			mark = "*"
		}
		fmt.Fprintf(stdout, "%s %d  %s (%s)\n", mark, i+1, m.Description, m.Name)
	}
}

// micUse saves the microphone numbered or exactly named n in 'spoka mic ls' as the one Spoka uses, restarting Spoka when it is on.
func micUse(deps Deps, n string, stdout, stderr io.Writer) int {
	settings, err := deps.Store.Load()
	if err != nil {
		return fail(stderr, readFailed, deps.Store.Path(), err)
	}
	mics, _, err := useMic(context.Background(), deps, "", stderr)
	if err != nil {
		return fail(stderr, "%v", err)
	}
	mic, err := pickMic(mics, n)
	if err != nil {
		return fail(stderr, "%v", err)
	}
	settings.Mic = mic.Name
	restarted, err := saveAndRestart(deps, settings, "microphone")
	if err != nil {
		return fail(stderr, "%v", err)
	}
	fmt.Fprintf(stdout, micUsed, mic.Description, mic.Name)
	if restarted {
		fmt.Fprint(stdout, "Spoka restarted\n")
	}
	return 0
}

// saveAndRestart saves settings and restarts Spoka when it is on; what names the saved choice in the restart error.
func saveAndRestart(deps Deps, settings config.Settings, what string) (restarted bool, err error) {
	if err := deps.Store.Save(settings); err != nil {
		return false, fmt.Errorf(saveFailed, deps.Store.Path(), err)
	}
	active, err := deps.Service.IsActive()
	if err != nil {
		return false, fmt.Errorf(stateFailed, err)
	}
	if !active {
		return false, nil
	}
	if err := deps.Service.Restart(); err != nil {
		return false, fmt.Errorf(restartFailed, what, err)
	}
	return true, nil
}

// pickMic finds the microphone numbered or exactly named n in 'spoka mic ls'.
func pickMic(mics []devices.Mic, n string) (devices.Mic, error) {
	i, err := strconv.Atoi(n)
	if err != nil {
		named := slices.IndexFunc(mics, func(m devices.Mic) bool { return m.Name == n })
		if named == -1 {
			return devices.Mic{}, fmt.Errorf("no microphone %q — choose a number or name from 'spoka mic ls'", n)
		}
		return mics[named], nil
	}
	if i < 1 || i > len(mics) {
		return devices.Mic{}, fmt.Errorf("no microphone number %s — choose 1 to %d from 'spoka mic ls'", n, len(mics))
	}
	return mics[i-1], nil
}

// serve writes the filter config for the saved settings and the microphone in use, then runs the filter.
func serve(deps Deps, stderr io.Writer) int {
	settings, err := loadWithModel(deps)
	if err != nil {
		return fail(stderr, "%v", err)
	}
	_, mic, err := useMic(context.Background(), deps, settings.Mic, stderr)
	if err != nil {
		return fail(stderr, "%v", err)
	}
	settings.Mic = mic.Name
	content, err := pwconf.Render(settings, deps.Models.Dir(settings.Model)+"/"+pwconf.PluginFile)
	if err != nil {
		return fail(stderr, "cannot build the filter config: %v — check the microphone in %s and XDG_DATA_HOME", err, deps.Store.Path())
	}
	path, err := deps.Filter.Write(content)
	if err != nil {
		return fail(stderr, "cannot write the filter config: %v — check that the config folder is writable", err)
	}
	if err := deps.Supervisor.Run(path); err != nil {
		return fail(stderr, "the filter stopped: %v — see 'journalctl --user -u spoka'", err)
	}
	return 0
}
