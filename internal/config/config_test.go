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

var loadDefaults = Settings{Mic: "m0", AttenuationLimitDB: 40, Model: "dfn3"}

// errString returns err's text, or "" for a nil error.
func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func TestValidate_Defaults_ReturnsNil(t *testing.T) {
	s := Defaults()

	err := Validate(s)

	if err != nil {
		t.Errorf("Validate(Defaults()) = %v, want nil", err)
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
			s := Defaults()
			s.AttenuationLimitDB = c.limit

			err := Validate(s)

			if got := errString(err); got != c.wantErr {
				t.Errorf("Validate(limit=%d) error = %q, want %q", c.limit, got, c.wantErr)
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
			s := Defaults()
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
			s := Defaults()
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
		mic     string
		wantErr string
	}{
		{"limit and mic invalid", 101, "spoka", "attenuation limit must be between 0 and 100 dB, got 101"},
		{"only mic invalid", 50, "spoka", `mic "spoka" is Spoka's own source`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := Settings{Mic: c.mic, AttenuationLimitDB: c.limit, Model: "dfn3"}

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

func TestLoad_MissingFullOrModellessFile_ReturnsDefaultsFileValuesOrEmptyModel(t *testing.T) {
	cases := []struct {
		name  string
		fsys  *fakeFS
		mic   string
		limit int
		model string
	}{
		{"missing file", &fakeFS{}, "", 100, ""},
		{"full file", &fakeFS{files: map[string][]byte{configName: []byte(`{"mic": "alsa_input.a", "attenuation_limit_db": 40, "model": "dfn3"}`)}},
			"alsa_input.a", 40, "dfn3"},
		{"no model key", &fakeFS{files: map[string][]byte{configName: []byte(`{"mic": "alsa_input.a", "attenuation_limit_db": 40}`)}},
			"alsa_input.a", 40, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			want := Settings{Mic: c.mic, AttenuationLimitDB: c.limit}
			want.Model = c.model

			got, err := Load(c.fsys, configName, Defaults())

			if err != nil || got != want {
				t.Errorf("Load(%q) = %#v, %v; want %#v, nil", configName, got, err, want)
			}
		})
	}
}

func TestLoad_FileOnlyAtAnotherName_ReturnsDefaults(t *testing.T) {
	fsys := &fakeFS{files: map[string][]byte{"spoka.json": []byte(`{"mic":"m1","attenuation_limit_db":0,"model":"test"}`)}}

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
		{"full file", `{"mic":"m1","attenuation_limit_db":70,"model":"test"}`,
			Settings{Mic: "m1", AttenuationLimitDB: 70, Model: "test"}},
		{"only mic", `{"mic":"m1"}`, Settings{Mic: "m1", AttenuationLimitDB: 40, Model: "dfn3"}},
		{"only model", `{"model":"test"}`, Settings{Mic: "m0", AttenuationLimitDB: 40, Model: "test"}},
		{"explicit zero attenuation", `{"attenuation_limit_db":0}`, Settings{Mic: "m0", AttenuationLimitDB: 0, Model: "dfn3"}},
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

func TestLoad_PluginPathField_IgnoredWhileOtherFieldsStayStrict(t *testing.T) {
	cases := []struct {
		name    string
		body    string
		want    Settings
		wantErr string
	}{
		{"v1 path", `{"mic": "alsa_input.x", "attenuation_limit_db": 100, "plugin_path": "/home/u/.ladspa/libdeep_filter_ladspa.so"}`,
			Settings{Mic: "alsa_input.x", AttenuationLimitDB: 100}, ""},
		{"relative path", `{"plugin_path": "x.so"}`, Settings{AttenuationLimitDB: 100}, ""},
		{"number", `{"plugin_path": 5}`, Settings{AttenuationLimitDB: 100}, ""},
		{"null", `{"plugin_path": null}`, Settings{AttenuationLimitDB: 100}, ""},
		{"unknown plugin", `{"plugin": "x"}`, Settings{}, `load config: json: unknown field "plugin"`},
		{"unknown plugin_paths", `{"plugin_paths": "x"}`, Settings{}, `load config: json: unknown field "plugin_paths"`},
		{"model number", `{"model": 5}`, Settings{},
			"load config: json: cannot unmarshal number into Go struct field Settings.model of type string"},
		{"model upper case", `{"model": "DFN3"}`, Settings{AttenuationLimitDB: 100, Model: "DFN3"}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fsys := &fakeFS{files: map[string][]byte{configName: []byte(c.body)}}

			got, err := Load(fsys, configName, Defaults())

			if got != c.want || errString(err) != c.wantErr {
				t.Errorf("Load(%s) = %#v, %q; want %#v, %q", c.body, got, errString(err), c.want, c.wantErr)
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
	s := Settings{Mic: "m1", AttenuationLimitDB: 100, Model: "dfn3"}
	want := "{\n  \"mic\": \"m1\",\n  \"attenuation_limit_db\": 100,\n  \"model\": \"dfn3\"\n}\n"

	err := Save(fsys, configName, s)

	if got := string(fsys.files[configName]); err != nil || got != want {
		t.Errorf("Save(%#v) wrote %q to %q, %v; want %q, nil", s, got, configName, err, want)
	}
}

func TestSave_ModelSetOrEmpty_WritesMicAttenuationModelInOrderWithoutPluginPath(t *testing.T) {
	cases := []struct {
		name string
		s    Settings
		want string
	}{
		{"model dfn3", Settings{Mic: "alsa_input.a", AttenuationLimitDB: 100, Model: "dfn3"},
			"{\n  \"mic\": \"alsa_input.a\",\n  \"attenuation_limit_db\": 100,\n  \"model\": \"dfn3\"\n}\n"},
		{"empty model of a v1 config", Settings{Mic: "alsa_input.x", AttenuationLimitDB: 100, Model: ""},
			"{\n  \"mic\": \"alsa_input.x\",\n  \"attenuation_limit_db\": 100,\n  \"model\": \"\"\n}\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fsys := &fakeFS{}

			err := Save(fsys, configName, c.s)

			if got := string(fsys.files[configName]); err != nil || got != c.want {
				t.Errorf("Save(%#v) wrote %q to %q, %v; want %q, nil", c.s, got, configName, err, c.want)
			}
		})
	}
}

func TestSave_ThenLoad_ReturnsSavedSettings(t *testing.T) {
	fsys := &fakeFS{}
	s := Settings{Mic: "USB Mic \"2\" {x} \\ é", AttenuationLimitDB: 0, Model: "test"}

	saveErr := Save(fsys, configName, s)
	got, loadErr := Load(fsys, configName, loadDefaults)

	if saveErr != nil || loadErr != nil || got != s {
		t.Errorf("Save then Load = %#v, %v, %v; want %#v, nil, nil", got, saveErr, loadErr, s)
	}
}

func TestSave_InvalidSettings_ReturnsSaveConfigErrorAndWritesNothing(t *testing.T) {
	fsys := &fakeFS{}
	s := Settings{Mic: "m1", AttenuationLimitDB: 101, Model: "dfn3"}
	const want = "save config: attenuation limit must be between 0 and 100 dB, got 101"

	err := Save(fsys, configName, s)

	if got := errString(err); got != want || len(fsys.files) != 0 {
		t.Errorf("Save(%#v) = %q, files %q; want %q, no files", s, got, fsys.files, want)
	}
}

func TestSave_WriteError_ReturnsSaveConfigWriteError(t *testing.T) {
	fsys := &fakeFS{writeErr: errors.New("disk full")}
	s := Settings{Mic: "m1", AttenuationLimitDB: 50, Model: "dfn3"}

	err := Save(fsys, configName, s)

	if got := errString(err); got != "save config: disk full" {
		t.Errorf("Save(%#v) error = %q, want %q", s, got, "save config: disk full")
	}
}
