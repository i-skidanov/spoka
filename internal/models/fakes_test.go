package models

import (
	"cmp"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"
)

// request is what the fake GitHub saw of one HTTP request.
type request struct {
	Method, Path, UserAgent string
}

// asset is one file of a release.
type asset struct {
	Name string
	Body []byte
	// Digest is the raw JSON of the asset's digest field: nil leaves the
	// field out, `null` publishes null, a JSON string publishes that string.
	Digest json.RawMessage
}

// fakeGitHub is GitHub over HTTPS for one repository: releases/latest answers
// with tag and assets, each asset is served from its browser_download_url
// under the release download path, anything else answers 404.
type fakeGitHub struct {
	*httptest.Server
	repo   string // owner/name
	tag    string
	assets []asset
	// assetsAt, when set, is the base URL every asset download answers 302 to,
	// keeping the path (GitHub serves assets through a redirect).
	assetsAt string
	// midBody, when set, runs after the first half of an asset body is sent
	// and flushed, before the second half.
	midBody func()
	// chunked, when set, sends asset bodies without a Content-Length;
	// otherwise each asset answers with Content-Length set to its body length.
	chunked bool
	// latest, when set, is what releases/latest answers instead of the release.
	latest *answer
	// downloadBase, when set, is the base URL of every browser_download_url
	// instead of this server's URL.
	downloadBase string
	// assetStall, when set, makes asset downloads send nothing ("headers") or
	// only the status and headers ("body"), then nothing until the client goes away.
	assetStall string
	// trickle, when set, sends each asset body one byte at a time, waiting
	// trickle before each byte, and stops when the client goes away.
	trickle time.Duration

	mu       sync.Mutex
	requests []request
	closed   int // stalled or trickling requests the client went away from
}

// answer is a raw HTTP answer: Status (200 when 0), then Header, then Body;
// with Stall it sends the status and headers, then nothing until the client
// goes away; with Hang it sends nothing until the client goes away; with
// Trickle it sends Body one byte at a time, waiting Trickle before each byte.
type answer struct {
	Status  int
	Header  map[string]string
	Body    string
	Stall   bool
	Hang    bool
	Trickle time.Duration
}

// newInMemoryFakeGitHub is newFakeGitHub on the in-memory network of
// httptest, which testing/synctest can wait on; its Client sends every request
// to it, and its URL is https://example.com.
func newInMemoryFakeGitHub(t *testing.T, repo, tag string, assets []asset) *fakeGitHub {
	t.Helper()
	g := &fakeGitHub{repo: repo, tag: tag, assets: assets}
	g.Server = httptest.NewTestServer(t, http.HandlerFunc(g.serve))
	g.Client() // starts it
	g.URL = "https://example.com"
	return g
}

func newFakeGitHub(t *testing.T, repo, tag string, assets []asset) *fakeGitHub {
	t.Helper()
	g := &fakeGitHub{repo: repo, tag: tag, assets: assets}
	g.Server = httptest.NewTLSServer(http.HandlerFunc(g.serve))
	t.Cleanup(g.Close)
	return g
}

// newPlainFakeGitHub is newFakeGitHub over plain HTTP.
func newPlainFakeGitHub(t *testing.T, repo, tag string, assets []asset) *fakeGitHub {
	t.Helper()
	g := &fakeGitHub{repo: repo, tag: tag, assets: assets}
	g.Server = httptest.NewServer(http.HandlerFunc(g.serve))
	t.Cleanup(g.Close)
	return g
}

// newUntrustedFakeGitHub is newFakeGitHub with its own self-signed
// certificate, which the Client of no other fake trusts.
func newUntrustedFakeGitHub(t *testing.T, repo, tag string, assets []asset) *fakeGitHub {
	t.Helper()
	key := ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize)) // fixed seed: the same certificate every run
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		IPAddresses:  []net.IP{net.IPv4(127, 0, 0, 1), net.IPv6loopback},
		NotBefore:    time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC),
		NotAfter:     time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, key.Public(), key)
	if err != nil {
		t.Fatal(err)
	}
	g := &fakeGitHub{repo: repo, tag: tag, assets: assets}
	g.Server = httptest.NewUnstartedServer(http.HandlerFunc(g.serve))
	g.Config.ErrorLog = log.New(io.Discard, "", 0) // the refused handshake is the point, not news
	g.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}
	g.StartTLS()
	t.Cleanup(g.Close)
	return g
}

func (g *fakeGitHub) downloadPath(name string) string {
	return "/" + g.repo + "/releases/download/" + g.tag + "/" + name
}

func (g *fakeGitHub) serve(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	g.requests = append(g.requests, request{Method: r.Method, Path: r.URL.RequestURI(), UserAgent: r.UserAgent()})
	g.mu.Unlock()

	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if r.URL.Path == "/repos/"+g.repo+"/releases/latest" && g.latest != nil && g.latest.Hang {
		<-r.Context().Done()
		g.sawClose()
		return
	}
	if r.URL.Path == "/repos/"+g.repo+"/releases/latest" && g.latest != nil {
		for k, v := range g.latest.Header {
			w.Header().Set(k, v)
		}
		w.WriteHeader(cmp.Or(g.latest.Status, http.StatusOK))
		if g.latest.Stall {
			w.(http.Flusher).Flush()
			<-r.Context().Done()
			g.sawClose()
			return
		}
		if g.latest.Trickle > 0 {
			w.(http.Flusher).Flush()
			for _, b := range []byte(g.latest.Body) {
				select {
				case <-time.After(g.latest.Trickle): // the fake clock of testing/synctest
				case <-r.Context().Done():
					g.sawClose()
					return
				}
				w.Write([]byte{b})
				w.(http.Flusher).Flush()
			}
			return
		}
		io.WriteString(w, g.latest.Body)
		return
	}
	if r.URL.Path == "/repos/"+g.repo+"/releases/latest" {
		type jsonAsset struct {
			Name               string          `json:"name"`
			Size               int             `json:"size"`
			BrowserDownloadURL string          `json:"browser_download_url"`
			Digest             json.RawMessage `json:"digest,omitempty"`
		}
		release := struct {
			TagName string      `json:"tag_name"`
			Assets  []jsonAsset `json:"assets"`
		}{TagName: g.tag, Assets: []jsonAsset{}}
		for _, a := range g.assets {
			release.Assets = append(release.Assets, jsonAsset{Name: a.Name, Size: len(a.Body), BrowserDownloadURL: cmp.Or(g.downloadBase, g.URL) + g.downloadPath(a.Name), Digest: a.Digest})
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(release)
		return
	}
	for _, a := range g.assets {
		if r.URL.Path == g.downloadPath(a.Name) && g.assetsAt != "" {
			http.Redirect(w, r, g.assetsAt+r.URL.Path, http.StatusFound)
			return
		}
		if r.URL.Path == g.downloadPath(a.Name) && g.assetStall == "headers" {
			<-r.Context().Done()
			g.sawClose()
			return
		}
		if r.URL.Path == g.downloadPath(a.Name) && g.assetStall == "body" {
			w.Header().Set("Content-Length", strconv.Itoa(len(a.Body)))
			w.WriteHeader(http.StatusOK)
			w.(http.Flusher).Flush()
			<-r.Context().Done()
			g.sawClose()
			return
		}
		if r.URL.Path == g.downloadPath(a.Name) && g.trickle > 0 {
			w.Header().Set("Content-Length", strconv.Itoa(len(a.Body)))
			w.WriteHeader(http.StatusOK)
			w.(http.Flusher).Flush()
			for _, b := range a.Body {
				select {
				case <-time.After(g.trickle): // the fake clock of testing/synctest
				case <-r.Context().Done():
					g.sawClose()
					return
				}
				w.Write([]byte{b})
				w.(http.Flusher).Flush()
			}
			return
		}
		if r.URL.Path == g.downloadPath(a.Name) {
			w.Header().Set("Content-Type", "application/octet-stream")
			if g.chunked {
				w.(http.Flusher).Flush() // headers go out before the length is known
			} else {
				w.Header().Set("Content-Length", strconv.Itoa(len(a.Body)))
			}
			if g.midBody != nil {
				half := len(a.Body) / 2
				w.Write(a.Body[:half])
				w.(http.Flusher).Flush()
				g.midBody()
				w.Write(a.Body[half:])
				return
			}
			w.Write(a.Body)
			return
		}
	}
	http.NotFound(w, r)
}

// sawClose counts a stalled or trickling request the client went away from.
func (g *fakeGitHub) sawClose() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.closed++
}

// closedRequests is how many stalled or trickling requests the client went away from.
func (g *fakeGitHub) closedRequests() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.closed
}

// seen returns the requests received so far, in order.
func (g *fakeGitHub) seen() []request {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]request(nil), g.requests...)
}

// cancelledOnceExists is a context that is cancelled from the moment path
// exists on disk: every check of it after path appears sees context.Canceled.
type cancelledOnceExists struct {
	context.Context
	path string
	once sync.Once
	done chan struct{}
}

func newCancelledOnceExists(path string) *cancelledOnceExists {
	return &cancelledOnceExists{Context: context.Background(), path: path, done: make(chan struct{})}
}

func (c *cancelledOnceExists) Done() <-chan struct{} {
	c.Err() // closes done once path exists
	return c.done
}

func (c *cancelledOnceExists) Err() error {
	if _, err := os.Stat(c.path); err != nil {
		return nil
	}
	c.once.Do(func() { close(c.done) })
	return context.Canceled
}

// recordingTransport is a network that records the URL of every request and
// answers none of them (each fails with errNoNetwork).
type recordingTransport struct {
	mu   sync.Mutex
	urls []string
}

var errNoNetwork = errors.New("no network in this test")

func (r *recordingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.urls = append(r.urls, req.URL.String())
	return nil, errNoNetwork
}

func (r *recordingTransport) seen() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.urls)
}

// unflushableDisk is a disk that stores files in the real directory but fails
// every flush to the device with err, like a disk that reports an I/O error.
type unflushableDisk struct{ err error }

func (d unflushableDisk) Create(name string) (File, error) {
	f, err := os.Create(name)
	if err != nil {
		return nil, err
	}
	return unflushableFile{f, d.err}, nil
}

// unflushableFile is a real file whose Sync fails with err.
type unflushableFile struct {
	*os.File
	err error
}

func (f unflushableFile) Sync() error { return f.err }

// fullDisk is a disk that creates files in the real directory but fails every
// write to them with err, like a disk with no space left.
type fullDisk struct{ err error }

func (d fullDisk) Create(name string) (File, error) {
	f, err := os.Create(name)
	if err != nil {
		return nil, err
	}
	return fullFile{f, d.err}, nil
}

// fullFile is a real file whose Write stores nothing and fails with err.
type fullFile struct {
	*os.File
	err error
}

func (f fullFile) Write([]byte) (int, error) { return 0, f.err }
