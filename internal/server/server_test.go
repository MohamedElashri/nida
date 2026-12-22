package server

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MohamedElashri/nida/internal/safepath"
)

func TestFileHandlerServesOutputDirectory(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("hello"), 0o644); err != nil {
		t.Fatalf("write index: %v", err)
	}

	handler, err := FileHandler(dir)
	if err != nil {
		t.Fatalf("FileHandler returned error: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Body.String() != "hello" {
		t.Fatalf("unexpected body %q", rec.Body.String())
	}
}

func TestLoopbackPreviewRequiresLocalHost(t *testing.T) {
	handler := requireLoopbackHost(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	for _, test := range []struct {
		host string
		want int
	}{
		{"localhost:1702", http.StatusNoContent},
		{"127.0.0.1:1702", http.StatusNoContent},
		{"[::1]:1702", http.StatusNoContent},
		{"preview.example.test:1702", http.StatusForbidden},
	} {
		req := httptest.NewRequest(http.MethodGet, "http://"+test.host+"/", nil)
		resp := httptest.NewRecorder()
		handler.ServeHTTP(resp, req)
		if resp.Code != test.want {
			t.Errorf("host %q got %d, want %d", test.host, resp.Code, test.want)
		}
	}
}

func TestFileHandlerServesCustom404PageForMissingRoutes(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("hello"), 0o644); err != nil {
		t.Fatalf("write index: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "404.html"), []byte("custom not found"), 0o644); err != nil {
		t.Fatalf("write 404: %v", err)
	}

	handler, err := FileHandler(dir)
	if err != nil {
		t.Fatalf("FileHandler returned error: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/missing/", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 status, got %d", rec.Code)
	}
	if rec.Body.String() != "custom not found" {
		t.Fatalf("unexpected body %q", rec.Body.String())
	}
}

func TestFileHandlerRejectsSymlinkedFiles(t *testing.T) {
	dir := t.TempDir()
	outside := t.TempDir()
	secret := filepath.Join(outside, "secret.txt")
	if err := os.WriteFile(secret, []byte("secret"), 0o644); err != nil {
		t.Fatalf("write secret: %v", err)
	}
	if err := os.Symlink(secret, filepath.Join(dir, "secret.txt")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}

	handler, err := FileHandler(dir)
	if err != nil {
		t.Fatalf("FileHandler returned error: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/secret.txt", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code == http.StatusOK || strings.Contains(rec.Body.String(), "secret") {
		t.Fatalf("expected symlinked file not to be served, status=%d body=%q", rec.Code, rec.Body.String())
	}
}

func TestFileHandlerInjectsLiveReloadScript(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<!doctype html><html><body><main>hello</main></body></html>"), 0o644); err != nil {
		t.Fatalf("write index: %v", err)
	}

	handler, err := fileHandler(dir, true, newReloadBroker())
	if err != nil {
		t.Fatalf("fileHandler returned error: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 status, got %d", rec.Code)
	}
	if body := rec.Body.String(); !strings.Contains(body, `<script src="/_nida/livereload.js" data-nida-generation="`) {
		t.Fatalf("expected livereload script in response, got %q", body)
	}
}

func TestLiveReloadUsesTheSameRepresentationForHeadAndRanges(t *testing.T) {
	root := t.TempDir()
	for name, data := range map[string]string{
		"index.html": "<!doctype html><html><body>preview</body></html>",
		"download":   "<!doctype html><html><body>extensionless preview</body></html>",
		"data.bin":   "binary preview asset",
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	broker := newReloadBroker()
	handler, err := fileHandlerWithBasePath(filepath.Dir(root), root, "/docs", true, broker, nil)
	if err != nil {
		t.Fatal(err)
	}
	request := func(method, path, byteRange string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, nil)
		if byteRange != "" {
			req.Header.Set("Range", byteRange)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	for _, path := range []string{"/docs/", "/docs/download"} {
		t.Run(path, func(t *testing.T) {
			full := request(http.MethodGet, path, "")
			body := full.Body.String()
			script := `<script src="/docs/_nida/livereload.js" data-nida-generation="` + broker.currentGeneration() + `"></script>`
			start := strings.Index(body, script)
			if full.Code != http.StatusOK || start == -1 {
				t.Fatalf("full GET: status %d, body %q", full.Code, body)
			}
			size := strconv.Itoa(len(body))
			head := request(http.MethodHead, path, "")
			if head.Code != http.StatusOK || head.Body.Len() != 0 || head.Header().Get("Content-Length") != size ||
				full.Header().Get("Content-Length") != size || head.Header().Get("Content-Type") != full.Header().Get("Content-Type") ||
				head.Header().Get("ETag") == "" || head.Header().Get("ETag") != full.Header().Get("ETag") {
				t.Fatalf("HEAD: status %d, headers %v, body %q; GET headers %v", head.Code, head.Header(), head.Body, full.Header())
			}
			end := start + len(script) - 1
			partial := request(http.MethodGet, path, fmt.Sprintf("bytes=%d-%d", start, end))
			wantRange := fmt.Sprintf("bytes %d-%d/%s", start, end, size)
			if partial.Code != http.StatusPartialContent || partial.Header().Get("Content-Range") != wantRange || partial.Body.String() != body[start:end+1] {
				t.Fatalf("ranged GET: status %d, range %q, body %q", partial.Code, partial.Header().Get("Content-Range"), partial.Body)
			}

			invalid := request(http.MethodGet, path, "bytes="+size+"-")
			if invalid.Code != http.StatusRequestedRangeNotSatisfiable || invalid.Header().Get("Content-Range") != "bytes */"+size {
				t.Fatalf("unsatisfiable GET: status %d, range %q", invalid.Code, invalid.Header().Get("Content-Range"))
			}
		})
	}
	asset := request(http.MethodGet, "/docs/data.bin", "bytes=0-5")
	if asset.Code != http.StatusPartialContent || asset.Body.String() != "binary" {
		t.Fatalf("asset GET: status %d, body %q", asset.Code, asset.Body)
	}
}

func TestLiveReloadConditionalRequestsTrackChangedHTMLWithinOneSecond(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "index.html")
	slot := time.Unix(1_700_000_000, 100_000_000)
	writePage := func(body string, modTime time.Time) {
		t.Helper()
		if err := os.WriteFile(path, []byte("<html><body>"+body+"</body></html>"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, modTime, modTime); err != nil {
			t.Fatal(err)
		}
	}
	handler, err := fileHandler(dir, true, newReloadBroker())
	if err != nil {
		t.Fatal(err)
	}
	get := func(headers map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		for header, value := range headers {
			req.Header.Set(header, value)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	writePage("Old preview", slot)
	old := get(nil)
	oldTag := old.Header().Get("ETag")
	if old.Code != http.StatusOK || oldTag == "" || old.Header().Get("Last-Modified") != "" {
		t.Fatalf("initial HTML validators: status=%d headers=%v", old.Code, old.Header())
	}

	writePage("New preview", slot.Add(400*time.Millisecond))
	fresh := get(map[string]string{"If-Modified-Since": slot.UTC().Format(http.TimeFormat)})
	freshTag := fresh.Header().Get("ETag")
	if fresh.Code != http.StatusOK || !strings.Contains(fresh.Body.String(), "New preview") || freshTag == "" || freshTag == oldTag {
		t.Fatalf("conditional refresh: status=%d headers=%v body=%q", fresh.Code, fresh.Header(), fresh.Body)
	}
	if cached := get(map[string]string{"If-None-Match": freshTag}); cached.Code != http.StatusNotModified || cached.Body.Len() != 0 {
		t.Fatalf("unchanged conditional GET: status=%d body=%q", cached.Code, cached.Body)
	}
	if partial := get(map[string]string{"Range": "bytes=0-5", "If-Range": freshTag}); partial.Code != http.StatusPartialContent ||
		partial.Body.String() != fresh.Body.String()[:6] {
		t.Fatalf("matching If-Range: status=%d body=%q", partial.Code, partial.Body)
	}
	if complete := get(map[string]string{"Range": "bytes=0-5", "If-Range": oldTag}); complete.Code != http.StatusOK ||
		complete.Body.String() != fresh.Body.String() {
		t.Fatalf("stale If-Range: status=%d body=%q", complete.Code, complete.Body)
	}
}

func TestLiveReloadAssetsAvoidStaleTimestampValidation(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "style.css")
	slot := time.Unix(1_700_000_000, 100_000_000)
	writeStyle := func(body string, modTime time.Time) {
		t.Helper()
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, modTime, modTime); err != nil {
			t.Fatal(err)
		}
	}
	request := func(handler http.Handler, method string, headers map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/style.css", nil)
		for header, value := range headers {
			req.Header.Set(header, value)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	writeStyle("body { color: red }", slot)
	static, err := FileHandler(dir)
	if err != nil {
		t.Fatal(err)
	}
	old := request(static, http.MethodGet, nil)
	oldDate := old.Header().Get("Last-Modified")
	if old.Code != http.StatusOK || oldDate != slot.UTC().Format(http.TimeFormat) {
		t.Fatalf("initial static stylesheet: status=%d headers=%v", old.Code, old.Header())
	}
	if cached := request(static, http.MethodGet, map[string]string{"If-Modified-Since": oldDate}); cached.Code != http.StatusNotModified {
		t.Fatalf("unchanged conditional GET without live reload: status=%d body=%q", cached.Code, cached.Body)
	}

	broker := newReloadBroker()
	handler, err := fileHandler(dir, true, broker)
	if err != nil {
		t.Fatal(err)
	}
	const current = "body { color: blue }"
	writeStyle(current, slot.Add(400*time.Millisecond))
	broker.Reload()
	fresh := request(handler, http.MethodGet, map[string]string{"If-Modified-Since": oldDate})
	if fresh.Code != http.StatusOK || fresh.Body.String() != current ||
		fresh.Header().Get("Last-Modified") != "" || fresh.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("updated preview stylesheet: status=%d headers=%v body=%q", fresh.Code, fresh.Header(), fresh.Body)
	}
	head := request(handler, http.MethodHead, nil)
	if head.Code != http.StatusOK || head.Body.Len() != 0 || head.Header().Get("Content-Length") != strconv.Itoa(len(current)) {
		t.Fatalf("stylesheet HEAD: status=%d headers=%v body=%q", head.Code, head.Header(), head.Body)
	}
	byteRange := "bytes=14-17" // blue
	partial := request(handler, http.MethodGet, map[string]string{"Range": byteRange})
	if partial.Code != http.StatusPartialContent || partial.Body.String() != "blue" {
		t.Fatalf("stylesheet range: status=%d body=%q", partial.Code, partial.Body)
	}
	full := request(handler, http.MethodGet, map[string]string{"Range": byteRange, "If-Range": oldDate})
	if full.Code != http.StatusOK || full.Body.String() != current {
		t.Fatalf("stylesheet with a stale If-Range: status=%d body=%q", full.Code, full.Body)
	}
}

func TestLiveReloadCustomNotFoundHeadMatchesGet(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "404.html"), []byte("<body>Missing page</body>"), 0o644); err != nil {
		t.Fatal(err)
	}
	handler, err := fileHandler(root, true, nil)
	if err != nil {
		t.Fatal(err)
	}
	get, head := httptest.NewRecorder(), httptest.NewRecorder()
	handler.ServeHTTP(get, httptest.NewRequest(http.MethodGet, "/missing/", nil))
	handler.ServeHTTP(head, httptest.NewRequest(http.MethodHead, "/missing/", nil))
	if get.Code != http.StatusNotFound || !strings.Contains(get.Body.String(), `src="/_nida/livereload.js"`) ||
		head.Code != get.Code || head.Body.Len() != 0 || head.Header().Get("Content-Length") != strconv.Itoa(get.Body.Len()) {
		t.Fatalf("custom 404 GET: %d %q; HEAD: %d %v %q", get.Code, get.Body, head.Code, head.Header(), head.Body)
	}
}

func TestInjectReloadSnippetPreservesUnicode(t *testing.T) {
	body := "<!doctype html><html><body>العربية K</BODY></html>"
	want := `<!doctype html><html><body>العربية K<script src="/_nida/livereload.js" data-nida-generation="preview"></script></BODY></html>`
	if got := string(injectReloadSnippet([]byte(body), "", "preview")); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestLiveReloadScriptURLPreservesHTMLSpecialCharactersInBasePath(t *testing.T) {
	const base = "/archive&copy;"
	body := string(injectReloadSnippet([]byte("<body>Preview</body>"), base, "preview"))
	if !strings.Contains(body, `src="/archive&amp;copy;/_nida/livereload.js"`) {
		t.Fatalf("script URL was not HTML-escaped: %s", body)
	}

	dir := t.TempDir()
	handler, err := fileHandlerWithBasePath(filepath.Dir(dir), dir, base, true, newReloadBroker(), nil)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, base+"/_nida/livereload.js", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `new EventSource("/archive&copy;/_nida/livereload")`) {
		t.Fatalf("script did not connect under the base path: status=%d body=%q", rec.Code, rec.Body)
	}
}

func TestFileHandlerServesExternalLiveReloadScript(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<!doctype html><html><body><main>hello</main></body></html>"), 0o644); err != nil {
		t.Fatalf("write index: %v", err)
	}

	handler, err := fileHandler(dir, true, newReloadBroker())
	if err != nil {
		t.Fatalf("fileHandler returned error: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "/_nida/livereload.js", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 status, got %d", rec.Code)
	}
	if contentType := rec.Header().Get("Content-Type"); !strings.Contains(contentType, "text/javascript") {
		t.Fatalf("expected javascript content type, got %q", contentType)
	}
	if body := rec.Body.String(); !strings.Contains(body, `new EventSource("/_nida/livereload")`) {
		t.Fatalf("expected livereload client script, got %q", body)
	}
}

func TestLiveReloadEventsSynchronizeInitialAndReconnectingClients(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<html><body>Preview</body></html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	broker := newReloadBroker()
	handler, err := fileHandler(dir, true, broker)
	if err != nil {
		t.Fatal(err)
	}
	loadPage := func() string {
		t.Helper()
		page := httptest.NewRecorder()
		handler.ServeHTTP(page, httptest.NewRequest(http.MethodGet, "/", nil))
		_, attr, ok := strings.Cut(page.Body.String(), `data-nida-generation="`)
		generation, _, _ := strings.Cut(attr, `"`)
		if page.Code != http.StatusOK || !ok || generation == "" {
			t.Fatalf("missing page generation: status=%d body=%q", page.Code, page.Body)
		}
		return generation
	}
	openStream := func() (func() string, func()) {
		t.Helper()
		ctx, cancel := context.WithCancel(t.Context())
		w := &flushedEventRecorder{ResponseRecorder: httptest.NewRecorder(), ctx: ctx, events: make(chan string)}
		done := make(chan struct{})
		go func() {
			defer close(done)
			handler.ServeHTTP(w, httptest.NewRequestWithContext(ctx, http.MethodGet, "/_nida/livereload", nil))
		}()
		closeStream := func() {
			cancel()
			<-done
		}
		t.Cleanup(closeStream)
		return func() string {
			t.Helper()
			select {
			case event := <-w.events:
				generation, ok := strings.CutPrefix(event, "data: ")
				if !ok || !strings.HasSuffix(generation, "\n\n") {
					t.Fatalf("unexpected preview event: %q", event)
				}
				return strings.TrimSuffix(generation, "\n\n")
			case <-time.After(3 * time.Second):
				t.Fatal("no publication generation on the event stream")
				return ""
			}
		}, closeStream
	}

	old := loadPage()
	broker.Reload()
	read, closeStream := openStream()
	latest := read()
	if latest == old || latest != loadPage() {
		t.Fatal("late connection must see a generation that differs from its stale page")
	}
	broker.Reload()
	next := read()
	if next == latest || next != loadPage() {
		t.Fatal("an open connection must observe each new generation")
	}
	closeStream()

	broker.Reload()
	read, closeStream = openStream()
	defer closeStream()
	if latest := read(); latest == next || latest != loadPage() {
		t.Fatal("a reconnect must learn the missed generation, and a fresh page must see a matching generation")
	}
}

type flushedEventRecorder struct {
	*httptest.ResponseRecorder
	ctx    context.Context
	events chan string
}

func (w *flushedEventRecorder) Flush() {
	select {
	case w.events <- w.Body.String():
	case <-w.ctx.Done():
	}
	w.Body.Reset()
}

func FileHandler(outputDir string) (http.Handler, error) {
	return fileHandler(outputDir, false, nil)
}

func fileHandler(outputDir string, injectLiveReload bool, reloader *reloadBroker) (http.Handler, error) {
	return fileHandlerWithBasePath(filepath.Dir(outputDir), outputDir, "", injectLiveReload, reloader, nil)
}

func TestWithBasePathStripsDecodedBasePath(t *testing.T) {
	seen := ""
	handler := withBasePath(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { seen = r.URL.Path }), "/my%20blog")
	for target, want := range map[string]string{
		"/my%20blog/":             "/",
		"/my%20blog/posts/a%20b/": "/posts/a b/",
		"/my%20blogger/":          "/my blogger/",
		"/other/":                 "/other/",
	} {
		seen = ""
		handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, target, nil))
		if seen != want {
			t.Errorf("%s: handler saw %q, want %q", target, seen, want)
		}
	}
	for target, want := range map[string]string{
		"/my%20blog":                     "/my%20blog/",
		"/my%20blog?language=en&q=a%2Fb": "/my%20blog/?language=en&q=a%2Fb",
		"/my%20blog?":                    "/my%20blog/?",
	} {
		seen = ""
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
		if rec.Code != http.StatusMovedPermanently || rec.Header().Get("Location") != want || seen != "" {
			t.Errorf("%s: redirect status=%d Location=%q, handler saw %q", target, rec.Code, rec.Header().Get("Location"), seen)
		}
	}
}

func TestFileHandlerDoesNotListDirectories(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "posts", "gone"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "posts", "gone", "note.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	handler, err := FileHandler(dir)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/posts/gone/", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for a directory without index.html, got %d: %s", rec.Code, rec.Body)
	}
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/posts/gone/note.txt", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected the file itself to be served, got %d", rec.Code)
	}
}

func TestPreviewRequiresMatchingPublicationAfterReplacement(t *testing.T) {
	root := t.TempDir()
	output := filepath.Join(root, "public")
	writeTree := func(marker, body string) {
		t.Helper()
		if err := os.Mkdir(output, 0o755); err != nil {
			t.Fatal(err)
		}
		for name, text := range map[string]string{safepath.PublicationOutputMarker: marker, "index.html": body} {
			if err := os.WriteFile(filepath.Join(output, name), []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	initial := safepath.PublicationMarker + strings.Repeat("a", 64) + "\n"
	replacement := safepath.PublicationMarker + strings.Repeat("b", 64) + "\n"
	writeTree(initial, "initial preview")
	marker := &atomic.Pointer[string]{}
	preview := &Instance{publicationMarker: marker}
	preview.Reload(initial)
	handler, err := fileHandlerWithBasePath(root, output, "", false, nil, marker)
	if err != nil {
		t.Fatal(err)
	}
	request := func() *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
		return rec
	}
	if rec := request(); rec.Code != http.StatusOK || rec.Body.String() != "initial preview" {
		t.Fatalf("initial publication: status=%d body=%q", rec.Code, rec.Body.String())
	}
	if err := os.Rename(output, filepath.Join(root, "previous")); err != nil {
		t.Fatal(err)
	}
	writeTree(replacement, "replacement preview")
	if rec := request(); rec.Code != http.StatusServiceUnavailable || strings.Contains(rec.Body.String(), "replacement preview") {
		t.Fatalf("different publication: status=%d body=%q", rec.Code, rec.Body.String())
	}
	preview.Reload(replacement)
	if rec := request(); rec.Code != http.StatusOK || rec.Body.String() != "replacement preview" {
		t.Fatalf("updated preview: status=%d body=%q", rec.Code, rec.Body.String())
	}
}

func TestPreviewResponseStreamsUnchangedContent(t *testing.T) {
	for _, status := range []int{http.StatusOK, http.StatusPartialContent} {
		recorder := httptest.NewRecorder()
		writer := &previewResponse{ResponseWriter: recorder, custom404: true}
		writer.WriteHeader(status)
		if _, err := writer.Write([]byte("preview bytes")); err != nil {
			t.Fatal(err)
		}
		if recorder.Code != status || recorder.Body.String() != "preview bytes" {
			t.Fatalf("expected %d, got status %d, body %q before finishing request", status, recorder.Code, recorder.Body.String())
		}
	}
}

func TestLiveReloadIgnoresBodyEndTextInComment(t *testing.T) {
	body := "<body>Hello</BODY ><!-- an example: </body> -->"
	want := "<body>Hello<script src=\"/_nida/livereload.js\" data-nida-generation=\"preview\"></script></BODY ><!-- an example: </body> -->"
	if got := string(injectReloadSnippet([]byte(body), "", "preview")); got != want {
		t.Fatalf("reload insertion = %q, want %q", got, want)
	}
}
