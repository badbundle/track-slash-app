package server

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	objectstorage "github.com/bradleymackey/track-slash/internal/storage"
)

// readBodyHandler reads the whole request body, after raise has had its say,
// and records how much arrived and how the read ended.
func readBodyHandler(read *int64, readErr *error, raise func(http.ResponseWriter, *http.Request)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if raise != nil {
			raise(w, r)
		}
		*read, *readErr = io.Copy(io.Discard, r.Body)
	})
}

func TestLimitRequestBodyCapsABodyNoHandlerSized(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		size    int64
		wantErr bool
	}{
		"at the cap":   {size: defaultMaxRequestBodyBytes},
		"over the cap": {size: defaultMaxRequestBodyBytes + 1, wantErr: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var read int64
			var readErr error
			req := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(make([]byte, tc.size)))
			limitRequestBody(readBodyHandler(&read, &readErr, nil)).ServeHTTP(httptest.NewRecorder(), req)

			var tooLarge *http.MaxBytesError
			if got := errors.As(readErr, &tooLarge); got != tc.wantErr {
				t.Fatalf("read %d bytes, err = %v, want too large = %v", read, readErr, tc.wantErr)
			}
			if tc.wantErr && tooLarge.Limit != defaultMaxRequestBodyBytes {
				t.Fatalf("limit = %d, want the default cap", tooLarge.Limit)
			}
			if !tc.wantErr && read != tc.size {
				t.Fatalf("read %d bytes, want %d", read, tc.size)
			}
		})
	}
}

// A request with no body has nothing to cap, and a handler still finds the
// body it would have found without the middleware.
func TestLimitRequestBodyLeavesARequestWithoutABodyAlone(t *testing.T) {
	t.Parallel()
	for name, body := range map[string]io.ReadCloser{"no body": http.NoBody, "nil body": nil} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			req.Body = body
			var seen io.ReadCloser
			limitRequestBody(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				seen = r.Body
			})).ServeHTTP(httptest.NewRecorder(), req)
			if seen != body {
				t.Fatalf("handler body = %T, want the request's own", seen)
			}
		})
	}
}

func TestSetRequestBodyLimitReplacesTheDefaultCap(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		size, limit int64
		capped      bool
		wantErr     bool
	}{
		"raised above the default cap": {size: defaultMaxRequestBodyBytes + 1024, limit: defaultMaxRequestBodyBytes + 2048, capped: true},
		"over the raised limit":        {size: defaultMaxRequestBodyBytes + 2049, limit: defaultMaxRequestBodyBytes + 2048, capped: true, wantErr: true},
		"lowered under the default":    {size: 2048, limit: 1024, capped: true, wantErr: true},
		"no default cap to replace":    {size: 2048, limit: 1024, wantErr: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var read int64
			var readErr error
			handler := readBodyHandler(&read, &readErr, func(w http.ResponseWriter, r *http.Request) {
				setRequestBodyLimit(w, r, tc.limit)
			})
			if tc.capped {
				handler = limitRequestBody(handler)
			}
			req := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(make([]byte, tc.size)))
			handler.ServeHTTP(httptest.NewRecorder(), req)

			var tooLarge *http.MaxBytesError
			if got := errors.As(readErr, &tooLarge); got != tc.wantErr {
				t.Fatalf("read %d bytes, err = %v, want too large = %v", read, readErr, tc.wantErr)
			}
			if tc.wantErr && tooLarge.Limit != tc.limit {
				t.Fatalf("limit = %d, want %d", tooLarge.Limit, tc.limit)
			}
			if !tc.wantErr && read != tc.size {
				t.Fatalf("read %d bytes, want %d", read, tc.size)
			}
		})
	}
}

// An MCP call can carry an attachment as base64, which is larger than the
// default cap allows, so the MCP limit stands in for the default one.
func TestLimitMCPBodyReplacesTheDefaultCap(t *testing.T) {
	t.Parallel()
	storage, err := objectstorage.NewLocalService(t.TempDir(), "local", 12<<20)
	if err != nil {
		t.Fatalf("NewLocalService: %v", err)
	}
	srv := &Server{objectStorage: storage}
	for name, tc := range map[string]struct {
		size    int64
		wantErr bool
	}{
		"an upload over the default cap": {size: defaultMaxRequestBodyBytes + 1<<20},
		"over the MCP limit":             {size: maxJSONBodyBytes + 16<<20 + 5, wantErr: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var read int64
			var readErr error
			req := httptest.NewRequest(http.MethodPost, mcpPath, bytes.NewReader(make([]byte, tc.size)))
			limitRequestBody(srv.limitMCPBody(readBodyHandler(&read, &readErr, nil))).ServeHTTP(httptest.NewRecorder(), req)

			var tooLarge *http.MaxBytesError
			if got := errors.As(readErr, &tooLarge); got != tc.wantErr {
				t.Fatalf("read %d bytes, err = %v, want too large = %v", read, readErr, tc.wantErr)
			}
			if !tc.wantErr && read != tc.size {
				t.Fatalf("read %d bytes, want %d", read, tc.size)
			}
		})
	}
}
