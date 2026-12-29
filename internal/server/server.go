package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	htmlstd "html"
	"io"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/MohamedElashri/nida/internal/output"
	"github.com/MohamedElashri/nida/internal/safepath"
	"golang.org/x/net/html"
)

type Instance struct {
	Address           string
	server            *http.Server
	listener          net.Listener
	reloader          *reloadBroker
	publicationMarker *atomic.Pointer[string]
}

func fileHandlerWithBasePath(siteRoot, outputDir, basePath string, injectLiveReload bool, reloader *reloadBroker, publicationMarker *atomic.Pointer[string]) (http.Handler, error) {
	absOutputDir, err := filepath.Abs(outputDir)
	if err != nil {
		return nil, fmt.Errorf("resolve output directory %q: %w", outputDir, err)
	}

	fileHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		unlock, err := output.LockPreviewSnapshot(r.Context(), siteRoot, absOutputDir)
		if errors.Is(err, os.ErrNotExist) {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			http.Error(w, "Preview output is unavailable", http.StatusServiceUnavailable)
			return
		}
		var root *os.Root
		release := sync.OnceFunc(func() {
			if root != nil {
				_ = root.Close()
			}
			unlock()
		})
		defer release()

		root, err = safepath.OpenDirectory(siteRoot, absOutputDir)
		if os.IsNotExist(err) {
			release()
			http.NotFound(w, r)
			return
		}
		if err != nil {
			release()
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
		if publicationMarker != nil && !matchesPublication(root, publicationMarker.Load()) {
			release()
			http.Error(w, "Preview output does not match the current build settings", http.StatusServiceUnavailable)
			return
		}
		var files http.FileSystem = noSymlinkFS{root: root}
		if injectLiveReload {
			// Read the generation while the selected tree is still locked.
			var generation string
			if reloader != nil {
				generation = reloader.currentGeneration()
			}
			files = liveReloadFS{FileSystem: files, basePath: basePath, generation: generation, header: w.Header()}
		}
		if runtime.GOOS == "windows" {
			files = detachedSnapshotFS{files}
		}
		response := &previewResponse{
			ResponseWriter: w,
			custom404:      r.URL.Path != "/404.html",
			release:        release,
		}
		http.FileServer(files).ServeHTTP(response, r)
		if response.status == http.StatusNotFound && response.custom404 &&
			serveNotFound(response, r, files) {
			return
		}
		response.finish()
	})

	if !injectLiveReload || reloader == nil {
		return withBasePath(fileHandler, basePath), nil
	}

	mux := http.NewServeMux()
	mux.Handle("/_nida/livereload", reloader)
	mux.HandleFunc("/_nida/livereload.js", liveReloadScriptHandler(basePath))
	mux.Handle("/", fileHandler)
	return withBasePath(mux, basePath), nil
}

func matchesPublication(output *os.Root, expected *string) bool {
	if expected == nil || *expected == "" {
		return false
	}
	return safepath.ReadPreviewMarker(output) == *expected
}

type noSymlinkFS struct {
	root *os.Root
}

func (f noSymlinkFS) Open(name string) (http.File, error) {
	rel := strings.TrimPrefix(path.Clean("/"+name), "/")
	if rel == "" {
		rel = "."
	}
	file, err := safepath.OpenAt(f.root, filepath.FromSlash(rel))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fs.ErrNotExist
		}
		return nil, fs.ErrPermission
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, err
	}
	if info.IsDir() {
		// A directory is served only through a regular index, never as a list.
		index, err := safepath.OpenAt(f.root, filepath.FromSlash(path.Join(rel, "index.html")))
		if err != nil {
			_ = file.Close()
			return nil, fs.ErrNotExist
		}
		indexInfo, err := index.Stat()
		_ = index.Close()
		if err != nil || !indexInfo.Mode().IsRegular() {
			_ = file.Close()
			return nil, fs.ErrNotExist
		}
	}
	return file, nil
}

// liveReloadFS adjusts cache validation for preview files and supplies
// modified HTML before FileServer calculates lengths and byte ranges.
type liveReloadFS struct {
	http.FileSystem
	basePath   string
	generation string
	header     http.Header
}

func (f liveReloadFS) Open(name string) (http.File, error) {
	file, err := f.FileSystem.Open(name)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return file, nil
	}
	contentType := mime.TypeByExtension(filepath.Ext(info.Name()))
	if contentType == "" {
		// Match FileServer's sniffing for files without a known extension.
		var prefix [512]byte
		n, _ := io.ReadFull(file, prefix[:])
		contentType = http.DetectContentType(prefix[:n])
		if _, err := file.Seek(0, io.SeekStart); err != nil {
			_ = file.Close()
			return nil, err
		}
	}
	mediaType, _, _ := mime.ParseMediaType(contentType)
	preview := previewFile{File: file, info: previewFileInfo{FileInfo: info, size: info.Size()}}
	if mediaType != "text/html" {
		// Avoid caching assets by a whole-second timestamp across builds.
		// Keep files seekable and stream directly from disk.
		f.header.Set("Cache-Control", "no-store")
		return preview, nil
	}
	body, err := io.ReadAll(file)
	if err := errors.Join(err, file.Close()); err != nil {
		return nil, err
	}
	body = injectReloadSnippet(body, f.basePath, f.generation)
	f.header.Set("ETag", fmt.Sprintf(`"%x"`, sha256.Sum256(body)))
	f.header.Set("Cache-Control", "no-cache")
	preview.info.size = int64(len(body))
	return &previewMemoryFile{Reader: bytes.NewReader(body), info: preview.info}, nil
}

type previewFile struct {
	http.File
	info previewFileInfo
}

func (f previewFile) Stat() (fs.FileInfo, error) { return f.info, nil }

type previewMemoryFile struct {
	*bytes.Reader
	info fs.FileInfo
}

func (f *previewMemoryFile) Stat() (fs.FileInfo, error)         { return f.info, nil }
func (f *previewMemoryFile) Readdir(int) ([]fs.FileInfo, error) { return nil, fs.ErrPermission }
func (f *previewMemoryFile) Close() error                       { return nil }

type previewFileInfo struct {
	fs.FileInfo
	size int64
}

func (f previewFileInfo) Size() int64 { return f.size }

// HTTP timestamps lose subsecond precision, so multiple publications in
// the same second cannot safely use them for cache validation.
func (f previewFileInfo) ModTime() time.Time { return time.Time{} }

func Start(ctx context.Context, siteRoot, outputDir, host string, port int, livereload bool, basePath, publicationMarker string) (*Instance, error) {
	var reloader *reloadBroker
	if livereload {
		reloader = newReloadBroker()
	}

	marker := &atomic.Pointer[string]{}
	marker.Store(&publicationMarker)
	handler, err := fileHandlerWithBasePath(siteRoot, outputDir, basePath, livereload, reloader, marker)
	if err != nil {
		return nil, err
	}

	listener, err := net.Listen("tcp", net.JoinHostPort(host, fmt.Sprintf("%d", port)))
	if err != nil {
		return nil, fmt.Errorf("listen on %s:%d: %w", host, port, err)
	}
	if listener.Addr().(*net.TCPAddr).IP.IsLoopback() {
		handler = requireLoopbackHost(handler)
	}

	srv := &http.Server{
		Handler:           handler,
		BaseContext:       func(net.Listener) context.Context { return ctx },
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}

	instance := &Instance{
		Address:           "http://" + listener.Addr().String(),
		server:            srv,
		listener:          listener,
		reloader:          reloader,
		publicationMarker: marker,
	}

	go func() {
		<-ctx.Done()
		// Preview requests, including event streams, end with the session.
		_ = srv.Close()
	}()

	go func() {
		err := srv.Serve(listener)
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			_ = listener.Close()
		}
	}()

	return instance, nil
}

func requireLoopbackHost(handler http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, err := net.SplitHostPort(r.Host)
		if err != nil {
			host = r.Host
		}
		address, err := netip.ParseAddr(strings.Trim(host, "[]"))
		if !strings.EqualFold(strings.TrimSuffix(host, "."), "localhost") &&
			(err != nil || address.Zone() != "" || !address.Unmap().IsLoopback()) {
			http.Error(w, "Unexpected host for local preview", http.StatusForbidden)
			return
		}
		handler.ServeHTTP(w, r)
	})
}

func (i *Instance) Reload(publicationMarker string) {
	i.publicationMarker.Store(&publicationMarker)
	if i.reloader != nil {
		i.reloader.Reload()
	}
}

// previewResponse delays 404s while the handler looks for a custom page.
// Once the file is open, it releases the snapshot before writing to the client.
type previewResponse struct {
	http.ResponseWriter
	custom404 bool
	status    int
	buffer    *bytes.Buffer
	release   func()
}

func (w *previewResponse) WriteHeader(status int) {
	if w.status != 0 {
		return
	}
	w.status = status
	if status == http.StatusNotFound && w.custom404 {
		w.buffer = &bytes.Buffer{}
		return
	}
	w.commit(status)
}

func (w *previewResponse) Write(body []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	if w.buffer != nil {
		return w.buffer.Write(body)
	}
	return w.ResponseWriter.Write(body)
}

func (w *previewResponse) finish() {
	if w.buffer == nil {
		return
	}
	w.commit(w.status)
	_, _ = w.buffer.WriteTo(w.ResponseWriter)
}

func (w *previewResponse) commit(status int) {
	if w.release != nil {
		w.release()
	}
	w.ResponseWriter.WriteHeader(status)
}

func serveNotFound(w *previewResponse, r *http.Request, files http.FileSystem) bool {
	file, err := files.Open("/404.html")
	if err != nil {
		return false
	}
	defer func() { _ = file.Close() }()

	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return false
	}

	header := w.Header()
	header.Set("Content-Length", strconv.FormatInt(info.Size(), 10))
	header.Set("Content-Type", "text/html; charset=utf-8")
	header.Set("X-Content-Type-Options", "nosniff")
	w.commit(http.StatusNotFound)
	if r.Method != http.MethodHead {
		_, _ = io.Copy(w.ResponseWriter, file)
	}
	return true
}

func injectReloadSnippet(body []byte, basePath, generation string) []byte {
	scriptURL := htmlstd.EscapeString(basePath + "/_nida/livereload.js")
	snippet := []byte(`<script src="` + scriptURL + `" data-nida-generation="` + htmlstd.EscapeString(generation) + `"></script>`)
	tokens := html.NewTokenizer(bytes.NewReader(body))
	offset, templateDepth := 0, 0
	for kind := tokens.Next(); kind != html.ErrorToken; kind = tokens.Next() {
		size := len(tokens.Raw())
		name, _ := tokens.TagName()
		switch {
		case kind == html.StartTagToken && string(name) == "template":
			templateDepth++
		case kind == html.EndTagToken && string(name) == "template" && templateDepth > 0:
			templateDepth--
		case kind == html.EndTagToken && string(name) == "body" && templateDepth == 0:
			out := make([]byte, 0, len(body)+len(snippet))
			out = append(out, body[:offset]...)
			out = append(out, snippet...)
			return append(out, body[offset:]...)
		}
		offset += size
	}
	return append(body, snippet...)
}

func liveReloadScriptHandler(basePath string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = io.WriteString(w, strings.ReplaceAll(liveReloadScript, "{{EVENT_URL}}", strconv.Quote(basePath+"/_nida/livereload")))
	}
}

const liveReloadScript = `
(() => {
  const generation = document.currentScript.dataset.nidaGeneration;
  if (!generation) return;
  const source = new EventSource({{EVENT_URL}});
  source.onmessage = ({ data }) => {
    if (data === generation) return;
    source.close();
    window.location.reload();
  };
})();
`

// withBasePath serves the site under basePath, the escaped path that
// config.BasePath returns, as it is published.
func withBasePath(handler http.Handler, basePath string) http.Handler {
	if basePath == "" {
		return handler
	}
	// Request paths arrive decoded, so compare them with the decoded base
	// path; "/my%20blog" is requested as "/my blog".
	escapedBasePath := basePath
	if decoded, err := url.PathUnescape(basePath); err == nil {
		basePath = decoded
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rest, ok := strings.CutPrefix(r.URL.Path, basePath)
		if !ok || (rest != "" && !strings.HasPrefix(rest, "/")) {
			handler.ServeHTTP(w, r)
			return
		}
		if rest == "" {
			// Give relative resources the same base as at the published root.
			target := escapedBasePath + "/"
			if r.URL.RawQuery != "" || r.URL.ForceQuery {
				target += "?" + r.URL.RawQuery
			}
			http.Redirect(w, r, target, http.StatusMovedPermanently)
			return
		}
		clone := r.Clone(r.Context())
		clone.URL.Path = rest
		clone.URL.RawPath = ""
		handler.ServeHTTP(w, clone)
	})
}

type reloadBroker struct {
	mu          sync.Mutex
	generation  string
	subscribers map[chan struct{}]struct{}
}

func newReloadBroker() *reloadBroker {
	return &reloadBroker{generation: rand.Text(), subscribers: map[chan struct{}]struct{}{}}
}

func (b *reloadBroker) currentGeneration() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.generation
}

func (b *reloadBroker) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	ch := make(chan struct{}, 1)
	b.mu.Lock()
	b.subscribers[ch] = struct{}{}
	generation := b.generation
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		delete(b.subscribers, ch)
		b.mu.Unlock()
	}()

	ticker := time.NewTicker(20 * time.Second)
	defer ticker.Stop()

	w.WriteHeader(http.StatusOK)
	// A browser may connect after the build or reconnect after missing a
	// notification. Send the current generation on every connection.
	_, _ = fmt.Fprintf(w, "data: %s\n\n", generation)
	flusher.Flush()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
			_, _ = io.WriteString(w, ": keepalive\n\n")
			flusher.Flush()
		case <-ch:
			_, _ = fmt.Fprintf(w, "data: %s\n\n", b.currentGeneration())
			flusher.Flush()
		}
	}
}

func (b *reloadBroker) Reload() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.generation = rand.Text()
	for ch := range b.subscribers {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}
