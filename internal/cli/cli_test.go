package cli

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/i-skidanov/spoka/internal/config"
	"github.com/i-skidanov/spoka/internal/devices"
	"github.com/i-skidanov/spoka/internal/pwconf"
)

func TestRun_Version_PrintsVersionAndExits0(t *testing.T) {
	for _, args := range [][]string{{"version"}, {"--version"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			var stdout, stderr strings.Builder

			code := Run(args, Deps{Version: "1.0.0"}, &stdout, &stderr)

			if code != 0 || stdout.String() != "spoka 1.0.0\n" || stderr.String() != "" {
				t.Errorf("Run(%q) = %d, stdout %q, stderr %q; want 0, stdout %q, empty stderr",
					args, code, stdout.String(), stderr.String(), "spoka 1.0.0\n")
			}
		})
	}
}

func TestRun_HelpCommand_PrintsCommandListWithoutServeAndExits0(t *testing.T) {
	const help = "Usage: spoka <command> [flags]\n\nCommands:\n" +
		"  start             Turn Spoka on, now and at every login\n" +
		"  stop              Turn Spoka off, now and at every login\n" +
		"  restart           Apply changes made in the config file\n" +
		"  status [--json]   Show whether Spoka is on, its microphone and settings\n" +
		"  mic ls            List microphones; * marks the one Spoka uses\n" +
		"  mic use <N|name>  Make Spoka use another microphone\n" +
		"  help [command]    Show help for a command\n" +
		"  version           Show the version\n" +
		"\nThe attenuation limit and the plugin path are set in the config file shown by 'spoka status'.\n"
	for _, args := range [][]string{{"help"}, {"-h"}, {"--help"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			var stdout, stderr strings.Builder

			code := Run(args, Deps{Version: "1.0.0"}, &stdout, &stderr)

			if code != 0 || stdout.String() != help || stderr.String() != "" {
				t.Errorf("Run(%q) = %d, stdout %q, stderr %q; want 0, stdout %q, empty stderr",
					args, code, stdout.String(), stderr.String(), help)
			}
		})
	}
}

func TestRun_CommandHelp_PrintsThatCommandsUsageAndExits0(t *testing.T) {
	const (
		start   = "Usage: spoka start\n\nTurn Spoka on, now and at every login.\n"
		stop    = "Usage: spoka stop\n\nTurn Spoka off, now and at every login.\n"
		restart = "Usage: spoka restart\n\nApply changes made in the config file.\n"
		status  = "Usage: spoka status [--json]\n\nShow whether Spoka is on, its microphone and settings.\nExit code: 0 when on, 3 when off.\n"
		mic     = "Usage: spoka mic ls\n       spoka mic use <N|name>\n\nList microphones or choose the one Spoka uses.\n"
		micLs   = "Usage: spoka mic ls\n\nList microphones; * marks the one Spoka uses.\n"
		micUse  = "Usage: spoka mic use <N|name>\n\nMake Spoka use another microphone.\n"
		help    = "Usage: spoka help [command]\n\nShow help for a command.\n"
		version = "Usage: spoka version\n\nShow the version.\n"
		serve   = "Usage: spoka serve\n\nRun the filter; started by the systemd unit.\n"
	)
	cases := []struct {
		args   []string
		stdout string
	}{
		{[]string{"help", "start"}, start},
		{[]string{"start", "--help"}, start},
		{[]string{"start", "-h"}, start},
		{[]string{"help", "stop"}, stop},
		{[]string{"stop", "-h"}, stop},
		{[]string{"help", "restart"}, restart},
		{[]string{"restart", "-h"}, restart},
		{[]string{"help", "status"}, status},
		{[]string{"status", "-h"}, status},
		{[]string{"help", "mic"}, mic},
		{[]string{"mic", "--help"}, mic},
		{[]string{"help", "mic", "ls"}, micLs},
		{[]string{"mic", "ls", "-h"}, micLs},
		{[]string{"help", "mic", "use"}, micUse},
		{[]string{"mic", "use", "-h"}, micUse}, // help wins over the missing <N|name>
		{[]string{"help", "help"}, help},
		{[]string{"help", "--help"}, help},
		{[]string{"help", "version"}, version},
		{[]string{"version", "-h"}, version},
		{[]string{"serve", "-h"}, serve},
	}
	for _, c := range cases {
		t.Run(strings.Join(c.args, " "), func(t *testing.T) {
			var stdout, stderr strings.Builder

			code := Run(c.args, Deps{Version: "1.0.0"}, &stdout, &stderr)

			if code != 0 || stdout.String() != c.stdout || stderr.String() != "" {
				t.Errorf("Run(%q) = %d, stdout %q, stderr %q; want 0, stdout %q, empty stderr",
					c.args, code, stdout.String(), stderr.String(), c.stdout)
			}
		})
	}
}

// usageRun runs args with no outside world; a panic in Run fails the test instead of crashing the binary.
func usageRun(t *testing.T, args []string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errOut strings.Builder
	code = -1
	func() {
		defer func() {
			if r := recover(); r != nil {
				t.Errorf("Run(%q) panicked: %v", args, r)
			}
		}()
		code = Run(args, Deps{Version: "1.0.0"}, &out, &errOut)
	}()
	return code, out.String(), errOut.String()
}

func TestRun_UsageError_Exits2WithReasonAndUsageOnStderr(t *testing.T) {
	const (
		top = "Usage: spoka <command> [flags]\nRun 'spoka help' to see the commands.\n"
		mic = "Usage: spoka mic ls\n       spoka mic use <N|name>\n"
	)
	cases := []struct {
		args   []string
		stderr string
	}{
		{[]string{}, "spoka: no command given\n" + top},
		{[]string{"foo"}, "spoka: unknown command \"foo\"\n" + top},
		{[]string{"Start"}, "spoka: unknown command \"Start\"\n" + top},
		{[]string{"serve-x"}, "spoka: unknown command \"serve-x\"\n" + top},
		{[]string{"help", "foo"}, "spoka: unknown command \"foo\"\n" + top},
		{[]string{"help", "serve"}, "spoka: unknown command \"serve\"\n" + top},
		{[]string{"help", "mic", "rm"}, "spoka: unknown command \"mic rm\"\n" + top},
		{[]string{"help", "start", "stop"}, "spoka: unknown command \"start stop\"\n" + top},
		{[]string{"version", "x"}, "spoka: version takes no arguments\nUsage: spoka version\n"},
		{[]string{"--version", "x"}, "spoka: version takes no arguments\nUsage: spoka version\n"},
		{[]string{"start", "x"}, "spoka: start takes no arguments\nUsage: spoka start\n"},
		{[]string{"stop", "x"}, "spoka: stop takes no arguments\nUsage: spoka stop\n"},
		{[]string{"restart", "x"}, "spoka: restart takes no arguments\nUsage: spoka restart\n"},
		{[]string{"status", "x"}, "spoka: status takes no arguments\nUsage: spoka status [--json]\n"},
		{[]string{"mic"}, "spoka: mic needs a subcommand: ls or use\n" + mic},
		{[]string{"mic", "rm"}, "spoka: unknown command \"mic rm\"\n" + mic},
		{[]string{"mic", "ls", "x"}, "spoka: mic ls takes no arguments\nUsage: spoka mic ls\n"},
		{[]string{"mic", "use"}, "spoka: mic use takes exactly one argument: <N|name>\nUsage: spoka mic use <N|name>\n"},
		{[]string{"mic", "use", "1", "2"}, "spoka: mic use takes exactly one argument: <N|name>\nUsage: spoka mic use <N|name>\n"},
		{[]string{"serve", "x"}, "spoka: serve takes no arguments\nUsage: spoka serve\n"},
	}
	for _, c := range cases {
		t.Run(strings.Join(c.args, " "), func(t *testing.T) {
			code, stdout, stderr := usageRun(t, c.args)

			if code != 2 || stdout != "" || stderr != c.stderr {
				t.Errorf("Run(%q) = %d, stdout %q, stderr %q; want 2, empty stdout, stderr %q",
					c.args, code, stdout, stderr, c.stderr)
			}
		})
	}
}

// The reason for an unknown flag is worded by the flag package; only its place in our message is ours.
func TestRun_UnknownFlag_Exits2WithAReasonNamingTheFlagAndTheUsage(t *testing.T) {
	const top = "Usage: spoka <command> [flags]\nRun 'spoka help' to see the commands.\n"
	cases := []struct {
		args  []string
		flag  string // as the reason names it
		usage string
	}{
		{[]string{"-v"}, "v", top},
		{[]string{"--json", "status"}, "json", top},
		{[]string{"help", "--json"}, "json", "Usage: spoka help [command]\n"},
		{[]string{"version", "--json"}, "json", "Usage: spoka version\n"},
		{[]string{"start", "--json"}, "json", "Usage: spoka start\n"},
		{[]string{"status", "--yaml"}, "yaml", "Usage: spoka status [--json]\n"},
		{[]string{"mic", "ls", "--json"}, "json", "Usage: spoka mic ls\n"},
		{[]string{"mic", "ls", "--yaml"}, "yaml", "Usage: spoka mic ls\n"},
		{[]string{"mic", "use", "-1"}, "1", "Usage: spoka mic use <N|name>\n"},
		{[]string{"serve", "--json"}, "json", "Usage: spoka serve\n"},
	}
	for _, c := range cases {
		t.Run(strings.Join(c.args, " "), func(t *testing.T) {
			code, stdout, stderr := usageRun(t, c.args)

			reason, isOurs := strings.CutPrefix(stderr, "spoka: ")
			reason, endsWithUsage := strings.CutSuffix(reason, "\n"+c.usage)
			if code != 2 || stdout != "" || !isOurs || !endsWithUsage || reason == "" || strings.Contains(reason, "\n") ||
				!strings.Contains(reason, c.flag) {
				t.Errorf("Run(%q) = %d, stdout %q, stderr %q; want 2, empty stdout, stderr \"spoka: <reason naming %s>\\n%s\"",
					c.args, code, stdout, stderr, c.flag, c.usage)
			}
		})
	}
}

func TestRun_StartWhenAlreadyActive_PrintsAlreadyOnAndChangesNothing(t *testing.T) {
	service := &fakeService{active: true}
	store := &fakeStore{}
	units := &fakeUnits{unit: staleUnit}
	deps := Deps{
		Version: "1.0.0",
		Service: service,
		Store:   store,
		Lister:  &fakeLister{err: errors.New("boom")},
		Units:   units,
	}
	var stdout, stderr strings.Builder

	code := Run([]string{"start"}, deps, &stdout, &stderr)

	if code != 0 || stdout.String() != "Spoka is already on\n" || stderr.String() != "" {
		t.Errorf("Run(start) = %d, stdout %q, stderr %q; want 0, stdout %q, empty stderr",
			code, stdout.String(), stderr.String(), "Spoka is already on\n")
	}
	if store.settings != nil {
		t.Errorf("config file was created: %+v", *store.settings)
	}
	if units.unit != staleUnit {
		t.Errorf("unit is %q; want %q, left as it was", units.unit, staleUnit)
	}
	if !service.active || service.enabled {
		t.Errorf("service active %v, enabled %v; want active, not enabled", service.active, service.enabled)
	}
}

func TestRun_StartOnFirstUse_CreatesConfigWithFirstMicAndTurnsOn(t *testing.T) {
	service := &fakeService{}
	store := &fakeStore{}
	units := &fakeUnits{}
	deps := Deps{
		Version: "1.0.0",
		Service: service,
		Store:   store,
		Lister:  &fakeLister{dump: []byte(twoMicDump)},
		Units:   units,
		Home:    "/home/u",
	}
	var stdout, stderr strings.Builder

	code := Run([]string{"start"}, deps, &stdout, &stderr)

	const want = "Created config file /cfg/spoka.conf\nMicrophone: Mic A (alsa_input.a)\nSpoka is on\n"
	if code != 0 || stdout.String() != want || stderr.String() != "" {
		t.Errorf("Run(start) = %d, stdout %q, stderr %q; want 0, stdout %q, empty stderr",
			code, stdout.String(), stderr.String(), want)
	}
	wantSettings := config.Defaults("/home/u")
	wantSettings.Mic = "alsa_input.a"
	if store.settings == nil || *store.settings != wantSettings {
		t.Errorf("config file holds %+v; want %+v", store.settings, wantSettings)
	}
	if units.unit != currentUnit {
		t.Errorf("unit is %q; want %q", units.unit, currentUnit)
	}
	if !service.active || !service.enabled {
		t.Errorf("service active %v, enabled %v; want active and enabled", service.active, service.enabled)
	}
}

func TestRun_StartWithExistingConfig_KeepsConfigReinstallsUnitAndTurnsOn(t *testing.T) {
	cases := []struct {
		name    string
		saved   config.Settings
		enabled bool // inactive but still enabled for login, e.g. after a failure
		want    string
	}{
		{"saved mic", config.Settings{Mic: "alsa_input.b", AttenuationLimitDB: 40, PluginPath: "/p/x.so"}, false,
			"Microphone: Mic B (alsa_input.b)\nSpoka is on\n"},
		{"empty mic", config.Settings{Mic: "", AttenuationLimitDB: 40, PluginPath: "/p/x.so"}, false,
			"Microphone: Mic A (alsa_input.a)\nSpoka is on\n"},
		{"inactive but enabled", config.Settings{Mic: "alsa_input.b", AttenuationLimitDB: 40, PluginPath: "/p/x.so"}, true,
			"Microphone: Mic B (alsa_input.b)\nSpoka is on\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			service := &fakeService{enabled: c.enabled}
			saved := c.saved
			store := &fakeStore{settings: &saved}
			units := &fakeUnits{unit: staleUnit} // installed by an older spoka
			deps := Deps{
				Version: "1.0.0",
				Home:    "/home/u",
				Service: service,
				Store:   store,
				Lister:  &fakeLister{dump: []byte(twoMicDump)},
				Units:   units,
			}
			var stdout, stderr strings.Builder

			code := Run([]string{"start"}, deps, &stdout, &stderr)

			if code != 0 || stdout.String() != c.want || stderr.String() != "" {
				t.Errorf("Run(start) = %d, stdout %q, stderr %q; want 0, stdout %q, empty stderr",
					code, stdout.String(), stderr.String(), c.want)
			}
			if store.saves != 0 || store.settings == nil || *store.settings != c.saved {
				t.Errorf("config saved %d times, holds %+v; want no save, %+v", store.saves, store.settings, c.saved)
			}
			if units.unit != currentUnit {
				t.Errorf("unit is %q; want %q (reinstalled on this start)", units.unit, currentUnit)
			}
			if !service.active || !service.enabled {
				t.Errorf("service active %v, enabled %v; want active and enabled", service.active, service.enabled)
			}
		})
	}
}

func TestRun_StartWithSavedMicNotConnected_UsesFirstMicWarnsAndKeepsSavedChoice(t *testing.T) {
	saved := config.Settings{Mic: "alsa_input.gone", AttenuationLimitDB: 40, PluginPath: "/p/x.so"}
	settings := saved
	store := &fakeStore{settings: &settings}
	service := &fakeService{}
	deps := Deps{
		Version: "1.0.0",
		Home:    "/home/u",
		Service: service,
		Store:   store,
		Lister:  &fakeLister{dump: []byte(twoMicDump)},
		Units:   &fakeUnits{},
	}
	var stdout, stderr strings.Builder

	code := Run([]string{"start"}, deps, &stdout, &stderr)

	const (
		wantOut = "Microphone: Mic A (alsa_input.a)\nSpoka is on\n"
		wantErr = "spoka: warning: microphone \"alsa_input.gone\" from the config is not connected, using \"alsa_input.a\"\n"
	)
	if code != 0 || stdout.String() != wantOut || stderr.String() != wantErr {
		t.Errorf("Run(start) = %d, stdout %q, stderr %q; want 0, stdout %q, stderr %q",
			code, stdout.String(), stderr.String(), wantOut, wantErr)
	}
	if store.saves != 0 || store.settings == nil || *store.settings != saved {
		t.Errorf("config saved %d times, holds %+v; want no save, %+v", store.saves, store.settings, saved)
	}
	if !service.active || !service.enabled {
		t.Errorf("service active %v, enabled %v; want active and enabled", service.active, service.enabled)
	}
}

func TestRun_StartWhenAStepFails_StopsLaterStepsAndExits1WithItsLine(t *testing.T) {
	boom := errors.New("boom")
	_, parseErr := devices.Parse([]byte("not json"))
	saved := config.Settings{Mic: "alsa_input.b", AttenuationLimitDB: 40, PluginPath: "/p/x.so"}
	created := config.Defaults("/home/u")
	created.Mic = "alsa_input.a"
	cases := []struct {
		name                        string
		existing                    *config.Settings // nil: first use, no config file
		isActiveErr, enableErr      error
		existsErr, loadErr, saveErr error
		dump                        string
		listErr, installErr         error
		wantErr                     string
		wantSettings                *config.Settings // the config file afterwards, nil: none
		wantUnit                    string
	}{
		{name: "is-active", isActiveErr: boom, dump: twoMicDump,
			wantErr: "spoka: cannot get the service state: boom — check that 'systemctl --user' works\n"},
		{name: "config exists", existsErr: boom, dump: twoMicDump,
			wantErr: "spoka: cannot check the config file /cfg/spoka.conf: boom — check access to its folder\n"},
		{name: "load", existing: &saved, loadErr: boom, dump: twoMicDump,
			wantErr:      "spoka: cannot read the config file /cfg/spoka.conf: boom — fix the file or delete it to get the defaults\n",
			wantSettings: &saved},
		{name: "device lister", listErr: boom,
			wantErr: "spoka: cannot list microphones: boom — check that PipeWire is running\n"},
		{name: "unparsable pw-dump", dump: "not json",
			wantErr: "spoka: cannot list microphones: " + parseErr.Error() + " — check that PipeWire is running\n"},
		{name: "no physical microphone", dump: "[]",
			wantErr: "spoka: no physical microphone found — connect a microphone and try again\n"},
		{name: "save", saveErr: boom, dump: twoMicDump,
			wantErr: "spoka: cannot save the config file /cfg/spoka.conf: boom — check that its folder is writable\n"},
		{name: "unit install keeps the created config", installErr: boom, dump: twoMicDump,
			wantErr:      "spoka: cannot install the systemd unit: boom — check that ~/.config/systemd/user is writable\n",
			wantSettings: &created},
		{name: "enable --now", existing: &saved, enableErr: boom, dump: twoMicDump,
			wantErr:      "spoka: cannot start the service: boom — see 'journalctl --user -u spoka'\n",
			wantSettings: &saved, wantUnit: currentUnit},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			service := &fakeService{isActiveErr: c.isActiveErr, enableErr: c.enableErr}
			store := &fakeStore{existsErr: c.existsErr, loadErr: c.loadErr, saveErr: c.saveErr}
			if c.existing != nil {
				existing := *c.existing
				store.settings = &existing
			}
			units := &fakeUnits{err: c.installErr}
			deps := Deps{
				Version: "1.0.0",
				Home:    "/home/u",
				Service: service,
				Store:   store,
				Lister:  &fakeLister{dump: []byte(c.dump), err: c.listErr},
				Units:   units,
			}
			var stdout, stderr strings.Builder

			code := Run([]string{"start"}, deps, &stdout, &stderr)

			if code != 1 || stdout.String() != "" || stderr.String() != c.wantErr {
				t.Errorf("Run(start) = %d, stdout %q, stderr %q; want 1, empty stdout, stderr %q",
					code, stdout.String(), stderr.String(), c.wantErr)
			}
			if (store.settings == nil) != (c.wantSettings == nil) ||
				(store.settings != nil && *store.settings != *c.wantSettings) {
				t.Errorf("config file holds %+v; want %+v", store.settings, c.wantSettings)
			}
			if units.unit != c.wantUnit {
				t.Errorf("unit is %q; want %q", units.unit, c.wantUnit)
			}
			if service.active || service.enabled {
				t.Errorf("service active %v, enabled %v; want inactive, not enabled", service.active, service.enabled)
			}
		})
	}
}

func TestRun_Stop_DisablesNowAndReportsOff(t *testing.T) {
	cases := []struct {
		name            string
		active, enabled bool
		wantOut         string
	}{
		{"active and enabled", true, true, "Spoka is off\n"},
		{"already off", false, false, "Spoka is already off\n"},
		{"inactive but still enabled", false, true, "Spoka is already off\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			service := &fakeService{active: c.active, enabled: c.enabled}
			deps := Deps{Version: "1.0.0", Home: "/home/u", Service: service}
			var stdout, stderr strings.Builder

			code := Run([]string{"stop"}, deps, &stdout, &stderr)

			if code != 0 || stdout.String() != c.wantOut || stderr.String() != "" {
				t.Errorf("Run(stop) = %d, stdout %q, stderr %q; want 0, stdout %q, empty stderr",
					code, stdout.String(), stderr.String(), c.wantOut)
			}
			if service.active || service.enabled {
				t.Errorf("service active %v, enabled %v; want inactive, not enabled", service.active, service.enabled)
			}
		})
	}
}

func TestRun_StopWhenAStepFails_Exits1LeavingStateUnchanged(t *testing.T) {
	boom := errors.New("boom")
	cases := []struct {
		name                    string
		active                  bool // enabled in every case
		isActiveErr, disableErr error
		wantErr                 string
	}{
		{name: "disable fails", active: true, disableErr: boom,
			wantErr: "spoka: cannot stop the service: boom — see 'journalctl --user -u spoka'\n"},
		{name: "disable fails when already off", disableErr: boom,
			wantErr: "spoka: cannot stop the service: boom — see 'journalctl --user -u spoka'\n"},
		{name: "is-active fails", active: true, isActiveErr: boom,
			wantErr: "spoka: cannot get the service state: boom — check that 'systemctl --user' works\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			service := &fakeService{active: c.active, enabled: true, isActiveErr: c.isActiveErr, disableErr: c.disableErr}
			deps := Deps{Version: "1.0.0", Home: "/home/u", Service: service}
			var stdout, stderr strings.Builder

			code := Run([]string{"stop"}, deps, &stdout, &stderr)

			if code != 1 || stdout.String() != "" || stderr.String() != c.wantErr {
				t.Errorf("Run(stop) = %d, stdout %q, stderr %q; want 1, empty stdout, stderr %q",
					code, stdout.String(), stderr.String(), c.wantErr)
			}
			if service.active != c.active || !service.enabled {
				t.Errorf("service active %v, enabled %v; want active %v, enabled", service.active, service.enabled, c.active)
			}
		})
	}
}

func TestRun_RestartWhenOn_RunsWithTheEditedConfigFile(t *testing.T) {
	old := config.Settings{Mic: "alsa_input.a", AttenuationLimitDB: 40, PluginPath: "/p/x.so"}
	edited := config.Settings{Mic: "alsa_input.a", AttenuationLimitDB: 20, PluginPath: "/p/x.so"}
	store := &fakeStore{settings: &edited}
	service := &fakeService{active: true, enabled: true, config: store, runs: old}
	deps := Deps{Version: "1.0.0", Home: "/home/u", Service: service, Store: store}
	var stdout, stderr strings.Builder

	code := Run([]string{"restart"}, deps, &stdout, &stderr)

	if code != 0 || stdout.String() != "Spoka restarted\n" || stderr.String() != "" {
		t.Errorf("Run(restart) = %d, stdout %q, stderr %q; want 0, stdout %q, empty stderr",
			code, stdout.String(), stderr.String(), "Spoka restarted\n")
	}
	if !service.active || service.runs != edited {
		t.Errorf("service active %v, runs with %+v; want active with %+v", service.active, service.runs, edited)
	}
}

func TestRun_RestartWhenOffOrAStepFails_Exits1WithoutRestarting(t *testing.T) {
	boom := errors.New("boom")
	cases := []struct {
		name                             string
		active                           bool
		isActiveErr, loadErr, restartErr error
		wantErr                          string
	}{
		{name: "off",
			wantErr: "spoka: Spoka is off — run 'spoka start' to turn it on\n"},
		{name: "broken config", active: true, loadErr: boom,
			wantErr: "spoka: cannot read the config file /cfg/spoka.conf: boom — fix the file or delete it to get the defaults\n"},
		{name: "restart fails", active: true, restartErr: boom,
			wantErr: "spoka: cannot restart the service: boom — see 'journalctl --user -u spoka'\n"},
		{name: "is-active fails", active: true, isActiveErr: boom,
			wantErr: "spoka: cannot get the service state: boom — check that 'systemctl --user' works\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			settings := config.Defaults("/home/u")
			store := &fakeStore{settings: &settings, loadErr: c.loadErr}
			service := &fakeService{active: c.active, enabled: c.active, config: store, isActiveErr: c.isActiveErr, restartErr: c.restartErr}
			deps := Deps{Version: "1.0.0", Home: "/home/u", Service: service, Store: store}
			var stdout, stderr strings.Builder

			code := Run([]string{"restart"}, deps, &stdout, &stderr)

			if code != 1 || stdout.String() != "" || stderr.String() != c.wantErr {
				t.Errorf("Run(restart) = %d, stdout %q, stderr %q; want 1, empty stdout, stderr %q",
					code, stdout.String(), stderr.String(), c.wantErr)
			}
			if service.active != c.active || service.restarts != 0 {
				t.Errorf("service active %v, restarts %d; want active %v, restarts 0",
					service.active, service.restarts, c.active)
			}
		})
	}
}

func TestRun_Status_PrintsStateMicLimitAndConfigFileExits0On3OffOr1WhenAStepFails(t *testing.T) {
	boom := errors.New("boom")
	saved := func(mic string, limit int) *config.Settings {
		s := config.Defaults("/home/u")
		s.Mic, s.AttenuationLimitDB = mic, limit
		return &s
	}
	cases := []struct {
		name                 string
		active               bool
		settings             *config.Settings
		isActiveErr, loadErr error
		wantCode             int
		wantOut, wantErr     string
	}{
		{name: "on", active: true, settings: saved("alsa_input.a", 40),
			wantOut: "Spoka: on\nMicrophone: alsa_input.a\nAttenuation limit: 40 dB\nConfig file: /cfg/spoka.conf\n"},
		{name: "off", settings: saved("alsa_input.a", 40), wantCode: 3,
			wantOut: "Spoka: off\nMicrophone: alsa_input.a\nAttenuation limit: 40 dB\nConfig file: /cfg/spoka.conf\n"},
		{name: "no config file", wantCode: 3,
			wantOut: "Spoka: off\nMicrophone: not chosen (the first one found is used)\nAttenuation limit: 100 dB\nConfig file: /cfg/spoka.conf\n"},
		{name: "limit 0", active: true, settings: saved("alsa_input.b", 0),
			wantOut: "Spoka: on\nMicrophone: alsa_input.b\nAttenuation limit: 0 dB\nConfig file: /cfg/spoka.conf\n"},
		{name: "is-active fails", isActiveErr: boom, settings: saved("alsa_input.a", 40), wantCode: 1,
			wantErr: "spoka: cannot get the service state: boom — check that 'systemctl --user' works\n"},
		{name: "load fails when off", loadErr: boom, wantCode: 1,
			wantErr: "spoka: cannot read the config file /cfg/spoka.conf: boom — fix the file or delete it to get the defaults\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			deps := Deps{
				Version: "1.0.0",
				Home:    "/home/u",
				Service: &fakeService{active: c.active, enabled: c.active, isActiveErr: c.isActiveErr},
				Store:   &fakeStore{settings: c.settings, loadErr: c.loadErr},
				Lister:  &fakeLister{err: boom}, // status does not need PipeWire
				Units:   &fakeUnits{},
			}
			var stdout, stderr strings.Builder

			code := Run([]string{"status"}, deps, &stdout, &stderr)

			if code != c.wantCode || stdout.String() != c.wantOut || stderr.String() != c.wantErr {
				t.Errorf("Run(status) = %d, stdout %q, stderr %q; want %d, stdout %q, stderr %q",
					code, stdout.String(), stderr.String(), c.wantCode, c.wantOut, c.wantErr)
			}
		})
	}
}

func TestRun_StatusJSON_PrintsOneJSONLineWithSameExitCodes(t *testing.T) {
	boom := errors.New("boom")
	saved := config.Defaults("/home/u")
	saved.Mic, saved.AttenuationLimitDB = "alsa_input.a", 40
	cases := []struct {
		name                 string
		active               bool
		settings             *config.Settings
		isActiveErr, loadErr error
		wantCode             int
		wantOut, wantErr     string
	}{
		{name: "on", active: true, settings: &saved,
			wantOut: "{\"on\":true,\"mic\":\"alsa_input.a\",\"attenuation_limit_db\":40,\"config_file\":\"/cfg/spoka.conf\"}\n"},
		{name: "off without config file", wantCode: 3,
			wantOut: "{\"on\":false,\"mic\":\"\",\"attenuation_limit_db\":100,\"config_file\":\"/cfg/spoka.conf\"}\n"},
		{name: "is-active fails", isActiveErr: boom, settings: &saved, wantCode: 1,
			wantErr: "spoka: cannot get the service state: boom — check that 'systemctl --user' works\n"},
		{name: "load fails", active: true, loadErr: boom, wantCode: 1,
			wantErr: "spoka: cannot read the config file /cfg/spoka.conf: boom — fix the file or delete it to get the defaults\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			deps := Deps{
				Version: "1.0.0",
				Home:    "/home/u",
				Service: &fakeService{active: c.active, enabled: c.active, isActiveErr: c.isActiveErr},
				Store:   &fakeStore{settings: c.settings, loadErr: c.loadErr},
				Lister:  &fakeLister{err: boom}, // status does not need PipeWire
				Units:   &fakeUnits{},
			}
			var stdout, stderr strings.Builder

			code := Run([]string{"status", "--json"}, deps, &stdout, &stderr)

			if code != c.wantCode || stdout.String() != c.wantOut || stderr.String() != c.wantErr {
				t.Errorf("Run(status --json) = %d, stdout %q, stderr %q; want %d, stdout %q, stderr %q",
					code, stdout.String(), stderr.String(), c.wantCode, c.wantOut, c.wantErr)
			}
		})
	}
}

func TestRun_MicLs_ListsNumberedMicsMarkingTheUsedOneOrExits1(t *testing.T) {
	boom := errors.New("boom")
	const oneMicDump = `[
{"type": "PipeWire:Interface:Node", "info": {"props": {"media.class": "Audio/Source", "node.name": "alsa_input.a", "node.description": "Mic A"}}}
]`
	withMic := func(mic string) *config.Settings {
		s := config.Defaults("/home/u")
		s.Mic = mic
		return &s
	}
	const (
		firstChosen = "* 1  Mic A (alsa_input.a)\n  2  Mic B (alsa_input.b)\n"
		noMic       = "spoka: no physical microphone found — connect a microphone and try again\n"
	)
	cases := []struct {
		name             string
		settings         *config.Settings // nil: no config file
		dump             string
		listErr, loadErr error
		wantCode         int
		wantOut, wantErr string
	}{
		{name: "one mic without config file", dump: oneMicDump,
			wantOut: "* 1  Mic A (alsa_input.a)\n"},
		{name: "saved second mic", settings: withMic("alsa_input.b"), dump: twoMicDump,
			wantOut: "  1  Mic A (alsa_input.a)\n* 2  Mic B (alsa_input.b)\n"},
		{name: "saved first mic", settings: withMic("alsa_input.a"), dump: twoMicDump,
			wantOut: firstChosen},
		{name: "no config file", dump: twoMicDump,
			wantOut: firstChosen},
		{name: "saved mic not chosen", settings: withMic(""), dump: twoMicDump,
			wantOut: firstChosen},
		{name: "saved mic not connected", settings: withMic("alsa_input.gone"), dump: twoMicDump,
			wantOut: firstChosen,
			wantErr: "spoka: warning: microphone \"alsa_input.gone\" from the config is not connected, using \"alsa_input.a\"\n"},
		{name: "no physical microphone", dump: "[]", wantCode: 1, wantErr: noMic},
		{name: "device lister fails", listErr: boom, wantCode: 1,
			wantErr: "spoka: cannot list microphones: boom — check that PipeWire is running\n"},
		{name: "load fails", settings: withMic("alsa_input.a"), loadErr: boom, dump: twoMicDump, wantCode: 1,
			wantErr: "spoka: cannot read the config file /cfg/spoka.conf: boom — fix the file or delete it to get the defaults\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			store := &fakeStore{loadErr: c.loadErr}
			if c.settings != nil {
				settings := *c.settings
				store.settings = &settings
			}
			deps := Deps{
				Version: "1.0.0",
				Home:    "/home/u",
				Service: &fakeService{},
				Store:   store,
				Lister:  &fakeLister{dump: []byte(c.dump), err: c.listErr},
				Units:   &fakeUnits{},
			}
			var stdout, stderr strings.Builder

			code := Run([]string{"mic", "ls"}, deps, &stdout, &stderr)

			if code != c.wantCode || stdout.String() != c.wantOut || stderr.String() != c.wantErr {
				t.Errorf("Run(mic ls) = %d, stdout %q, stderr %q; want %d, stdout %q, stderr %q",
					code, stdout.String(), stderr.String(), c.wantCode, c.wantOut, c.wantErr)
			}
			if store.saves != 0 || (store.settings == nil) != (c.settings == nil) ||
				(store.settings != nil && *store.settings != *c.settings) {
				t.Errorf("config saved %d times, holds %+v; want no save, %+v", store.saves, store.settings, c.settings)
			}
		})
	}
}

// micUseDeps is the outside world of 'spoka mic use' with Mic B and Mic A connected and Spoka off;
// the config file holds savedMic with a 40 dB limit and plugin /p/x.so.
func micUseDeps(savedMic string) (Deps, *fakeStore) {
	saved := config.Settings{Mic: savedMic, AttenuationLimitDB: 40, PluginPath: "/p/x.so"}
	store := &fakeStore{settings: &saved}
	return Deps{
		Version: "1.0.0",
		Home:    "/home/u",
		Service: &fakeService{config: store},
		Store:   store,
		Lister:  &fakeLister{dump: []byte(twoMicDump)},
	}, store
}

func TestRun_MicUseNumberInRange_SavesThatMic(t *testing.T) {
	cases := []struct {
		name, arg, savedMic string
		wantOut, wantMic    string
	}{
		{"1 lowest", "1", "alsa_input.b", "Microphone: Mic A (alsa_input.a)\n", "alsa_input.a"},
		{"2 count", "2", "alsa_input.a", "Microphone: Mic B (alsa_input.b)\n", "alsa_input.b"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			deps, store := micUseDeps(c.savedMic)
			var stdout, stderr strings.Builder

			code := Run([]string{"mic", "use", c.arg}, deps, &stdout, &stderr)

			if code != 0 || stdout.String() != c.wantOut || stderr.String() != "" {
				t.Errorf("Run(mic use %s) = %d, stdout %q, stderr %q; want 0, stdout %q, empty stderr",
					c.arg, code, stdout.String(), stderr.String(), c.wantOut)
			}
			want := config.Settings{Mic: c.wantMic, AttenuationLimitDB: 40, PluginPath: "/p/x.so"}
			if *store.settings != want {
				t.Errorf("config file holds %+v; want %+v", *store.settings, want)
			}
		})
	}
}

func TestRun_MicUseNumberOutOfRange_Exits1SavingNothing(t *testing.T) {
	const outOfRange = "spoka: no microphone number %s — choose 1 to 2 from 'spoka mic ls'\n"
	for _, arg := range []string{"0", "3"} { // below 1, and the mic count + 1
		t.Run(arg, func(t *testing.T) {
			deps, store := micUseDeps("alsa_input.b")
			saved := *store.settings
			var stdout, stderr strings.Builder

			code := Run([]string{"mic", "use", arg}, deps, &stdout, &stderr)

			wantErr := fmt.Sprintf(outOfRange, arg)
			if code != 1 || stdout.String() != "" || stderr.String() != wantErr {
				t.Errorf("Run(mic use %s) = %d, stdout %q, stderr %q; want 1, empty stdout, stderr %q",
					arg, code, stdout.String(), stderr.String(), wantErr)
			}
			if store.saves != 0 || *store.settings != saved {
				t.Errorf("config saved %d times, holds %+v; want no save, %+v", store.saves, *store.settings, saved)
			}
		})
	}
}

func TestRun_MicUseExactNodeName_SavesThatMic(t *testing.T) {
	deps, store := micUseDeps("alsa_input.a")
	var stdout, stderr strings.Builder

	code := Run([]string{"mic", "use", "alsa_input.b"}, deps, &stdout, &stderr)

	const wantOut = "Microphone: Mic B (alsa_input.b)\n"
	if code != 0 || stdout.String() != wantOut || stderr.String() != "" {
		t.Errorf("Run(mic use alsa_input.b) = %d, stdout %q, stderr %q; want 0, stdout %q, empty stderr",
			code, stdout.String(), stderr.String(), wantOut)
	}
	want := config.Settings{Mic: "alsa_input.b", AttenuationLimitDB: 40, PluginPath: "/p/x.so"}
	if *store.settings != want {
		t.Errorf("config file holds %+v; want %+v", *store.settings, want)
	}
}

func TestRun_MicUseNameNotAnExactNodeName_Exits1SavingNothing(t *testing.T) {
	const noSuchMic = "spoka: no microphone %q — choose a number or name from 'spoka mic ls'\n"
	cases := []struct{ name, arg string }{
		{"description", "Mic B"},
		{"prefix", "alsa_input"},
		{"other case", "ALSA_INPUT.B"},
		{"unknown word", "foo"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			deps, store := micUseDeps("alsa_input.a")
			saved := *store.settings
			var stdout, stderr strings.Builder

			code := Run([]string{"mic", "use", c.arg}, deps, &stdout, &stderr)

			wantErr := fmt.Sprintf(noSuchMic, c.arg)
			if code != 1 || stdout.String() != "" || stderr.String() != wantErr {
				t.Errorf("Run(mic use %s) = %d, stdout %q, stderr %q; want 1, empty stdout, stderr %q",
					c.arg, code, stdout.String(), stderr.String(), wantErr)
			}
			if store.saves != 0 || *store.settings != saved {
				t.Errorf("config saved %d times, holds %+v; want no save, %+v", store.saves, *store.settings, saved)
			}
		})
	}
}

func TestRun_MicUseWhenOff_SavesOnlyTheMicAndLeavesSpokaOff(t *testing.T) {
	chosen := config.Settings{Mic: "alsa_input.b", AttenuationLimitDB: 40, PluginPath: "/p/x.so"}
	defaultsChosen := config.Defaults("/home/u")
	defaultsChosen.Mic = "alsa_input.b"
	cases := []struct {
		name         string
		settings     *config.Settings // nil: no config file
		wantSettings config.Settings
	}{
		{"saved settings keep all but the mic", &config.Settings{Mic: "alsa_input.a", AttenuationLimitDB: 40, PluginPath: "/p/x.so"}, chosen},
		{"no config file saves the defaults with the mic", nil, defaultsChosen},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			store := &fakeStore{settings: c.settings}
			service := &fakeService{config: store}
			deps := Deps{Version: "1.0.0", Home: "/home/u", Service: service, Store: store, Lister: &fakeLister{dump: []byte(twoMicDump)}}
			var stdout, stderr strings.Builder

			code := Run([]string{"mic", "use", "2"}, deps, &stdout, &stderr)

			const wantOut = "Microphone: Mic B (alsa_input.b)\n"
			if code != 0 || stdout.String() != wantOut || stderr.String() != "" {
				t.Errorf("Run(mic use 2) = %d, stdout %q, stderr %q; want 0, stdout %q, empty stderr",
					code, stdout.String(), stderr.String(), wantOut)
			}
			if store.settings == nil || *store.settings != c.wantSettings {
				t.Errorf("config file holds %+v; want %+v", store.settings, c.wantSettings)
			}
			if service.active || service.enabled || service.restarts != 0 {
				t.Errorf("service active %v, enabled %v, restarts %d; want inactive, not enabled, restarts 0",
					service.active, service.enabled, service.restarts)
			}
		})
	}
}

func TestRun_MicUseWhenOn_SavesTheMicAndRestartsSpokaWithIt(t *testing.T) {
	saved := config.Settings{Mic: "alsa_input.a", AttenuationLimitDB: 40, PluginPath: "/p/x.so"}
	chosen := config.Settings{Mic: "alsa_input.b", AttenuationLimitDB: 40, PluginPath: "/p/x.so"}
	settings := saved
	store := &fakeStore{settings: &settings}
	service := &fakeService{active: true, enabled: true, config: store, runs: saved}
	deps := Deps{Version: "1.0.0", Home: "/home/u", Service: service, Store: store, Lister: &fakeLister{dump: []byte(twoMicDump)}}
	var stdout, stderr strings.Builder

	code := Run([]string{"mic", "use", "2"}, deps, &stdout, &stderr)

	const wantOut = "Microphone: Mic B (alsa_input.b)\nSpoka restarted\n"
	if code != 0 || stdout.String() != wantOut || stderr.String() != "" {
		t.Errorf("Run(mic use 2) = %d, stdout %q, stderr %q; want 0, stdout %q, empty stderr",
			code, stdout.String(), stderr.String(), wantOut)
	}
	if store.settings == nil || *store.settings != chosen {
		t.Errorf("config file holds %+v; want %+v", store.settings, chosen)
	}
	if !service.active || !service.enabled || service.runs != chosen {
		t.Errorf("service active %v, enabled %v, runs with %+v; want active and enabled with %+v",
			service.active, service.enabled, service.runs, chosen)
	}
}

func TestRun_MicUseWhenAStepBeforeTheSaveFails_Exits1SavingNothing(t *testing.T) {
	boom := errors.New("boom")
	cases := []struct {
		name                      string
		dump                      string
		loadErr, saveErr, listErr error
		wantErr                   string
	}{
		{name: "broken config never overwritten", dump: twoMicDump, loadErr: boom,
			wantErr: "spoka: cannot read the config file /cfg/spoka.conf: boom — fix the file or delete it to get the defaults\n"},
		{name: "device lister fails", listErr: boom,
			wantErr: "spoka: cannot list microphones: boom — check that PipeWire is running\n"},
		{name: "no physical microphone", dump: "[]",
			wantErr: "spoka: no physical microphone found — connect a microphone and try again\n"},
		{name: "save fails", dump: twoMicDump, saveErr: boom,
			wantErr: "spoka: cannot save the config file /cfg/spoka.conf: boom — check that its folder is writable\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			saved := config.Settings{Mic: "alsa_input.a", AttenuationLimitDB: 40, PluginPath: "/p/x.so"}
			settings := saved
			store := &fakeStore{settings: &settings, loadErr: c.loadErr, saveErr: c.saveErr}
			service := &fakeService{active: true, enabled: true, config: store}
			deps := Deps{Version: "1.0.0", Home: "/home/u", Service: service, Store: store, Lister: &fakeLister{dump: []byte(c.dump), err: c.listErr}}
			var stdout, stderr strings.Builder

			code := Run([]string{"mic", "use", "2"}, deps, &stdout, &stderr)

			if code != 1 || stdout.String() != "" || stderr.String() != c.wantErr {
				t.Errorf("Run(mic use 2) = %d, stdout %q, stderr %q; want 1, empty stdout, stderr %q",
					code, stdout.String(), stderr.String(), c.wantErr)
			}
			if store.saves != 0 || *store.settings != saved {
				t.Errorf("config saved %d times, holds %+v; want no save, %+v", store.saves, *store.settings, saved)
			}
			if !service.active || service.restarts != 0 {
				t.Errorf("service active %v, restarts %d; want active, restarts 0", service.active, service.restarts)
			}
		})
	}
}

func TestRun_MicUseWhenAStepAfterTheSaveFails_Exits1KeepingTheSave(t *testing.T) {
	boom := errors.New("boom")
	saved := config.Settings{Mic: "alsa_input.a", AttenuationLimitDB: 40, PluginPath: "/p/x.so"}
	chosen := config.Settings{Mic: "alsa_input.b", AttenuationLimitDB: 40, PluginPath: "/p/x.so"}
	cases := []struct {
		name                    string
		active                  bool
		isActiveErr, restartErr error
		wantErr                 string
	}{
		{name: "is-active fails", isActiveErr: boom,
			wantErr: "spoka: cannot get the service state: boom — check that 'systemctl --user' works\n"},
		{name: "restart fails", active: true, restartErr: boom,
			wantErr: "spoka: microphone saved but restart failed: boom — run 'spoka restart'\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			settings := saved
			store := &fakeStore{settings: &settings}
			service := &fakeService{active: c.active, enabled: c.active, config: store, runs: saved,
				isActiveErr: c.isActiveErr, restartErr: c.restartErr}
			deps := Deps{Version: "1.0.0", Home: "/home/u", Service: service, Store: store, Lister: &fakeLister{dump: []byte(twoMicDump)}}
			var stdout, stderr strings.Builder

			code := Run([]string{"mic", "use", "2"}, deps, &stdout, &stderr)

			if code != 1 || stdout.String() != "" || stderr.String() != c.wantErr {
				t.Errorf("Run(mic use 2) = %d, stdout %q, stderr %q; want 1, empty stdout, stderr %q",
					code, stdout.String(), stderr.String(), c.wantErr)
			}
			if *store.settings != chosen {
				t.Errorf("config file holds %+v; want %+v", *store.settings, chosen)
			}
			if service.active != c.active || service.restarts != 0 || service.runs != saved {
				t.Errorf("service active %v, restarts %d, runs with %+v; want active %v, restarts 0, still with %+v",
					service.active, service.restarts, service.runs, c.active, saved)
			}
		})
	}
}

func TestRun_Serve_WritesRenderedFilterConfigRunsSupervisorOnceAndExits0(t *testing.T) {
	const path = "/run/user/1000/spoka/filter.conf"
	saved := config.Settings{Mic: "alsa_input.b", AttenuationLimitDB: 40, PluginPath: "/p/x.so"}
	defaultsA := config.Defaults("/home/u")
	defaultsA.Mic = "alsa_input.a"
	cases := []struct {
		name     string
		settings *config.Settings // nil: no config file
		rendered config.Settings
	}{
		{name: "saved settings", settings: &saved, rendered: saved},
		{name: "no config file uses defaults with first mic", rendered: defaultsA},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			want, err := pwconf.Render(c.rendered)
			if err != nil {
				t.Fatalf("pwconf.Render(%+v): %v", c.rendered, err)
			}
			store := &fakeStore{}
			if c.settings != nil {
				settings := *c.settings
				store.settings = &settings
			}
			filter := &fakeFilter{path: path}
			supervisor := &fakeSupervisor{filter: filter}
			deps := Deps{
				Version:    "1.0.0",
				Home:       "/home/u",
				Service:    &fakeService{active: true, enabled: true},
				Store:      store,
				Lister:     &fakeLister{dump: []byte(twoMicDump)},
				Units:      &fakeUnits{},
				Filter:     filter,
				Supervisor: supervisor,
			}
			var stdout, stderr strings.Builder

			code := Run([]string{"serve"}, deps, &stdout, &stderr)

			if code != 0 || stdout.String() != "" || stderr.String() != "" {
				t.Errorf("Run(serve) = %d, stdout %q, stderr %q; want 0, empty, empty", code, stdout.String(), stderr.String())
			}
			if !filter.written || filter.content != want {
				t.Errorf("filter config written %v, holds %q; want %q", filter.written, filter.content, want)
			}
			if len(supervisor.paths) != 1 || supervisor.paths[0] != path || supervisor.seen[0] != want {
				t.Errorf("supervisor ran with paths %q seeing %q; want once with %q seeing %q", supervisor.paths, supervisor.seen, path, want)
			}
			if store.saves != 0 || (store.settings == nil) != (c.settings == nil) {
				t.Errorf("config saved %d times, holds %+v; want never saved", store.saves, store.settings)
			}
		})
	}
}

func TestRun_ServeWithSavedMicNotConnected_RendersFirstMicWarnsAndKeepsSavedChoice(t *testing.T) {
	const path = "/run/user/1000/spoka/filter.conf"
	saved := config.Settings{Mic: "alsa_input.gone", AttenuationLimitDB: 40, PluginPath: "/p/x.so"}
	rendered := saved
	rendered.Mic = "alsa_input.a"
	want, err := pwconf.Render(rendered)
	if err != nil {
		t.Fatalf("pwconf.Render(%+v): %v", rendered, err)
	}
	settings := saved
	store := &fakeStore{settings: &settings}
	filter := &fakeFilter{path: path}
	supervisor := &fakeSupervisor{filter: filter}
	deps := Deps{
		Version:    "1.0.0",
		Home:       "/home/u",
		Service:    &fakeService{active: true, enabled: true},
		Store:      store,
		Lister:     &fakeLister{dump: []byte(twoMicDump)},
		Units:      &fakeUnits{},
		Filter:     filter,
		Supervisor: supervisor,
	}
	var stdout, stderr strings.Builder

	code := Run([]string{"serve"}, deps, &stdout, &stderr)

	const wantErr = "spoka: warning: microphone \"alsa_input.gone\" from the config is not connected, using \"alsa_input.a\"\n"
	if code != 0 || stdout.String() != "" || stderr.String() != wantErr {
		t.Errorf("Run(serve) = %d, stdout %q, stderr %q; want 0, empty, stderr %q", code, stdout.String(), stderr.String(), wantErr)
	}
	if !filter.written || filter.content != want {
		t.Errorf("filter config written %v, holds %q; want %q", filter.written, filter.content, want)
	}
	if len(supervisor.paths) != 1 || supervisor.paths[0] != path {
		t.Errorf("supervisor ran with paths %q; want once with %q", supervisor.paths, path)
	}
	if store.saves != 0 || store.settings == nil || *store.settings != saved {
		t.Errorf("config saved %d times, holds %+v; want no save, %+v", store.saves, store.settings, saved)
	}
}

func TestRun_ServeWhenAStepFails_Exits1WithItsLineAndStartsNoFilter(t *testing.T) {
	const path = "/run/user/1000/spoka/filter.conf"
	boom := errors.New("boom")
	saved := config.Settings{Mic: "alsa_input.b", AttenuationLimitDB: 40, PluginPath: "/p/x.so"}
	// pw-dump lists one mic whose node name carries a BEL control character.
	const bellMicDump = `[
{"type": "PipeWire:Interface:Node", "info": {"props": {"media.class": "Audio/Source", "node.name": "alsa_input.\u0007bell", "node.description": "Bell"}}}
]`
	cases := []struct {
		name                       string
		loadErr, listErr, writeErr error
		superviseErr               error
		dump                       string
		wantErr                    string
		wantWritten                bool
		wantRuns                   int
	}{
		{name: "load", loadErr: boom, dump: twoMicDump,
			wantErr: "spoka: cannot read the config file /cfg/spoka.conf: boom — fix the file or delete it to get the defaults\n"},
		{name: "device lister", listErr: boom,
			wantErr: "spoka: cannot list microphones: boom — check that PipeWire is running\n"},
		{name: "no physical microphone", dump: "[]",
			wantErr: "spoka: no physical microphone found — connect a microphone and try again\n"},
		{name: "render rejects the mic name", dump: bellMicDump,
			wantErr: "spoka: warning: microphone \"alsa_input.b\" from the config is not connected, using \"alsa_input.\\abell\"\n" +
				"spoka: cannot build the filter config: mic name contains a control character — check the microphone and plugin path in /cfg/spoka.conf\n"},
		{name: "filter-config writer", writeErr: boom, dump: twoMicDump,
			wantErr: "spoka: cannot write the filter config: boom — check that the config folder is writable\n"},
		{name: "supervisor", superviseErr: boom, dump: twoMicDump,
			wantErr:     "spoka: the filter stopped: boom — see 'journalctl --user -u spoka'\n",
			wantWritten: true, wantRuns: 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			settings := saved
			store := &fakeStore{settings: &settings, loadErr: c.loadErr}
			filter := &fakeFilter{path: path, err: c.writeErr}
			supervisor := &fakeSupervisor{filter: filter, err: c.superviseErr}
			deps := Deps{
				Version:    "1.0.0",
				Home:       "/home/u",
				Service:    &fakeService{active: true, enabled: true},
				Store:      store,
				Lister:     &fakeLister{dump: []byte(c.dump), err: c.listErr},
				Units:      &fakeUnits{},
				Filter:     filter,
				Supervisor: supervisor,
			}
			var stdout, stderr strings.Builder

			code := Run([]string{"serve"}, deps, &stdout, &stderr)

			if code != 1 || stdout.String() != "" || stderr.String() != c.wantErr {
				t.Errorf("Run(serve) = %d, stdout %q, stderr %q; want 1, empty stdout, stderr %q",
					code, stdout.String(), stderr.String(), c.wantErr)
			}
			if filter.written != c.wantWritten {
				t.Errorf("filter config written %v (holds %q); want written %v", filter.written, filter.content, c.wantWritten)
			}
			if len(supervisor.paths) != c.wantRuns {
				t.Errorf("supervisor ran %d times with paths %q; want %d runs", len(supervisor.paths), supervisor.paths, c.wantRuns)
			}
			if store.saves != 0 || *store.settings != saved {
				t.Errorf("config saved %d times, holds %+v; want no save, %+v", store.saves, store.settings, saved)
			}
		})
	}
}
