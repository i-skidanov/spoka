package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/i-skidanov/spoka/internal/cli"
	"github.com/i-skidanov/spoka/internal/files"
	"github.com/i-skidanov/spoka/internal/models"
)

// The tests here run cli.Run in this process with the real config store and model directory (files.Store and
// models.Local): they pin what only the CLI and these adapters show together, the bytes and read errors of
// config.json and the catalog lines read from the model directory.

// adapterDeps is spoka on x86_64 at a terminal with the real config store and model directory under new
// XDG_CONFIG_HOME and XDG_DATA_HOME folders, Mic A and Mic B connected (testdata/pw/pw-dump-two-mics.json), Spoka off
// and answers typed on stdin; any download fails. It returns them with the config.json path and the dfn3 model directory.
func adapterDeps(t *testing.T, answers string) (deps cli.Deps, configPath, dfn3Dir string) {
	t.Helper()
	cfgHome, dataHome, home := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfgHome)
	t.Setenv("XDG_DATA_HOME", dataHome)
	twoMics, err := os.ReadFile(filepath.Join("..", "..", "testdata", "pw", "pw-dump-two-mics.json"))
	if err != nil {
		t.Fatal(err)
	}
	deps = cli.Deps{Service: &fakeService{}, Store: files.Store{Home: home}, Models: models.Local{Home: home},
		Catalog: models.Local{Home: home}, Lister: fakeLister{string(twoMics)}, Installer: noInstall{},
		Terminal: terminal(true), Stdin: strings.NewReader(answers), Arch: "x86_64"}
	return deps, filepath.Join(cfgHome, "spoka", "config.json"), filepath.Join(dataHome, "spoka", "models", "dfn3")
}

// dfn3Line is DeepFilterNet3's numbered line in setup's model list, before its install state.
const dfn3Line = "  1  DeepFilterNet3 (dfn3): recommended; cleanest sound; audio up to 24 kHz; about 155 MB RAM; about 53 MB download; "

func TestRunWithRealAdapters_SetupStartsWithDfn3NotInstalledOrInstalledV056_ListsTheModelDirectorysLineThenThePrompt(t *testing.T) {
	cases := []struct {
		name  string
		arch  string
		files map[string]string // what the dfn3 model directory holds; nil means dfn3 is not installed
		state string
	}{
		{"not installed on x86_64", "x86_64", nil, "not installed"},
		{"not installed on aarch64", "aarch64", nil, "not installed"},
		{"installed v0.5.6", "x86_64", map[string]string{"version": "v0.5.6\n"}, "installed v0.5.6"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			deps, _, dfn3 := adapterDeps(t, "") // input ends at the model question
			deps.Arch = c.arch
			for name, content := range c.files {
				mustWrite(t, filepath.Join(dfn3, name), content)
			}
			var stdout, stderr strings.Builder

			code := cli.Run([]string{"setup"}, deps, &stdout, &stderr)

			wantStdout := dfn3Line + c.state + "\nModel number: "
			const wantStderr = "spoka: setup cancelled — nothing changed\n"
			if code != 1 || stdout.String() != wantStdout || stderr.String() != wantStderr {
				t.Errorf("Run(setup) on %s = %d, stdout %q, stderr %q; want 1, stdout %q, stderr %q",
					c.arch, code, stdout.String(), stderr.String(), wantStdout, wantStderr)
			}
		})
	}
}

func TestRunWithRealAdapters_SetupOrStartWithBrokenConfigJSON_Exits1WithTheJSONReadErrorAndLeavesTheFile(t *testing.T) {
	const broken = "not json"
	jsonErr := json.NewDecoder(strings.NewReader(broken)).Decode(&struct{}{})
	for _, command := range []string{"setup", "start"} {
		t.Run(command, func(t *testing.T) {
			deps, cfg, dfn3 := adapterDeps(t, "1\n1\n")
			mustWrite(t, cfg, broken)
			mustWrite(t, filepath.Join(dfn3, "version"), "v0.5.6\n")
			var stdout, stderr strings.Builder

			code := cli.Run([]string{command}, deps, &stdout, &stderr)

			wantErr := "spoka: cannot read the config file " + cfg + ": load config: " + jsonErr.Error() +
				" — fix the file or delete it to get the defaults\n"
			if code != 1 || stdout.String() != "" || stderr.String() != wantErr {
				t.Errorf("Run(%s) = %d, stdout %q, stderr %q; want 1, empty stdout, stderr %q",
					command, code, stdout.String(), stderr.String(), wantErr)
			}
			if got, err := os.ReadFile(cfg); err != nil || string(got) != broken {
				t.Errorf("config.json = %q, %v; want it byte for byte %q", got, err, broken)
			}
		})
	}
}

func TestRunWithRealAdapters_SetupWithExistingLimit40OrV1PluginPathConfig_KeepsTheLimitSavesMicAndDfn3WithoutPluginPath(t *testing.T) {
	cases := []struct {
		name, file string
		wantLimit  int
	}{
		{"limit 40", `{"mic": "alsa_input.a", "attenuation_limit_db": 40, "model": ""}`, 40},
		{"v1 file with plugin_path", `{"mic": "alsa_input.a", "attenuation_limit_db": 100, "plugin_path": "/home/u/.ladspa/libdeep_filter_ladspa.so"}`, 100},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			deps, cfg, dfn3 := adapterDeps(t, "1\n2\n")
			mustWrite(t, cfg, c.file)
			mustWrite(t, filepath.Join(dfn3, "version"), "v0.5.6\n") // installed, so setup needs no download
			var stdout, stderr strings.Builder

			code := cli.Run([]string{"setup"}, deps, &stdout, &stderr)

			want := fmt.Sprintf("{\n  \"mic\": \"alsa_input.b\",\n  \"attenuation_limit_db\": %d,\n  \"model\": \"dfn3\"\n}\n", c.wantLimit)
			saved, err := os.ReadFile(cfg)
			if code != 0 || err != nil || string(saved) != want {
				t.Errorf("Run(setup) with config.json %s and answers 1, 2 = %d, stderr %q, config.json %q, %v; want 0, config.json %q",
					c.file, code, stderr.String(), saved, err, want)
			}
		})
	}
}

func TestRunWithRealAdapters_MicUseWithPluginPathInConfig_SavesNewMicWithoutPluginPath(t *testing.T) {
	deps, cfg, _ := adapterDeps(t, "")
	mustWrite(t, cfg, `{"mic": "alsa_input.a", "attenuation_limit_db": 40, "plugin_path": "/home/u/.ladspa/libdeep_filter_ladspa.so"}`)
	var stdout, stderr strings.Builder

	code := cli.Run([]string{"mic", "use", "2"}, deps, &stdout, &stderr)

	const wantOut = "Microphone: Mic B (alsa_input.b)\n"
	if code != 0 || stdout.String() != wantOut || stderr.String() != "" {
		t.Errorf("Run(mic use 2) = %d, stdout %q, stderr %q; want 0, stdout %q, empty stderr",
			code, stdout.String(), stderr.String(), wantOut)
	}
	const want = "{\n  \"mic\": \"alsa_input.b\",\n  \"attenuation_limit_db\": 40,\n  \"model\": \"\"\n}\n"
	if got, err := os.ReadFile(cfg); err != nil || string(got) != want {
		t.Errorf("config.json = %q, %v; want %q", got, err, want)
	}
}

// longestConfigPath is a config.json path under a new temp folder exactly as long as Linux takes (PATH_MAX, 4096
// bytes with the closing NUL): config.json there can be read and written, but the save's temp file beside it has a
// longer name and cannot be created, by root either. It returns the path and the XDG_CONFIG_HOME it lies under.
func longestConfigPath(t *testing.T) (path, cfgHome string) {
	t.Helper()
	const pathMax, tail = 4096, "/spoka/config.json"
	var b strings.Builder
	b.WriteString(t.TempDir())
	// Folders of up to 200 bytes each with their slash; never leave a single byte, which would make an empty name.
	for need := pathMax - 1 - b.Len() - len(tail); need > 0; {
		n := min(need, 200)
		if need-n == 1 {
			n--
		}
		b.WriteString("/" + strings.Repeat("d", n-1))
		need -= n
	}
	return b.String() + tail, b.String()
}

func TestRunWithRealAdapters_SetupWhenTheSaveCannotCreateItsTempFile_Exits1WithTheOSReasonAndKeepsTheOldFile(t *testing.T) {
	deps, _, dfn3 := adapterDeps(t, "1\n2\n")
	mustWrite(t, filepath.Join(dfn3, "version"), "v0.5.6\n")
	cfg, cfgHome := longestConfigPath(t)
	t.Setenv("XDG_CONFIG_HOME", cfgHome)
	const old = "{\"mic\": \"alsa_input.a\", \"attenuation_limit_db\": 40, \"model\": \"dfn3\"}\n"
	mustWrite(t, cfg, old)
	var stdout, stderr strings.Builder

	code := cli.Run([]string{"setup"}, deps, &stdout, &stderr)

	// the files adapter names its own temp file; only the CLI's frame and the OS reason are pinned
	prefix := "spoka: cannot save the config file " + cfg + ": "
	const suffix = " — check that its folder is writable\n"
	line := stderr.String()
	stderrOK := strings.HasPrefix(line, prefix) && strings.HasSuffix(line, suffix) &&
		strings.Count(line, "\n") == 1 && strings.Contains(line, "file name too long")
	after, _ := os.ReadFile(cfg)
	if code != 1 || !stderrOK || string(after) != old || strings.Contains(stdout.String(), "Model:") {
		t.Errorf("Run(setup) with a config.json whose temp file cannot be created = %d, stdout %q, stderr %q, config.json %q; want 1, no Model: line, one stderr line %q…file name too long…%q, config.json %q unchanged",
			code, stdout.String(), stderr.String(), after, prefix, suffix, old)
	}
}
