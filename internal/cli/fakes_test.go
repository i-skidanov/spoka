package cli

import (
	"github.com/i-skidanov/spoka/internal/config"
)

var (
	_ Service       = (*fakeService)(nil)
	_ Store         = (*fakeStore)(nil)
	_ Lister        = (*fakeLister)(nil)
	_ UnitInstaller = (*fakeUnits)(nil)
	_ FilterWriter  = (*fakeFilter)(nil)
	_ Supervisor    = (*fakeSupervisor)(nil)
)

// fakeService is the spoka user service: active means running now, enabled means started at login;
// runs is the config the running service has read, which Restart reloads from config.
type fakeService struct {
	active, enabled bool
	config          *fakeStore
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

// fakeStore is the config file at /cfg/spoka.conf; a nil settings means there is no file; saves counts writes.
type fakeStore struct {
	settings                    *config.Settings
	saves                       int
	existsErr, loadErr, saveErr error
}

func (s *fakeStore) Path() string { return "/cfg/spoka.conf" }

func (s *fakeStore) Exists() (bool, error) { return s.settings != nil, s.existsErr }

// Load returns the saved settings, or Defaults for home /home/u when there is no file, like the real store.
func (s *fakeStore) Load() (config.Settings, error) {
	if s.loadErr != nil {
		return config.Settings{}, s.loadErr
	}
	if s.settings == nil {
		return config.Defaults("/home/u"), nil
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

// fakeLister returns pw-dump output.
type fakeLister struct {
	dump []byte
	err  error
}

func (l *fakeLister) Dump() ([]byte, error) { return l.dump, l.err }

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
