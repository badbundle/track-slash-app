package server

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/bradleymackey/track-slash/internal/model"
	objectstorage "github.com/bradleymackey/track-slash/internal/storage"
)

// stallingMediaBackend serves a form file that stalls: on Open, or once
// stallAfter bytes have been read, it waits for its context to end. With
// seekable, the body is an io.ReadSeeker, which http.ServeContent streams.
type stallingMediaBackend struct {
	objectstorage.Backend
	content    []byte
	stallOpen  bool
	stallAfter int
	seekable   bool
}

func (b stallingMediaBackend) Open(ctx context.Context, _ string) (io.ReadCloser, error) {
	if b.stallOpen {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	body := &stallingMediaBody{ctx: ctx, content: bytes.NewReader(b.content), stallAfter: b.stallAfter}
	if b.seekable {
		return seekableStallingMediaBody{body}, nil
	}
	return body, nil
}

type stallingMediaBody struct {
	ctx        context.Context
	content    *bytes.Reader
	stallAfter int
	served     int
}

func (b *stallingMediaBody) Read(p []byte) (int, error) {
	if b.served >= b.stallAfter {
		<-b.ctx.Done()
		return 0, b.ctx.Err()
	}
	if len(p) > b.stallAfter-b.served {
		p = p[:b.stallAfter-b.served]
	}
	n, err := b.content.Read(p)
	b.served += n
	return n, err
}

func (b *stallingMediaBody) Close() error { return nil }

type seekableStallingMediaBody struct{ *stallingMediaBody }

func (b seekableStallingMediaBody) Seek(offset int64, whence int) (int64, error) {
	return b.content.Seek(offset, whence)
}

// A form file's download has no request deadline either, so it is cut off
// when the backend stops making progress, as every other download is.
func TestFormMediaDownloadStopsWhenTheBackendStalls(t *testing.T) {
	t.Parallel()
	content := bytes.Repeat([]byte("0123456789abcdef"), 256)
	object := model.StorageObject{ObjectKey: "media", Filename: "clip.mp3", ContentType: "audio/mpeg", ByteSize: int64(len(content)), SHA256: "abc"}
	for _, tc := range []struct {
		name    string
		backend stallingMediaBackend
		code    int
	}{
		{name: "open stalls", backend: stallingMediaBackend{stallOpen: true}, code: http.StatusInternalServerError},
		{name: "unseekable read stalls", backend: stallingMediaBackend{content: content, stallAfter: 1024}, code: http.StatusInternalServerError},
		{name: "seekable read stalls", backend: stallingMediaBackend{content: content, stallAfter: 1024, seekable: true}, code: http.StatusOK},
	} {
		storage, err := objectstorage.NewService("local", "local", int64(len(content)), tc.backend)
		if err != nil {
			t.Fatalf("%s: NewService: %v", tc.name, err)
		}
		srv := NewWithOptions(nil, nil, Options{ObjectStorage: storage, DownloadIdleTimeout: 50 * time.Millisecond})
		recorder := httptest.NewRecorder()
		started := time.Now()
		srv.streamFormMediaContent(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/form-files/KEY", nil), object)
		if elapsed := time.Since(started); elapsed > 5*time.Second {
			t.Fatalf("%s: download ended after %v", tc.name, elapsed)
		}
		if recorder.Code != tc.code {
			t.Fatalf("%s: code = %d, want %d", tc.name, recorder.Code, tc.code)
		}
		if tc.code == http.StatusOK && (recorder.Body.Len() != 1024 || recorder.Header().Get("Cache-Control") != "private, no-store") {
			t.Fatalf("%s: served %d bytes with Cache-Control %q, want the 1024 before the stall, uncached", tc.name, recorder.Body.Len(), recorder.Header().Get("Cache-Control"))
		}
	}
}
