package server_test

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

// An upload larger than the multipart memory limit is spooled to a temp file
// rather than held in memory, and the temp file is removed with the request.
// Not parallel: it points TMPDIR at a directory of its own.
func TestHTTPLargeUploadsSpoolToTempFilesAndCleanUp(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	e, _ := newStorageHTTPEnv(t, 8<<20)

	var face bytes.Buffer
	gray := image.NewGray(image.Rect(0, 0, 4, 4))
	gray.SetGray(1, 1, color.Gray{Y: 128})
	if err := png.Encode(&face, gray); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	// A PNG decoder stops at the image end, so padding keeps it valid.
	paddedFace := append(face.Bytes(), make([]byte, 3<<20)...)

	for _, tc := range []struct {
		name     string
		path     string
		filename string
		content  []byte
		want     int
	}{
		{name: "object", path: e.projectObjectsPath(), filename: "large.bin", content: bytes.Repeat([]byte("x"), 3<<20), want: http.StatusCreated},
		{name: "profile image", path: "/me/profile-image", filename: "face.png", content: paddedFace, want: http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, body, spooled := e.postMultipartWatchingTempDir(t, tc.path, tc.filename, tc.content, tmp)
			if code != tc.want {
				t.Fatalf("upload code = %d body = %s", code, body)
			}
			if !spooled {
				t.Fatal("upload was never spooled to a temp file")
			}
			if left := multipartTempFiles(t, tmp); len(left) != 0 {
				t.Fatalf("temp files left after the request: %v", left)
			}
		})
	}
}

// postMultipartWatchingTempDir uploads content through a pipe and, once the
// first 2 MiB of it are sent, reports whether a multipart temp file appears
// in dir before the rest follows.
func (e *httpEnv) postMultipartWatchingTempDir(t *testing.T, path, filename string, content []byte, dir string) (int, []byte, bool) {
	t.Helper()
	reader, writer := io.Pipe()
	form := multipart.NewWriter(writer)
	req, err := http.NewRequestWithContext(e.ctx, http.MethodPost, e.ts.URL+apiPath(path), reader)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	req.Header.Set("Content-Type", form.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+e.authToken)

	type result struct {
		res *http.Response
		err error
	}
	done := make(chan result, 1)
	go func() {
		res, err := e.ts.Client().Do(req)
		done <- result{res: res, err: err}
	}()

	part, err := form.CreateFormFile("file", filename)
	if err != nil {
		t.Fatalf("CreateFormFile: %v", err)
	}
	head, rest := content[:2<<20], content[2<<20:]
	if _, err := part.Write(head); err != nil {
		t.Fatalf("write head: %v", err)
	}
	spooled := false
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if len(multipartTempFiles(t, dir)) > 0 {
			spooled = true
			break
		}
	}
	if _, err := part.Write(rest); err != nil {
		t.Fatalf("write rest: %v", err)
	}
	if err := form.Close(); err != nil {
		t.Fatalf("form.Close: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("writer.Close: %v", err)
	}

	got := <-done
	if got.err != nil {
		t.Fatalf("upload: %v", got.err)
	}
	defer got.res.Body.Close()
	body, err := io.ReadAll(got.res.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	return got.res.StatusCode, body, spooled
}

func multipartTempFiles(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	var names []string
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "multipart-") {
			names = append(names, entry.Name())
		}
	}
	return names
}

// A multipart body sent to a route that reads form values, not files, is cut
// off at the default body cap. None of it reaches a temp file, which nothing
// would remove. Not parallel: it points TMPDIR at a directory of its own.
func TestUIMultipartFormPostIsNeverSpooledToTempFiles(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	e := newHTTPEnv(t)
	_, token := e.mustProjectMemberToken(t, "ui-multipart-form")

	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	if err := form.WriteField("title", "Launch ideas"); err != nil {
		t.Fatalf("WriteField: %v", err)
	}
	part, err := form.CreateFormFile("file", "large.bin")
	if err != nil {
		t.Fatalf("CreateFormFile: %v", err)
	}
	// More than the 32 MiB a form value read keeps in memory before it spools.
	if _, err := part.Write(make([]byte, 33<<20)); err != nil {
		t.Fatalf("write file: %v", err)
	}
	if err := form.Close(); err != nil {
		t.Fatalf("form.Close: %v", err)
	}

	// Served without a connection, so the answer does not race the unread
	// rest of the body.
	req := httptest.NewRequest(http.MethodPost, e.whiteboardPath(), &body).WithContext(e.ctx)
	req.Header.Set("Content-Type", form.FormDataContentType())
	req.Header.Set("HX-Request", "true")
	req.Header.Set("X-CSRF-Token", uiCSRFTokenForTest("session", token))
	req.AddCookie(&http.Cookie{Name: uiCookieNameForTest, Value: token, Path: "/"})
	rec := httptest.NewRecorder()
	e.ts.Config.Handler.ServeHTTP(rec, req)

	// The form was never read to its end, so the page is not created.
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "title required, max 200 chars") {
		t.Fatalf("multipart form post code = %d body = %s", rec.Code, rec.Body.String())
	}
	if left := multipartTempFiles(t, tmp); len(left) != 0 {
		t.Fatalf("temp files left after the request: %v", left)
	}
}

// An upload route sets its own limit in place of the default body cap, so a
// file larger than that cap still arrives whole.
func TestHTTPUploadLargerThanTheDefaultBodyCap(t *testing.T) {
	t.Parallel()
	e, _ := newStorageHTTPEnv(t, 12<<20)
	content := bytes.Repeat([]byte("x"), 11<<20)
	object := e.mustUploadObject(t, "large.bin", content)
	if object.ByteSize != int64(len(content)) {
		t.Fatalf("stored %d bytes, want %d", object.ByteSize, len(content))
	}

	// An image upload reads its body through a parser of its own.
	var face bytes.Buffer
	if err := png.Encode(&face, image.NewGray(image.Rect(0, 0, 4, 4))); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	// A PNG decoder stops at the image end, so padding keeps it valid.
	padded := append(face.Bytes(), make([]byte, 11<<20)...)
	if code, body := e.postFile(t, e.authToken, apiPath("/me/profile-image"), "face.png", "", padded); code != http.StatusOK {
		t.Fatalf("profile image upload code = %d body = %s", code, body)
	}
}
