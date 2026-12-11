package server

import (
	"io"
	"net/http"
)

// defaultMaxRequestBodyBytes caps a request body that no handler has sized for
// itself. It is what net/http allows a URL-encoded form.
//
// It is also well under the 32 MiB at which FormValue and PostFormValue start
// spooling a multipart body to temp files. net/http removes those only for the
// request it created, and middleware has replaced that request by the time a
// handler reads a form value, so a spooled file would stay on disk for good.
const defaultMaxRequestBodyBytes = 10 << 20

// defaultCappedBody is a request body under the default cap. It keeps the body
// it wraps, so a handler that takes an upload can read that one under a limit
// of its own instead.
type defaultCappedBody struct {
	io.ReadCloser
	uncapped io.ReadCloser
}

// limitRequestBody caps every request body at defaultMaxRequestBodyBytes. A
// handler that takes more, such as an upload or an MCP call that carries one,
// says so with setRequestBodyLimit, and removes whatever it spools to disk.
func limitRequestBody(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Body != nil && r.Body != http.NoBody {
			r.Body = &defaultCappedBody{
				ReadCloser: http.MaxBytesReader(w, r.Body, defaultMaxRequestBodyBytes),
				uncapped:   r.Body,
			}
		}
		next.ServeHTTP(w, r)
	})
}

// setRequestBodyLimit caps the body of r at limit, in place of the default cap.
func setRequestBodyLimit(w http.ResponseWriter, r *http.Request, limit int64) {
	body := r.Body
	if capped, ok := body.(*defaultCappedBody); ok {
		body = capped.uncapped
	}
	r.Body = http.MaxBytesReader(w, body, limit)
}
