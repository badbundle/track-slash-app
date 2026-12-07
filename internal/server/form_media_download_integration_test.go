package server_test

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/bradleymackey/track-slash/internal/server"
	objectstorage "github.com/bradleymackey/track-slash/internal/storage"
)

// newFormDownloadEnv is a server whose stored bytes are read back through
// backend, with a form that carries one file holding content. It returns the
// form's ref and the file's.
func newFormDownloadEnv(t *testing.T, options server.Options, backend objectstorage.Backend, content []byte) (*httpEnv, string, string) {
	t.Helper()
	storageSvc, err := objectstorage.NewService("local", "local", 1024*1024, backend)
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	options.ObjectStorage = storageSvc
	e := newHTTPEnvWithOptions(t, options)
	asked := e.mustUploadFile(t, e.mustUploadURL(t, e.authToken).UploadURL, "asked.bin", "", content)
	code, raw := e.doWithToken(t, e.authToken, http.MethodPost, e.formsPath(), map[string]any{
		"title": "Needs files", "sections": formTestSections(), "attachments": []string{asked.Object},
	})
	if code != http.StatusCreated {
		t.Fatalf("create form code = %d body = %s", code, raw)
	}
	return e, decode[formJSON](t, raw).Ref, asked.Object
}

func newLocalBackend(t *testing.T) objectstorage.Backend {
	t.Helper()
	local, err := objectstorage.NewLocalBackend(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalBackend: %v", err)
	}
	return local
}

// formDownloads are the two ways a form's file is fetched: the members' own
// content route, and a download URL that carries its key.
func (e *httpEnv) formDownloads(t *testing.T, ref, object string) map[string]func() *http.Response {
	t.Helper()
	get := func(token, path string) *http.Response {
		req, err := http.NewRequestWithContext(e.ctx, http.MethodGet, e.ts.URL+path, nil)
		if err != nil {
			t.Fatalf("NewRequest: %v", err)
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		res, err := e.ts.Client().Do(req)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		return res
	}
	downloadURL := e.mustFileURL(t, e.authToken, ref, object).DownloadURL
	return map[string]func() *http.Response{
		"content route": func() *http.Response { return get(e.authToken, apiPath(e.formContentPath(ref, object))) },
		"download URL":  func() *http.Response { return get("", downloadURL) },
	}
}

// A form's file outlives the ordinary request deadline, as every other
// download does, on its content route and through a download URL.
func TestFormFileDownloadOutlivesRequestDeadline(t *testing.T) {
	t.Parallel()
	content := bytes.Repeat([]byte("0123456789abcdef"), 256)
	backend := &slowOpenBackend{Backend: newLocalBackend(t), chunk: 1024, delay: 400 * time.Millisecond}
	e, ref, object := newFormDownloadEnv(t, server.Options{RequestTimeout: time.Second}, backend, content)

	for name, download := range e.formDownloads(t, ref, object) {
		res := download()
		got, err := io.ReadAll(res.Body)
		res.Body.Close()
		if err != nil {
			t.Fatalf("%s: read after %d of %d bytes: %v", name, len(got), len(content), err)
		}
		if res.StatusCode != http.StatusOK || !bytes.Equal(got, content) {
			t.Fatalf("%s: code = %d, %d bytes, want 200 and %d bytes", name, res.StatusCode, len(got), len(content))
		}
	}
}

// A backend that stops answering does not hold a form's file open: the read
// into memory is cut off once it makes no progress for the idle timeout.
func TestFormFileDownloadStopsWhenBackendStalls(t *testing.T) {
	t.Parallel()
	content := bytes.Repeat([]byte("0123456789abcdef"), 256)
	for name, backend := range map[string]*slowOpenBackend{
		"read": {chunk: 1024, stallAfter: 1024},
		"open": {stallOpen: true},
	} {
		// Uploading reads nothing back, so only the downloads meet the stall.
		backend.Backend = newLocalBackend(t)
		e, ref, object := newFormDownloadEnv(t, server.Options{DownloadIdleTimeout: 100 * time.Millisecond}, backend, content)
		for route, download := range e.formDownloads(t, ref, object) {
			started := time.Now()
			res := download()
			res.Body.Close()
			if res.StatusCode != http.StatusInternalServerError {
				t.Fatalf("stalled %s, %s: code = %d, want 500", name, route, res.StatusCode)
			}
			if elapsed := time.Since(started); elapsed > 5*time.Second {
				t.Fatalf("stalled %s, %s: ended after %v", name, route, elapsed)
			}
		}
	}
}

// seekableZeroBackend serves size zero bytes for any key as a body that can
// seek, the way a local file does, and reports when the server closes it.
type seekableZeroBackend struct {
	objectstorage.Backend
	size   int64
	closed chan struct{}
}

func (b *seekableZeroBackend) Open(context.Context, string) (io.ReadCloser, error) {
	return &zeroFile{size: b.size, closed: b.closed}, nil
}

type zeroFile struct {
	size, offset int64
	closed       chan struct{}
}

func (f *zeroFile) Read(p []byte) (int, error) {
	if f.offset >= f.size {
		return 0, io.EOF
	}
	if left := f.size - f.offset; int64(len(p)) > left {
		p = p[:left]
	}
	clear(p)
	f.offset += int64(len(p))
	return len(p), nil
}

func (f *zeroFile) Seek(offset int64, whence int) (int64, error) {
	switch whence {
	case io.SeekCurrent:
		offset += f.offset
	case io.SeekEnd:
		offset += f.size
	}
	f.offset = offset
	return offset, nil
}

func (f *zeroFile) Close() error {
	close(f.closed)
	return nil
}

// A client that stops reading must not hold a form's file open either: each
// write has to finish within the idle timeout.
func TestFormFileDownloadStopsWhenClientStopsReading(t *testing.T) {
	t.Parallel()
	backend := &seekableZeroBackend{Backend: newLocalBackend(t), size: 64 << 20, closed: make(chan struct{})}
	e, ref, object := newFormDownloadEnv(t, server.Options{DownloadIdleTimeout: 100 * time.Millisecond}, backend, []byte("small"))

	req, err := http.NewRequestWithContext(e.ctx, http.MethodGet, e.ts.URL+apiPath(e.formContentPath(ref, object)), nil)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+e.authToken)
	res, err := e.ts.Client().Do(req)
	if err != nil {
		t.Fatalf("download: %v", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK || res.ContentLength != backend.size {
		t.Fatalf("download code = %d length = %d", res.StatusCode, res.ContentLength)
	}
	select {
	case <-backend.closed:
	case <-time.After(10 * time.Second):
		t.Fatal("download still open 10s after the client stopped reading")
	}
}
