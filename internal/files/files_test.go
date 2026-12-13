package files

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/i-skidanov/spoka/internal/config"
)

// errString returns err's text, or "" for a nil error.
func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func TestFilterFile_Write_WritesUnderXDGRuntimeDirOrGivesExactError(t *testing.T) {
	const notAbs = "XDG_RUNTIME_DIR is not set to an absolute path"
	cases := []struct {
		name     string
		env      func(r string) string        // XDG_RUNTIME_DIR for the temp dir r
		arrange  func(t *testing.T, r string) // what is on disk before Write
		content  string
		wantPath func(r string) string
		wantErr  func(r string) string
		wantFile string // exact bytes of <r>/spoka/filter.conf after a successful Write
	}{
		{
			name:     "no spoka folder yet",
			env:      func(r string) string { return r },
			arrange:  func(t *testing.T, r string) {},
			content:  "a\n",
			wantPath: func(r string) string { return r + "/spoka/filter.conf" },
			wantErr:  func(r string) string { return "" },
			wantFile: "a\n",
		},
		{
			name: "older longer file",
			env:  func(r string) string { return r },
			arrange: func(t *testing.T, r string) {
				mustMkdir(t, filepath.Join(r, "spoka"))
				mustWrite(t, filepath.Join(r, "spoka", "filter.conf"), "an older and much longer text\n")
			},
			content:  "b\n",
			wantPath: func(r string) string { return r + "/spoka/filter.conf" },
			wantErr:  func(r string) string { return "" },
			wantFile: "b\n",
		},
		{
			name:     "empty XDG_RUNTIME_DIR",
			env:      func(r string) string { return "" },
			arrange:  func(t *testing.T, r string) {},
			content:  "a\n",
			wantPath: func(r string) string { return "" },
			wantErr:  func(r string) string { return notAbs },
		},
		{
			name:     "relative XDG_RUNTIME_DIR",
			env:      func(r string) string { return "run" },
			arrange:  func(t *testing.T, r string) {},
			content:  "a\n",
			wantPath: func(r string) string { return "" },
			wantErr:  func(r string) string { return notAbs },
		},
		{
			name:     "file in place of the spoka folder",
			env:      func(r string) string { return r },
			arrange:  func(t *testing.T, r string) { mustWrite(t, filepath.Join(r, "spoka"), "x") },
			content:  "a\n",
			wantPath: func(r string) string { return "" },
			wantErr:  func(r string) string { return "mkdir " + r + "/spoka: not a directory" },
		},
		{
			name:     "folder in place of filter.conf",
			env:      func(r string) string { return r },
			arrange:  func(t *testing.T, r string) { mustMkdir(t, filepath.Join(r, "spoka", "filter.conf")) },
			content:  "a\n",
			wantPath: func(r string) string { return "" },
			wantErr:  func(r string) string { return "open " + r + "/spoka/filter.conf: is a directory" },
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := t.TempDir()
			c.arrange(t, r)
			t.Setenv("XDG_RUNTIME_DIR", c.env(r))

			path, err := FilterFile{}.Write(c.content)

			if path != c.wantPath(r) || errString(err) != c.wantErr(r) {
				t.Fatalf("Write(%q) = %q, %q; want %q, %q", c.content, path, errString(err), c.wantPath(r), c.wantErr(r))
			}
			if err != nil {
				return
			}
			got, rerr := os.ReadFile(filepath.Join(r, "spoka", "filter.conf"))
			if rerr != nil || string(got) != c.wantFile {
				t.Errorf("filter.conf holds %q (read error %v); want %q", got, rerr, c.wantFile)
			}
		})
	}
}

func TestStore_Path_UsesAbsoluteXDGConfigHomeElseHomeConfig(t *testing.T) {
	cases := []struct {
		name string
		set  bool   // whether XDG_CONFIG_HOME is set at all
		env  string // its value when set; "<x>" stands for an absolute temp dir
		want string // "<x>" and "<h>" stand for the temp dirs
	}{
		{name: "absolute XDG_CONFIG_HOME", set: true, env: "<x>", want: "<x>/spoka/config.json"},
		{name: "unset XDG_CONFIG_HOME", set: false, want: "<h>/.config/spoka/config.json"},
		{name: "empty XDG_CONFIG_HOME", set: true, env: "", want: "<h>/.config/spoka/config.json"},
		{name: "relative XDG_CONFIG_HOME", set: true, env: "cfg", want: "<h>/.config/spoka/config.json"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			x, h := t.TempDir(), t.TempDir()
			expand := strings.NewReplacer("<x>", x, "<h>", h).Replace
			t.Setenv("XDG_CONFIG_HOME", expand(c.env))
			if !c.set {
				os.Unsetenv("XDG_CONFIG_HOME")
			}

			got := Store{Home: h}.Path()

			if want := expand(c.want); got != want {
				t.Errorf("Store{Home: %q}.Path() = %q; want %q", h, got, want)
			}
		})
	}
}

func TestStore_ExistsLoadSave_RoundTripExactJSONAndPrefixedErrors(t *testing.T) {
	t.Run("missing XDG_CONFIG_HOME folder: defaults, then Save creates it and round-trips", func(t *testing.T) {
		x, h := t.TempDir(), t.TempDir()
		cfg := filepath.Join(x, "cfg") // does not exist yet
		t.Setenv("XDG_CONFIG_HOME", cfg)
		s := Store{Home: h}

		exists, err := s.Exists()
		if exists || err != nil {
			t.Fatalf("Exists() before Save = %v, %q; want false, \"\"", exists, errString(err))
		}
		got, err := s.Load()
		if want := (config.Settings{AttenuationLimitDB: 100}); got != want || err != nil {
			t.Fatalf("Load() before Save = %+v, %q; want %+v, \"\"", got, errString(err), want)
		}

		saved := config.Settings{Mic: "alsa_input.a", AttenuationLimitDB: 100, Model: "dfn3"}
		if err := s.Save(saved); err != nil {
			t.Fatalf("Save(%+v) = %q; want nil", saved, errString(err))
		}
		data, rerr := os.ReadFile(cfg + "/spoka/config.json")
		wantJSON := indentedJSON(saved)
		if rerr != nil || string(data) != wantJSON {
			t.Fatalf("config.json holds %q (read error %v); want %q", data, rerr, wantJSON)
		}

		exists, err = s.Exists()
		if !exists || err != nil {
			t.Errorf("Exists() after Save = %v, %q; want true, \"\"", exists, errString(err))
		}
		got, err = s.Load()
		if got != saved || err != nil {
			t.Errorf("Load() after Save = %+v, %q; want %+v, \"\"", got, errString(err), saved)
		}
	})

	cases := []struct {
		name    string
		arrange func(t *testing.T, x string)
		action  func(s Store) error
		wantErr string // "<x>" stands for XDG_CONFIG_HOME
	}{
		{
			name:    "Save of an invalid attenuation",
			arrange: func(t *testing.T, x string) {},
			action: func(s Store) error {
				return s.Save(config.Settings{AttenuationLimitDB: 101, Model: "dfn3"})
			},
			wantErr: "save config: attenuation limit must be between 0 and 100 dB, got 101",
		},
		{
			name:    "Save when the spoka folder is a file",
			arrange: func(t *testing.T, x string) { mustWrite(t, filepath.Join(x, "spoka"), "x") },
			action:  func(s Store) error { return s.Save(config.Settings{AttenuationLimitDB: 100}) },
			wantErr: "save config: mkdir <x>/spoka: not a directory",
		},
		{
			name: "Load of a truncated config.json",
			arrange: func(t *testing.T, x string) {
				mustMkdir(t, filepath.Join(x, "spoka"))
				mustWrite(t, filepath.Join(x, "spoka", "config.json"), "{")
			},
			action:  func(s Store) error { _, err := s.Load(); return err },
			wantErr: "load config: unexpected EOF",
		},
		{
			name:    "Load when config.json is a directory",
			arrange: func(t *testing.T, x string) { mustMkdir(t, filepath.Join(x, "spoka", "config.json")) },
			action:  func(s Store) error { _, err := s.Load(); return err },
			wantErr: "load config: read <x>/spoka/config.json: is a directory",
		},
		{
			name:    "Exists when the spoka folder is a file",
			arrange: func(t *testing.T, x string) { mustWrite(t, filepath.Join(x, "spoka"), "x") },
			action: func(s Store) error {
				exists, err := s.Exists()
				if exists {
					return errors.New("Exists returned true")
				}
				return err
			},
			wantErr: "stat <x>/spoka/config.json: not a directory",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			x, h := t.TempDir(), t.TempDir()
			t.Setenv("XDG_CONFIG_HOME", x)
			c.arrange(t, x)

			err := c.action(Store{Home: h})

			if want := strings.ReplaceAll(c.wantErr, "<x>", x); errString(err) != want {
				t.Errorf("error = %q; want %q", errString(err), want)
			}
		})
	}
}

func TestStore_SaveAtomic_KeepsOldBytesOnFailureAndLeavesNoTempFile(t *testing.T) {
	const oldJSON = "{\n  \"mic\": \"alsa_input.a_much_longer_older_mic_name\",\n  \"attenuation_limit_db\": 50,\n  \"plugin_path\": \"/old/p.so\"\n}\n"
	newSettings := func(h string) config.Settings {
		return config.Settings{Mic: "alsa_input.b", AttenuationLimitDB: 100, Model: "dfn3"}
	}
	cases := []struct {
		name     string
		arrange  func(t *testing.T, dir string) // dir is <x>/spoka
		settings func(h string) config.Settings
		wantErr  func(err error) bool
		wantFile func(h string) string // exact bytes of config.json; "" means it must stay a directory
	}{
		{
			name:     "success over a longer old file",
			arrange:  func(t *testing.T, dir string) {},
			settings: newSettings,
			wantErr:  func(err error) bool { return err == nil },
			wantFile: func(h string) string { return indentedJSON(newSettings(h)) },
		},
		{
			name:    "invalid attenuation",
			arrange: func(t *testing.T, dir string) {},
			settings: func(h string) config.Settings {
				st := newSettings(h)
				st.AttenuationLimitDB = 101
				return st
			},
			wantErr: func(err error) bool {
				return errString(err) == "save config: attenuation limit must be between 0 and 100 dB, got 101"
			},
			wantFile: func(h string) string { return oldJSON },
		},
		{
			name: "read-only spoka folder",
			arrange: func(t *testing.T, dir string) {
				if err := os.Chmod(dir, 0o500); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { os.Chmod(dir, 0o700) })
			},
			settings: newSettings,
			wantErr:  func(err error) bool { return errors.Is(err, fs.ErrPermission) },
			wantFile: func(h string) string { return oldJSON },
		},
		{
			name: "final rename onto a non-empty directory",
			arrange: func(t *testing.T, dir string) {
				path := filepath.Join(dir, "config.json")
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				mustMkdir(t, path)
				mustWrite(t, filepath.Join(path, "keep"), "k")
			},
			settings: newSettings,
			wantErr:  func(err error) bool { return errors.Is(err, syscall.EISDIR) },
			wantFile: func(h string) string { return "" },
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			x, h := t.TempDir(), t.TempDir()
			t.Setenv("XDG_CONFIG_HOME", x)
			dir := filepath.Join(x, "spoka")
			mustMkdir(t, dir)
			mustWrite(t, filepath.Join(dir, "config.json"), oldJSON)
			c.arrange(t, dir)

			err := Store{Home: h}.Save(c.settings(h))

			if !c.wantErr(err) {
				t.Errorf("Save error = %q (%#v); not the expected error", errString(err), err)
			}
			entries, rerr := os.ReadDir(dir)
			var names []string
			for _, e := range entries {
				names = append(names, e.Name())
			}
			if rerr != nil || strings.Join(names, ",") != "config.json" {
				t.Errorf("spoka folder holds %q (read error %v); want exactly [config.json]", names, rerr)
			}
			want := c.wantFile(h)
			if want == "" {
				if fi, serr := os.Stat(filepath.Join(dir, "config.json")); serr != nil || !fi.IsDir() {
					t.Errorf("config.json is no longer the directory (stat error %v)", serr)
				}
				return
			}
			got, rerr := os.ReadFile(filepath.Join(dir, "config.json"))
			if rerr != nil || string(got) != want {
				t.Errorf("config.json holds %q (read error %v); want %q", got, rerr, want)
			}
		})
	}
}

func TestStore_LoadThenSaveV1ConfigWithPluginPath_LoadLeavesFileUntouchedAndSaveDropsPluginPath(t *testing.T) {
	const v1JSON = `{"mic": "alsa_input.x", "attenuation_limit_db": 100, "plugin_path": "/home/u/.ladspa/libdeep_filter_ladspa.so"}`
	x, h := t.TempDir(), t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", x)
	path := filepath.Join(x, "spoka", "config.json")
	mustMkdir(t, filepath.Dir(path))
	mustWrite(t, path, v1JSON)
	old := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC) // a fixed past time, so any rewrite changes it
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	s := Store{Home: h}

	st, err := s.Load()

	want := config.Settings{Mic: "alsa_input.x", AttenuationLimitDB: 100}
	if st != want || err != nil {
		t.Fatalf("Load() = %+v, %q; want %+v, \"\"", st, errString(err), want)
	}
	data, rerr := os.ReadFile(path)
	if rerr != nil || string(data) != v1JSON {
		t.Errorf("config.json after Load holds %q (read error %v); want %q", data, rerr, v1JSON)
	}
	if fi, serr := os.Stat(path); serr != nil || !fi.ModTime().Equal(old) {
		t.Errorf("config.json modification time after Load = %v (stat error %v); want %v", fi.ModTime(), serr, old)
	}

	if err := s.Save(st); err != nil {
		t.Fatalf("Save(%+v) = %q; want nil", st, errString(err))
	}
	data, rerr = os.ReadFile(path)
	const wantSaved = "{\n  \"mic\": \"alsa_input.x\",\n  \"attenuation_limit_db\": 100,\n  \"model\": \"\"\n}\n"
	if rerr != nil || string(data) != wantSaved {
		t.Errorf("config.json after Save holds %q (read error %v); want %q", data, rerr, wantSaved)
	}
}

// indentedJSON is s as config.Save writes it: two-space indented JSON with a trailing newline.
func indentedJSON(s config.Settings) string {
	data, _ := json.MarshalIndent(s, "", "  ") // Settings has only strings and ints, so marshalling cannot fail.
	return string(data) + "\n"
}

func mustMkdir(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
}

func mustWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
