// Package cli turns command-line arguments into actions and exit codes.
package cli

import (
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
	Exists() (bool, error)
	Load() (config.Settings, error)
	Save(config.Settings) error
}

// Lister returns pw-dump output.
type Lister interface {
	Dump() ([]byte, error)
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

// Deps is what the commands need from the outside world.
type Deps struct {
	Version    string
	Home       string // the user's home directory, base of the default plugin path
	HomeErr    error  // why the home directory is unknown, if it is
	Service    Service
	Store      Store
	Lister     Lister
	Units      UnitInstaller
	Filter     FilterWriter
	Supervisor Supervisor
}

const help = `Usage: spoka <command> [flags]

Commands:
  start             Turn Spoka on, now and at every login
  stop              Turn Spoka off, now and at every login
  restart           Apply changes made in the config file
  status [--json]   Show whether Spoka is on, its microphone and settings
  mic ls            List microphones; * marks the one Spoka uses
  mic use <N|name>  Make Spoka use another microphone
  help [command]    Show help for a command
  version           Show the version

The attenuation limit and the plugin path are set in the config file shown by 'spoka status'.
`

var usages = map[string]string{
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
	"start": {}, "stop": {}, "restart": {}, "status": {json: true},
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
)

// useMic lists the physical microphones and picks the saved one, warning when it falls back to another.
func useMic(deps Deps, saved string, stderr io.Writer) ([]devices.Mic, devices.Mic, error) {
	dump, err := deps.Lister.Dump()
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

// start turns Spoka on, creating the config file on first use.
func start(deps Deps, stdout, stderr io.Writer) int {
	active, err := deps.Service.IsActive()
	if err != nil {
		return fail(stderr, stateFailed, err)
	}
	if active {
		fmt.Fprintln(stdout, "Spoka is already on")
		return 0
	}
	path := deps.Store.Path()
	settings := config.Defaults(deps.Home)
	exists, err := deps.Store.Exists()
	if err != nil {
		return fail(stderr, "cannot check the config file %s: %v — check access to its folder", path, err)
	}
	if exists {
		if settings, err = deps.Store.Load(); err != nil {
			return fail(stderr, readFailed, path, err)
		}
	}
	_, mic, err := useMic(deps, settings.Mic, stderr)
	if err != nil {
		return fail(stderr, "%v", err)
	}
	// stdout stays empty unless every step succeeds.
	var out strings.Builder
	if !exists {
		settings.Mic = mic.Name
		if err := deps.Store.Save(settings); err != nil {
			return fail(stderr, saveFailed, path, err)
		}
		fmt.Fprintf(&out, "Created config file %s\n", path)
	}
	fmt.Fprintf(&out, micUsed, mic.Description, mic.Name)
	if err := deps.Units.Install(); err != nil {
		return fail(stderr, "cannot install the systemd unit: %v — check that ~/.config/systemd/user is writable", err)
	}
	if err := deps.Service.EnableNow(); err != nil {
		return fail(stderr, "cannot start the service: %v — see 'journalctl --user -u spoka'", err)
	}
	fmt.Fprintf(stdout, "%sSpoka is on\n", out.String())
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

// restart reloads a running Spoka so it applies the config, after checking the config file reads.
func restart(deps Deps, stdout, stderr io.Writer) int {
	active, err := deps.Service.IsActive()
	if err != nil {
		return fail(stderr, stateFailed, err)
	}
	if !active {
		return fail(stderr, "Spoka is off — run 'spoka start' to turn it on")
	}
	if _, err := deps.Store.Load(); err != nil {
		return fail(stderr, readFailed, deps.Store.Path(), err)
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
	mics, used, err := useMic(deps, settings.Mic, stderr)
	if err != nil {
		return fail(stderr, "%v", err)
	}
	for i, m := range mics {
		mark := " "
		if m == used {
			mark = "*"
		}
		fmt.Fprintf(stdout, "%s %d  %s (%s)\n", mark, i+1, m.Description, m.Name)
	}
	return 0
}

// micUse saves the microphone numbered or exactly named n in 'spoka mic ls' as the one Spoka uses, restarting Spoka when it is on.
func micUse(deps Deps, n string, stdout, stderr io.Writer) int {
	settings, err := deps.Store.Load()
	if err != nil {
		return fail(stderr, readFailed, deps.Store.Path(), err)
	}
	mics, _, err := useMic(deps, "", stderr)
	if err != nil {
		return fail(stderr, "%v", err)
	}
	mic, err := pickMic(mics, n)
	if err != nil {
		return fail(stderr, "%v", err)
	}
	settings.Mic = mic.Name
	if err := deps.Store.Save(settings); err != nil {
		return fail(stderr, saveFailed, deps.Store.Path(), err)
	}
	active, err := deps.Service.IsActive()
	if err != nil {
		return fail(stderr, stateFailed, err)
	}
	// stdout stays empty unless every step succeeds.
	out := fmt.Sprintf(micUsed, mic.Description, mic.Name)
	if active {
		if err := deps.Service.Restart(); err != nil {
			return fail(stderr, "microphone saved but restart failed: %v — run 'spoka restart'", err)
		}
		out += "Spoka restarted\n"
	}
	fmt.Fprint(stdout, out)
	return 0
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
	settings, err := deps.Store.Load()
	if err != nil {
		return fail(stderr, readFailed, deps.Store.Path(), err)
	}
	_, mic, err := useMic(deps, settings.Mic, stderr)
	if err != nil {
		return fail(stderr, "%v", err)
	}
	settings.Mic = mic.Name
	content, err := pwconf.Render(settings)
	if err != nil {
		return fail(stderr, "cannot build the filter config: %v — check the microphone and plugin path in %s", err, deps.Store.Path())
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
