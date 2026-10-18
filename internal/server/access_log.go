package server

import (
	"io"
	"log"
	"net/http"
	"runtime"

	"github.com/go-chi/chi/v5/middleware"
)

// newAccessLogger logs each request as chi's middleware.Logger does, but with
// its path alone, and with the key of a form's wait, upload or download URL
// left out. A query string can carry what does not belong in a log, such as an
// email address typed into member search, and so can a path that holds a key.
// The handler still gets the whole request.
func newAccessLogger(out io.Writer) func(http.Handler) http.Handler {
	return middleware.RequestLogger(pathOnlyLogFormatter{&middleware.DefaultLogFormatter{
		Logger:  log.New(out, "", log.LstdFlags),
		NoColor: runtime.GOOS == "windows",
	}})
}

type pathOnlyLogFormatter struct {
	middleware.LogFormatter
}

func (f pathOnlyLogFormatter) NewLogEntry(r *http.Request) middleware.LogEntry {
	logged := r.WithContext(r.Context())
	logged.RequestURI = accessLogPath(r)
	return f.LogFormatter.NewLogEntry(logged)
}

// accessLogPath is the path the access log records for a request.
func accessLogPath(r *http.Request) string {
	if path, secret := redactedSecretRoutePath(r); secret {
		return path
	}
	return r.URL.EscapedPath()
}
