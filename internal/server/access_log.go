package server

import (
	"io"
	"log"
	"net/http"
	"runtime"
	"strings"

	"github.com/go-chi/chi/v5/middleware"
)

// newAccessLogger logs each request as chi's middleware.Logger does, but with
// its path alone, and without the secret key of a route whose path holds one
// (formSecretRoutes). A query string can carry what does not belong in a log,
// such as an email address typed into member search.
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
	logged.RequestURI = loggedRequestPath(r)
	return f.LogFormatter.NewLogEntry(logged)
}

// loggedRequestPath is a request's path as the access log shows it: no query
// string, and a placeholder for the key of a wait, upload or download URL.
func loggedRequestPath(r *http.Request) string {
	for _, route := range formSecretRoutes {
		if strings.HasPrefix(r.URL.Path, route.prefix) {
			return route.prefix + route.placeholder
		}
	}
	return r.URL.EscapedPath()
}
