package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/iotest"
	"testing/synctest"
	"time"

	"github.com/i-skidanov/spoka/internal/config"
	"github.com/i-skidanov/spoka/internal/devices"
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

func TestRun_HelpAndSetupHelpWithoutTerminal_ListSetupBeforeStartEndWithConfigLineAndExit0(t *testing.T) {
	const (
		help = "Usage: spoka <command> [flags]\n\nCommands:\n" +
			"  setup             Choose the noise model and the microphone\n" +
			"  start             Turn Spoka on, now and at every login\n" +
			"  stop              Turn Spoka off, now and at every login\n" +
			"  restart           Apply changes made in the config file\n" +
			"  status [--json]   Show whether Spoka is on, its microphone and settings\n" +
			"  mic ls            List microphones; * marks the one Spoka uses\n" +
			"  mic use <N|name>  Make Spoka use another microphone\n" +
			"  help [command]    Show help for a command\n" +
			"  version           Show the version\n" +
			"\nThe attenuation limit is set in the config file shown by 'spoka status'.\n"
		setup = "Usage: spoka setup\n\nChoose the noise model and the microphone; install the model if needed.\n"
	)
	cases := []struct {
		args   []string
		stdout string
	}{
		{[]string{"help"}, help},
		{[]string{"-h"}, help},
		{[]string{"--help"}, help},
		{[]string{"help", "setup"}, setup},
		{[]string{"setup", "-h"}, setup},
		{[]string{"setup", "--help"}, setup},
	}
	for _, c := range cases {
		t.Run(strings.Join(c.args, " "), func(t *testing.T) {
			var stdout, stderr strings.Builder

			// Deps has no terminal: standard input is not a terminal, help still comes first.
			code := Run(c.args, Deps{Version: "1.0.0"}, &stdout, &stderr)

			if code != 0 || stdout.String() != c.stdout || stderr.String() != "" {
				t.Errorf("Run(%q) = %d, stdout %q, stderr %q; want 0, stdout %q, empty stderr",
					c.args, code, stdout.String(), stderr.String(), c.stdout)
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

func TestRun_SetupWithArgumentOrJSONFlag_Exits2WithUsageErrorWithOrWithoutTerminal(t *testing.T) {
	cases := []struct {
		args   []string
		stderr string
	}{
		{[]string{"setup", "x"}, "spoka: setup takes no arguments\nUsage: spoka setup\n"},
		{[]string{"setup", "--json"}, "spoka: flag provided but not defined: -json\nUsage: spoka setup\n"},
	}
	for _, c := range cases {
		for _, terminal := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s terminal=%v", strings.Join(c.args, " "), terminal), func(t *testing.T) {
				var stdout, stderr strings.Builder

				code := Run(c.args, Deps{Version: "1.0.0", Terminal: fakeTerminal(terminal)}, &stdout, &stderr)

				if code != 2 || stdout.String() != "" || stderr.String() != c.stderr {
					t.Errorf("Run(%q) = %d, stdout %q, stderr %q; want 2, empty stdout, stderr %q",
						c.args, code, stdout.String(), stderr.String(), c.stderr)
				}
			})
		}
	}
}

// setupDeps is the outside world of 'spoka setup' on x86_64 at a terminal: Mic B and Mic A connected, Spoka off,
// store as the config file, no model installed, dfn3 alone in the catalog and stdin holding the typed answers.
func setupDeps(store *fakeStore, stdin io.Reader) Deps {
	return Deps{Version: "1.0.0", Service: &fakeService{config: store}, Store: store, Models: fakeModels(nil),
		Catalog: dfn3Catalog("not installed"), Lister: &fakeLister{dump: []byte(twoMicDump)},
		Terminal: fakeTerminal(true), Stdin: stdin, Arch: "x86_64"}
}

// Setup's questions with dfn3 not installed, as stdout shows them up to the microphone prompt.
const (
	micQuestion    = "* 1  Mic A (alsa_input.a)\n  2  Mic B (alsa_input.b)\nMicrophone number: "
	modelQuestion  = "  1  " + dfn3Line + "not installed\nModel number: "
	setupQuestions = modelQuestion + micQuestion
	cancelLine     = "spoka: setup cancelled — nothing changed\n"
)

func TestRun_SetupWithoutTerminal_Exits2AskingForATerminalReadingNothingAndSavingNothing(t *testing.T) {
	cases := []struct {
		name string
		dump string
	}{
		{"two mics", twoMicDump},
		{"no mic", "[]"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			saved := config.Settings{Mic: "alsa_input.a", AttenuationLimitDB: 40, Model: "dfn3"}
			store := storeWith(saved)
			const answers = "1\n2\n"
			stdin := strings.NewReader(answers)
			installer := &fakeInstaller{models: &fakeModels{}}
			deps := setupDeps(store, stdin)
			deps.Lister, deps.Terminal, deps.Installer = &fakeLister{dump: []byte(c.dump)}, fakeTerminal(false), installer
			var stdout, stderr strings.Builder

			code := Run([]string{"setup"}, deps, &stdout, &stderr)

			const wantErr = "spoka: setup asks questions — run it in a terminal\n"
			if code != 2 || stdout.String() != "" || stderr.String() != wantErr {
				t.Errorf("Run(setup) = %d, stdout %q, stderr %q; want 2, empty stdout, stderr %q",
					code, stdout.String(), stderr.String(), wantErr)
			}
			if stdin.Len() != len(answers) {
				t.Errorf("setup read %d bytes of standard input; want none", len(answers)-stdin.Len())
			}
			if store.saves != 0 || *store.settings != saved {
				t.Errorf("config saved %d times, holds %+v; want no save, %+v", store.saves, *store.settings, saved)
			}
			if len(installer.seen) != 0 {
				t.Errorf("installer ran %d times; want no install", len(installer.seen))
			}
		})
	}
}

func TestRun_SetupWithNoMicrophoneOrFailingPwDump_Exits1WithTheMicrophoneErrorBeforeAnyOtherCheck(t *testing.T) {
	const noMic = "spoka: no physical microphone found — connect a microphone and try again\n"
	cases := []struct {
		name   string
		arch   string
		store  *fakeStore
		lister *fakeLister
		stderr string
	}{
		{"no mic", "x86_64", &fakeStore{}, &fakeLister{dump: []byte("[]")}, noMic},
		{"no mic on riscv64", "riscv64", &fakeStore{}, &fakeLister{dump: []byte("[]")}, noMic},
		{"no mic with an unreadable config file", "x86_64", &fakeStore{loadErr: errors.New("load config: unexpected EOF")},
			&fakeLister{dump: []byte("[]")}, noMic},
		{"pw-dump fails", "x86_64", &fakeStore{}, &fakeLister{err: errors.New("boom")},
			"spoka: cannot list microphones: boom — check that PipeWire is running\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			deps := setupDeps(c.store, strings.NewReader("1\n1\n"))
			deps.Catalog, deps.Lister, deps.Arch = noModelOnRiscv64, c.lister, c.arch
			var stdout, stderr strings.Builder

			code := Run([]string{"setup"}, deps, &stdout, &stderr)

			if code != 1 || stdout.String() != "" || stderr.String() != c.stderr {
				t.Errorf("Run(setup) = %d, stdout %q, stderr %q; want 1, empty stdout, stderr %q",
					code, stdout.String(), stderr.String(), c.stderr)
			}
		})
	}
}

func TestRun_SetupWithMicrophoneAndUnreadableConfig_Exits1WithTheReadErrorEmptyStdoutAndNoSave(t *testing.T) {
	store := &fakeStore{loadErr: errors.New("boom")}
	deps := setupDeps(store, strings.NewReader("1\n1\n"))
	var stdout, stderr strings.Builder

	code := Run([]string{"setup"}, deps, &stdout, &stderr)

	const wantErr = "spoka: cannot read the config file /cfg/spoka.conf: boom — fix the file or delete it to get the defaults\n"
	if code != 1 || stdout.String() != "" || stderr.String() != wantErr || store.saves != 0 {
		t.Errorf("Run(setup) = %d, stdout %q, stderr %q, saves %d; want 1, empty stdout, stderr %q, no save",
			code, stdout.String(), stderr.String(), store.saves, wantErr)
	}
}

func TestRun_SetupOnRiscv64WithCatalogReportingNoneOrOneModelAvailable_Exits1WithNoModelLineOrAsksTheModelQuestion(t *testing.T) {
	saved := config.Settings{Mic: "alsa_input.a", AttenuationLimitDB: 40, Model: "dfn3"}
	cases := []struct {
		name    string
		catalog fakeCatalog
		stdout  string
		stderr  string
	}{
		{"no model available", noModelOnRiscv64, "", "spoka: no model can be installed on riscv64\n"},
		// Standard input ends at the model question, so setup is cancelled right after its prompt.
		{"one model available", dfn3Catalog("not installed"), modelQuestion, cancelLine},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			store := storeWith(saved)
			deps := setupDeps(store, strings.NewReader(""))
			deps.Catalog, deps.Arch = c.catalog, "riscv64"
			var stdout, stderr strings.Builder

			code := Run([]string{"setup"}, deps, &stdout, &stderr)

			if code != 1 || stdout.String() != c.stdout || stderr.String() != c.stderr || store.saves != 0 {
				t.Errorf("Run(setup) on riscv64 = %d, stdout %q, stderr %q, saves %d; want 1, stdout %q, stderr %q, no save",
					code, stdout.String(), stderr.String(), store.saves, c.stdout, c.stderr)
			}
		})
	}
}

func TestRun_SetupWithOnlyALaterModelAvailableOrAnEmptyCatalog_AsksTheModelQuestionOrExits1WithNoModelLine(t *testing.T) {
	const first = "First (first): small; audio up to 16 kHz; about 10 MB RAM; about 1 MB download; not available on aarch64"
	const second = "Second (second): small; audio up to 16 kHz; about 10 MB RAM; about 1 MB download; not available on aarch64"
	const third = "Third (third): small; audio up to 48 kHz; about 20 MB RAM; about 2 MB download; not installed"
	cases := []struct {
		name    string
		catalog fakeCatalog
		stdout  string
		stderr  string
	}{
		// Standard input ends at the model question, so setup is cancelled right after its prompt.
		{"only the third of three available", fakeCatalog{
			{ID: "first", Name: "First", Available: false, Line: first},
			{ID: "second", Name: "Second", Available: false, Line: second},
			{ID: "third", Name: "Third", Available: true, Line: third}},
			"  1  " + first + "\n  2  " + second + "\n  3  " + third + "\nModel number: ", cancelLine},
		{"empty catalog", fakeCatalog{}, "", "spoka: no model can be installed on aarch64\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			store := &fakeStore{}
			deps := setupDeps(store, strings.NewReader(""))
			deps.Catalog, deps.Arch = c.catalog, "aarch64"
			var stdout, stderr strings.Builder

			code := Run([]string{"setup"}, deps, &stdout, &stderr)

			if code != 1 || stdout.String() != c.stdout || stderr.String() != c.stderr || store.saves != 0 {
				t.Errorf("Run(setup) on aarch64 = %d, stdout %q, stderr %q, saves %d; want 1, stdout %q, stderr %q, no save",
					code, stdout.String(), stderr.String(), store.saves, c.stdout, c.stderr)
			}
		})
	}
}

func TestRun_SetupWhenTheMachineArchitectureCannotBeRead_Exits1WithTheArchitectureErrorAndNoPrompt(t *testing.T) {
	store := &fakeStore{}
	deps := setupDeps(store, strings.NewReader("1\n1\n"))
	deps.ArchErr = errors.New("uname: permission denied")
	var stdout, stderr strings.Builder

	code := Run([]string{"setup"}, deps, &stdout, &stderr)

	const wantErr = "spoka: cannot read the machine architecture: uname: permission denied\n"
	if code != 1 || stdout.String() != "" || stderr.String() != wantErr || store.saves != 0 {
		t.Errorf("Run(setup) with unreadable arch = %d, stdout %q, stderr %q, saves %d; want 1, empty stdout, stderr %q, no save",
			code, stdout.String(), stderr.String(), store.saves, wantErr)
	}
}

func TestRun_SetupStartsWithDfn3NotInstalledOrInstalledAndNamedInTheConfig_PrintsTheCatalogLineAndModelPromptBeforeAnyAnswer(t *testing.T) {
	cases := []struct {
		name      string
		store     *fakeStore
		installed fakeModels
		state     string // the install state the catalog line ends with
	}{
		{"not installed, no config", &fakeStore{}, nil, "not installed"},
		{"installed v0.5.6, named in the config", storeWith(config.Settings{Mic: "alsa_input.a", AttenuationLimitDB: 40, Model: "dfn3"}),
			fakeModels{"dfn3"}, "installed v0.5.6"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var stdout, stderr strings.Builder
			stdin := &unansweredStdin{stdout: &stdout}
			deps := setupDeps(c.store, stdin)
			deps.Models, deps.Catalog = c.installed, dfn3Catalog(c.state)

			Run([]string{"setup"}, deps, &stdout, &stderr)

			want := "  1  " + dfn3Line + c.state + "\nModel number: "
			if len(stdin.seen) == 0 || stdin.seen[0] != want {
				t.Errorf("Run(setup) stdout at the first read of standard input = %q (reads %d), stderr %q; want %q",
					stdin.seen, len(stdin.seen), stderr.String(), want)
			}
		})
	}
}

func TestRun_SetupModelAnswerOutOfRangeThenOne_PrintsTheRangeHintOnceThenTheMicrophoneList(t *testing.T) {
	deps := setupDeps(&fakeStore{}, strings.NewReader("5\n1\n"))
	var stdout, stderr strings.Builder

	Run([]string{"setup"}, deps, &stdout, &stderr)

	// Input ends at the microphone question, so stdout stops at its prompt.
	const want = modelQuestion + "Type a number from 1 to 1.\nModel number: " + micQuestion
	if stdout.String() != want {
		t.Errorf("Run(setup) with answers 5, 1: stdout %q, stderr %q; want stdout %q", stdout.String(), stderr.String(), want)
	}
}

func TestRun_SetupAnswerTwoUnavailableThenOne_PrintsNotAvailableOnArchThenTheMicrophoneQuestion(t *testing.T) {
	const old = "Old (old): small; audio up to 16 kHz; about 10 MB RAM; about 1 MB download; not available on x86_64"
	deps := setupDeps(&fakeStore{}, strings.NewReader("2\n1\n"))
	deps.Catalog = append(dfn3Catalog("not installed"), config.CatalogEntry{ID: "old", Name: "Old", Available: false, Line: old})
	var stdout, stderr strings.Builder

	Run([]string{"setup"}, deps, &stdout, &stderr)

	// Input ends at the microphone question, so stdout stops at its prompt.
	const want = "  1  " + dfn3Line + "not installed\n  2  " + old + "\nModel number: " +
		"Old is not available on x86_64.\nModel number: " + micQuestion
	if stdout.String() != want {
		t.Errorf("Run(setup) with answers 2, 1: stdout %q, stderr %q; want stdout %q", stdout.String(), stderr.String(), want)
	}
}

func TestRun_SetupChoosingAModelWhoseNameContainsSpaceParen_SavesThatModelsID(t *testing.T) {
	// The name and the line both hold " (" before the id, so only the catalog's id field names the model.
	const line = "Mini (beta) (mini): small; audio up to 16 kHz; about 10 MB RAM; about 1 MB download; installed v1"
	store := &fakeStore{}
	deps := setupDeps(store, strings.NewReader("1\n2\n"))
	deps.Models, deps.Catalog = fakeModels{"mini"}, fakeCatalog{{ID: "mini", Name: "Mini (beta)", Available: true, Line: line}}
	var stdout, stderr strings.Builder

	code := Run([]string{"setup"}, deps, &stdout, &stderr)

	const wantStdout = "  1  " + line + "\nModel number: " + micQuestion +
		"Model: Mini (beta) (mini)\nMicrophone: Mic B (alsa_input.b)\nRun 'spoka start' to turn Spoka on.\n"
	want := config.Settings{Mic: "alsa_input.b", AttenuationLimitDB: 100, Model: "mini"}
	if code != 0 || stdout.String() != wantStdout || stderr.String() != "" || store.settings == nil || *store.settings != want {
		t.Errorf("Run(setup) with answers 1, 2 = %d, stdout %q, stderr %q, saved %+v; want 0, stdout %q, empty stderr, saved %+v",
			code, stdout.String(), stderr.String(), store.settings, wantStdout, want)
	}
}

func TestRun_SetupModelAnswerFormats_AcceptsPaddedOrLeadingZeroOneAndRejectsEverythingElseWithTheRangeHint(t *testing.T) {
	const hint = "Type a number from 1 to 1.\nModel number: "
	cases := []struct {
		name   string
		answer string
		want   string // stdout up to the microphone prompt, where input ends
	}{
		{"01", "01\n", setupQuestions},
		{"22 digits", "0000000000000000000001\n", setupQuestions},
		{"padded", "  1  \n", setupQuestions},
		{"0", "0\n1\n", modelQuestion + hint + micQuestion},
		{"00", "00\n1\n", modelQuestion + hint + micQuestion},
		{"2", "2\n1\n", modelQuestion + hint + micQuestion},
		{"overflow", "99999999999999999999999\n1\n", modelQuestion + hint + micQuestion},
		{"empty", "\n1\n", modelQuestion + hint + micQuestion},
		{"plus", "+1\n1\n", modelQuestion + hint + micQuestion},
		{"minus", "-1\n1\n", modelQuestion + hint + micQuestion},
		{"decimal", "1.0\n1\n", modelQuestion + hint + micQuestion},
		{"inner space", "1 1\n1\n", modelQuestion + hint + micQuestion},
		{"id", "dfn3\n1\n", modelQuestion + hint + micQuestion},
		{"fullwidth", "１\n1\n", modelQuestion + hint + micQuestion},
		{"arabic-indic", "١\n1\n", modelQuestion + hint + micQuestion},
		{"100000 chars", strings.Repeat("x", 100000) + "\n1\n", modelQuestion + hint + micQuestion},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			deps := setupDeps(&fakeStore{}, strings.NewReader(c.answer))
			var stdout, stderr strings.Builder

			Run([]string{"setup"}, deps, &stdout, &stderr)

			if stdout.String() != c.want {
				t.Errorf("Run(setup) with model answer %.40q: stdout %q, stderr %q; want stdout %q",
					c.answer, stdout.String(), stderr.String(), c.want)
			}
		})
	}
}

func TestRun_SetupModelOneWithTwoMicrophones_ListsTheMicrophonesAsMicLsMarkingTheSavedOrFirstOne(t *testing.T) {
	const markA = "* 1  Mic A (alsa_input.a)\n  2  Mic B (alsa_input.b)\n"
	const markB = "  1  Mic A (alsa_input.a)\n* 2  Mic B (alsa_input.b)\n"
	cases := []struct {
		name    string
		saved   *config.Settings // nil means no config.json
		mics    string           // the lines of 'spoka mic ls' with this config
		warning string           // stderr of 'spoka mic ls' with this config
	}{
		{"no config", nil, markA, ""},
		{"saved mic B", &config.Settings{Mic: "alsa_input.b", AttenuationLimitDB: 40}, markB, ""},
		{"saved mic not connected", &config.Settings{Mic: "alsa_input.z", AttenuationLimitDB: 40}, markA,
			"spoka: warning: microphone \"alsa_input.z\" from the config is not connected, using \"alsa_input.a\"\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			deps := setupDeps(&fakeStore{settings: c.saved}, strings.NewReader("1\n"))
			var stdout, stderr strings.Builder

			Run([]string{"setup"}, deps, &stdout, &stderr)

			// Input ends at the microphone question, so stdout stops at its prompt and stderr may end with the cancel line.
			want := modelQuestion + c.mics + "Microphone number: "
			wantStderr := regexp.MustCompile("^" + regexp.QuoteMeta(c.warning) + "(" + regexp.QuoteMeta(cancelLine) + ")?$")
			if stdout.String() != want || !wantStderr.MatchString(stderr.String()) {
				t.Errorf("Run(setup) with answer 1: stdout %q, stderr %q; want stdout %q, stderr matching %q",
					stdout.String(), stderr.String(), want, wantStderr)
			}
		})
	}
}

func TestRun_SetupMicrophoneAnswers_RejectsOutOfRangeWithTheRangeHintAndSavesTheNumberedMic(t *testing.T) {
	const questions = "  1  " + dfn3Line + "installed v0.5.6\nModel number: " + micQuestion
	const hint = "Type a number from 1 to 2.\nMicrophone number: "
	cases := []struct {
		name    string
		input   string // strings.Reader hands all of it over in one Read
		hints   int
		wantMic string
		desc    string
	}{
		{"3 then 0 then 1", "1\n3\n0\n1\n", 2, "alsa_input.a", "Mic A"},
		{"1", "1\n1\n", 0, "alsa_input.a", "Mic A"},
		{"2", "1\n2\n", 0, "alsa_input.b", "Mic B"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			store := &fakeStore{}
			deps := setupDeps(store, strings.NewReader(c.input))
			// dfn3 is installed already, so setup needs no download.
			deps.Models, deps.Catalog = fakeModels{"dfn3"}, dfn3Catalog("installed v0.5.6")
			var stdout, stderr strings.Builder

			Run([]string{"setup"}, deps, &stdout, &stderr)

			// The closing lines belong to another item; if printed here they must be the exact ones.
			wantStdout := regexp.MustCompile("^" + regexp.QuoteMeta(questions+strings.Repeat(hint, c.hints)) +
				"(" + regexp.QuoteMeta("Model: DeepFilterNet3 (dfn3)\nMicrophone: "+c.desc+" ("+c.wantMic+")\nRun 'spoka start' to turn Spoka on.\n") + ")?$")
			if !wantStdout.MatchString(stdout.String()) || store.settings == nil || store.settings.Mic != c.wantMic || store.settings.Model != "dfn3" {
				t.Errorf("Run(setup) with input %q: stdout %q, stderr %q, saved %+v; want stdout matching %q and mic %q, model \"dfn3\" saved",
					c.input, stdout.String(), stderr.String(), store.settings, wantStdout, c.wantMic)
			}
		})
	}
}

func TestRun_SetupFirstRunAnswersOneThenTwo_InstallsDfn3AfterTheQuestionsSavesMicBAndModelAndTellsToStart(t *testing.T) {
	store := &fakeStore{}
	installed := fakeModels{}
	var stdout, stderr strings.Builder
	installer := &fakeInstaller{models: &installed, stdout: &stdout}
	deps := setupDeps(store, strings.NewReader("1\n2\n"))
	deps.Models, deps.Installer = &installed, installer

	code := Run([]string{"setup"}, deps, &stdout, &stderr)

	const closing = "Model: DeepFilterNet3 (dfn3)\nMicrophone: Mic B (alsa_input.b)\nRun 'spoka start' to turn Spoka on.\n"
	if code != 0 || stdout.String() != setupQuestions+closing || stderr.String() != "" {
		t.Errorf("Run(setup) with answers 1, 2 = %d, stdout %q, stderr %q; want 0, stdout %q, empty stderr",
			code, stdout.String(), stderr.String(), setupQuestions+closing)
	}
	if !reflect.DeepEqual(installer.seen, []string{setupQuestions}) || !installed.Installed("dfn3") {
		t.Errorf("installs ran with stdout %q, installed %q; want one dfn3 install once stdout held %q", installer.seen, installed, setupQuestions)
	}
	want := config.Settings{Mic: "alsa_input.b", AttenuationLimitDB: 100, Model: "dfn3"}
	if store.settings == nil || *store.settings != want {
		t.Errorf("config file holds %+v; want %+v", store.settings, want)
	}
}

func TestRun_SetupWithDfn3AlreadyInstalled_Exits0WithEmptyStderrAndRunsNoInstall(t *testing.T) {
	cases := []struct {
		name string
		err  error // what an install would answer
	}{
		{"installer free", nil},
		{"another install holds the lock", errBusy},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			installer := &fakeInstaller{models: &fakeModels{}, err: c.err}
			deps := setupDeps(&fakeStore{}, strings.NewReader("1\n1\n"))
			deps.Models, deps.Catalog, deps.Installer = fakeModels{"dfn3"}, dfn3Catalog("installed v0.5.5"), installer
			var stdout, stderr strings.Builder

			code := Run([]string{"setup"}, deps, &stdout, &stderr)

			if code != 0 || stderr.String() != "" || len(installer.seen) != 0 {
				t.Errorf("Run(setup) with dfn3 installed at v0.5.5 = %d, stderr %q, installs %d; want 0, empty stderr, no install",
					code, stderr.String(), len(installer.seen))
			}
		})
	}
}

func TestRun_SetupWithASavedLimit40_KeepsTheLimitAndSavesMicBAndDfn3(t *testing.T) {
	store := storeWith(config.Settings{Mic: "alsa_input.a", AttenuationLimitDB: 40})
	deps := setupDeps(store, strings.NewReader("1\n2\n"))
	deps.Models, deps.Catalog = fakeModels{"dfn3"}, dfn3Catalog("installed v0.5.6")
	var stdout, stderr strings.Builder

	code := Run([]string{"setup"}, deps, &stdout, &stderr)

	want := config.Settings{Mic: "alsa_input.b", AttenuationLimitDB: 40, Model: "dfn3"}
	if code != 0 || stderr.String() != "" || *store.settings != want {
		t.Errorf("Run(setup) with limit 40 saved and answers 1, 2 = %d, stderr %q, saved %+v; want 0, empty stderr, saved %+v",
			code, stderr.String(), *store.settings, want)
	}
}

func TestRun_SetupWhileSpokaIsOn_RestartsSpokaOrExits1KeepingTheSavedChoiceWhenTheRestartFails(t *testing.T) {
	const questions = "  1  " + dfn3Line + "installed v0.5.6\nModel number: " + micQuestion
	const closing = "Model: DeepFilterNet3 (dfn3)\nMicrophone: Mic B (alsa_input.b)\nSpoka restarted\n"
	cases := []struct {
		name       string
		restartErr error
		wantCode   int
		wantStdout string
		wantStderr string
	}{
		{"restart succeeds", nil, 0, questions + closing, ""},
		{"restart fails", errors.New("boom"), 1, questions, "spoka: setup saved but restart failed: boom — run 'spoka restart'\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			store := &fakeStore{}
			deps := setupDeps(store, strings.NewReader("1\n2\n"))
			deps.Service = &fakeService{active: true, config: store, restartErr: c.restartErr}
			deps.Models, deps.Catalog = fakeModels{"dfn3"}, dfn3Catalog("installed v0.5.6")
			var stdout, stderr strings.Builder

			code := Run([]string{"setup"}, deps, &stdout, &stderr)

			want := config.Settings{Mic: "alsa_input.b", AttenuationLimitDB: 100, Model: "dfn3"}
			if code != c.wantCode || stdout.String() != c.wantStdout || stderr.String() != c.wantStderr || store.settings == nil || *store.settings != want {
				t.Errorf("Run(setup) with Spoka on, answers 1, 2 = %d, stdout %q, stderr %q, saved %+v; want %d, stdout %q, stderr %q, saved %+v",
					code, stdout.String(), stderr.String(), store.settings, c.wantCode, c.wantStdout, c.wantStderr, want)
			}
		})
	}
}

func TestRun_SetupWhenTheStateCannotBeReadAfterTheSave_Exits1WithTheStateErrorKeepingTheSavedChoice(t *testing.T) {
	store := &fakeStore{}
	deps := setupDeps(store, strings.NewReader("1\n2\n"))
	deps.Service = &fakeService{config: store, isActiveErr: errors.New("boom")}
	deps.Models, deps.Catalog = fakeModels{"dfn3"}, dfn3Catalog("installed v0.5.6")
	var stdout, stderr strings.Builder

	code := Run([]string{"setup"}, deps, &stdout, &stderr)

	const wantStderr = "spoka: cannot get the service state: boom — check that 'systemctl --user' works\n"
	want := config.Settings{Mic: "alsa_input.b", AttenuationLimitDB: 100, Model: "dfn3"}
	if code != 1 || stderr.String() != wantStderr || store.settings == nil || *store.settings != want {
		t.Errorf("Run(setup) with an unreadable service state = %d, stderr %q, saved %+v; want 1, stderr %q, saved %+v",
			code, stderr.String(), store.settings, wantStderr, want)
	}
}

func TestRun_SetupWhenSavingTheConfigFails_Exits1WithTheSaveErrorNoClosingLinesAndDfn3Installed(t *testing.T) {
	store := &fakeStore{saveErr: errors.New("boom")}
	installed := fakeModels{}
	deps := setupDeps(store, strings.NewReader("1\n2\n"))
	deps.Models, deps.Installer = &installed, &fakeInstaller{models: &installed}
	var stdout, stderr strings.Builder

	code := Run([]string{"setup"}, deps, &stdout, &stderr)

	const wantStderr = "spoka: cannot save the config file /cfg/spoka.conf: boom — check that its folder is writable\n"
	if code != 1 || stdout.String() != setupQuestions || stderr.String() != wantStderr || !installed.Installed("dfn3") {
		t.Errorf("Run(setup) with a failing save = %d, stdout %q, stderr %q, installed %q; want 1, stdout %q, stderr %q, dfn3 installed",
			code, stdout.String(), stderr.String(), installed, setupQuestions, wantStderr)
	}
}

func TestRun_SetupWhenTheInstallerFails_Exits1WithItsErrorOnceNoClosingLinesAndConfigUntouched(t *testing.T) {
	installers := []struct {
		name string
		err  error
	}{
		{"download fails", errors.New("download of libdeep_filter_ladspa-0.5.6-x86_64-unknown-linux-gnu.so failed: connection reset — check the connection and try again")},
		{"another install holds the lock", errBusy},
	}
	configs := []struct {
		name  string
		saved *config.Settings // nil means no config.json
	}{
		{"no config.json", nil},
		{"existing config.json", &config.Settings{Mic: "alsa_input.a", AttenuationLimitDB: 40}},
	}
	for _, in := range installers {
		for _, f := range configs {
			t.Run(in.name+", "+f.name, func(t *testing.T) {
				store := &fakeStore{settings: f.saved}
				installed := fakeModels{}
				deps := setupDeps(store, strings.NewReader("1\n2\n"))
				deps.Models, deps.Installer = &installed, &fakeInstaller{models: &installed, err: in.err}
				var stdout, stderr strings.Builder

				code := Run([]string{"setup"}, deps, &stdout, &stderr)

				wantStderr := "spoka: " + in.err.Error() + "\n"
				if code != 1 || stdout.String() != setupQuestions || stderr.String() != wantStderr {
					t.Errorf("Run(setup) with a failing installer = %d, stdout %q, stderr %q; want 1, stdout %q, stderr %q",
						code, stdout.String(), stderr.String(), setupQuestions, wantStderr)
				}
				if store.saves != 0 || store.settings != f.saved {
					t.Errorf("config saved %d times, holds %+v; want no save, %+v", store.saves, store.settings, f.saved)
				}
			})
		}
	}
}

func TestRun_SetupWhenStdinEndsOrFailsAtAQuestion_Exits1WithTheCancelLineAndChangesNothing(t *testing.T) {
	inputs := []struct {
		name   string
		stdin  func() io.Reader
		prompt string // the question stdout ends with when input ends
	}{
		{"ends at Model number", func() io.Reader { return strings.NewReader("") }, "Model number: "},
		{"fails at Model number", func() io.Reader { return iotest.ErrReader(errors.New("input/output error")) }, "Model number: "},
		{"ends right after the rejected answer 5", func() io.Reader { return strings.NewReader("5\n") }, "Model number: "},
		{"ends at Microphone number", func() io.Reader { return strings.NewReader("1\n") }, "Microphone number: "},
		{"fails at Microphone number", func() io.Reader {
			return io.MultiReader(strings.NewReader("1\n"), iotest.ErrReader(errors.New("input/output error")))
		}, "Microphone number: "},
		{"1 without a newline then ends", func() io.Reader { return strings.NewReader("1") }, "Microphone number: "},
	}
	states := []struct {
		name      string
		saved     *config.Settings // nil means no config.json
		installed fakeModels
		state     string // the install state of dfn3's catalog line
	}{
		{"no config.json, dfn3 not installed", nil, nil, "not installed"},
		{"existing config.json, dfn3 installed", &config.Settings{Mic: "alsa_input.b", AttenuationLimitDB: 40, Model: "dfn3"},
			fakeModels{"dfn3"}, "installed v0.5.5"},
	}
	for _, in := range inputs {
		for _, s := range states {
			t.Run(in.name+", "+s.name, func(t *testing.T) {
				store := &fakeStore{settings: s.saved}
				installed := slices.Clone(s.installed)
				installer := &fakeInstaller{models: &installed}
				deps := setupDeps(store, in.stdin())
				deps.Models, deps.Catalog, deps.Installer = &installed, dfn3Catalog(s.state), installer
				var stdout, stderr strings.Builder

				code := Run([]string{"setup"}, deps, &stdout, &stderr)

				if code != 1 || stderr.String() != cancelLine {
					t.Errorf("Run(setup) = %d, stderr %q; want 1, stderr %q", code, stderr.String(), cancelLine)
				}
				if !strings.HasSuffix(stdout.String(), in.prompt) {
					t.Errorf("stdout = %q; want it ending in %q", stdout.String(), in.prompt)
				}
				if store.saves != 0 || store.settings != s.saved {
					t.Errorf("config saved %d times, holds %+v; want no save, %+v", store.saves, store.settings, s.saved)
				}
				if len(installer.seen) != 0 || !slices.Equal(installed, s.installed) {
					t.Errorf("installer ran %d times, installed %q; want no install, installed %q", len(installer.seen), installed, s.installed)
				}
			})
		}
	}
}

func TestRun_SetupInterruptedAtPwDumpAQuestionOrTheInstall_Exits1WithinHalfASecondWithTheCancelLineAndNoGoroutineLeft(t *testing.T) {
	// Each case makes the step it names send the interrupt; release lets a read or install that waits go once Run returned.
	cases := []struct {
		name       string
		arrange    func(deps *Deps, interrupt context.CancelFunc, release chan struct{})
		wantStdout string
	}{
		{"pw-dump killed by the interrupt", func(deps *Deps, interrupt context.CancelFunc, _ chan struct{}) {
			deps.Lister = &interruptedLister{interrupt: interrupt, err: errors.New("signal: interrupt")}
		}, ""},
		{"pw-dump finished as the interrupt came", func(deps *Deps, interrupt context.CancelFunc, _ chan struct{}) {
			deps.Lister = &interruptedLister{interrupt: interrupt, dump: []byte(twoMicDump)}
		}, ""},
		{"at Model number", func(deps *Deps, interrupt context.CancelFunc, release chan struct{}) {
			deps.Stdin = &interruptedStdin{answers: strings.NewReader(""), interrupt: interrupt, release: release}
		}, modelQuestion},
		{"at Microphone number", func(deps *Deps, interrupt context.CancelFunc, release chan struct{}) {
			deps.Stdin = &interruptedStdin{answers: strings.NewReader("1\n"), interrupt: interrupt, release: release}
		}, setupQuestions},
		{"during the install", func(deps *Deps, interrupt context.CancelFunc, release chan struct{}) {
			deps.Stdin = &interruptedStdin{answers: strings.NewReader("1\n2\n"), interrupt: func() {}, release: release}
			deps.Installer = &interruptedInstaller{interrupt: interrupt, release: release}
		}, setupQuestions},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// synctest fails the test if a goroutine started by Run is still blocked when the bubble ends.
			synctest.Test(t, func(t *testing.T) {
				ctx, interrupt := context.WithCancel(context.Background())
				defer interrupt()
				release := make(chan struct{})
				var stdout, stderr strings.Builder
				// Unless the case says otherwise, nobody presses Ctrl+C, no answer comes and no install is expected.
				deps := setupDeps(&fakeStore{}, &interruptedStdin{answers: strings.NewReader(""), interrupt: func() {}, release: release})
				deps.Installer = &fakeInstaller{models: &fakeModels{}, err: errors.New("no install expected")}
				deps.Interrupt = ctx
				c.arrange(&deps, interrupt, release)
				done := make(chan int, 1)

				go func() { done <- Run([]string{"setup"}, deps, &stdout, &stderr) }()

				var code int
				returned := true
				select {
				case code = <-done:
				case <-time.After(500 * time.Millisecond):
					returned = false
					close(release)
					code = <-done
				}
				if !returned || code != 1 || stdout.String() != c.wantStdout || stderr.String() != cancelLine {
					t.Errorf("Run(setup) interrupted %s: returned within 0.5 s %v, exit %d, stdout %q, stderr %q; want true, 1, stdout %q, stderr %q",
						c.name, returned, code, stdout.String(), stderr.String(), c.wantStdout, cancelLine)
				}
				if returned {
					close(release) // the waiting read or install ends, as at process exit
				}
			})
		})
	}
}

func TestRun_SetupInterruptedWhilePwDumpHangs_Exits1WithinHalfASecondWithTheCancelLine(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, interrupt := context.WithCancel(context.Background())
		defer interrupt()
		release := make(chan struct{})
		var stdout, stderr strings.Builder
		deps := setupDeps(&fakeStore{}, strings.NewReader(""))
		deps.Lister = &hangingLister{release: release}
		deps.Installer = &fakeInstaller{models: &fakeModels{}, err: errors.New("no install expected")}
		deps.Interrupt = ctx
		done := make(chan int, 1)

		go func() { done <- Run([]string{"setup"}, deps, &stdout, &stderr) }()
		synctest.Wait() // setup is waiting for pw-dump
		interrupt()

		var code int
		returned := true
		select {
		case code = <-done:
		case <-time.After(500 * time.Millisecond):
			returned = false
			close(release) // pw-dump ends, as at process exit
			code = <-done
		}
		if !returned || code != 1 || stdout.String() != "" || stderr.String() != cancelLine {
			t.Errorf("Run(setup) interrupted while pw-dump hangs: returned within 0.5 s %v, exit %d, stdout %q, stderr %q; want true, 1, \"\", %q",
				returned, code, stdout.String(), stderr.String(), cancelLine)
		}
	})
}

func TestRun_SetupMicrophoneAnswerAndInterruptBothReady_Exits1WithTheCancelLineAndSavesNothing(t *testing.T) {
	for name, installed := range map[string]fakeModels{"dfn3 not installed": nil, "dfn3 installed": {"dfn3"}} {
		t.Run(name, func(t *testing.T) {
			// Both ready makes a plain select pick either one; enough rounds make a lucky pass practically impossible.
			for round := range 100 {
				synctest.Test(t, func(t *testing.T) {
					ctx, interrupt := context.WithCancel(context.Background())
					defer interrupt()
					old := config.Settings{Mic: "alsa_input.a", AttenuationLimitDB: 40, Model: "dfn3"}
					store := storeWith(old)
					var stdout, stderr strings.Builder
					deps := setupDeps(store, &typedWithCtrlC{answers: []string{"1\n", "2\n"}, ctrlCAt: 1, interrupt: interrupt})
					deps.Models = installed
					deps.Installer = &fakeInstaller{models: &fakeModels{}, err: errors.New("no install expected")}
					deps.Interrupt = settledInterrupt{ctx}

					code := Run([]string{"setup"}, deps, &stdout, &stderr)

					if code != 1 || stderr.String() != cancelLine || store.saves != 0 || *store.settings != old {
						t.Fatalf("round %d: Run(setup) with answer 2 and Ctrl+C together at Microphone number = %d, stderr %q, saves %d, config %+v; want 1, stderr %q, no save, config %+v",
							round, code, stderr.String(), store.saves, *store.settings, cancelLine, old)
					}
				})
			}
		})
	}
}

func TestRun_SetupInterruptAfterTheInstallFinished_SavesTheChoiceWithoutTheCancelLineAndExits0(t *testing.T) {
	ctx, interrupt := context.WithCancel(context.Background())
	defer interrupt()
	store := &fakeStore{}
	installed := fakeModels{}
	deps := setupDeps(store, strings.NewReader("1\n2\n"))
	deps.Models = &installed
	deps.Installer = &finishedThenInterruptedInstaller{fakeInstaller{models: &installed}, interrupt}
	deps.Interrupt = ctx
	var stdout, stderr strings.Builder

	code := Run([]string{"setup"}, deps, &stdout, &stderr)

	const closing = "Model: DeepFilterNet3 (dfn3)\nMicrophone: Mic B (alsa_input.b)\nRun 'spoka start' to turn Spoka on.\n"
	want := config.Settings{Mic: "alsa_input.b", AttenuationLimitDB: 100, Model: "dfn3"}
	if code != 0 || stdout.String() != setupQuestions+closing || stderr.String() != "" || store.settings == nil || *store.settings != want {
		t.Errorf("Run(setup) with answers 1, 2 and Ctrl+C right after the install = %d, stdout %q, stderr %q, saved %+v; want 0, stdout %q, empty stderr, saved %+v",
			code, stdout.String(), stderr.String(), store.settings, setupQuestions+closing, want)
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

func TestRun_StartWithoutAnInstalledModel_Exits1WithSetupHintAndChangesNothing(t *testing.T) {
	cases := []struct {
		name      string
		saved     *config.Settings // nil means no config.json
		installed fakeModels
	}{
		{"no config.json, nothing installed", nil, nil},
		{"no config.json, dfn3 installed", nil, fakeModels{"dfn3"}},
		{"no model key", &config.Settings{Mic: "alsa_input.a", AttenuationLimitDB: 40}, fakeModels{"dfn3"}},
		{"dfn3 not installed", &config.Settings{Mic: "alsa_input.a", AttenuationLimitDB: 100, Model: "dfn3"}, nil},
		{"DFN3", &config.Settings{Mic: "alsa_input.a", AttenuationLimitDB: 100, Model: "DFN3"}, fakeModels{"dfn3"}},
		{"foo", &config.Settings{Mic: "alsa_input.a", AttenuationLimitDB: 100, Model: "foo"}, fakeModels{"dfn3"}},
	}
	for _, c := range cases {
		for _, on := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, on %v", c.name, on), func(t *testing.T) {
				store := &fakeStore{settings: c.saved}
				service := &fakeService{active: on, enabled: on}
				units := &fakeUnits{}
				deps := Deps{
					Version: "1.0.0",
					Service: service,
					Store:   store,
					Models:  c.installed,
					Lister:  &fakeLister{dump: []byte(twoMicDump)},
					Units:   units,
				}
				var stdout, stderr strings.Builder

				code := Run([]string{"start"}, deps, &stdout, &stderr)

				const wantErr = "spoka: no model installed — run 'spoka setup'\n"
				if code != 1 || stdout.String() != "" || stderr.String() != wantErr {
					t.Errorf("Run(start) = %d, stdout %q, stderr %q; want 1, empty stdout, stderr %q",
						code, stdout.String(), stderr.String(), wantErr)
				}
				if units.unit != noUnit {
					t.Errorf("unit is %q; want none written", units.unit)
				}
				if service.active != on || service.enabled != on || service.restarts != 0 {
					t.Errorf("service active %v, enabled %v, restarts %d; want active %v, enabled %v, no restart",
						service.active, service.enabled, service.restarts, on, on)
				}
				if store.saves != 0 || store.settings != c.saved {
					t.Errorf("config saved %d times, holds %+v; want no save, %+v", store.saves, store.settings, c.saved)
				}
			})
		}
	}
}

func TestRun_StartWhenAlreadyActive_PrintsAlreadyOnAndChangesNothing(t *testing.T) {
	saved := config.Settings{Mic: "alsa_input.b", AttenuationLimitDB: 40, Model: "dfn3"}
	settings := saved
	service := &fakeService{active: true}
	store := &fakeStore{settings: &settings}
	units := &fakeUnits{unit: staleUnit}
	deps := Deps{
		Version: "1.0.0",
		Service: service,
		Store:   store,
		Models:  fakeModels{"dfn3"},
		Lister:  &fakeLister{err: errors.New("boom")},
		Units:   units,
	}
	var stdout, stderr strings.Builder

	code := Run([]string{"start"}, deps, &stdout, &stderr)

	if code != 0 || stdout.String() != "Spoka is already on\n" || stderr.String() != "" {
		t.Errorf("Run(start) = %d, stdout %q, stderr %q; want 0, stdout %q, empty stderr",
			code, stdout.String(), stderr.String(), "Spoka is already on\n")
	}
	if store.saves != 0 || *store.settings != saved {
		t.Errorf("config saved %d times, holds %+v; want no save, %+v", store.saves, *store.settings, saved)
	}
	if units.unit != staleUnit {
		t.Errorf("unit is %q; want %q, left as it was", units.unit, staleUnit)
	}
	if !service.active || service.enabled {
		t.Errorf("service active %v, enabled %v; want active, not enabled", service.active, service.enabled)
	}
}

func TestRun_StartWithExistingConfig_KeepsConfigReinstallsUnitAndTurnsOn(t *testing.T) {
	cases := []struct {
		name    string
		saved   config.Settings
		enabled bool // inactive but still enabled for login, e.g. after a failure
		want    string
	}{
		{"saved mic", config.Settings{Mic: "alsa_input.b", AttenuationLimitDB: 40, Model: "dfn3"}, false,
			"Microphone: Mic B (alsa_input.b)\nSpoka is on\n"},
		{"empty mic", config.Settings{Mic: "", AttenuationLimitDB: 40, Model: "dfn3"}, false,
			"Microphone: Mic A (alsa_input.a)\nSpoka is on\n"},
		{"inactive but enabled", config.Settings{Mic: "alsa_input.b", AttenuationLimitDB: 40, Model: "dfn3"}, true,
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
				Service: service,
				Store:   store,
				Models:  fakeModels{"dfn3"},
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
	saved := config.Settings{Mic: "alsa_input.gone", AttenuationLimitDB: 40, Model: "dfn3"}
	settings := saved
	store := &fakeStore{settings: &settings}
	service := &fakeService{}
	deps := Deps{
		Version: "1.0.0",
		Service: service,
		Store:   store,
		Models:  fakeModels{"dfn3"},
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
	saved := config.Settings{Mic: "alsa_input.b", AttenuationLimitDB: 40, Model: "dfn3"}
	cases := []struct {
		name                   string
		isActiveErr, enableErr error
		loadErr                error
		dump                   string
		listErr, installErr    error
		wantErr                string
		wantUnit               string
	}{
		{name: "is-active", isActiveErr: boom, dump: twoMicDump,
			wantErr: "spoka: cannot get the service state: boom — check that 'systemctl --user' works\n"},
		{name: "load", loadErr: boom, dump: twoMicDump,
			wantErr: "spoka: cannot read the config file /cfg/spoka.conf: boom — fix the file or delete it to get the defaults\n"},
		{name: "device lister", listErr: boom,
			wantErr: "spoka: cannot list microphones: boom — check that PipeWire is running\n"},
		{name: "unparsable pw-dump", dump: "not json",
			wantErr: "spoka: cannot list microphones: " + parseErr.Error() + " — check that PipeWire is running\n"},
		{name: "no physical microphone", dump: "[]",
			wantErr: "spoka: no physical microphone found — connect a microphone and try again\n"},
		{name: "unit install", installErr: boom, dump: twoMicDump,
			wantErr: "spoka: cannot install the systemd unit: boom — check that ~/.config/systemd/user is writable\n"},
		{name: "enable --now", enableErr: boom, dump: twoMicDump,
			wantErr:  "spoka: cannot start the service: boom — see 'journalctl --user -u spoka'\n",
			wantUnit: currentUnit},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			service := &fakeService{isActiveErr: c.isActiveErr, enableErr: c.enableErr}
			existing := saved
			store := &fakeStore{settings: &existing, loadErr: c.loadErr}
			units := &fakeUnits{err: c.installErr}
			deps := Deps{
				Version: "1.0.0",
				Service: service,
				Store:   store,
				Models:  fakeModels{"dfn3"},
				Lister:  &fakeLister{dump: []byte(c.dump), err: c.listErr},
				Units:   units,
			}
			var stdout, stderr strings.Builder

			code := Run([]string{"start"}, deps, &stdout, &stderr)

			if code != 1 || stdout.String() != "" || stderr.String() != c.wantErr {
				t.Errorf("Run(start) = %d, stdout %q, stderr %q; want 1, empty stdout, stderr %q",
					code, stdout.String(), stderr.String(), c.wantErr)
			}
			if store.saves != 0 || *store.settings != saved {
				t.Errorf("config saved %d times, holds %+v; want no save, %+v", store.saves, *store.settings, saved)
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

func TestRun_StartWithModelsPortApartFromTheStore_TurnsOnWhenItReportsDfn3OrExits1WithSetupHint(t *testing.T) {
	cases := []struct {
		name      string
		installed fakeModels
		wantCode  int
		wantOut   string
		wantErr   string
		wantUnit  string
	}{
		{"Models reports dfn3 installed", fakeModels{"dfn3"}, 0, "Microphone: Mic A (alsa_input.a)\nSpoka is on\n", "", currentUnit},
		{"Models reports dfn3 not installed", fakeModels{}, 1, "", "spoka: no model installed — run 'spoka setup'\n", noUnit},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			saved := config.Settings{Mic: "alsa_input.a", AttenuationLimitDB: 100, Model: "dfn3"}
			settings := saved
			store := &fakeStore{settings: &settings} // knows nothing about models
			service := &fakeService{}
			units := &fakeUnits{}
			deps := Deps{
				Version: "1.0.0",
				Service: service,
				Store:   store,
				Lister:  &fakeLister{dump: []byte(twoMicDump)},
				Units:   units,
			}
			deps.Models = c.installed // a port of its own, apart from the Store
			var stdout, stderr strings.Builder

			code := Run([]string{"start"}, deps, &stdout, &stderr)

			if code != c.wantCode || stdout.String() != c.wantOut || stderr.String() != c.wantErr {
				t.Errorf("Run(start) = %d, stdout %q, stderr %q; want %d, stdout %q, stderr %q",
					code, stdout.String(), stderr.String(), c.wantCode, c.wantOut, c.wantErr)
			}
			wantOn := c.wantCode == 0
			if service.active != wantOn || service.enabled != wantOn {
				t.Errorf("service active %v, enabled %v; want both %v", service.active, service.enabled, wantOn)
			}
			if units.unit != c.wantUnit {
				t.Errorf("unit is %q; want %q", units.unit, c.wantUnit)
			}
			if store.saves != 0 || *store.settings != saved {
				t.Errorf("config saved %d times, holds %+v; want no save, %+v", store.saves, *store.settings, saved)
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
			deps := Deps{Version: "1.0.0", Service: service}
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
			deps := Deps{Version: "1.0.0", Service: service}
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
	old := config.Settings{Mic: "alsa_input.a", AttenuationLimitDB: 40, Model: "dfn3"}
	edited := config.Settings{Mic: "alsa_input.a", AttenuationLimitDB: 20, Model: "dfn3"}
	store := &fakeStore{settings: &edited}
	service := &fakeService{active: true, enabled: true, config: store, runs: old}
	deps := Deps{Version: "1.0.0", Service: service, Store: store, Models: fakeModels{"dfn3"}}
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
			settings := config.Settings{AttenuationLimitDB: 100, Model: "dfn3"}
			store := &fakeStore{settings: &settings, loadErr: c.loadErr}
			service := &fakeService{active: c.active, enabled: c.active, config: store, isActiveErr: c.isActiveErr, restartErr: c.restartErr}
			deps := Deps{Version: "1.0.0", Service: service, Store: store, Models: fakeModels{"dfn3"}}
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

func TestRun_RestartWithoutAnInstalledModelOrWithDfn3_Exits1WithSetupHintOrRestarts(t *testing.T) {
	const noModel = "spoka: no model installed — run 'spoka setup'\n"
	noModelKey := &config.Settings{Mic: "alsa_input.a", AttenuationLimitDB: 40}
	dfn3 := &config.Settings{Mic: "alsa_input.a", AttenuationLimitDB: 100, Model: "dfn3"}
	cases := []struct {
		name      string
		saved     *config.Settings // nil means no config.json
		installed fakeModels
		on        bool
		wantCode  int
		wantOut   string
		wantErr   string
	}{
		{"no model key, on", noModelKey, fakeModels{"dfn3"}, true, 1, "", noModel},
		{"no model key, off", noModelKey, fakeModels{"dfn3"}, false, 1, "", noModel},
		{"dfn3 not installed, on", dfn3, nil, true, 1, "", noModel},
		{"dfn3 not installed, off", dfn3, nil, false, 1, "", noModel},
		{"no config.json, on", nil, fakeModels{"dfn3"}, true, 1, "", noModel},
		{"no config.json, off", nil, fakeModels{"dfn3"}, false, 1, "", noModel},
		{"dfn3 installed, on", dfn3, fakeModels{"dfn3"}, true, 0, "Spoka restarted\n", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			store := &fakeStore{settings: c.saved}
			service := &fakeService{active: c.on, enabled: c.on, config: store}
			deps := Deps{Version: "1.0.0", Service: service, Store: store, Models: c.installed}
			var stdout, stderr strings.Builder

			code := Run([]string{"restart"}, deps, &stdout, &stderr)

			if code != c.wantCode || stdout.String() != c.wantOut || stderr.String() != c.wantErr {
				t.Errorf("Run(restart) = %d, stdout %q, stderr %q; want %d, stdout %q, stderr %q",
					code, stdout.String(), stderr.String(), c.wantCode, c.wantOut, c.wantErr)
			}
			wantRestarts := 1 - c.wantCode
			if service.active != c.on || service.restarts != wantRestarts {
				t.Errorf("service active %v, restarts %d; want active %v, restarts %d",
					service.active, service.restarts, c.on, wantRestarts)
			}
		})
	}
}

func TestRun_Status_PrintsStateMicLimitAndConfigFileExits0On3OffOr1WhenAStepFails(t *testing.T) {
	boom := errors.New("boom")
	saved := func(mic string, limit int) *config.Settings {
		s := defaultSettings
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
	saved := defaultSettings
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
		s := defaultSettings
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
	saved := config.Settings{Mic: savedMic, AttenuationLimitDB: 40, Model: "dfn3"}
	store := &fakeStore{settings: &saved}
	return Deps{
		Version: "1.0.0",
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
			want := config.Settings{Mic: c.wantMic, AttenuationLimitDB: 40, Model: "dfn3"}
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
	want := config.Settings{Mic: "alsa_input.b", AttenuationLimitDB: 40, Model: "dfn3"}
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
	chosen := config.Settings{Mic: "alsa_input.b", AttenuationLimitDB: 40, Model: "dfn3"}
	defaultsChosen := defaultSettings
	defaultsChosen.Mic = "alsa_input.b"
	cases := []struct {
		name         string
		settings     *config.Settings // nil: no config file
		wantSettings config.Settings
	}{
		{"saved settings keep all but the mic", &config.Settings{Mic: "alsa_input.a", AttenuationLimitDB: 40, Model: "dfn3"}, chosen},
		{"no config file saves the defaults with the mic", nil, defaultsChosen},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			store := &fakeStore{settings: c.settings}
			service := &fakeService{config: store}
			deps := Deps{Version: "1.0.0", Service: service, Store: store, Lister: &fakeLister{dump: []byte(twoMicDump)}}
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
	saved := config.Settings{Mic: "alsa_input.a", AttenuationLimitDB: 40, Model: "dfn3"}
	chosen := config.Settings{Mic: "alsa_input.b", AttenuationLimitDB: 40, Model: "dfn3"}
	settings := saved
	store := &fakeStore{settings: &settings}
	service := &fakeService{active: true, enabled: true, config: store, runs: saved}
	deps := Deps{Version: "1.0.0", Service: service, Store: store, Lister: &fakeLister{dump: []byte(twoMicDump)}}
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
			saved := config.Settings{Mic: "alsa_input.a", AttenuationLimitDB: 40, Model: "dfn3"}
			settings := saved
			store := &fakeStore{settings: &settings, loadErr: c.loadErr, saveErr: c.saveErr}
			service := &fakeService{active: true, enabled: true, config: store}
			deps := Deps{Version: "1.0.0", Service: service, Store: store, Lister: &fakeLister{dump: []byte(c.dump), err: c.listErr}}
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
	saved := config.Settings{Mic: "alsa_input.a", AttenuationLimitDB: 40, Model: "dfn3"}
	chosen := config.Settings{Mic: "alsa_input.b", AttenuationLimitDB: 40, Model: "dfn3"}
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
			deps := Deps{Version: "1.0.0", Service: service, Store: store, Lister: &fakeLister{dump: []byte(twoMicDump)}}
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

// rendersFor reports whether content is a filter config for s's mic and attenuation limit;
// the plugin line is left to the serve tests that install a model.
func rendersFor(content string, s config.Settings) bool {
	return strings.HasPrefix(content, "# Spoka: physical mic -> DeepFilterNet3 (LADSPA)") &&
		strings.Contains(content, fmt.Sprintf("\n        target.object = %q\n", s.Mic)) &&
		strings.Contains(content, fmt.Sprintf("\n            control = { \"Attenuation Limit (dB)\" = %d } }\n", s.AttenuationLimitDB))
}

func TestRun_Serve_WritesRenderedFilterConfigRunsSupervisorOnceAndExits0(t *testing.T) {
	const path = "/run/user/1000/spoka/filter.conf"
	saved := config.Settings{Mic: "alsa_input.b", AttenuationLimitDB: 40, Model: "dfn3"}
	noMic := config.Settings{AttenuationLimitDB: 100, Model: "dfn3"}
	firstMic := noMic
	firstMic.Mic = "alsa_input.a"
	cases := []struct {
		name     string
		settings *config.Settings // nil: no config file
		rendered config.Settings
	}{
		{name: "saved settings", settings: &saved, rendered: saved},
		{name: "no mic chosen uses the first mic", settings: &noMic, rendered: firstMic},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			store := &fakeStore{}
			if c.settings != nil {
				settings := *c.settings
				store.settings = &settings
			}
			filter := &fakeFilter{path: path}
			supervisor := &fakeSupervisor{filter: filter}
			deps := Deps{
				Version:    "1.0.0",
				Service:    &fakeService{active: true, enabled: true},
				Store:      store,
				Models:     fakeModels{"dfn3"},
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
			if !filter.written || !rendersFor(filter.content, c.rendered) {
				t.Errorf("filter config written %v, holds %q; want the config for %+v", filter.written, filter.content, c.rendered)
			}
			if len(supervisor.paths) != 1 || supervisor.paths[0] != path || supervisor.seen[0] != filter.content {
				t.Errorf("supervisor ran with paths %q seeing %q; want once with %q seeing %q", supervisor.paths, supervisor.seen, path, filter.content)
			}
			if store.saves != 0 || (store.settings == nil) != (c.settings == nil) {
				t.Errorf("config saved %d times, holds %+v; want never saved", store.saves, store.settings)
			}
		})
	}
}

func TestRun_ServeWithModelsPortReportingNoModelDfn3OrANewlineDir_Exits1WithSetupHintRendersItsPluginOrRejectsThePath(t *testing.T) {
	const (
		path    = "/run/user/1000/spoka/filter.conf"
		noModel = "spoka: no model installed — run 'spoka setup'\n"
	)
	saved := config.Settings{Mic: "alsa_input.b", AttenuationLimitDB: 40, Model: "dfn3"}
	cases := []struct {
		name       string
		settings   *config.Settings // nil: no config.json
		models     Models
		wantCode   int
		wantErr    string
		wantPlugin string // the plugin line of the written filter config; "" when none is written
	}{
		{name: "dfn3 config, no model installed", settings: &saved, models: fakeModels{}, wantCode: 1, wantErr: noModel},
		{name: "no config.json, dfn3 installed", models: fakeModels{"dfn3"}, wantCode: 1, wantErr: noModel},
		{name: "dfn3 installed in /data/spoka/models/dfn3", settings: &saved, models: modelsUnder{"/data/spoka/models", fakeModels{"dfn3"}},
			wantPlugin: `plugin = "/data/spoka/models/dfn3/libdeep_filter_ladspa.so"`},
		{name: "model directory with a newline", settings: &saved, models: modelsUnder{"/da\nta/spoka/models", fakeModels{"dfn3"}}, wantCode: 1,
			wantErr: "spoka: cannot build the filter config: plugin path contains a control character — check the microphone in /cfg/spoka.conf and XDG_DATA_HOME\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			store := &fakeStore{}
			if c.settings != nil {
				settings := *c.settings
				store.settings = &settings
			}
			filter := &fakeFilter{path: path}
			supervisor := &fakeSupervisor{filter: filter}
			deps := Deps{
				Version:    "1.0.0",
				Service:    &fakeService{active: true, enabled: true},
				Store:      store,
				Models:     c.models,
				Lister:     &fakeLister{dump: []byte(twoMicDump)},
				Units:      &fakeUnits{},
				Filter:     filter,
				Supervisor: supervisor,
			}
			var stdout, stderr strings.Builder

			code := Run([]string{"serve"}, deps, &stdout, &stderr)

			if code != c.wantCode || stdout.String() != "" || stderr.String() != c.wantErr {
				t.Errorf("Run(serve) = %d, stdout %q, stderr %q; want %d, empty stdout, stderr %q",
					code, stdout.String(), stderr.String(), c.wantCode, c.wantErr)
			}
			if c.wantPlugin == "" {
				if filter.written || len(supervisor.paths) != 0 {
					t.Errorf("filter config written %v (holds %q), supervisor ran with paths %q; want nothing written and no filter started",
						filter.written, filter.content, supervisor.paths)
				}
			} else {
				if !filter.written || !rendersFor(filter.content, saved) || !strings.Contains(filter.content, "\n            "+c.wantPlugin+"\n") {
					t.Errorf("filter config written %v, holds %q; want the config for %+v with the line %q", filter.written, filter.content, saved, c.wantPlugin)
				}
				if len(supervisor.paths) != 1 || supervisor.paths[0] != path {
					t.Errorf("supervisor ran with paths %q; want once with %q", supervisor.paths, path)
				}
			}
			if store.saves != 0 {
				t.Errorf("config saved %d times; want never saved", store.saves)
			}
		})
	}
}

func TestRun_ServeWithSavedMicNotConnected_RendersFirstMicWarnsAndKeepsSavedChoice(t *testing.T) {
	const path = "/run/user/1000/spoka/filter.conf"
	saved := config.Settings{Mic: "alsa_input.gone", AttenuationLimitDB: 40, Model: "dfn3"}
	rendered := saved
	rendered.Mic = "alsa_input.a"
	settings := saved
	store := &fakeStore{settings: &settings}
	filter := &fakeFilter{path: path}
	supervisor := &fakeSupervisor{filter: filter}
	deps := Deps{
		Version:    "1.0.0",
		Service:    &fakeService{active: true, enabled: true},
		Store:      store,
		Models:     fakeModels{"dfn3"},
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
	if !filter.written || !rendersFor(filter.content, rendered) {
		t.Errorf("filter config written %v, holds %q; want the config for %+v", filter.written, filter.content, rendered)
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
	saved := config.Settings{Mic: "alsa_input.b", AttenuationLimitDB: 40, Model: "dfn3"}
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
				"spoka: cannot build the filter config: mic name contains a control character — check the microphone in /cfg/spoka.conf and XDG_DATA_HOME\n"},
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
				Service:    &fakeService{active: true, enabled: true},
				Store:      store,
				Models:     fakeModels{"dfn3"},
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
