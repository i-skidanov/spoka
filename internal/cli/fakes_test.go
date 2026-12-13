package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing/synctest"

	"github.com/i-skidanov/spoka/internal/config"
)

var (
	_ Service         = (*fakeService)(nil)
	_ Store           = (*fakeStore)(nil)
	_ Models          = fakeModels(nil)
	_ Catalog         = fakeCatalog(nil)
	_ Lister          = (*fakeLister)(nil)
	_ UnitInstaller   = (*fakeUnits)(nil)
	_ FilterWriter    = (*fakeFilter)(nil)
	_ Supervisor      = (*fakeSupervisor)(nil)
	_ Terminal        = fakeTerminal(false)
	_ ModelInstaller  = (*fakeInstaller)(nil)
	_ ModelInstaller  = (*interruptedInstaller)(nil)
	_ ModelInstaller  = (*finishedThenInterruptedInstaller)(nil)
	_ Lister          = (*interruptedLister)(nil)
	_ Lister          = (*hangingLister)(nil)
	_ context.Context = settledInterrupt{}
)

// fakeService is the spoka user service: active means running now, enabled means started at login;
// runs is the config the running service has read, which Restart reloads from config.
type fakeService struct {
	active, enabled bool
	config          Store
	runs            config.Settings
	isActiveErr     error
	enableErr       error
	disableErr      error
	restartErr      error
	restarts        int
}

func (s *fakeService) IsActive() (bool, error) { return s.active, s.isActiveErr }

// EnableNow starts the service now and at every login.
func (s *fakeService) EnableNow() error {
	if s.enableErr != nil {
		return s.enableErr
	}
	s.active, s.enabled = true, true
	return nil
}

// DisableNow stops the service now and keeps it from starting at login.
func (s *fakeService) DisableNow() error {
	if s.disableErr != nil {
		return s.disableErr
	}
	s.active, s.enabled = false, false
	return nil
}

// Restart stops and starts the running service so it runs with the config file; restarts counts successful ones.
func (s *fakeService) Restart() error {
	if s.restartErr != nil {
		return s.restartErr
	}
	s.active = true
	s.runs, _ = s.config.Load()
	s.restarts++
	return nil
}

// defaultSettings are the settings the real store returns when there is no config file (config.Defaults).
var defaultSettings = config.Settings{AttenuationLimitDB: 100}

// fakeStore is the config file at /cfg/spoka.conf; a nil settings means there is no file; saves counts writes.
type fakeStore struct {
	settings                    *config.Settings
	saves                       int
	existsErr, loadErr, saveErr error
}

// storeWith is the config file holding settings.
func storeWith(settings config.Settings) *fakeStore { return &fakeStore{settings: &settings} }

func (s *fakeStore) Path() string { return "/cfg/spoka.conf" }

func (s *fakeStore) Exists() (bool, error) { return s.settings != nil, s.existsErr }

// Load returns the saved settings, or defaultSettings when there is no file, like the real store.
func (s *fakeStore) Load() (config.Settings, error) {
	if s.loadErr != nil {
		return config.Settings{}, s.loadErr
	}
	if s.settings == nil {
		return defaultSettings, nil
	}
	return *s.settings, nil
}

func (s *fakeStore) Save(settings config.Settings) error {
	if s.saveErr != nil {
		return s.saveErr
	}
	s.settings = &settings
	s.saves++
	return nil
}

// fakeModels is the model directory /data/spoka/models holding the installed model ids.
type fakeModels []string

func (m fakeModels) Installed(id string) bool { return slices.Contains(m, id) }

// Dir is the directory of model id under /data/spoka/models.
func (m fakeModels) Dir(id string) string { return modelsUnder{"/data/spoka/models", m}.Dir(id) }

// modelsUnder is the model directory base holding the installed model ids.
type modelsUnder struct {
	base      string
	installed fakeModels
}

func (m modelsUnder) Installed(id string) bool { return m.installed.Installed(id) }

func (m modelsUnder) Dir(id string) string { return m.base + "/" + id }

// fakeCatalog is a fixed model list, the same on every arch: each model's id, name, availability and line.
type fakeCatalog []config.CatalogEntry

func (c fakeCatalog) Entries(string) []config.CatalogEntry { return c }

// dfn3Line is the catalog line of DeepFilterNet3 before its install state.
const dfn3Line = "DeepFilterNet3 (dfn3): recommended; cleanest sound; audio up to 24 kHz; about 155 MB RAM; about 53 MB download; "

// dfn3Catalog is a catalog whose only model, dfn3, is available and in the install state given.
func dfn3Catalog(state string) fakeCatalog {
	return fakeCatalog{{ID: "dfn3", Name: "DeepFilterNet3", Available: true, Line: dfn3Line + state}}
}

// noModelOnRiscv64 is a catalog whose only model, dfn3, is not available on riscv64.
var noModelOnRiscv64 = fakeCatalog{{ID: "dfn3", Name: "DeepFilterNet3", Available: false, Line: dfn3Line + "not available on riscv64"}}

// fakeLister returns pw-dump output.
type fakeLister struct {
	dump []byte
	err  error
}

func (l *fakeLister) DumpContext(context.Context) ([]byte, error) { return l.dump, l.err }

// The spoka unit in the systemd user unit directory: none, written by an older spoka, or as this spoka writes it.
const (
	noUnit      = ""
	staleUnit   = "stale"
	currentUnit = "current"
)

// fakeUnits is the systemd user unit directory; unit is the state of the spoka unit there.
type fakeUnits struct {
	unit string
	err  error
}

func (u *fakeUnits) Install() error {
	if u.err != nil {
		return u.err
	}
	u.unit = currentUnit
	return nil
}

// twoMicDump is pw-dump output listing alsa_input.b "Mic B" before alsa_input.a "Mic A".
const twoMicDump = `[
{"type": "PipeWire:Interface:Node", "info": {"props": {"media.class": "Audio/Source", "node.name": "alsa_input.b", "node.description": "Mic B"}}},
{"type": "PipeWire:Interface:Node", "info": {"props": {"media.class": "Audio/Source", "node.name": "alsa_input.a", "node.description": "Mic A"}}}
]`

// fakeFilter is the filter-config file: content is what was last written, nothing written yet when written is false; path is where it lives.
type fakeFilter struct {
	content string
	written bool
	path    string
	err     error
}

func (f *fakeFilter) Write(content string) (string, error) {
	if f.err != nil {
		return "", f.err
	}
	f.content, f.written = content, true
	return f.path, nil
}

// fakeSupervisor runs the filter until it stops; paths holds the filter-config path of each run and seen the filter-config content at that moment.
type fakeSupervisor struct {
	filter *fakeFilter
	paths  []string
	seen   []string
	err    error
}

func (s *fakeSupervisor) Run(path string) error {
	s.paths = append(s.paths, path)
	s.seen = append(s.seen, s.filter.content)
	return s.err
}

// fakeTerminal is standard input: true when it is a terminal.
type fakeTerminal bool

func (f fakeTerminal) IsTerminal() bool { return bool(f) }

// unansweredStdin is standard input before the user answers: each Read records what stdout holds at that moment in seen, then input ends.
type unansweredStdin struct {
	stdout *strings.Builder
	seen   []string
}

func (s *unansweredStdin) Read([]byte) (int, error) {
	s.seen = append(s.seen, s.stdout.String())
	return 0, io.EOF
}

// fakeInstaller is GitHub serving dfn3: each Install records in seen what stdout held at that moment (nothing
// when stdout is nil), then fails with err or adds the model to models, as a finished download does.
type fakeInstaller struct {
	models *fakeModels
	stdout *strings.Builder
	seen   []string
	err    error
}

func (f *fakeInstaller) Install(_ context.Context, id string) error {
	var out string
	if f.stdout != nil {
		out = f.stdout.String()
	}
	f.seen = append(f.seen, out)
	if f.err != nil {
		return f.err
	}
	*f.models = append(*f.models, id)
	return nil
}

// errBusy is the installer's answer while another install holds the lock.
var errBusy = errors.New("another install is running — wait for it to finish")

// interruptedLister is pw-dump while the user presses Ctrl+C: DumpContext sends the interrupt, then returns dump and err,
// as pw-dump does when the same Ctrl+C kills it (err) or when it finished just before.
type interruptedLister struct {
	interrupt context.CancelFunc
	dump      []byte
	err       error
}

func (l *interruptedLister) DumpContext(context.Context) ([]byte, error) {
	l.interrupt()
	return l.dump, l.err
}

// hangingLister is pw-dump that does not return: it ends only when the context it was given is done (killed then),
// or when release is closed, as when the process exits.
type hangingLister struct{ release chan struct{} }

func (l *hangingLister) DumpContext(ctx context.Context) ([]byte, error) {
	select {
	case <-ctx.Done():
	case <-l.release:
	}
	return nil, errors.New("signal: killed")
}

// interruptedStdin is the terminal: Read gives the typed answers, then the user presses Ctrl+C (interrupt)
// while the next read waits; that read never returns until release is closed, as when the process exits.
type interruptedStdin struct {
	answers   io.Reader
	interrupt context.CancelFunc
	release   chan struct{}
}

func (s *interruptedStdin) Read(p []byte) (int, error) {
	if n, err := s.answers.Read(p); n > 0 || err != io.EOF {
		return n, err
	}
	s.interrupt()
	<-s.release
	return 0, io.EOF
}

// interruptedInstaller is GitHub while the user presses Ctrl+C during the download: Install sends the interrupt and,
// once its context is done (or release is closed), fails with the download error wrapping context.Canceled.
type interruptedInstaller struct {
	interrupt context.CancelFunc
	release   chan struct{}
}

func (f *interruptedInstaller) Install(ctx context.Context, _ string) error {
	f.interrupt()
	select {
	case <-ctx.Done():
	case <-f.release:
	}
	return fmt.Errorf("download of libdeep_filter_ladspa-0.5.6-x86_64-unknown-linux-gnu.so failed: %w — check the connection and try again", context.Canceled)
}

// finishedThenInterruptedInstaller is GitHub serving dfn3 while the user presses Ctrl+C just after the install
// finished: Install installs as fakeInstaller does, then sends the interrupt and returns the install's result.
type finishedThenInterruptedInstaller struct {
	fakeInstaller
	interrupt context.CancelFunc
}

func (f *finishedThenInterruptedInstaller) Install(ctx context.Context, id string) error {
	err := f.fakeInstaller.Install(ctx, id)
	f.interrupt()
	return err
}

// typedWithCtrlC is the terminal where the user types one answer per line and presses Ctrl+C (interrupt)
// together with answer number ctrlCAt (from 0); input ends after the last answer.
type typedWithCtrlC struct {
	answers   []string
	ctrlCAt   int
	interrupt context.CancelFunc
}

func (s *typedWithCtrlC) Read(p []byte) (int, error) {
	if len(s.answers) == 0 {
		return 0, io.EOF
	}
	if s.ctrlCAt == 0 {
		s.interrupt()
	}
	n := copy(p, s.answers[0])
	s.answers, s.ctrlCAt = s.answers[1:], s.ctrlCAt-1
	return n, nil
}

// settledInterrupt is the Ctrl+C signal inside a synctest bubble: Done first lets every other goroutine run until
// it blocks or ends, so an answer being read has arrived by the time anyone waits on the signal.
type settledInterrupt struct{ context.Context }

func (c settledInterrupt) Done() <-chan struct{} {
	synctest.Wait()
	return c.Context.Done()
}
