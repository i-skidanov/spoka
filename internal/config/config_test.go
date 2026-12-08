package config

import (
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"testing"
)

// configName is deliberately not the app's file name, so an implementation that ignores the name argument fails.
const configName = "settings.json"

var loadDefaults = Settings{Mic: "m0", AttenuationLimitDB: 40, PluginPath: "/opt/dfn.so"}

// errString returns err's text, or "" for a nil error.
func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func TestDefaults_HomeWithOrWithoutTrailingSlash_GivesStandardSettings(t *testing.T) {
	want := Settings{Mic: "", AttenuationLimitDB: 100, PluginPath: "/home/u/.ladspa/libdeep_filter_ladspa.so"}
	for _, home := range []string{"/home/u", "/home/u/"} {
		t.Run(home, func(t *testing.T) {
			got := Defaults(home)

			if got != want {
				t.Errorf("Defaults(%q) = %#v, want %#v", home, got, want)
			}
		})
	}
}

func TestValidate_Defaults_ReturnsNil(t *testing.T) {
	s := Defaults("/home/u")

	err := Validate(s)

	if err != nil {
		t.Errorf("Validate(Defaults(%q)) = %v, want nil", "/home/u", err)
	}
}

func TestValidate_AttenuationLimitBounds_RejectsOutsideZeroToHundred(t *testing.T) {
	cases := []struct {
		limit   int
		wantErr string
	}{
		{0, ""},
		{100, ""},
		{-1, "attenuation limit must be between 0 and 100 dB, got -1"},
		{101, "attenuation limit must be between 0 and 100 dB, got 101"},
	}
	for _, c := range cases {
		t.Run(fmt.Sprint(c.limit), func(t *testing.T) {
			s := Defaults("/home/u")
			s.AttenuationLimitDB = c.limit

			err := Validate(s)

			if got := errString(err); got != c.wantErr {
				t.Errorf("Validate(limit=%d) error = %q, want %q", c.limit, got, c.wantErr)
			}
		})
	}
}

func TestValidate_PluginPath_RejectsEmptyRelativeOrControlCharacter(t *testing.T) {
	cases := []struct {
		path    string
		wantErr string
	}{
		{"/opt/ladspa/libdeep_filter_ladspa.so", ""},
		{"", "plugin path is not set"},
		{"libdeep_filter_ladspa.so", `plugin path must be absolute, got "libdeep_filter_ladspa.so"`},
		{"/home/u/.ladspa/lib\ndeep.so", "plugin path contains a control character"},
		{"/home/u/.ladspa/lib\x7fdeep.so", "plugin path contains a control character"},
	}
	for _, c := range cases {
		t.Run(fmt.Sprintf("%q", c.path), func(t *testing.T) {
			s := Defaults("/home/u")
			s.PluginPath = c.path

			err := Validate(s)

			if got := errString(err); got != c.wantErr {
				t.Errorf("Validate(PluginPath=%q) error = %q, want %q", c.path, got, c.wantErr)
			}
		})
	}
}

func TestValidate_MicExactlySpoka_RejectedButSpokaUsbAccepted(t *testing.T) {
	cases := []struct {
		mic     string
		wantErr string
	}{
		{"spoka", `mic "spoka" is Spoka's own source`},
		{"spoka_usb", ""},
	}
	for _, c := range cases {
		t.Run(fmt.Sprintf("%q", c.mic), func(t *testing.T) {
			s := Defaults("/home/u")
			s.Mic = c.mic

			err := Validate(s)

			if got := errString(err); got != c.wantErr {
				t.Errorf("Validate(Mic=%q) error = %q, want %q", c.mic, got, c.wantErr)
			}
		})
	}
}

func TestValidate_MicControlCharacter_RejectsOnlyControlCharacters(t *testing.T) {
	cases := []struct {
		mic     string
		wantErr string
	}{
		{"mic\x00x", "mic name contains a control character"},
		{"mic\nx", "mic name contains a control character"},
		{"mic\x1fx", "mic name contains a control character"},
		{"mic\x7fx", "mic name contains a control character"},
		{"mic\u0085x", "mic name contains a control character"},
		{"mic~x", ""},
		{`USB Mic "2" {x} #1`, ""},
		{"Микрофон é", ""},
	}
	for _, c := range cases {
		t.Run(fmt.Sprintf("%q", c.mic), func(t *testing.T) {
			s := Defaults("/home/u")
			s.Mic = c.mic

			err := Validate(s)

			if got := errString(err); got != c.wantErr {
				t.Errorf("Validate(Mic=%q) error = %q, want %q", c.mic, got, c.wantErr)
			}
		})
	}
}

func TestValidate_SeveralInvalidFields_ReturnsFirstInCheckOrder(t *testing.T) {
	cases := []struct {
		name    string
		limit   int
		path    string
		mic     string
		wantErr string
	}{
		{"all invalid", 101, "relative.so", "spoka", "attenuation limit must be between 0 and 100 dB, got 101"},
		{"path and mic invalid", 50, "relative.so", "spoka", `plugin path must be absolute, got "relative.so"`},
		{"empty path and mic control", 50, "", "mic\nx", "plugin path is not set"},
		{"only mic invalid", 50, "/opt/p.so", "spoka", `mic "spoka" is Spoka's own source`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := Settings{Mic: c.mic, AttenuationLimitDB: c.limit, PluginPath: c.path}

			err := Validate(s)

			if got := errString(err); got != c.wantErr {
				t.Errorf("Validate(%#v) error = %q, want %q", s, got, c.wantErr)
			}
		})
	}
}

func TestLoad_MissingFile_ReturnsDefaults(t *testing.T) {
	cases := []struct {
		name string
		fsys *fakeFS
	}{
		{"plain not-exist error", &fakeFS{readErr: fs.ErrNotExist}},
		{"wrapped not-exist error", &fakeFS{readErr: &fs.PathError{Op: "open", Path: configName, Err: fs.ErrNotExist}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := Load(c.fsys, configName, loadDefaults)

			if err != nil || got != loadDefaults {
				t.Errorf("Load(%q) = %#v, %v; want %#v, nil", configName, got, err, loadDefaults)
			}
		})
	}
}

func TestLoad_FileOnlyAtAnotherName_ReturnsDefaults(t *testing.T) {
	fsys := &fakeFS{files: map[string][]byte{"spoka.json": []byte(`{"mic":"m1","attenuation_limit_db":0,"plugin_path":"/opt/other.so"}`)}}

	got, err := Load(fsys, configName, loadDefaults)

	if err != nil || got != loadDefaults {
		t.Errorf("Load(%q) with only spoka.json present = %#v, %v; want %#v, nil", configName, got, err, loadDefaults)
	}
}

func TestLoad_ExistingFile_OverridesOnlyPresentFields(t *testing.T) {
	cases := []struct {
		name string
		body string
		want Settings
	}{
		{"full file", `{"mic":"m1","attenuation_limit_db":70,"plugin_path":"/opt/other.so"}`,
			Settings{Mic: "m1", AttenuationLimitDB: 70, PluginPath: "/opt/other.so"}},
		{"only mic", `{"mic":"m1"}`, Settings{Mic: "m1", AttenuationLimitDB: 40, PluginPath: "/opt/dfn.so"}},
		{"only plugin path", `{"plugin_path":"/opt/other.so"}`, Settings{Mic: "m0", AttenuationLimitDB: 40, PluginPath: "/opt/other.so"}},
		{"explicit zero attenuation", `{"attenuation_limit_db":0}`, Settings{Mic: "m0", AttenuationLimitDB: 0, PluginPath: "/opt/dfn.so"}},
		{"empty object", `{}`, loadDefaults},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fsys := &fakeFS{files: map[string][]byte{configName: []byte(c.body)}}

			got, err := Load(fsys, configName, loadDefaults)

			if err != nil || got != c.want {
				t.Errorf("Load(%s) = %#v, %v; want %#v, nil", c.body, got, err, c.want)
			}
		})
	}
}

func TestLoad_BadFileContent_ReturnsZeroSettingsAndLoadConfigError(t *testing.T) {
	const prefix = "load config: "
	cases := []struct {
		name    string
		body    string
		wantErr string // full text of an error Spoka writes; "" when the reason comes from the JSON decoder
	}{
		{"unknown field", `{"mic":"m1","volume":3}`, ""},
		{"unclosed object", `{`, ""},
		{"empty file", ``, ""},
		{"trailing object", `{} {}`, prefix + "unexpected data after settings"},
		{"trailing invalid JSON", `{} x`, prefix + "unexpected data after settings"},
		{"attenuation out of range", `{"attenuation_limit_db":101}`, prefix + "attenuation limit must be between 0 and 100 dB, got 101"},
		{"mic is own source", `{"mic":"spoka"}`, prefix + `mic "spoka" is Spoka's own source`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fsys := &fakeFS{files: map[string][]byte{configName: []byte(c.body)}}

			got, err := Load(fsys, configName, loadDefaults)

			if got != (Settings{}) {
				t.Errorf("Load(%q) settings = %#v, want %#v", c.body, got, Settings{})
			}
			msg := errString(err)
			if c.wantErr != "" && msg != c.wantErr {
				t.Errorf("Load(%q) error = %q, want %q", c.body, msg, c.wantErr)
			}
			if c.wantErr == "" && (!strings.HasPrefix(msg, prefix) || len(msg) == len(prefix)) {
				t.Errorf("Load(%q) error = %q, want %q followed by the decoder's reason", c.body, msg, prefix)
			}
		})
	}
}

func TestLoad_ReadErrorOtherThanNotExist_ReturnsPrefixedErrorAndZeroSettings(t *testing.T) {
	fsys := &fakeFS{readErr: errors.New("disk on fire")}

	got, err := Load(fsys, configName, loadDefaults)

	if errString(err) != "load config: disk on fire" || got != (Settings{}) {
		t.Errorf("Load(%q) = %#v, %v; want %#v, %q", configName, got, err, Settings{}, "load config: disk on fire")
	}
}

func TestSave_ValidSettings_WritesIndentedJSONWithTrailingNewline(t *testing.T) {
	fsys := &fakeFS{}
	s := Settings{Mic: "m1", AttenuationLimitDB: 100, PluginPath: "/home/u/.ladspa/libdeep_filter_ladspa.so"}
	want := "{\n  \"mic\": \"m1\",\n  \"attenuation_limit_db\": 100,\n  \"plugin_path\": \"/home/u/.ladspa/libdeep_filter_ladspa.so\"\n}\n"

	err := Save(fsys, configName, s)

	if got := string(fsys.files[configName]); err != nil || got != want {
		t.Errorf("Save(%#v) wrote %q to %q, %v; want %q, nil", s, got, configName, err, want)
	}
}

func TestSave_ThenLoad_ReturnsSavedSettings(t *testing.T) {
	fsys := &fakeFS{}
	s := Settings{Mic: "USB Mic \"2\" {x} \\ é", AttenuationLimitDB: 0, PluginPath: "/opt/other.so"}

	saveErr := Save(fsys, configName, s)
	got, loadErr := Load(fsys, configName, loadDefaults)

	if saveErr != nil || loadErr != nil || got != s {
		t.Errorf("Save then Load = %#v, %v, %v; want %#v, nil, nil", got, saveErr, loadErr, s)
	}
}

func TestSave_InvalidSettings_ReturnsSaveConfigErrorAndWritesNothing(t *testing.T) {
	fsys := &fakeFS{}
	s := Settings{Mic: "m1", AttenuationLimitDB: 101, PluginPath: "/opt/dfn.so"}
	const want = "save config: attenuation limit must be between 0 and 100 dB, got 101"

	err := Save(fsys, configName, s)

	if got := errString(err); got != want || len(fsys.files) != 0 {
		t.Errorf("Save(%#v) = %q, files %q; want %q, no files", s, got, fsys.files, want)
	}
}

func TestSave_WriteError_ReturnsSaveConfigWriteError(t *testing.T) {
	fsys := &fakeFS{writeErr: errors.New("disk full")}
	s := Settings{Mic: "m1", AttenuationLimitDB: 50, PluginPath: "/opt/dfn.so"}

	err := Save(fsys, configName, s)

	if got := errString(err); got != "save config: disk full" {
		t.Errorf("Save(%#v) error = %q, want %q", s, got, "save config: disk full")
	}
}
