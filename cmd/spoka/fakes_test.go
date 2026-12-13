package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// fakeBin writes each program as an executable shell script into a new temp folder and returns that folder, to be used as PATH.
func fakeBin(t *testing.T, programs map[string]string) string {
	t.Helper()
	bin := t.TempDir()
	for name, script := range programs {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return bin
}

// fakeLister is pw-dump that prints dump.
type fakeLister struct{ dump string }

func (l fakeLister) Dump() ([]byte, error) { return []byte(l.dump), nil }

func (l fakeLister) DumpContext(context.Context) ([]byte, error) { return l.Dump() }

// fakeService is the spoka systemd service, on when active.
type fakeService struct{ active bool }

func (s *fakeService) IsActive() (bool, error) { return s.active, nil }
func (s *fakeService) EnableNow() error        { s.active = true; return nil }
func (s *fakeService) DisableNow() error       { s.active = false; return nil }
func (s *fakeService) Restart() error          { return nil }

// noInstall is a model installer for runs that must not download: every Install fails.
type noInstall struct{}

func (noInstall) Install(context.Context, string) error { return errors.New("no install expected") }

// terminal is standard input that is a terminal when true.
type terminal bool

func (t terminal) IsTerminal() bool { return bool(t) }

// newFakeGitHub is GitHub over HTTPS whose latest Rikorose/DeepFilterNet release is tag with one asset name holding
// body, served from its browser_download_url and published with digest ("" leaves the digest out); anything else answers 404.
func newFakeGitHub(t *testing.T, tag, name string, body []byte, digest string) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	var srv *httptest.Server
	mux.HandleFunc("GET /repos/Rikorose/DeepFilterNet/releases/latest", func(w http.ResponseWriter, r *http.Request) {
		asset := map[string]any{"name": name, "browser_download_url": srv.URL + "/Rikorose/DeepFilterNet/releases/download/" + tag + "/" + name}
		if digest != "" {
			asset["digest"] = digest
		}
		json.NewEncoder(w).Encode(map[string]any{"tag_name": tag, "assets": []map[string]any{asset}})
	})
	mux.HandleFunc("GET /Rikorose/DeepFilterNet/releases/download/"+tag+"/"+name, func(w http.ResponseWriter, r *http.Request) {
		w.Write(body)
	})
	srv = httptest.NewTLSServer(mux)
	t.Cleanup(srv.Close)
	return srv
}
