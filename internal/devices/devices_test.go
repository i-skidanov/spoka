package devices

import (
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

// pwNode returns one pw-dump node object whose props are the given JSON members.
func pwNode(props string) string {
	return `{"type": "PipeWire:Interface:Node", "info": {"props": {` + props + `}}}`
}

// source returns a pw-dump Audio/Source node with the given name and description.
func source(name, desc string) string {
	return pwNode(`"media.class": "Audio/Source", "node.name": "` + name + `", "node.description": "` + desc + `"`)
}

// pwDump returns a pw-dump top-level array of the given objects.
func pwDump(objects ...string) []byte {
	return []byte("[" + strings.Join(objects, ",") + "]")
}

func TestParse_EmptyArrayOrNull_ReturnsEmptyListAndNilError(t *testing.T) {
	for _, input := range []string{"[]", "null"} {
		t.Run(input, func(t *testing.T) {
			got, err := Parse([]byte(input))

			if err != nil || len(got) != 0 {
				t.Errorf("Parse(%q) = %#v, %v; want an empty list, nil", input, got, err)
			}
		})
	}
}

func TestParse_MalformedTopLevel_ReturnsParseError(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		wantErr *regexp.Regexp
	}{
		{name: "truncated array", input: "[", wantErr: regexp.MustCompile(`^parse pw-dump: unexpected end of JSON input$`)},
		{name: "object instead of array", input: "{}", wantErr: regexp.MustCompile(`^parse pw-dump: json: cannot unmarshal object into Go value of type \S+$`)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Parse([]byte(tt.input))

			if err == nil {
				t.Fatalf("Parse(%q) = %#v, nil error; want error matching %s", tt.input, got, tt.wantErr)
			}
			if !tt.wantErr.MatchString(err.Error()) {
				t.Errorf("Parse(%q) error = %q, want match %s", tt.input, err.Error(), tt.wantErr)
			}
		})
	}
}

func TestParse_OneAudioSourceNode_NameAndDescriptionWithNameFallback(t *testing.T) {
	// Names without the "alsa_input." prefix and an "alsa_input." stream sibling: the media class decides, not the name.
	stream := pwNode(`"media.class": "Stream/Input/Audio", "node.name": "alsa_input.stream"`)
	tests := []struct {
		name  string
		props string
		want  Mic
	}{
		{
			name:  "with description",
			props: `"media.class": "Audio/Source", "node.name": "bluez_input.headset", "node.description": "Headset"`,
			want:  Mic{Name: "bluez_input.headset", Description: "Headset"},
		},
		{
			name:  "without description",
			props: `"media.class": "Audio/Source", "node.name": "usb_mic"`,
			want:  Mic{Name: "usb_mic", Description: "usb_mic"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			input := pwDump(stream, pwNode(tt.props))

			got, err := Parse(input)

			if err != nil {
				t.Fatalf("Parse error = %v, want nil", err)
			}
			if !reflect.DeepEqual(got, []Mic{tt.want}) {
				t.Errorf("Parse(%s) = %#v, want [%#v]", input, got, tt.want)
			}
		})
	}
}

func TestParse_PwDumpFixture_OnlyTheTwoAlsaMicsInOrder(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "pw", "pw-dump-sources.json"))
	if err != nil {
		t.Fatal(err)
	}
	want := []Mic{
		{Name: "alsa_input.pci-0000_04_00.6.analog-stereo", Description: "Family 17h/19h HD Audio Controller Analog Stereo"},
		{Name: "alsa_input.usb-Apple__Inc._EarPods_0000000000-00.mono-fallback", Description: "EarPods Mono"},
	}

	got, err := Parse(data)

	if err != nil {
		t.Fatalf("Parse error = %v, want nil", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Parse(pw-dump-sources.json) =\n%#v\nwant\n%#v", got, want)
	}
}

func TestParse_UnsortedNames_SortedByteWise(t *testing.T) {
	input := pwDump(source("mic.b", "B"), source("mic.a", "A"), source("mic.Z", "Z"), source("mic.c", "C"))
	want := []Mic{
		{Name: "mic.Z", Description: "Z"},
		{Name: "mic.a", Description: "A"},
		{Name: "mic.b", Description: "B"},
		{Name: "mic.c", Description: "C"},
	}

	got, err := Parse(input)

	if err != nil {
		t.Fatalf("Parse error = %v, want nil", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Parse =\n%#v\nwant\n%#v", got, want)
	}
}

func TestParse_DuplicateNamesAmongThirteenMics_FirstInInputOrderKept(t *testing.T) {
	// Go's unstable sort is insertion sort, hence stable, up to 12 elements; 13 make an unstable sort reorder duplicates.
	input := pwDump(
		source("mic.dup", "dup 1st"), source("mic.j", "J"), source("mic.i", "I"),
		source("mic.dup", "dup 2nd"), source("mic.h", "H"), source("mic.g", "G"),
		source("mic.dup", "dup 3rd"), source("mic.f", "F"), source("mic.e", "E"),
		source("mic.dup", "dup 4th"), source("mic.c", "C"), source("mic.b", "B"), source("mic.a", "A"),
	)
	want := []Mic{
		{Name: "mic.a", Description: "A"},
		{Name: "mic.b", Description: "B"},
		{Name: "mic.c", Description: "C"},
		{Name: "mic.dup", Description: "dup 1st"},
		{Name: "mic.e", Description: "E"},
		{Name: "mic.f", Description: "F"},
		{Name: "mic.g", Description: "G"},
		{Name: "mic.h", Description: "H"},
		{Name: "mic.i", Description: "I"},
		{Name: "mic.j", Description: "J"},
	}

	got, err := Parse(input)

	if err != nil {
		t.Fatalf("Parse error = %v, want nil", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Parse =\n%#v\nwant\n%#v", got, want)
	}
}

func TestParse_NonPhysicalOrNonSourceEntries_ExcludedOnlyThoseKept(t *testing.T) {
	input := pwDump(
		pwNode(`"media.class": "Audio/Sink", "node.name": "alsa_output.sink"`),
		pwNode(`"media.class": "Stream/Input/Audio", "node.name": "alsa_input.stream"`),
		pwNode(`"media.class": "Audio/Source/Virtual", "node.name": "alsa_input.virtualclass"`),
		pwNode(`"media.class": "Audio/Source", "node.name": "alsa_input.virt", "node.virtual": true`),
		pwNode(`"media.class": "Audio/Source", "node.name": "alsa_input.real", "node.virtual": false`),
		pwNode(`"media.class": "Audio/Source", "node.name": "alsa_input.x.monitor"`),
		pwNode(`"media.class": "Audio/Source", "node.name": "alsa_input.monitor.y"`),
		pwNode(`"media.class": "Audio/Source", "node.name": "spoka"`),
		pwNode(`"media.class": "Audio/Source", "node.name": "spoka_usb"`),
		pwNode(`"media.class": "Audio/Source", "node.name": ""`),
		`{"id": 50, "type": "PipeWire:Interface:Device", "info": {"props": {"media.class": "Audio/Source", "node.name": "alsa_input.device"}}}`,
	)
	want := []Mic{
		{Name: "alsa_input.monitor.y", Description: "alsa_input.monitor.y"},
		{Name: "alsa_input.real", Description: "alsa_input.real"},
		{Name: "spoka_usb", Description: "spoka_usb"},
	}

	got, err := Parse(input)

	if err != nil {
		t.Fatalf("Parse error = %v, want nil", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Parse =\n%#v\nwant\n%#v", got, want)
	}
}

func TestParse_MalformedEntriesNextToValidMic_SkippedValidMicReturned(t *testing.T) {
	input := `[
		5,
		{"id": 40, "type": "PipeWire:Interface:Node", "info": null},
		{"id": 41, "type": "PipeWire:Interface:Node", "info": {"props": "alsa_input.props"}},
		{"id": 42, "type": "PipeWire:Interface:Node", "info": {"props": {"media.class": "Audio/Source", "node.name": "alsa_input.virtstr", "node.virtual": "true"}}},
		{"id": 43, "type": "PipeWire:Interface:Node", "info": {"props": {"media.class": "Audio/Source", "node.name": 7}}},
		{"id": 44, "type": "PipeWire:Interface:Node", "info": {"props": {"media.class": "Audio/Source", "node.name": "alsa_input.good", "node.description": "Good Mic"}}}
	]`
	want := []Mic{{Name: "alsa_input.good", Description: "Good Mic"}}

	got, err := Parse([]byte(input))

	if err != nil {
		t.Fatalf("Parse error = %v, want nil", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Parse =\n%#v\nwant\n%#v", got, want)
	}
}

var (
	micA = Mic{Name: "alsa_input.pci-x", Description: "Built-in Mic"}
	micB = Mic{Name: "alsa_input.usb", Description: "USB Mic"}
)

func TestChoose_NoMics_ReturnsNoMicError(t *testing.T) {
	tests := []struct {
		name  string
		mics  []Mic
		saved string
	}{
		{name: "nil list, nothing saved", mics: nil, saved: ""},
		{name: "empty list, saved name", mics: []Mic{}, saved: "alsa_input.x"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Choose(tt.mics, tt.saved)

			if err == nil || err.Error() != "no physical microphone found" || got != (Mic{}) {
				t.Errorf("Choose(%#v, %q) = %#v, %v; want %#v, %q", tt.mics, tt.saved, got, err, Mic{}, "no physical microphone found")
			}
		})
	}
}

func TestChoose_SavedNameListed_ReturnsSavedMic(t *testing.T) {
	mics := []Mic{micA, micB}

	got, err := Choose(mics, micB.Name)

	if err != nil || got != micB {
		t.Errorf("Choose(%#v, %q) = %#v, %v; want %#v, nil", mics, micB.Name, got, err, micB)
	}
}

func TestChoose_SavedNameNotListed_ReturnsFirstMic(t *testing.T) {
	tests := []struct {
		name  string
		mics  []Mic
		saved string
	}{
		{name: "one mic, nothing saved", mics: []Mic{micA}, saved: ""},
		{name: "saved mic unplugged", mics: []Mic{micA, micB}, saved: "alsa_input.gone"},
		{name: "saved is a name prefix", mics: []Mic{micA, micB}, saved: "alsa_input.u"},
		{name: "saved is a description", mics: []Mic{micA, micB}, saved: micB.Description},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Choose(tt.mics, tt.saved)

			if err != nil || got != micA {
				t.Errorf("Choose(%#v, %q) = %#v, %v; want %#v, nil", tt.mics, tt.saved, got, err, micA)
			}
		})
	}
}

func FuzzParse_AnyInput_NoPanicAndValidSortedMics(f *testing.F) {
	fixture, err := os.ReadFile(filepath.Join("..", "..", "testdata", "pw", "pw-dump-sources.json"))
	if err != nil {
		f.Fatal(err)
	}
	node := func(name string) string {
		return `{"type": "PipeWire:Interface:Node", "info": {"props": {"media.class": "Audio/Source", "node.name": "` + name + `"}}}`
	}
	// The fixture holds no Spoka, monitor, nameless, duplicate or description-less mic; this seed does.
	edges := "[" + node("spoka") + "," + node("alsa_input.x.monitor") + "," + node("") + "," +
		node("alsa_input.b") + "," + node("alsa_input.a") + "," + node("alsa_input.a") + "]"
	for _, seed := range []string{string(fixture), "", "[]", "[", "{", "null", edges} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		mics, err := Parse(data)

		if err != nil {
			return
		}
		for i, m := range mics {
			if m.Name == "" || m.Description == "" {
				t.Errorf("Parse = %#v: mic %d has an empty Name or Description", mics, i)
			}
			if m.Name == "spoka" || strings.HasSuffix(m.Name, ".monitor") {
				t.Errorf("Parse = %#v: mic %d is Spoka's own output or a monitor", mics, i)
			}
			if i > 0 && mics[i-1].Name >= m.Name {
				t.Errorf("Parse = %#v: names not strictly ascending at %d", mics, i)
			}
		}
	})
}

func TestParse_SeveralArraysWithUpdatesAndRemovals_FinalStateMicsOrParseError(t *testing.T) {
	// idSource returns a pw-dump Audio/Source node object with the given id, name and description.
	idSource := func(id, name, desc string) string {
		return `{"id": ` + id + `, "type": "PipeWire:Interface:Node", "info": {"props": {"media.class": "Audio/Source", "node.name": "` + name + `", "node.description": "` + desc + `"}}}`
	}
	first := pwDump(
		idSource("30", "alsa_input.a", "Mic A"),
		idSource("31", "alsa_input.b", "Mic B"),
		idSource("32", "alsa_input.c", "Mic C old"),
		idSource("34", "alsa_input.e", "Mic E"),
	)
	update := pwDump(
		`{"id": 31, "info": null}`,
		idSource("32", "alsa_input.c", "Mic C new"),
		idSource("33", "alsa_input.d", "Mic D"),
		`{"id": 34, "type": "PipeWire:Interface:Node", "info": {"props": {"media.class": "Audio/Sink", "node.name": "alsa_output.e"}}}`,
	)
	again := pwDump(`{"id": 30, "info": null}`)
	input := []byte(string(first) + "\n" + string(update) + "\n" + string(again) + "\n")
	want := []Mic{
		{Name: "alsa_input.c", Description: "Mic C new"},
		{Name: "alsa_input.d", Description: "Mic D"},
	}

	got, err := Parse(input)

	if err != nil {
		t.Fatalf("Parse error = %v, want nil", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Parse(%s) =\n%#v\nwant\n%#v", input, got, want)
	}

	broken := []byte(string(first) + "\n" + `[{"id": 31, "info": null},` + "\n")
	wantErr := regexp.MustCompile(`^parse pw-dump: .+$`)

	got, err = Parse(broken)

	if err == nil || !wantErr.MatchString(err.Error()) || got != nil {
		t.Errorf("Parse(%s) = %#v, %v; want nil, error matching %s", broken, got, err, wantErr)
	}
}
