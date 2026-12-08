package pwconf

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/i-skidanov/spoka/internal/config"
)

// valid holds the settings testdata/spoka.conf was rendered from.
var valid = config.Settings{
	Mic:                "alsa_input.pci-0000_04_00.6.analog-stereo",
	AttenuationLimitDB: 100,
	PluginPath:         "/home/u/.ladspa/libdeep_filter_ladspa.so",
}

// The golden lines that carry each value of valid.
const (
	goldenMic    = `target.object = "alsa_input.pci-0000_04_00.6.analog-stereo"`
	goldenPlugin = `plugin = "/home/u/.ladspa/libdeep_filter_ladspa.so"`
	goldenLimit  = `"Attenuation Limit (dB)" = 100 }`
)

// readGolden returns testdata/spoka.conf.
func readGolden(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "spoka.conf"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// goldenWith returns the golden text with its one occurrence of old replaced by new.
func goldenWith(t *testing.T, old, new string) string {
	t.Helper()
	golden := readGolden(t)
	if strings.Count(golden, old) != 1 {
		t.Fatalf("golden must contain %q exactly once", old)
	}
	return strings.Replace(golden, old, new, 1)
}

func TestRender_ValidSettings_MatchesGoldenByteForByte(t *testing.T) {
	want := readGolden(t)

	got, err := Render(valid)

	if err != nil {
		t.Fatalf("Render(%#v) error = %v, want nil", valid, err)
	}
	if got != want {
		t.Errorf("Render(%#v) =\n%s\nwant (testdata/spoka.conf)\n%s", valid, got, want)
	}
}

func TestRender_InvalidSettings_ReturnsEmptyTextAndError(t *testing.T) {
	cases := []struct {
		name    string
		edit    func(*config.Settings)
		wantErr string
	}{
		{"empty mic", func(s *config.Settings) { s.Mic = "" }, "mic is not set"},
		{"empty mic before validate", func(s *config.Settings) { s.Mic = ""; s.AttenuationLimitDB = 101 }, "mic is not set"},
		{"attenuation 101", func(s *config.Settings) { s.AttenuationLimitDB = 101 }, "attenuation limit must be between 0 and 100 dB, got 101"},
		{"mic spoka", func(s *config.Settings) { s.Mic = "spoka" }, `mic "spoka" is Spoka's own source`},
		{"mic with newline", func(s *config.Settings) { s.Mic = "mic\nx" }, "mic name contains a control character"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := valid
			c.edit(&s)

			got, err := Render(s)

			if got != "" {
				t.Errorf("Render(%#v) text = %q, want empty", s, got)
			}
			if err == nil || err.Error() != c.wantErr {
				t.Errorf("Render(%#v) error = %v, want %q", s, err, c.wantErr)
			}
		})
	}
}

func TestRender_EdgeValues_OnlyChangedValueDiffersFromGolden(t *testing.T) {
	odd := "x {a} [b] c=d #e Микрофон ö"
	cases := []struct {
		name     string
		edit     func(*config.Settings)
		old, new string
	}{
		{"attenuation 0", func(s *config.Settings) { s.AttenuationLimitDB = 0 },
			goldenLimit, `"Attenuation Limit (dB)" = 0 }`},
		{"plugin path with spaces", func(s *config.Settings) { s.PluginPath = "/home/u/My Plugins/libdeep filter.so" },
			goldenPlugin, `plugin = "/home/u/My Plugins/libdeep filter.so"`},
		{"plugin path with special characters", func(s *config.Settings) { s.PluginPath = "/home/u/" + odd + ".so" },
			goldenPlugin, `plugin = "/home/u/` + odd + `.so"`},
		{"mic with special characters", func(s *config.Settings) { s.Mic = odd },
			goldenMic, `target.object = "` + odd + `"`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			want := goldenWith(t, c.old, c.new)
			s := valid
			c.edit(&s)

			got, err := Render(s)

			if err != nil {
				t.Fatalf("Render(%#v) error = %v, want nil", s, err)
			}
			if got != want {
				t.Errorf("Render(%#v) =\n%s\nwant\n%s", s, got, want)
			}
		})
	}
}

func TestRender_QuotesAndBackslashes_EscapedInsideQuotedValues(t *testing.T) {
	cases := []struct {
		name     string
		edit     func(*config.Settings)
		old, new string
	}{
		{"mic with quotes", func(s *config.Settings) { s.Mic = `My "Mic"` },
			goldenMic, `target.object = "My \"Mic\""`},
		{"mic with backslash", func(s *config.Settings) { s.Mic = `a\b` },
			goldenMic, `target.object = "a\\b"`},
		{"mic with backslash before quote", func(s *config.Settings) { s.Mic = `a\"b` },
			goldenMic, `target.object = "a\\\"b"`},
		{"plugin path with quotes", func(s *config.Settings) { s.PluginPath = `/home/u/My "Mic".so` },
			goldenPlugin, `plugin = "/home/u/My \"Mic\".so"`},
		{"plugin path with backslash", func(s *config.Settings) { s.PluginPath = `/home/u/a\b.so` },
			goldenPlugin, `plugin = "/home/u/a\\b.so"`},
		{"plugin path with backslash before quote", func(s *config.Settings) { s.PluginPath = `/home/u/a\"b.so` },
			goldenPlugin, `plugin = "/home/u/a\\\"b.so"`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			want := goldenWith(t, c.old, c.new)
			s := valid
			c.edit(&s)

			got, err := Render(s)

			if err != nil {
				t.Fatalf("Render(%#v) error = %v, want nil", s, err)
			}
			if got != want {
				t.Errorf("Render(%#v) =\n%s\nwant\n%s", s, got, want)
			}
		})
	}
}
