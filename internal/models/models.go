// Package models locates the noise-suppression models on disk and installs
// them from their GitHub releases.
package models

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/i-skidanov/spoka/internal/config"
	"github.com/i-skidanov/spoka/internal/pwconf"
)

// Model is one entry of the model list.
type Model struct {
	ID      string
	Name    string
	Summary string   // the facts shown between the name and the install state
	Arches  []string // CPU architectures (uname -m) the model is available on
}

// RunsOn reports whether model m is available on arch.
func (m Model) RunsOn(arch string) bool { return slices.Contains(m.Arches, arch) }

// List is the model list shown by spoka setup.
func List() []Model {
	return []Model{{
		ID:      "dfn3",
		Name:    "DeepFilterNet3",
		Summary: "recommended; cleanest sound; audio up to 24 kHz; about 155 MB RAM; about 53 MB download",
		Arches:  []string{"x86_64", "aarch64"},
	}}
}

// Entry is the list line of model m without mark and number, ending in its
// install state read from <models>/<id>/version (version unknown when the
// model directory exists without that file), or not available on arch when
// the model does not list it.
func Entry(home string, m Model, arch string) string {
	state := "not installed"
	if Installed(home, m.ID) {
		state = "installed (version unknown)"
	}
	if b, err := os.ReadFile(filepath.Join(Dir(home, m.ID), "version")); err == nil {
		state = "installed " + strings.TrimSuffix(string(b), "\n")
	}
	if !m.RunsOn(arch) {
		state = "not available on " + arch
	}
	return fmt.Sprintf("%s (%s): %s; %s", m.Name, m.ID, m.Summary, state)
}

// Dir is the directory of model name: $XDG_DATA_HOME/spoka/models/<name>,
// falling back to <home>/.local/share when XDG_DATA_HOME is not absolute
// (the XDG spec says relative values are invalid and must be ignored).
func Dir(home, name string) string {
	base := os.Getenv("XDG_DATA_HOME")
	if !filepath.IsAbs(base) {
		base = filepath.Join(home, ".local", "share")
	}
	return filepath.Join(base, "spoka", "models", name)
}

// Installed reports whether model id is installed: id is in List and its
// directory exists, with or without a version file, as Entry reads it.
func Installed(home, id string) bool {
	info, err := os.Stat(Dir(home, id))
	listed := slices.ContainsFunc(List(), func(m Model) bool { return m.ID == id })
	return listed && err == nil && info.IsDir()
}

// Local is the models installed under the user's data directory.
type Local struct{ Home string }

// Installed reports whether model id is installed under l.Home.
func (l Local) Installed(id string) bool { return Installed(l.Home, id) }

// Dir is the directory of model id under l.Home.
func (l Local) Dir(id string) string { return Dir(l.Home, id) }

// Entries is the model list under l.Home, one record per model with its Entry line and whether it runs on arch.
func (l Local) Entries(arch string) []config.CatalogEntry {
	var entries []config.CatalogEntry
	for _, m := range List() {
		entries = append(entries, config.CatalogEntry{ID: m.ID, Name: m.Name, Available: m.RunsOn(arch), Line: Entry(l.Home, m, arch)})
	}
	return entries
}

// SizeMB is a download size of contentLength bytes in whole megabytes
// (10^6 bytes), rounded half up, never below 1.
func SizeMB(contentLength int64) int64 {
	return max((contentLength+500000)/1000000, 1)
}

// IdleLimit is the product's limit on how long an answer from GitHub may send no
// data: 30 s, as a literal because coverage never reaches a constant expression.
const IdleLimit time.Duration = 30e9

// Installer downloads models from their GitHub releases.
type Installer struct {
	Home   string
	Arch   string // uname -m of this machine
	API    string // GitHub API base URL
	Client *http.Client
	Stderr io.Writer
	// IdleLimit is how long an answer from GitHub may send no data;
	// zero waits forever.
	IdleLimit time.Duration
	// Create creates the downloaded plugin file; nil is os.Create.
	Create func(name string) (File, error)
}

// File is a created file that put writes, flushes to the device and closes.
type File interface {
	io.Writer
	Sync() error
	Close() error
}

// NewInstaller is an Installer that talks to the real GitHub API with the
// product idle limit.
func NewInstaller(home, arch string, stderr io.Writer) Installer {
	return Installer{Home: home, Arch: arch, API: "https://api.github.com", Client: &http.Client{}, Stderr: stderr, IdleLimit: IdleLimit}
}

// release is the part of a GitHub release that Install reads.
type release struct {
	TagName string `json:"tag_name"`
	Assets  []struct {
		Name               string `json:"name"`
		BrowserDownloadURL string `json:"browser_download_url"`
		Digest             string `json:"digest"` // "sha256:<hex>"; missing or null is ""
	} `json:"assets"`
}

// cannotWrite is the error for a model folder (%s) that cannot be written to.
const cannotWrite = "cannot write the model folder %s: %w — check that it is writable"

// Install installs the model id from List, refusing an id not in List before
// any lock or request.
func (i Installer) Install(ctx context.Context, id string) error {
	for _, m := range List() {
		if m.ID == id {
			return i.install(ctx, m)
		}
	}
	return errors.New("unknown model " + id)
}

// install puts the latest DeepFilterNet LADSPA plugin for i.Arch into the
// directory of model m, with the release tag in its version file. It fills a
// new temporary directory next to it and renames that into place last, so a
// crash never leaves a partial model directory. It holds an flock on the
// models directory throughout, so a second install, in this process or
// another, is refused instead of racing it.
func (i Installer) install(ctx context.Context, m Model) error {
	models := filepath.Dir(Dir(i.Home, m.ID))
	held, err := lock(models)
	if err != nil {
		return err
	}
	defer held.Close() // releases the flock
	// made before asking GitHub, so an unwritable folder costs no request
	tmp, err := os.MkdirTemp(models, "."+m.ID+".tmp-")
	if err != nil {
		return fmt.Errorf(cannotWrite, models, err)
	}
	defer os.RemoveAll(tmp) // already gone after the rename
	release, err := i.latest(ctx)
	if err != nil {
		return fmt.Errorf("cannot find the latest %s version: %w — check the connection and try again", m.Name, err)
	}
	want := "libdeep_filter_ladspa-" + strings.TrimPrefix(release.TagName, "v") + "-" + i.Arch + "-unknown-linux-gnu.so"
	for _, a := range release.Assets {
		if a.Name == want {
			return i.put(ctx, tmp, Dir(i.Home, m.ID), a.Name, a.BrowserDownloadURL, a.Digest, release.TagName)
		}
	}
	return fmt.Errorf("%s %s cannot be installed: no file for %s in the release — choose another model or wait for a newer Spoka", m.Name, release.TagName, i.Arch)
}

// lock creates dir if missing and takes an exclusive flock on it, held until
// the returned file is closed, or refuses if another install holds it.
func lock(dir string) (*os.File, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf(cannotWrite, dir, err)
	}
	f, err := os.Open(dir)
	if err != nil {
		return nil, fmt.Errorf(cannotWrite, dir, err)
	}
	if syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		f.Close()
		return nil, errors.New("another install is running — wait for it to finish")
	}
	return f, nil
}

// latest is the latest DeepFilterNet release, or an error naming why it
// cannot be learned.
func (i Installer) latest(ctx context.Context) (release, error) {
	var r release
	ctx, stop, kick := i.idle(ctx)
	defer stop()
	resp, err := i.get(ctx, i.API+"/repos/Rikorose/DeepFilterNet/releases/latest")
	if err != nil {
		return r, err
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return r, errors.New("no release found")
	case resp.StatusCode == http.StatusTooManyRequests,
		resp.StatusCode == http.StatusForbidden && resp.Header.Get("X-RateLimit-Remaining") == "0":
		return r, errors.New("GitHub API rate limit reached")
	case resp.StatusCode != http.StatusOK:
		return r, fmt.Errorf("GitHub API answered %s", resp.Status)
	}
	err = json.NewDecoder(io.TeeReader(resp.Body, kicker{io.Discard, kick})).Decode(&r)
	if ctx.Err() != nil {
		return r, context.Cause(ctx)
	}
	if err != nil || strings.Contains(r.TagName, "\n") {
		return r, errors.New("unreadable answer from GitHub API")
	}
	if r.TagName == "" {
		return r, errors.New("no release found")
	}
	return r, nil
}

// put downloads the plugin asset name at url into the temporary directory
// tmp, checks it against a sha256 digest (other or no digests are not
// checked), writes tag to its version file and renames tmp to dir.
func (i Installer) put(ctx context.Context, tmp, dir, name, url, digest, tag string) error {
	create := i.Create
	if create == nil {
		create = func(name string) (File, error) { return os.Create(name) }
	}
	f, err := create(filepath.Join(tmp, pwconf.PluginFile))
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	disk := &recorder{Writer: f}
	if err := i.download(ctx, name, url, tag, io.MultiWriter(disk, h)); err != nil {
		if disk.err != nil { // the disk failed, not the network
			return fmt.Errorf(cannotWrite, filepath.Dir(dir), disk.err)
		}
		return fmt.Errorf("download of %s failed: %w — check the connection and try again", name, err)
	}
	if want, ok := strings.CutPrefix(digest, "sha256:"); ok && want != hex.EncodeToString(h.Sum(nil)) {
		return fmt.Errorf("checksum of %s does not match the one GitHub publishes — try again; if it repeats, report it", name)
	}
	// flushed before the rename, so a crash never leaves a renamed but empty plugin
	if err := errors.Join(f.Sync(), f.Close()); err != nil {
		return fmt.Errorf(cannotWrite, filepath.Dir(dir), err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "version"), []byte(tag+"\n"), 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, dir); err != nil {
		return fmt.Errorf(cannotWrite, dir, err)
	}
	return nil
}

// download copies the asset name at url, over HTTPS only, into w, telling
// i.Stderr what it downloads, or names why it cannot.
func (i Installer) download(ctx context.Context, name, url, tag string, w io.Writer) error {
	if !strings.HasPrefix(url, "https://") {
		return errors.New("not an HTTPS address")
	}
	ctx, stop, kick := i.idle(ctx)
	defer stop()
	plugin, err := i.get(ctx, url)
	if err != nil {
		return err
	}
	defer plugin.Body.Close()
	if plugin.Request.URL.Scheme != "https" { // redirected to plain HTTP
		return errors.New("not an HTTPS address")
	}
	if plugin.StatusCode != http.StatusOK {
		return fmt.Errorf("server answered %s", plugin.Status)
	}
	size := "" // no Content-Length: size unknown
	if plugin.ContentLength >= 0 {
		size = fmt.Sprintf(" (%d MB)", SizeMB(plugin.ContentLength))
	}
	fmt.Fprintf(i.Stderr, "Downloading %s %s%s…\n", name, tag, size)
	_, err = io.Copy(kicker{w, kick}, plugin.Body)
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	return err
}

// idle is ctx cancelled, with a cause naming i.IdleLimit, once i.IdleLimit
// passes without a kick; stop releases it, kick restarts the wait.
func (i Installer) idle(ctx context.Context) (context.Context, func(), func()) {
	ctx, cancel := context.WithCancelCause(ctx)
	if i.IdleLimit <= 0 {
		return ctx, func() { cancel(nil) }, func() {}
	}
	t := time.AfterFunc(i.IdleLimit, func() { cancel(fmt.Errorf("no data received for %v", i.IdleLimit)) })
	return ctx, func() { t.Stop(); cancel(nil) }, func() { t.Reset(i.IdleLimit) }
}

// recorder is a Writer that keeps the error of its last Write.
type recorder struct {
	io.Writer
	err error
}

func (r *recorder) Write(p []byte) (n int, err error) {
	n, err = r.Writer.Write(p)
	r.err = err
	return n, err
}

// kicker is a Writer that calls kick on every write: data arrived.
type kicker struct {
	io.Writer
	kick func()
}

func (k kicker) Write(p []byte) (int, error) {
	k.kick()
	return k.Writer.Write(p)
}

// get is the response to a GET of url, naming Spoka as the User-Agent, or an
// error naming why there is none.
func (i Installer) get(ctx context.Context, url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "spoka")
	resp, err := i.Client.Do(req)
	switch {
	case errors.Is(err, syscall.ECONNREFUSED):
		return nil, fmt.Errorf("cannot connect to %s", req.URL.Host)
	case errors.As(err, new(*tls.CertificateVerificationError)):
		return nil, errors.New("untrusted certificate")
	case ctx.Err() != nil: // the cause names why, such as the idle limit
		return nil, context.Cause(ctx)
	}
	return resp, err
}
