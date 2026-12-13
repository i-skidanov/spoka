package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strings"
	"unicode"
)

// OwnNode is the node name of Spoka's own virtual source.
const OwnNode = "spoka"

type Settings struct {
	Mic                string  `json:"mic"`
	AttenuationLimitDB int     `json:"attenuation_limit_db"`
	Model              string  `json:"model"`
	V1PluginPath       ignored `json:"plugin_path,omitzero"` // v1 files still name a plugin; accept the key, keep nothing
}

// ignored accepts any JSON value and stores nothing.
type ignored struct{}

func (*ignored) UnmarshalJSON([]byte) error { return nil }

func Defaults() Settings {
	return Settings{AttenuationLimitDB: 100}
}

func Validate(s Settings) error {
	if s.AttenuationLimitDB < 0 || s.AttenuationLimitDB > 100 {
		return fmt.Errorf("attenuation limit must be between 0 and 100 dB, got %d", s.AttenuationLimitDB)
	}
	if s.Mic == OwnNode {
		return fmt.Errorf("mic %q is Spoka's own source", s.Mic)
	}
	if strings.ContainsFunc(s.Mic, unicode.IsControl) {
		return fmt.Errorf("mic name contains a control character")
	}
	return nil
}

// FileReader reads a whole file by name; the adapter wraps the real file system.
type FileReader interface {
	ReadFile(name string) ([]byte, error)
}

// Load returns the settings stored in the named file, or defaults when the file is missing.
func Load(fsys FileReader, name string, defaults Settings) (Settings, error) {
	data, err := fsys.ReadFile(name)
	if errors.Is(err, fs.ErrNotExist) {
		return defaults, nil
	}
	if err != nil {
		return Settings{}, fmt.Errorf("load config: %w", err)
	}
	if err := parse(data, &defaults); err != nil {
		return Settings{}, fmt.Errorf("load config: %w", err)
	}
	return defaults, nil
}

// parse decodes one strict JSON object over s, so fields absent from the file keep their values, then validates it.
func parse(data []byte, s *Settings) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(s); err != nil {
		return err
	}
	if _, err := dec.Token(); err != io.EOF {
		return errors.New("unexpected data after settings")
	}
	return Validate(*s)
}

// FileWriter replaces a whole file by name; the adapter wraps the real file system.
type FileWriter interface {
	WriteFile(name string, data []byte) error
}

// Save validates s and writes it to the named file as indented JSON.
func Save(fsys FileWriter, name string, s Settings) error {
	if err := Validate(s); err != nil {
		return fmt.Errorf("save config: %w", err)
	}
	data, _ := json.MarshalIndent(s, "", "  ") // Settings has only strings, ints and an empty struct, so marshalling cannot fail.
	if err := fsys.WriteFile(name, append(data, '\n')); err != nil {
		return fmt.Errorf("save config: %w", err)
	}
	return nil
}

// CatalogEntry is one model of the catalog: its id and name, whether it runs on
// the asked arch, and its list line.
type CatalogEntry struct {
	ID, Name  string
	Available bool
	Line      string
}
