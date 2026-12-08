// Package files writes Spoka's runtime files to disk.
package files

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"

	"github.com/i-skidanov/spoka/internal/config"
)

// FilterFile writes the PipeWire filter config under $XDG_RUNTIME_DIR/spoka.
type FilterFile struct{}

// Write replaces $XDG_RUNTIME_DIR/spoka/filter.conf with content and returns its path.
func (FilterFile) Write(content string) (string, error) {
	runtime := os.Getenv("XDG_RUNTIME_DIR")
	if !filepath.IsAbs(runtime) {
		return "", errors.New("XDG_RUNTIME_DIR is not set to an absolute path")
	}
	path := filepath.Join(runtime, "spoka", "filter.conf")
	if err := (disk{}).WriteFile(path, []byte(content)); err != nil {
		return "", err
	}
	return path, nil
}

// disk is the real filesystem behind config.FileReader and config.FileWriter.
type disk struct{}

func (disk) ReadFile(name string) ([]byte, error) { return os.ReadFile(name) }

// WriteFile creates name's folder if needed, then replaces name with data.
func (disk) WriteFile(name string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
		return err
	}
	return os.WriteFile(name, data, 0o600)
}

// atomicDisk is a config.FileWriter that never leaves a half-written file behind.
type atomicDisk struct{}

// WriteFile creates name's folder if needed, writes data to a temp file beside name and
// renames it over name, so any failure keeps the old bytes and removes the temp file.
func (atomicDisk) WriteFile(name string, data []byte) error {
	dir := filepath.Dir(name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, filepath.Base(name)+".tmp*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name()) // fails harmlessly once the rename has succeeded
	_, werr := f.Write(data)
	if err := errors.Join(werr, f.Close()); err != nil {
		return err
	}
	// syscall.Rename, not os.Rename: os.Rename masks the kernel's EISDIR as EEXIST.
	if err := syscall.Rename(f.Name(), name); err != nil {
		return &os.LinkError{Op: "rename", Old: f.Name(), New: name, Err: err}
	}
	return nil
}

// Store keeps Spoka's config file under the XDG config directory.
type Store struct {
	Home string // the user's home directory, used when XDG_CONFIG_HOME is not absolute
}

// Path returns $XDG_CONFIG_HOME/spoka/config.json, or Home/.config/spoka/config.json
// when XDG_CONFIG_HOME is unset, empty or relative.
func (s Store) Path() string {
	base := os.Getenv("XDG_CONFIG_HOME")
	if !filepath.IsAbs(base) {
		base = filepath.Join(s.Home, ".config")
	}
	return filepath.Join(base, "spoka", "config.json")
}

// Exists reports whether the config file is there; a missing file or folder is not an error.
func (s Store) Exists() (bool, error) {
	_, err := os.Stat(s.Path())
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

// Load reads the config file, or returns the defaults when it does not exist.
func (s Store) Load() (config.Settings, error) {
	return config.Load(disk{}, s.Path(), config.Defaults(s.Home))
}

// Save validates st and writes it as the config file, creating its folders.
func (s Store) Save(st config.Settings) error {
	return config.Save(atomicDisk{}, s.Path(), st)
}
