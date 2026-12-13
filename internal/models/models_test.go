package models

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"maps"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/i-skidanov/spoka/internal/config"
)

func TestDir_XDGDataHomeAbsoluteOrNot_DataHomeOrLocalShareModelDir(t *testing.T) {
	cases := []struct {
		name string
		set  bool   // whether XDG_DATA_HOME is set at all
		env  string // its value when set
		want string
	}{
		{name: "absolute XDG_DATA_HOME", set: true, env: "/data", want: "/data/spoka/models/dfn3"},
		{name: "unset XDG_DATA_HOME", set: false, want: "/home/u/.local/share/spoka/models/dfn3"},
		{name: "empty XDG_DATA_HOME", set: true, env: "", want: "/home/u/.local/share/spoka/models/dfn3"},
		{name: "relative XDG_DATA_HOME", set: true, env: "data", want: "/home/u/.local/share/spoka/models/dfn3"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("XDG_DATA_HOME", c.env)
			if !c.set {
				os.Unsetenv("XDG_DATA_HOME")
			}

			got := Dir("/home/u", "dfn3")

			if got != c.want {
				t.Errorf("Dir(%q, %q) = %q; want %q", "/home/u", "dfn3", got, c.want)
			}
		})
	}
}

func TestInstalled_ModelDirectoryStateOrID_InstalledOnlyForDfn3Directory(t *testing.T) {
	cases := []struct {
		name    string
		arrange func(t *testing.T, models string)
		id      string
		want    bool
	}{
		{name: "dfn3 directory", id: "dfn3", want: true, arrange: func(t *testing.T, models string) {
			mkdir(t, filepath.Join(models, "dfn3"))
		}},
		{name: "missing", id: "dfn3", want: false, arrange: func(t *testing.T, models string) {
			mkdir(t, models)
		}},
		{name: "regular file", id: "dfn3", want: false, arrange: func(t *testing.T, models string) {
			mkdir(t, models)
			if err := os.WriteFile(filepath.Join(models, "dfn3"), []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "permission denied", id: "dfn3", want: false, arrange: func(t *testing.T, models string) {
			mkdir(t, filepath.Join(models, "dfn3"))
			if err := os.Chmod(models, 0); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { os.Chmod(models, 0o755) })
		}},
		{name: "only leftover temporary directory", id: "dfn3", want: false, arrange: func(t *testing.T, models string) {
			mkdir(t, filepath.Join(models, ".dfn3.tmp-123456"))
		}},
		{name: "upper-case id", id: "DFN3", want: false, arrange: func(t *testing.T, models string) {
			mkdir(t, filepath.Join(models, "dfn3"))
		}},
		{name: "path id", id: "../models/dfn3", want: false, arrange: func(t *testing.T, models string) {
			mkdir(t, filepath.Join(models, "dfn3"))
		}},
		{name: "empty id", id: "", want: false, arrange: func(t *testing.T, models string) {
			mkdir(t, filepath.Join(models, "dfn3"))
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			data := t.TempDir()
			t.Setenv("XDG_DATA_HOME", data)
			c.arrange(t, filepath.Join(data, "spoka", "models"))

			got := Installed("/home/u", c.id)

			if got != c.want {
				t.Errorf("Installed(%q, %q) = %v; want %v", "/home/u", c.id, got, c.want)
			}
		})
	}
}

func mkdir(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestEntry_Dfn3NotInstalledOrInstalledOnListedArch_ExactEntryAndListHoldsOnlyDfn3(t *testing.T) {
	const fields = "DeepFilterNet3 (dfn3): recommended; cleanest sound; audio up to 24 kHz; about 155 MB RAM; about 53 MB download; "
	cases := []struct {
		name    string
		arch    string
		version string // contents of <models>/dfn3/version; "" means dfn3 is not installed
		want    string
	}{
		{name: "not installed on x86_64", arch: "x86_64", want: fields + "not installed"},
		{name: "not installed on aarch64", arch: "aarch64", want: fields + "not installed"},
		{name: "installed v0.5.6 on x86_64", arch: "x86_64", version: "v0.5.6\n", want: fields + "installed v0.5.6"},
		{name: "installed v0.5.6 on aarch64", arch: "aarch64", version: "v0.5.6\n", want: fields + "installed v0.5.6"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			data := t.TempDir()
			t.Setenv("XDG_DATA_HOME", data)
			if c.version != "" {
				dir := filepath.Join(data, "spoka", "models", "dfn3")
				mkdir(t, dir)
				if err := os.WriteFile(filepath.Join(dir, "version"), []byte(c.version), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			list := List()
			if len(list) != 1 || list[0].ID != "dfn3" || !slices.Equal(list[0].Arches, []string{"x86_64", "aarch64"}) {
				t.Fatalf("List() = %+v; want exactly dfn3 with Arches [x86_64 aarch64]", list)
			}

			got := Entry("/home/u", list[0], c.arch)

			if got != c.want {
				t.Errorf("Entry(dfn3, %q) =\n%q\nwant\n%q", c.arch, got, c.want)
			}
		})
	}
}

func TestEntry_Dfn3DirectoryWithoutVersionFile_EndsInstalledVersionUnknown(t *testing.T) {
	data := t.TempDir()
	t.Setenv("XDG_DATA_HOME", data)
	mkdir(t, filepath.Join(data, "spoka", "models", "dfn3"))
	const want = "DeepFilterNet3 (dfn3): recommended; cleanest sound; audio up to 24 kHz; about 155 MB RAM; about 53 MB download; installed (version unknown)"

	got := Entry("/home/u", List()[0], "x86_64")

	if got != want {
		t.Errorf("Entry(dfn3 without version file) =\n%q\nwant\n%q", got, want)
	}
}

func TestEntry_Dfn3ArchNotListedInstalledOrNot_EndsNotAvailableOnArch(t *testing.T) {
	const fields = "DeepFilterNet3 (dfn3): recommended; cleanest sound; audio up to 24 kHz; about 155 MB RAM; about 53 MB download; "
	for _, arch := range []string{"riscv64", "amd64", "arm64", "X86_64"} {
		for _, installed := range []bool{false, true} {
			name := arch + " not installed"
			if installed {
				name = arch + " installed v0.5.6"
			}
			t.Run(name, func(t *testing.T) {
				data := t.TempDir()
				t.Setenv("XDG_DATA_HOME", data)
				if installed {
					dir := filepath.Join(data, "spoka", "models", "dfn3")
					mkdir(t, dir)
					if err := os.WriteFile(filepath.Join(dir, "version"), []byte("v0.5.6\n"), 0o644); err != nil {
						t.Fatal(err)
					}
				}
				want := fields + "not available on " + arch

				got := Entry("/home/u", List()[0], arch)

				if got != want {
					t.Errorf("Entry(dfn3, %q) =\n%q\nwant\n%q", arch, got, want)
				}
			})
		}
	}
}

func TestEntry_TestModelNotRecommendedWithOrWithoutCPUComparison_ExactEntry(t *testing.T) {
	const facts = "small; audio up to 16 kHz; about 10 MB RAM; about 1 MB download"
	cases := []struct {
		name    string
		summary string
		want    string
	}{
		{name: "without CPU comparison", summary: facts,
			want: "Test (test): small; audio up to 16 kHz; about 10 MB RAM; about 1 MB download; not installed"},
		{name: "with CPU comparison", summary: facts + "; about 5× less CPU than DeepFilterNet3",
			want: "Test (test): small; audio up to 16 kHz; about 10 MB RAM; about 1 MB download; about 5× less CPU than DeepFilterNet3; not installed"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("XDG_DATA_HOME", t.TempDir())
			m := Model{ID: "test", Name: "Test", Summary: c.summary, Arches: []string{"x86_64"}}

			got := Entry("/home/u", m, "x86_64")

			if got != c.want {
				t.Errorf("Entry(test model) =\n%q\nwant\n%q", got, c.want)
			}
		})
	}
}

func TestLocal_Dfn3InstalledV056OnListedOrUnlistedArch_EntriesInstalledAndDirUnderDataHome(t *testing.T) {
	const fields = "DeepFilterNet3 (dfn3): recommended; cleanest sound; audio up to 24 kHz; about 155 MB RAM; about 53 MB download; "
	data := t.TempDir()
	t.Setenv("XDG_DATA_HOME", data)
	dfn3 := filepath.Join(data, "spoka", "models", "dfn3")
	mkdir(t, dfn3)
	if err := os.WriteFile(filepath.Join(dfn3, "version"), []byte("v0.5.6\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	local := Local{Home: "/home/u"}
	cases := []struct {
		arch string
		want config.CatalogEntry
	}{
		{"x86_64", config.CatalogEntry{ID: "dfn3", Name: "DeepFilterNet3", Available: true, Line: fields + "installed v0.5.6"}},
		{"riscv64", config.CatalogEntry{ID: "dfn3", Name: "DeepFilterNet3", Available: false, Line: fields + "not available on riscv64"}},
	}
	for _, c := range cases {
		if got := local.Entries(c.arch); !slices.Equal(got, []config.CatalogEntry{c.want}) {
			t.Errorf("Local.Entries(%q) = %+v; want exactly [%+v]", c.arch, got, c.want)
		}
	}
	if !local.Installed("dfn3") || local.Installed("rnnoise") {
		t.Errorf("Local.Installed(dfn3), Local.Installed(rnnoise) = %v, %v; want true, false", local.Installed("dfn3"), local.Installed("rnnoise"))
	}
	if got := local.Dir("dfn3"); got != dfn3 {
		t.Errorf("Local.Dir(dfn3) = %q; want %q", got, dfn3)
	}
}

func TestSizeMB_ContentLengthAroundRoundingEdges_NearestWholeMBMinimumOne(t *testing.T) {
	cases := []struct {
		contentLength int64
		want          int64
	}{
		{53000000, 53},
		{1000000, 1}, // exactly 10^6 bytes
		{1499999, 1}, // just below the half rounds down
		{1500000, 2}, // exactly on the half rounds up
		{2500000, 3}, // the half rounds up, not to even
		{499999, 1},  // rounds to 0, raised to the minimum 1
		{0, 1},       // minimum 1
	}
	for _, c := range cases {
		got := SizeMB(c.contentLength)

		if got != c.want {
			t.Errorf("SizeMB(%d) = %d, want %d", c.contentLength, got, c.want)
		}
	}
}

func TestInstall_LatestV056WithX8664AssetOnX8664_Dfn3HoldsPluginAndVersionAndTwoRequests(t *testing.T) {
	x86 := []byte("\x7fELF x86_64 DeepFilterNet LADSPA plugin bytes")
	github := newFakeGitHub(t, "Rikorose/DeepFilterNet", "v0.5.6", []asset{
		{Name: "libdeep_filter_ladspa-0.5.6-aarch64-unknown-linux-gnu.so", Body: []byte("\x7fELF aarch64 plugin")},
		{Name: "libdeep_filter_ladspa-0.5.6-x86_64-unknown-linux-gnu.so", Body: x86},
		{Name: "deep-filter-0.5.6-x86_64-unknown-linux-musl", Body: []byte("\x7fELF cli")},
	})
	data := t.TempDir()
	t.Setenv("XDG_DATA_HOME", data)
	models := filepath.Join(data, "spoka", "models") // does not exist yet
	installer := Installer{Home: t.TempDir(), Arch: "x86_64", API: github.URL, Client: github.Client(), Stderr: io.Discard}

	err := installer.Install(context.Background(), "dfn3")

	if err != nil {
		t.Fatalf("Install(dfn3) = %v; want nil", err)
	}
	if got := dirNames(t, models); !slices.Equal(got, []string{"dfn3"}) {
		t.Errorf("entries of <models>/ = %q; want [dfn3]", got)
	}
	dfn3 := filepath.Join(models, "dfn3")
	if got := dirNames(t, dfn3); !slices.Equal(got, []string{"libdeep_filter_ladspa.so", "version"}) {
		t.Errorf("entries of <models>/dfn3/ = %q; want [libdeep_filter_ladspa.so version]", got)
	}
	if got, _ := os.ReadFile(filepath.Join(dfn3, "libdeep_filter_ladspa.so")); !bytes.Equal(got, x86) {
		t.Errorf("libdeep_filter_ladspa.so = %q; want the served x86_64 asset %q", got, x86)
	}
	if got, _ := os.ReadFile(filepath.Join(dfn3, "version")); string(got) != "v0.5.6\n" {
		t.Errorf("version = %q; want %q", got, "v0.5.6\n")
	}
	want := []request{
		{Method: "GET", Path: "/repos/Rikorose/DeepFilterNet/releases/latest", UserAgent: "spoka"},
		{Method: "GET", Path: "/Rikorose/DeepFilterNet/releases/download/v0.5.6/libdeep_filter_ladspa-0.5.6-x86_64-unknown-linux-gnu.so"},
	}
	got := github.seen()
	if len(got) == 2 {
		got[1].UserAgent = "" // only the API request is required to name Spoka
	}
	if !slices.Equal(got, want) {
		t.Errorf("GitHub got requests\n%+v\nwant\n%+v", got, want)
	}
}

// dirNames lists the entry names of dir in order, or none when dir is missing.
func dirNames(t *testing.T, dir string) []string {
	t.Helper()
	des, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	var names []string
	for _, de := range des {
		names = append(names, de.Name())
	}
	return names
}

func TestInstall_Aarch64OrTagWithoutVOrV060OrRedirectedAsset_StoresMatchingAssetAndTagAsGiven(t *testing.T) {
	cases := []struct {
		name, arch, tag string
		redirect        bool // the asset URL answers 302 to a second HTTPS server
		wantAsset       string
	}{
		{name: "aarch64", arch: "aarch64", tag: "v0.5.6", wantAsset: "libdeep_filter_ladspa-0.5.6-aarch64-unknown-linux-gnu.so"},
		{name: "tag without v", arch: "x86_64", tag: "0.5.7", wantAsset: "libdeep_filter_ladspa-0.5.7-x86_64-unknown-linux-gnu.so"},
		{name: "tag v0.6.0", arch: "x86_64", tag: "v0.6.0", wantAsset: "libdeep_filter_ladspa-0.6.0-x86_64-unknown-linux-gnu.so"},
		{name: "redirected asset", arch: "x86_64", tag: "v0.5.6", redirect: true, wantAsset: "libdeep_filter_ladspa-0.5.6-x86_64-unknown-linux-gnu.so"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			version := strings.TrimPrefix(c.tag, "v")
			assets := func(where string) []asset {
				return []asset{
					{Name: "libdeep_filter_ladspa-" + version + "-x86_64-unknown-linux-gnu.so", Body: []byte("\x7fELF x86_64 plugin from " + where)},
					{Name: "libdeep_filter_ladspa-" + version + "-aarch64-unknown-linux-gnu.so", Body: []byte("\x7fELF aarch64 plugin from " + where)},
				}
			}
			github := newFakeGitHub(t, "Rikorose/DeepFilterNet", c.tag, assets("github"))
			served := github.assets
			if c.redirect {
				storage := newFakeGitHub(t, "Rikorose/DeepFilterNet", c.tag, assets("storage"))
				github.assetsAt = storage.URL
				served = storage.assets
			}
			var want []byte
			for _, a := range served {
				if a.Name == c.wantAsset {
					want = a.Body
				}
			}
			data := t.TempDir()
			t.Setenv("XDG_DATA_HOME", data)
			dfn3 := filepath.Join(data, "spoka", "models", "dfn3")
			installer := Installer{Home: t.TempDir(), Arch: c.arch, API: github.URL, Client: github.Client(), Stderr: io.Discard}

			err := installer.Install(context.Background(), "dfn3")

			if err != nil {
				t.Fatalf("Install(dfn3) = %v; want nil", err)
			}
			if got, _ := os.ReadFile(filepath.Join(dfn3, "libdeep_filter_ladspa.so")); !bytes.Equal(got, want) {
				t.Errorf("libdeep_filter_ladspa.so = %q; want the served %s %q", got, c.wantAsset, want)
			}
			if got, _ := os.ReadFile(filepath.Join(dfn3, "version")); string(got) != c.tag+"\n" {
				t.Errorf("version = %q; want %q", got, c.tag+"\n")
			}
		})
	}
}

func TestInstall_DiskSeenMidBodyWithLeftoverTempDir_NoDfn3AndOneNewTempDirWithPartialFileThenInstalled(t *testing.T) {
	plugin := []byte("\x7fELF x86_64 DeepFilterNet LADSPA plugin bytes, both halves")
	github := newFakeGitHub(t, "Rikorose/DeepFilterNet", "v0.5.6", []asset{
		{Name: "libdeep_filter_ladspa-0.5.6-x86_64-unknown-linux-gnu.so", Body: plugin},
	})
	data := t.TempDir()
	t.Setenv("XDG_DATA_HOME", data)
	models := filepath.Join(data, "spoka", "models")
	leftover := filepath.Join(models, ".dfn3.tmp-123456") // an earlier install crashed mid-download
	mkdir(t, leftover)
	if err := os.WriteFile(filepath.Join(leftover, "libdeep_filter_ladspa.so"), []byte("\x7fELF old"), 0o644); err != nil {
		t.Fatal(err)
	}
	dfn3 := filepath.Join(models, "dfn3")
	half := plugin[:len(plugin)/2]
	var (
		dfn3SeenMidBody bool
		newEntries      []string // entries of <models>/ other than the leftover, mid-body
		partial         map[string]string
		looked          = make(chan struct{}) // closed once the handler has looked
	)
	github.midBody = func() {
		defer close(looked)
		// No clock: wait only while the one new file is a strict prefix of the half already sent.
		for {
			_, err := os.Lstat(dfn3)
			dfn3SeenMidBody = err == nil
			des, _ := os.ReadDir(models)
			newEntries, partial = nil, nil
			for _, de := range des {
				if de.Name() != ".dfn3.tmp-123456" {
					newEntries = append(newEntries, de.Name())
				}
			}
			if len(newEntries) != 1 {
				return
			}
			files, err := os.ReadDir(filepath.Join(models, newEntries[0]))
			if err != nil {
				return
			}
			partial = map[string]string{}
			growing := false // some regular file is still a strict prefix of the half
			for _, f := range files {
				b, _ := os.ReadFile(filepath.Join(models, newEntries[0], f.Name()))
				if f.Type().IsRegular() {
					partial[f.Name()] = string(b)
					growing = growing || len(b) < len(half) && bytes.HasPrefix(half, b)
				}
			}
			if !slices.Contains(slices.Collect(maps.Values(partial)), string(half)) && growing {
				runtime.Gosched()
				continue
			}
			return
		}
	}
	installer := Installer{Home: t.TempDir(), Arch: "x86_64", API: github.URL, Client: github.Client(), Stderr: io.Discard}

	err := installer.Install(context.Background(), "dfn3")

	select {
	case <-looked:
	default:
		t.Fatalf("Install(dfn3) = %v without the asset body being sent; want the download to happen", err)
	}
	if dfn3SeenMidBody {
		t.Errorf("<models>/dfn3 exists while the asset body is being sent; want it absent until every step is done")
	}
	if len(newEntries) != 1 {
		t.Fatalf("new entries of <models>/ mid-body = %q; want exactly one temporary directory", newEntries)
	}
	if !slices.Contains(slices.Collect(maps.Values(partial)), string(half)) {
		t.Errorf("regular files of <models>/%s mid-body = %q; want one holding the half sent so far %q", newEntries[0], partial, half)
	}
	if err != nil {
		t.Fatalf("Install(dfn3) with a leftover temporary directory = %v; want nil", err)
	}
	if got, _ := os.ReadFile(filepath.Join(dfn3, "libdeep_filter_ladspa.so")); !bytes.Equal(got, plugin) {
		t.Errorf("libdeep_filter_ladspa.so = %q; want the served asset %q", got, plugin)
	}
}

func TestInstall_AssetContentLength53MBOrZeroOrNoneOrAPIFailure_OneDownloadingLineOnStderrOnly(t *testing.T) {
	const name = "libdeep_filter_ladspa-0.5.6-x86_64-unknown-linux-gnu.so"
	cases := []struct {
		name       string
		repo       string // repository the fake GitHub serves; another one makes releases/latest answer 404
		body       []byte
		chunked    bool
		wantStderr string
	}{
		{name: "Content-Length 53000000", repo: "Rikorose/DeepFilterNet", body: bytes.Repeat([]byte{0x7f}, 53000000),
			wantStderr: "Downloading " + name + " v0.5.6 (53 MB)…\n"},
		{name: "Content-Length 0", repo: "Rikorose/DeepFilterNet", body: []byte{},
			wantStderr: "Downloading " + name + " v0.5.6 (1 MB)…\n"},
		{name: "no Content-Length", repo: "Rikorose/DeepFilterNet", body: []byte("\x7fELF x86_64 plugin"), chunked: true,
			wantStderr: "Downloading " + name + " v0.5.6…\n"},
		{name: "releases/latest answers 404", repo: "Someone/Else", body: []byte("\x7fELF x86_64 plugin"),
			wantStderr: ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			github := newFakeGitHub(t, c.repo, "v0.5.6", []asset{{Name: name, Body: c.body}})
			github.chunked = c.chunked
			t.Setenv("XDG_DATA_HOME", t.TempDir())
			stdout, err := os.Create(filepath.Join(t.TempDir(), "stdout"))
			if err != nil {
				t.Fatal(err)
			}
			defer stdout.Close()
			saved := os.Stdout
			os.Stdout = stdout
			defer func() { os.Stdout = saved }()
			var stderr bytes.Buffer
			installer := Installer{Home: t.TempDir(), Arch: "x86_64", API: github.URL, Client: github.Client(), Stderr: &stderr}

			err = installer.Install(context.Background(), "dfn3")

			os.Stdout = saved
			if c.wantStderr != "" && err != nil {
				t.Errorf("Install(dfn3) = %v; want nil", err)
			}
			if c.wantStderr == "" && err == nil {
				t.Errorf("Install(dfn3) with releases/latest answering 404 = nil; want an error")
			}
			if got := stderr.String(); got != c.wantStderr {
				t.Errorf("stderr = %q; want %q", got, c.wantStderr)
			}
			if got, _ := os.ReadFile(stdout.Name()); len(got) != 0 {
				t.Errorf("stdout = %q; want nothing", got)
			}
		})
	}
}

func TestInstall_DigestMatchingMissingNullSha512OrMismatchedOrEmpty_InstalledOrExactChecksumErrorAndNoEntries(t *testing.T) {
	const name = "libdeep_filter_ladspa-0.5.6-x86_64-unknown-linux-gnu.so"
	const checksumErr = "checksum of " + name + " does not match the one GitHub publishes — try again; if it repeats, report it"
	plugin := []byte("\x7fELF x86_64 DeepFilterNet LADSPA plugin bytes")
	sum := sha256.Sum256(plugin)
	hexSum := hex.EncodeToString(sum[:])
	lastHexOff := hexSum[:len(hexSum)-1] + "0"
	if strings.HasSuffix(hexSum, "0") {
		lastHexOff = hexSum[:len(hexSum)-1] + "1"
	}
	lastByteOff := slices.Clone(plugin)
	lastByteOff[len(lastByteOff)-1] ^= 1
	quoted := func(s string) json.RawMessage { b, _ := json.Marshal(s); return b }
	cases := []struct {
		name    string
		body    []byte
		digest  json.RawMessage
		wantErr string // "" means the install succeeds
	}{
		{name: "sha256 of the served bytes", body: plugin, digest: quoted("sha256:" + hexSum)},
		{name: "no digest field", body: plugin, digest: nil},
		{name: "null digest", body: plugin, digest: json.RawMessage("null")},
		{name: "sha512 digest", body: plugin, digest: quoted("sha512:" + strings.Repeat("ab", 64))},
		{name: "last hex character differs", body: plugin, digest: quoted("sha256:" + lastHexOff), wantErr: checksumErr},
		{name: "last served byte differs", body: lastByteOff, digest: quoted("sha256:" + hexSum), wantErr: checksumErr},
		{name: "sha256 with nothing after it", body: plugin, digest: quoted("sha256:"), wantErr: checksumErr},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			github := newFakeGitHub(t, "Rikorose/DeepFilterNet", "v0.5.6", []asset{{Name: name, Body: c.body, Digest: c.digest}})
			data := t.TempDir()
			t.Setenv("XDG_DATA_HOME", data)
			models := filepath.Join(data, "spoka", "models")
			var stderr bytes.Buffer
			installer := Installer{Home: t.TempDir(), Arch: "x86_64", API: github.URL, Client: github.Client(), Stderr: &stderr}

			err := installer.Install(context.Background(), "dfn3")

			if c.wantErr == "" {
				if err != nil {
					t.Fatalf("Install(dfn3) = %v; want nil", err)
				}
				if got, _ := os.ReadFile(filepath.Join(models, "dfn3", "libdeep_filter_ladspa.so")); !bytes.Equal(got, c.body) {
					t.Errorf("libdeep_filter_ladspa.so = %q; want the served asset %q", got, c.body)
				}
				return
			}
			if err == nil || err.Error() != c.wantErr {
				t.Errorf("Install(dfn3) = %v; want exactly %q", err, c.wantErr)
			}
			if got := dirNames(t, models); len(got) != 0 {
				t.Errorf("entries of <models>/ = %q; want none", got)
			}
			if got, want := stderr.String(), "Downloading "+name+" v0.5.6 (1 MB)…\n"; got != want {
				t.Errorf("stderr = %q; want %q", got, want)
			}
		})
	}
}

func TestInstall_LatestReleaseWithoutExactX8664AssetName_ExactNoFileErrorOnlyReleasesLatestAndNoEntries(t *testing.T) {
	const noFileErr = "DeepFilterNet3 v0.5.6 cannot be installed: no file for x86_64 in the release — choose another model or wait for a newer Spoka"
	elf := []byte("\x7fELF DeepFilterNet LADSPA plugin bytes")
	cases := []struct {
		name   string
		assets []asset
	}{
		{name: "only aarch64", assets: []asset{{Name: "libdeep_filter_ladspa-0.5.6-aarch64-unknown-linux-gnu.so", Body: elf}}},
		{name: "only sha256, musl or 0.5.5 names", assets: []asset{
			{Name: "libdeep_filter_ladspa-0.5.6-x86_64-unknown-linux-gnu.so.sha256", Body: []byte("ab  libdeep_filter_ladspa.so\n")},
			{Name: "libdeep_filter_ladspa-0.5.6-x86_64-unknown-linux-musl.so", Body: elf},
			{Name: "libdeep_filter_ladspa-0.5.5-x86_64-unknown-linux-gnu.so", Body: elf},
		}},
		{name: "no assets", assets: nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			github := newFakeGitHub(t, "Rikorose/DeepFilterNet", "v0.5.6", c.assets)
			data := t.TempDir()
			t.Setenv("XDG_DATA_HOME", data)
			models := filepath.Join(data, "spoka", "models")
			installer := Installer{Home: t.TempDir(), Arch: "x86_64", API: github.URL, Client: github.Client(), Stderr: io.Discard}

			err := installer.Install(context.Background(), "dfn3")

			if err == nil || err.Error() != noFileErr {
				t.Errorf("Install(dfn3) = %v; want exactly %q", err, noFileErr)
			}
			want := []request{{Method: "GET", Path: "/repos/Rikorose/DeepFilterNet/releases/latest", UserAgent: "spoka"}}
			if got := github.seen(); !slices.Equal(got, want) {
				t.Errorf("requests = %+v; want only %+v", got, want)
			}
			if got := dirNames(t, models); len(got) != 0 {
				t.Errorf("entries of <models>/ = %q; want none", got)
			}
		})
	}
}

func TestInstall_LatestVersionCannotBeLearned_ExactCannotFindLatestErrorWithReasonAndNoEntries(t *testing.T) {
	const tagged = `{"tag_name":"v0.5.6","assets":[]}`
	cases := []struct {
		name      string
		latest    *answer // nil serves the release normally
		repo      string  // "" is Rikorose/DeepFilterNet; another one makes releases/latest answer 404
		closed    bool    // the server is closed before Install
		untrusted bool    // the client does not trust the server's certificate
		reason    string  // "<host:port>" is replaced by the server address
	}{
		{name: "connection refused", closed: true, reason: "cannot connect to <host:port>"},
		{name: "404", repo: "Someone/Else", reason: "no release found"},
		{name: "tag_name missing", latest: &answer{Body: `{"assets":[]}`}, reason: "no release found"},
		{name: "tag_name empty", latest: &answer{Body: `{"tag_name":"","assets":[]}`}, reason: "no release found"},
		{name: "403 with X-RateLimit-Remaining 0", latest: &answer{Status: 403, Header: map[string]string{"X-RateLimit-Remaining": "0"}, Body: tagged}, reason: "GitHub API rate limit reached"},
		{name: "429", latest: &answer{Status: 429, Body: tagged}, reason: "GitHub API rate limit reached"},
		{name: "403 with X-RateLimit-Remaining 1", latest: &answer{Status: 403, Header: map[string]string{"X-RateLimit-Remaining": "1"}, Body: tagged}, reason: "GitHub API answered 403 Forbidden"},
		{name: "403 without X-RateLimit-Remaining", latest: &answer{Status: 403, Body: tagged}, reason: "GitHub API answered 403 Forbidden"},
		{name: "500", latest: &answer{Status: 500, Body: tagged}, reason: "GitHub API answered 500 Internal Server Error"},
		{name: "not JSON", latest: &answer{Body: "<html>v0.5.6</html>"}, reason: "unreadable answer from GitHub API"},
		{name: "JSON array", latest: &answer{Body: `[` + tagged + `]`}, reason: "unreadable answer from GitHub API"},
		{name: "tag_name with a newline", latest: &answer{Body: `{"tag_name":"v0.5.6\nx","assets":[]}`}, reason: "unreadable answer from GitHub API"},
		{name: "untrusted certificate", untrusted: true, reason: "untrusted certificate"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			repo := cmp.Or(c.repo, "Rikorose/DeepFilterNet")
			assets := []asset{{Name: "libdeep_filter_ladspa-0.5.6-x86_64-unknown-linux-gnu.so", Body: []byte("\x7fELF x86_64 plugin")}}
			github := newFakeGitHub(t, repo, "v0.5.6", assets)
			github.latest = c.latest
			client := github.Client()
			if c.untrusted {
				client = &http.Client{}
			}
			if c.closed {
				github.Close()
			}
			data := t.TempDir()
			t.Setenv("XDG_DATA_HOME", data)
			models := filepath.Join(data, "spoka", "models")
			// on the real network only the product limit: a short one fires on a slow TLS handshake
			installer := Installer{Home: t.TempDir(), Arch: "x86_64", API: github.URL, Client: client, Stderr: io.Discard, IdleLimit: IdleLimit}

			err := installer.Install(context.Background(), "dfn3")

			reason := strings.ReplaceAll(c.reason, "<host:port>", strings.TrimPrefix(github.URL, "https://"))
			want := "cannot find the latest DeepFilterNet3 version: " + reason + " — check the connection and try again"
			if err == nil || err.Error() != want {
				t.Errorf("Install(dfn3) = %v; want exactly %q", err, want)
			}
			if got := dirNames(t, models); len(got) != 0 {
				t.Errorf("entries of <models>/ = %q; want none", got)
			}
		})
	}
}

// fakeIdleLimit is the short idle limit of the fake-clock tests; on a real
// loopback server it could fire on a slow TLS handshake, so use it only inside synctest.Test.
const fakeIdleLimit = 100 * time.Millisecond

func TestInstall_LatestReleaseSendsHeadersThenNoDataOnFakeClock_ExactCannotFindLatestNoDataFor100msErrorAndNoEntries(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		assets := []asset{{Name: "libdeep_filter_ladspa-0.5.6-x86_64-unknown-linux-gnu.so", Body: []byte("\x7fELF x86_64 plugin")}}
		github := newInMemoryFakeGitHub(t, "Rikorose/DeepFilterNet", "v0.5.6", assets)
		github.latest = &answer{Stall: true}
		data := t.TempDir()
		t.Setenv("XDG_DATA_HOME", data)
		installer := Installer{Home: t.TempDir(), Arch: "x86_64", API: github.URL, Client: github.Client(), Stderr: io.Discard, IdleLimit: fakeIdleLimit}

		err := installer.Install(context.Background(), "dfn3")

		const want = "cannot find the latest DeepFilterNet3 version: no data received for 100ms — check the connection and try again"
		if err == nil || err.Error() != want {
			t.Errorf("Install(dfn3) = %v; want exactly %q", err, want)
		}
		if got := dirNames(t, filepath.Join(data, "spoka", "models")); len(got) != 0 {
			t.Errorf("entries of <models>/ = %q; want none", got)
		}
	})
}

func TestInstall_LatestReleaseTricklesOneByteEvery30msPast100msIdleLimitOnFakeClock_Installed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const name = "libdeep_filter_ladspa-0.5.6-x86_64-unknown-linux-gnu.so"
		plugin := []byte("\x7fELF x86_64 plugin")
		github := newInMemoryFakeGitHub(t, "Rikorose/DeepFilterNet", "v0.5.6", []asset{{Name: name, Body: plugin}})
		// one byte every 30 ms: the first 20 take 600 ms, the whole answer longer still
		github.latest = &answer{Trickle: 30 * time.Millisecond, Body: `{"tag_name":"v0.5.6","assets":[{"name":"` + name +
			`","browser_download_url":"` + github.URL + github.downloadPath(name) + `"}]}`}
		data := t.TempDir()
		t.Setenv("XDG_DATA_HOME", data)
		dfn3 := filepath.Join(data, "spoka", "models", "dfn3")
		installer := Installer{Home: t.TempDir(), Arch: "x86_64", API: github.URL, Client: github.Client(), Stderr: io.Discard, IdleLimit: fakeIdleLimit}

		err := installer.Install(context.Background(), "dfn3")

		if err != nil {
			t.Fatalf("Install(dfn3) = %v; want nil", err)
		}
		if got, _ := os.ReadFile(filepath.Join(dfn3, "libdeep_filter_ladspa.so")); !bytes.Equal(got, plugin) {
			t.Errorf("libdeep_filter_ladspa.so = %q; want the served asset %q", got, plugin)
		}
		if got, _ := os.ReadFile(filepath.Join(dfn3, "version")); string(got) != "v0.5.6\n" {
			t.Errorf("version = %q; want %q", got, "v0.5.6\n")
		}
	})
}

func TestInstall_AssetDownloadFails_ExactDownloadFailedErrorWithReasonNoEntriesAndOtherUnchanged(t *testing.T) {
	const name = "libdeep_filter_ladspa-0.5.6-x86_64-unknown-linux-gnu.so"
	plugin := []byte("\x7fELF x86_64 DeepFilterNet LADSPA plugin bytes, both halves")
	assets := func() []asset { return []asset{{Name: name, Body: plugin}} }
	cases := []struct {
		name string
		// arrange sets up where the asset of github is served from and returns
		// the server whose host:port the reason names, if any.
		arrange        func(t *testing.T, github *fakeGitHub) *fakeGitHub
		reason         string
		noPlainRequest bool // the plain HTTP server must receive no request
	}{
		{name: "404", reason: "server answered 404 Not Found", arrange: func(t *testing.T, github *fakeGitHub) *fakeGitHub {
			github.downloadBase = newFakeGitHub(t, "Someone/Else", "v0.5.6", nil).URL
			return nil
		}},
		{name: "closed after half the bytes", reason: "unexpected EOF", arrange: func(t *testing.T, github *fakeGitHub) *fakeGitHub {
			github.midBody = func() { panic(http.ErrAbortHandler) }
			return nil
		}},
		{name: "connection refused", reason: "cannot connect to <host:port>", arrange: func(t *testing.T, github *fakeGitHub) *fakeGitHub {
			closed := newFakeGitHub(t, "Rikorose/DeepFilterNet", "v0.5.6", assets())
			closed.Close()
			github.downloadBase = closed.URL
			return closed
		}},
		{name: "http:// URL", reason: "not an HTTPS address", noPlainRequest: true, arrange: func(t *testing.T, github *fakeGitHub) *fakeGitHub {
			github.downloadBase = newPlainFakeGitHub(t, "Rikorose/DeepFilterNet", "v0.5.6", assets()).URL
			return nil
		}},
		{name: "redirect to http://", reason: "not an HTTPS address", arrange: func(t *testing.T, github *fakeGitHub) *fakeGitHub {
			github.assetsAt = newPlainFakeGitHub(t, "Rikorose/DeepFilterNet", "v0.5.6", assets()).URL
			return nil
		}},
		{name: "untrusted certificate", reason: "untrusted certificate", arrange: func(t *testing.T, github *fakeGitHub) *fakeGitHub {
			github.downloadBase = newUntrustedFakeGitHub(t, "Rikorose/DeepFilterNet", "v0.5.6", assets()).URL
			return nil
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			github := newFakeGitHub(t, "Rikorose/DeepFilterNet", "v0.5.6", assets())
			named := c.arrange(t, github)
			var plain *fakeGitHub
			if c.noPlainRequest {
				plain = newPlainFakeGitHub(t, "Rikorose/DeepFilterNet", "v0.5.6", assets())
				github.downloadBase = plain.URL
			}
			data := t.TempDir()
			t.Setenv("XDG_DATA_HOME", data)
			models := filepath.Join(data, "spoka", "models")
			putOtherModel(t, models)
			// on the real network only the product limit: a short one fires on a slow TLS handshake
			installer := Installer{Home: t.TempDir(), Arch: "x86_64", API: github.URL, Client: github.Client(), Stderr: io.Discard, IdleLimit: IdleLimit}

			err := installer.Install(context.Background(), "dfn3")

			reason := c.reason
			if named != nil {
				reason = strings.ReplaceAll(reason, "<host:port>", strings.TrimPrefix(named.URL, "https://"))
			}
			want := "download of " + name + " failed: " + reason + " — check the connection and try again"
			if err == nil || err.Error() != want {
				t.Errorf("Install(dfn3) = %v; want exactly %q", err, want)
			}
			checkOnlyOtherModelUnchanged(t, models)
			if plain != nil {
				if got := plain.seen(); len(got) != 0 {
					t.Errorf("the http:// server got requests %+v; want none", got)
				}
			}
		})
	}
}

// otherModel is the content of <models>/other/model.bin, a model an install must leave alone.
var otherModel = []byte("\x7fELF another model, left alone")

// putOtherModel writes <models>/other/model.bin.
func putOtherModel(t *testing.T, models string) {
	t.Helper()
	other := filepath.Join(models, "other")
	mkdir(t, other)
	if err := os.WriteFile(filepath.Join(other, "model.bin"), otherModel, 0o644); err != nil {
		t.Fatal(err)
	}
}

// checkOnlyOtherModelUnchanged checks that <models>/ holds only other/ as putOtherModel left it.
func checkOnlyOtherModelUnchanged(t *testing.T, models string) {
	t.Helper()
	other := filepath.Join(models, "other")
	if got := dirNames(t, models); !slices.Equal(got, []string{"other"}) {
		t.Errorf("entries of <models>/ = %q; want only [other]", got)
	}
	if got := dirNames(t, other); !slices.Equal(got, []string{"model.bin"}) {
		t.Errorf("entries of <models>/other/ = %q; want [model.bin]", got)
	}
	if got, _ := os.ReadFile(filepath.Join(other, "model.bin")); !bytes.Equal(got, otherModel) {
		t.Errorf("<models>/other/model.bin = %q; want unchanged %q", got, otherModel)
	}
}

func TestInstall_BodyTrickleUnderIdleLimitOrStallPastItOnFakeClock_InstalledOrExactNoDataErrorRequestClosedAndOtherUnchanged(t *testing.T) {
	const name = "libdeep_filter_ladspa-0.5.6-x86_64-unknown-linux-gnu.so"
	plugin := []byte("\x7fELF 20 bytes plugin") // 20 bytes: one every 30 ms is 600 ms
	t.Run("one byte every 30ms for 600ms", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			github := newInMemoryFakeGitHub(t, "Rikorose/DeepFilterNet", "v0.5.6", []asset{{Name: name, Body: plugin}})
			github.trickle = 30 * time.Millisecond
			data := t.TempDir()
			t.Setenv("XDG_DATA_HOME", data)
			dfn3 := filepath.Join(data, "spoka", "models", "dfn3")
			installer := Installer{Home: t.TempDir(), Arch: "x86_64", API: github.URL, Client: github.Client(), Stderr: io.Discard, IdleLimit: fakeIdleLimit}

			err := installer.Install(context.Background(), "dfn3")

			if err != nil {
				t.Fatalf("Install(dfn3) = %v; want nil", err)
			}
			if got, _ := os.ReadFile(filepath.Join(dfn3, "libdeep_filter_ladspa.so")); !bytes.Equal(got, plugin) {
				t.Errorf("libdeep_filter_ladspa.so = %q; want the served asset %q", got, plugin)
			}
			if got, _ := os.ReadFile(filepath.Join(dfn3, "version")); string(got) != "v0.5.6\n" {
				t.Errorf("version = %q; want %q", got, "v0.5.6\n")
			}
		})
	})
	for _, stall := range []string{"headers", "body"} {
		t.Run("stall at "+stall, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				github := newInMemoryFakeGitHub(t, "Rikorose/DeepFilterNet", "v0.5.6", []asset{{Name: name, Body: plugin}})
				github.assetStall = stall
				data := t.TempDir()
				t.Setenv("XDG_DATA_HOME", data)
				models := filepath.Join(data, "spoka", "models")
				putOtherModel(t, models)
				installer := Installer{Home: t.TempDir(), Arch: "x86_64", API: github.URL, Client: github.Client(), Stderr: io.Discard, IdleLimit: fakeIdleLimit}
				// fake clock: a client that ignores the idle limit gives up at 1s instead of hanging the bubble
				ctx, cancel := context.WithTimeout(context.Background(), time.Second)
				defer cancel()

				err := installer.Install(ctx, "dfn3")
				synctest.Wait() // the server notices the closed request

				want := "download of " + name + " failed: no data received for 100ms — check the connection and try again"
				if err == nil || err.Error() != want {
					t.Errorf("Install(dfn3) = %v; want exactly %q", err, want)
				}
				if got := github.closedRequests(); got != 1 {
					t.Errorf("asset requests the server saw closed = %d; want 1", got)
				}
				checkOnlyOtherModelUnchanged(t, models)
			})
		})
	}
}

func TestInstall_ContextCancelledAtReleasesLatestOrMidBody_CanceledRequestClosedNoAssetRequestAndNoEntries(t *testing.T) {
	const name = "libdeep_filter_ladspa-0.5.6-x86_64-unknown-linux-gnu.so"
	plugin := []byte("\x7fELF 20 bytes plugin") // one byte every 30 ms: 3 bytes arrived at the cancel
	cases := []struct {
		name    string
		latest  *answer // nil serves the release normally
		atAsset bool    // the cancel comes while the asset body is received
	}{
		{name: "releases/latest before its headers", latest: &answer{Hang: true}},
		{name: "releases/latest after its headers", latest: &answer{Stall: true}},
		{name: "asset body", atAsset: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				github := newInMemoryFakeGitHub(t, "Rikorose/DeepFilterNet", "v0.5.6", []asset{{Name: name, Body: plugin}})
				github.latest = c.latest
				github.trickle = 30 * time.Millisecond
				data := t.TempDir()
				t.Setenv("XDG_DATA_HOME", data)
				models := filepath.Join(data, "spoka", "models")
				var stderr bytes.Buffer
				installer := Installer{Home: t.TempDir(), Arch: "x86_64", API: github.URL, Client: github.Client(), Stderr: &stderr, IdleLimit: IdleLimit}
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				time.AfterFunc(100*time.Millisecond, cancel) // fake clock

				err := installer.Install(ctx, "dfn3")
				synctest.Wait() // the server notices the closed request; no fake time passes, well within 0.5 s

				if !errors.Is(err, context.Canceled) {
					t.Errorf("Install(dfn3) = %v; want an error satisfying errors.Is(err, context.Canceled)", err)
				}
				if got := github.closedRequests(); got != 1 {
					t.Errorf("requests the server saw closed = %d; want 1", got)
				}
				if got := dirNames(t, models); len(got) != 0 {
					t.Errorf("entries of <models>/ = %q; want none", got)
				}
				if c.atAsset {
					return
				}
				want := []request{{Method: "GET", Path: "/repos/Rikorose/DeepFilterNet/releases/latest", UserAgent: "spoka"}}
				if got := github.seen(); !slices.Equal(got, want) {
					t.Errorf("requests = %+v; want only %+v", got, want)
				}
				if stderr.String() != "" {
					t.Errorf("stderr = %q; want exactly empty (no Downloading line)", stderr.String())
				}
			})
		})
	}
}

func TestInstall_ContextCancelledRightAfterRename_NilAndDfn3HoldsPluginAndVersion(t *testing.T) {
	plugin := []byte("\x7fELF x86_64 DeepFilterNet LADSPA plugin bytes")
	github := newFakeGitHub(t, "Rikorose/DeepFilterNet", "v0.5.6", []asset{
		{Name: "libdeep_filter_ladspa-0.5.6-x86_64-unknown-linux-gnu.so", Body: plugin},
	})
	data := t.TempDir()
	t.Setenv("XDG_DATA_HOME", data)
	dfn3 := filepath.Join(data, "spoka", "models", "dfn3")
	installer := Installer{Home: t.TempDir(), Arch: "x86_64", API: github.URL, Client: github.Client(), Stderr: io.Discard, IdleLimit: IdleLimit}
	ctx := newCancelledOnceExists(dfn3) // the rename of the temporary directory creates dfn3

	err := installer.Install(ctx, "dfn3")

	if err != nil {
		t.Fatalf("Install(dfn3) = %v; want nil", err)
	}
	if ctx.Err() == nil {
		t.Fatal("the context was never cancelled: <models>/dfn3 does not exist")
	}
	if got := dirNames(t, dfn3); !slices.Equal(got, []string{"libdeep_filter_ladspa.so", "version"}) {
		t.Errorf("entries of <models>/dfn3/ = %q; want [libdeep_filter_ladspa.so version]", got)
	}
	if got, _ := os.ReadFile(filepath.Join(dfn3, "libdeep_filter_ladspa.so")); !bytes.Equal(got, plugin) {
		t.Errorf("libdeep_filter_ladspa.so = %q; want the served asset %q", got, plugin)
	}
	if got, _ := os.ReadFile(filepath.Join(dfn3, "version")); string(got) != "v0.5.6\n" {
		t.Errorf("version = %q; want %q", got, "v0.5.6\n")
	}
}

// installHelperEnv, when set, makes the lock test run as the helper process:
// an install with Home set to its value that blocks mid-download, prints
// "ready" and goes on once its stdin is closed.
const installHelperEnv = "SPOKA_MODELS_INSTALL_HELPER_HOME"

func TestInstall_AnotherInstallHoldsLockInProcessOrHelperProcess_ExactBusyErrorNoRequestAndFirstCompletes(t *testing.T) {
	const busy = "another install is running — wait for it to finish"
	plugin := []byte("\x7fELF x86_64 DeepFilterNet LADSPA plugin bytes of the first install")
	assets := []asset{{Name: "libdeep_filter_ladspa-0.5.6-x86_64-unknown-linux-gnu.so", Body: plugin}}
	if home := os.Getenv(installHelperEnv); home != "" {
		github := newFakeGitHub(t, "Rikorose/DeepFilterNet", "v0.5.6", assets)
		github.midBody = func() {
			os.Stdout.WriteString("ready\n")
			io.Copy(io.Discard, os.Stdin) // blocked in the download until the parent closes stdin
		}
		installer := Installer{Home: home, Arch: "x86_64", API: github.URL, Client: github.Client(), Stderr: io.Discard}
		if err := installer.Install(context.Background(), "dfn3"); err != nil {
			t.Fatalf("helper Install(dfn3) = %v; want nil", err)
		}
		return
	}

	// second runs a second install against its own fake GitHub while the first
	// is blocked in its download, and checks it is refused without a request.
	second := func(t *testing.T, home string) {
		t.Helper()
		github := newFakeGitHub(t, "Rikorose/DeepFilterNet", "v0.5.6", []asset{
			{Name: "libdeep_filter_ladspa-0.5.6-x86_64-unknown-linux-gnu.so", Body: []byte("\x7fELF the second install")},
		})
		installer := Installer{Home: home, Arch: "x86_64", API: github.URL, Client: github.Client(), Stderr: io.Discard}

		err := installer.Install(context.Background(), "dfn3")

		if err == nil || err.Error() != busy {
			t.Errorf("second Install(dfn3) while the first is blocked = %v; want exactly %q", err, busy)
		}
		if got := github.seen(); len(got) != 0 {
			t.Errorf("second install sent requests %+v; want none", got)
		}
	}
	// installed checks that dfn3 holds the first install's plugin and version.
	installed := func(t *testing.T, dfn3 string) {
		t.Helper()
		if got, _ := os.ReadFile(filepath.Join(dfn3, "libdeep_filter_ladspa.so")); !bytes.Equal(got, plugin) {
			t.Errorf("libdeep_filter_ladspa.so = %q; want the first install's asset %q", got, plugin)
		}
		if got, _ := os.ReadFile(filepath.Join(dfn3, "version")); string(got) != "v0.5.6\n" {
			t.Errorf("version = %q; want %q", got, "v0.5.6\n")
		}
	}

	t.Run("install blocked in its download in this process", func(t *testing.T) {
		data := t.TempDir()
		t.Setenv("XDG_DATA_HOME", data)
		home := t.TempDir()
		github := newFakeGitHub(t, "Rikorose/DeepFilterNet", "v0.5.6", assets)
		blocked, release := make(chan struct{}), make(chan struct{})
		var once sync.Once
		t.Cleanup(func() { once.Do(func() { close(release) }) }) // runs before the server closes
		github.midBody = func() { close(blocked); <-release }
		first := make(chan error, 1)
		go func() {
			installer := Installer{Home: home, Arch: "x86_64", API: github.URL, Client: github.Client(), Stderr: io.Discard}
			first <- installer.Install(context.Background(), "dfn3")
		}()
		select {
		case <-blocked:
		case err := <-first:
			t.Fatalf("first Install(dfn3) = %v before its download blocked", err)
		}

		second(t, home)

		once.Do(func() { close(release) })
		if err := <-first; err != nil {
			t.Fatalf("first Install(dfn3) = %v; want nil", err)
		}
		installed(t, filepath.Join(data, "spoka", "models", "dfn3"))
	})

	t.Run("helper process blocked in its download", func(t *testing.T) {
		data := t.TempDir()
		t.Setenv("XDG_DATA_HOME", data)
		home := t.TempDir()
		helper := exec.Command(os.Args[0], "-test.run=^"+t.Name()[:strings.IndexByte(t.Name(), '/')]+"$", "-test.timeout=60s")
		helper.Env = append(os.Environ(), installHelperEnv+"="+home)
		stdin, err := helper.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		stdout, err := helper.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		var helperErr bytes.Buffer
		helper.Stderr = &helperErr
		if err := helper.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = helper.Process.Kill(); _ = helper.Wait() })
		lines := bufio.NewScanner(stdout)
		for lines.Scan() && lines.Text() != "ready" {
		}
		if lines.Text() != "ready" {
			t.Fatalf("helper ended before its download blocked; stderr:\n%s", helperErr.String())
		}

		second(t, home)

		stdin.Close()
		var rest bytes.Buffer // go test reports the helper's failures on stdout
		io.Copy(&rest, stdout)
		if err := helper.Wait(); err != nil {
			t.Fatalf("helper install = %v; want it to complete; output:\n%s%s", err, rest.String(), helperErr.String())
		}
		installed(t, filepath.Join(data, "spoka", "models", "dfn3"))
	})
}

func TestInstall_EarlierInstallSucceededFailedCancelledOrKilled_NewInstallNotRefusedAsBusy(t *testing.T) {
	const name = "libdeep_filter_ladspa-0.5.6-x86_64-unknown-linux-gnu.so"
	plugin := []byte("\x7fELF x86_64 DeepFilterNet LADSPA plugin bytes of the earlier install")
	// again runs a new install of dfn3 after the earlier one and checks it installs.
	again := func(t *testing.T, home, dfn3 string) {
		t.Helper()
		newPlugin := []byte("\x7fELF the new install")
		github := newFakeGitHub(t, "Rikorose/DeepFilterNet", "v0.5.6", []asset{{Name: name, Body: newPlugin}})
		installer := Installer{Home: home, Arch: "x86_64", API: github.URL, Client: github.Client(), Stderr: io.Discard}

		err := installer.Install(context.Background(), "dfn3")

		if err != nil {
			t.Fatalf("new Install(dfn3) after the earlier one = %v; want nil", err)
		}
		if got, _ := os.ReadFile(filepath.Join(dfn3, "libdeep_filter_ladspa.so")); !bytes.Equal(got, newPlugin) {
			t.Errorf("libdeep_filter_ladspa.so = %q; want the new install's asset %q", got, newPlugin)
		}
		if got, _ := os.ReadFile(filepath.Join(dfn3, "version")); string(got) != "v0.5.6\n" {
			t.Errorf("version = %q; want %q", got, "v0.5.6\n")
		}
	}
	// setup gives each case its own XDG_DATA_HOME and home; dfn3 is the model directory.
	setup := func(t *testing.T) (home, dfn3 string) {
		data := t.TempDir()
		t.Setenv("XDG_DATA_HOME", data)
		return t.TempDir(), filepath.Join(data, "spoka", "models", "dfn3")
	}

	t.Run("earlier install succeeded", func(t *testing.T) {
		home, dfn3 := setup(t)
		github := newFakeGitHub(t, "Rikorose/DeepFilterNet", "v0.5.6", []asset{{Name: name, Body: plugin}})
		installer := Installer{Home: home, Arch: "x86_64", API: github.URL, Client: github.Client(), Stderr: io.Discard}
		if err := installer.Install(context.Background(), "dfn3"); err != nil {
			t.Fatalf("earlier Install(dfn3) = %v; want nil", err)
		}
		if err := os.RemoveAll(dfn3); err != nil { // the user removed the model, so a new install has work to do
			t.Fatal(err)
		}

		again(t, home, dfn3)
	})

	t.Run("earlier install failed with the checksum error", func(t *testing.T) {
		home, dfn3 := setup(t)
		wrong, _ := json.Marshal("sha256:" + strings.Repeat("0", 64))
		github := newFakeGitHub(t, "Rikorose/DeepFilterNet", "v0.5.6", []asset{{Name: name, Body: plugin, Digest: wrong}})
		installer := Installer{Home: home, Arch: "x86_64", API: github.URL, Client: github.Client(), Stderr: io.Discard}
		const checksumErr = "checksum of " + name + " does not match the one GitHub publishes — try again; if it repeats, report it"
		if err := installer.Install(context.Background(), "dfn3"); err == nil || err.Error() != checksumErr {
			t.Fatalf("earlier Install(dfn3) = %v; want exactly %q", err, checksumErr)
		}

		again(t, home, dfn3)
	})

	t.Run("earlier install was cancelled", func(t *testing.T) {
		home, dfn3 := setup(t)
		github := newFakeGitHub(t, "Rikorose/DeepFilterNet", "v0.5.6", []asset{{Name: name, Body: plugin}})
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		github.midBody = cancel // cancelled while the body is received
		installer := Installer{Home: home, Arch: "x86_64", API: github.URL, Client: github.Client(), Stderr: io.Discard}
		const cancelledErr = "download of " + name + " failed: context canceled — check the connection and try again"
		if err := installer.Install(ctx, "dfn3"); err == nil || err.Error() != cancelledErr {
			t.Fatalf("earlier Install(dfn3) = %v; want exactly %q", err, cancelledErr)
		}

		again(t, home, dfn3)
	})

	t.Run("process holding the lock was killed with SIGKILL", func(t *testing.T) {
		home, dfn3 := setup(t)
		// the helper of the lock test: an install that blocks mid-download holding the lock
		helper := exec.Command(os.Args[0], "-test.run=^TestInstall_AnotherInstallHoldsLockInProcessOrHelperProcess_ExactBusyErrorNoRequestAndFirstCompletes$", "-test.timeout=60s")
		helper.Env = append(os.Environ(), installHelperEnv+"="+home)
		if _, err := helper.StdinPipe(); err != nil { // kept open: the helper stays blocked until killed
			t.Fatal(err)
		}
		stdout, err := helper.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		var helperErr bytes.Buffer
		helper.Stderr = &helperErr
		if err := helper.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = helper.Process.Kill(); _ = helper.Wait() })
		lines := bufio.NewScanner(stdout)
		for lines.Scan() && lines.Text() != "ready" {
		}
		if lines.Text() != "ready" {
			t.Fatalf("helper ended before its download blocked; stderr:\n%s", helperErr.String())
		}
		if err := helper.Process.Signal(syscall.SIGKILL); err != nil {
			t.Fatal(err)
		}
		io.Copy(io.Discard, stdout) // Wait must not close the pipe before it is drained
		_ = helper.Wait()

		again(t, home, dfn3)
	})
}

func TestInstall_ModelsReadOnlyOrDfn3RegularFile_ExactCannotWriteErrorNoRequestForReadOnlyAndFileUnchanged(t *testing.T) {
	const name = "libdeep_filter_ladspa-0.5.6-x86_64-unknown-linux-gnu.so"
	// want is the exact error for folder path with an OS error ending in one of errnos.
	want := func(path, errnos string) *regexp.Regexp {
		return regexp.MustCompile(`^cannot write the model folder ` + regexp.QuoteMeta(path) + `: ([^\n]+: )?(` + errnos + `) — check that it is writable$`)
	}

	t.Run("read-only models folder", func(t *testing.T) {
		github := newFakeGitHub(t, "Rikorose/DeepFilterNet", "v0.5.6", []asset{{Name: name, Body: []byte("\x7fELF plugin")}})
		data := t.TempDir()
		t.Setenv("XDG_DATA_HOME", data)
		models := filepath.Join(data, "spoka", "models")
		mkdir(t, models)
		if err := os.Chmod(models, 0o555); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Chmod(models, 0o755) })
		var stderr bytes.Buffer
		installer := Installer{Home: t.TempDir(), Arch: "x86_64", API: github.URL, Client: github.Client(), Stderr: &stderr}

		err := installer.Install(context.Background(), "dfn3")

		if re := want(models, "permission denied"); err == nil || !re.MatchString(err.Error()) {
			t.Errorf("Install(dfn3) = %v; want a full match of %s", err, re)
		}
		if got := github.seen(); len(got) != 0 {
			t.Errorf("GitHub got requests %+v; want none", got)
		}
		if stderr.Len() != 0 {
			t.Errorf("stderr = %q; want empty (no Downloading line)", stderr.String())
		}
	})

	t.Run("dfn3 is a regular file", func(t *testing.T) {
		github := newFakeGitHub(t, "Rikorose/DeepFilterNet", "v0.5.6", []asset{{Name: name, Body: []byte("\x7fELF plugin")}})
		data := t.TempDir()
		t.Setenv("XDG_DATA_HOME", data)
		models := filepath.Join(data, "spoka", "models")
		mkdir(t, models)
		dfn3 := filepath.Join(models, "dfn3")
		content := []byte("not a model directory\n")
		if err := os.WriteFile(dfn3, content, 0o644); err != nil {
			t.Fatal(err)
		}
		installer := Installer{Home: t.TempDir(), Arch: "x86_64", API: github.URL, Client: github.Client(), Stderr: io.Discard}

		err := installer.Install(context.Background(), "dfn3")

		if re := want(dfn3, "not a directory|file exists"); err == nil || !re.MatchString(err.Error()) {
			t.Errorf("Install(dfn3) = %v; want a full match of %s", err, re)
		}
		if got, _ := os.ReadFile(dfn3); !bytes.Equal(got, content) {
			t.Errorf("<models>/dfn3 = %q; want it unchanged %q", got, content)
		}
		if got := dirNames(t, models); !slices.Equal(got, []string{"dfn3"}) {
			t.Errorf("entries of <models>/ = %q; want only [dfn3]", got)
		}
	})
}

func TestInstall_ModelsCannotBeCreatedForInstallLock_ExactCannotWriteModelsErrorAndNoRequest(t *testing.T) {
	const name = "libdeep_filter_ladspa-0.5.6-x86_64-unknown-linux-gnu.so"
	github := newFakeGitHub(t, "Rikorose/DeepFilterNet", "v0.5.6", []asset{{Name: name, Body: []byte("\x7fELF plugin")}})
	data := t.TempDir()
	t.Setenv("XDG_DATA_HOME", data)
	// a regular file where the spoka folder should be: <models> cannot be created, even by root
	spoka := filepath.Join(data, "spoka")
	if err := os.WriteFile(spoka, []byte("not a folder\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	models := filepath.Join(spoka, "models")
	installer := Installer{Home: t.TempDir(), Arch: "x86_64", API: github.URL, Client: github.Client(), Stderr: io.Discard}

	err := installer.Install(context.Background(), "dfn3")

	want := "cannot write the model folder " + models + ": mkdir " + spoka + ": not a directory — check that it is writable"
	if err == nil || err.Error() != want {
		t.Errorf("Install(dfn3) = %v; want exactly %q", err, want)
	}
	if got := github.seen(); len(got) != 0 {
		t.Errorf("GitHub got requests %+v; want none", got)
	}
}

func TestInstall_IDNotInList_ExactUnknownModelErrorAndNoRequest(t *testing.T) {
	const name = "libdeep_filter_ladspa-0.5.6-x86_64-unknown-linux-gnu.so"
	github := newFakeGitHub(t, "Rikorose/DeepFilterNet", "v0.5.6", []asset{{Name: name, Body: []byte("\x7fELF plugin")}})
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	installer := Installer{Home: t.TempDir(), Arch: "x86_64", API: github.URL, Client: github.Client(), Stderr: io.Discard}

	err := installer.Install(context.Background(), "rnnoise")

	const want = "unknown model rnnoise"
	if err == nil || err.Error() != want {
		t.Errorf("Install(rnnoise) = %v; want exactly %q", err, want)
	}
	if got := github.seen(); len(got) != 0 {
		t.Errorf("GitHub got requests %+v; want none", got)
	}
}

func TestInstall_FlushingDownloadedPluginToDiskFails_ExactCannotWriteModelsErrorAndNoDfn3(t *testing.T) {
	const name = "libdeep_filter_ladspa-0.5.6-x86_64-unknown-linux-gnu.so"
	github := newFakeGitHub(t, "Rikorose/DeepFilterNet", "v0.5.6", []asset{{Name: name, Body: []byte("\x7fELF plugin")}})
	data := t.TempDir()
	t.Setenv("XDG_DATA_HOME", data)
	models := filepath.Join(data, "spoka", "models")
	installer := Installer{Home: t.TempDir(), Arch: "x86_64", API: github.URL, Client: github.Client(), Stderr: io.Discard,
		Create: unflushableDisk{err: syscall.EIO}.Create}

	err := installer.Install(context.Background(), "dfn3")

	re := regexp.MustCompile(`^cannot write the model folder ` + regexp.QuoteMeta(models) + `: ([^\n]+: )?input/output error — check that it is writable$`)
	if err == nil || !re.MatchString(err.Error()) {
		t.Errorf("Install(dfn3) = %v; want a full match of %s", err, re)
	}
	if _, err := os.Lstat(filepath.Join(models, "dfn3")); !os.IsNotExist(err) {
		t.Errorf("Lstat(<models>/dfn3) error = %v; want it not to exist", err)
	}
}

func TestInstall_WritingDownloadedPluginFails_ExactCannotWriteModelsErrorAndNoNewEntry(t *testing.T) {
	const name = "libdeep_filter_ladspa-0.5.6-x86_64-unknown-linux-gnu.so"
	github := newFakeGitHub(t, "Rikorose/DeepFilterNet", "v0.5.6", []asset{{Name: name, Body: []byte("\x7fELF plugin")}})
	data := t.TempDir()
	t.Setenv("XDG_DATA_HOME", data)
	models := filepath.Join(data, "spoka", "models")
	installer := Installer{Home: t.TempDir(), Arch: "x86_64", API: github.URL, Client: github.Client(), Stderr: io.Discard,
		Create: fullDisk{err: syscall.ENOSPC}.Create}

	err := installer.Install(context.Background(), "dfn3")

	re := regexp.MustCompile(`^cannot write the model folder ` + regexp.QuoteMeta(models) + `: ([^\n]+: )?no space left on device — check that it is writable$`)
	if err == nil || !re.MatchString(err.Error()) {
		t.Errorf("Install(dfn3) = %v; want a full match of %s", err, re)
	}
	if got := dirNames(t, models); len(got) != 0 {
		t.Errorf("entries of <models>/ = %q; want none", got)
	}
}

func TestNewInstaller_RunsWithRecordingTransport_FirstRequestIsGitHubReleasesLatest(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir()) // the install lock and models stay off the real disk
	network := &recordingTransport{}
	installer := NewInstaller(t.TempDir(), "x86_64", io.Discard)
	installer.Client = &http.Client{Transport: network}

	installer.Install(context.Background(), "dfn3")

	const want = "https://api.github.com/repos/Rikorose/DeepFilterNet/releases/latest"
	if got := network.seen(); len(got) == 0 || got[0] != want {
		t.Errorf("request URLs = %q; want the first to be exactly %q", got, want)
	}
}

func TestNewInstaller_UsedAsItIsAgainstTrustedTLSGitHub_Dfn3HoldsPluginAndVersion(t *testing.T) {
	// Go reads SSL_CERT_FILE once per process, so the install runs in a fresh
	// test process that loads its roots only after SSL_CERT_FILE is set.
	if api := os.Getenv("SPOKA_TEST_NEWINSTALLER_API"); api != "" {
		installer := NewInstaller(t.TempDir(), "x86_64", io.Discard)
		installer.API = api
		if err := installer.Install(context.Background(), "dfn3"); err != nil {
			t.Fatalf("Install(dfn3) = %v; want nil", err)
		}
		return
	}
	x86 := []byte("\x7fELF x86_64 DeepFilterNet LADSPA plugin bytes")
	github := newFakeGitHub(t, "Rikorose/DeepFilterNet", "v0.5.6", []asset{
		{Name: "libdeep_filter_ladspa-0.5.6-x86_64-unknown-linux-gnu.so", Body: x86},
	})
	roots := filepath.Join(t.TempDir(), "roots.pem")
	if err := os.WriteFile(roots, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: github.Certificate().Raw}), 0o644); err != nil {
		t.Fatal(err)
	}
	data := t.TempDir()
	cmd := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$", "-test.timeout=50s")
	cmd.Env = append(os.Environ(), "SSL_CERT_FILE="+roots, "XDG_DATA_HOME="+data, "SPOKA_TEST_NEWINSTALLER_API="+github.URL)

	out, err := cmd.CombinedOutput()

	if err != nil {
		t.Fatalf("NewInstaller(...).Install(dfn3) in a fresh process failed: %v\n%s", err, out)
	}
	dfn3 := filepath.Join(data, "spoka", "models", "dfn3")
	if got := dirNames(t, dfn3); !slices.Equal(got, []string{"libdeep_filter_ladspa.so", "version"}) {
		t.Errorf("entries of <models>/dfn3/ = %q; want [libdeep_filter_ladspa.so version]", got)
	}
	if got, _ := os.ReadFile(filepath.Join(dfn3, "libdeep_filter_ladspa.so")); !bytes.Equal(got, x86) {
		t.Errorf("libdeep_filter_ladspa.so = %q; want the served x86_64 asset %q", got, x86)
	}
	if got, _ := os.ReadFile(filepath.Join(dfn3, "version")); string(got) != "v0.5.6\n" {
		t.Errorf("version = %q; want %q", got, "v0.5.6\n")
	}
}

func TestNewInstaller_AssetSendsHeadersThenNoData_FailsWithNoDataFor30sAfter30sOfSilence(t *testing.T) {
	const name = "libdeep_filter_ladspa-0.5.6-x86_64-unknown-linux-gnu.so"
	synctest.Test(t, func(t *testing.T) {
		github := newInMemoryFakeGitHub(t, "Rikorose/DeepFilterNet", "v0.5.6", []asset{{Name: name, Body: []byte("\x7fELF plugin")}})
		github.assetStall = "body"
		t.Setenv("XDG_DATA_HOME", t.TempDir())
		installer := NewInstaller(t.TempDir(), "x86_64", io.Discard)
		installer.API = github.URL
		installer.Client = github.Client()
		// fake clock: an installer without the limit gives up at 1 min instead of hanging the bubble
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		deadline, _ := ctx.Deadline()

		err := installer.Install(ctx, "dfn3")
		elapsed := time.Minute - time.Until(deadline) // fake clock time spent in Install

		want := "download of " + name + " failed: no data received for 30s — check the connection and try again"
		if err == nil || err.Error() != want {
			t.Errorf("Install(dfn3) = %v; want exactly %q", err, want)
		}
		if elapsed != 30*time.Second {
			t.Errorf("Install(dfn3) returned after %v of silence; want exactly 30s", elapsed)
		}
	})
}
