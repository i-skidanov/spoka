package config

import "io/fs"

// fakeFS is an in-memory file system. A non-nil readErr or writeErr makes every read or write fail with it.
type fakeFS struct {
	files    map[string][]byte
	readErr  error
	writeErr error
}

func (f *fakeFS) ReadFile(name string) ([]byte, error) {
	if f.readErr != nil {
		return nil, f.readErr
	}
	b, ok := f.files[name]
	if !ok {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
	}
	return b, nil
}

func (f *fakeFS) WriteFile(name string, data []byte) error {
	if f.writeErr != nil {
		return f.writeErr
	}
	if f.files == nil {
		f.files = map[string][]byte{}
	}
	f.files[name] = data
	return nil
}
