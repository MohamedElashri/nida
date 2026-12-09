package server

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/MohamedElashri/nida/internal/safepath"
	"golang.org/x/net/html"
)

type Instance struct {
	Address  string
	server   *http.Server
	listener net.Listener
	reloader *reloadBroker
}

func fileHandlerWithBasePath(siteRoot, outputDir, basePath string, injectLiveReload bool, reloader *reloadBroker) (http.Handler, error) {
	absOutputDir, err := filepath.Abs(outputDir)
	if err != nil {
		return nil, fmt.Errorf("resolve output directory %q: %w", outputDir, err)
	}

	fileHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		output, err := safepath.OpenDirectory(siteRoot, absOutputDir)
		if os.IsNotExist(err) {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
		defer output.Close()
		files := noSymlinkFS{root: output}
		response := &previewResponse{
			ResponseWriter: w,
			rewriteHTML:    injectLiveReload && r.Method == http.MethodGet,
			custom404:      r.URL.Path != "/404.html",
		}
		http.FileServer(files).ServeHTTP(response, r)
		if response.status == http.StatusNotFound && response.custom404 &&
			serveNotFound(w, r, files, injectLiveReload, basePath) {
			return
		}
		response.finish(basePath)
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

func Start(ctx context.Context, siteRoot, outputDir, host string, port int, livereload bool, basePath string) (*Instance, error) {
	var reloader *reloadBroker
	if livereload {
		reloader = newReloadBroker()
	}

	handler, err := fileHandlerWithBasePath(siteRoot, outputDir, basePath, livereload, reloader)
	if err != nil {
		return nil, err
	}

	listener, err := net.Listen("tcp", net.JoinHostPort(host, fmt.Sprintf("%d", port)))
	if err != nil {
		return nil, fmt.Errorf("listen on %s:%d: %w", host, port, err)
	}

	srv := &http.Server{
		Handler:           handler,
		BaseContext:       func(net.Listener) context.Context { return ctx },
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}

	instance := &Instance{
		Address:  "http://" + listener.Addr().String(),
		server:   srv,
		listener: listener,
		reloader: reloader,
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

func (i *Instance) Reload() {
	if i == nil || i.reloader == nil {
		return
	}
	i.reloader.Reload()
}

// previewResponse delays successful HTML for script insertion and 404s
// for the custom error page. Every other response streams directly.
type previewResponse struct {
	http.ResponseWriter
	rewriteHTML bool
	custom404   bool
	status      int
	buffer      *bytes.Buffer
}

func (w *previewResponse) WriteHeader(status int) {
	if w.status != 0 {
		return
	}
	w.status = status
	contentType, _, _ := mime.ParseMediaType(w.Header().Get("Content-Type"))
	if status == http.StatusNotFound && w.custom404 ||
		status == http.StatusOK && w.rewriteHTML && contentType == "text/html" {
		w.buffer = &bytes.Buffer{}
		return
	}
	w.ResponseWriter.WriteHeader(status)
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

func (w *previewResponse) finish(basePath string) {
	if w.buffer == nil {
		return
	}
	body := w.buffer.Bytes()
	if w.status == http.StatusOK {
		body = injectReloadSnippet(body, basePath)
		w.Header().Del("Content-Length")
	}
	w.ResponseWriter.WriteHeader(w.status)
	_, _ = w.ResponseWriter.Write(body)
}

func serveNotFound(w http.ResponseWriter, r *http.Request, files noSymlinkFS, injectLiveReload bool, basePath string) bool {
	file, err := files.Open("/404.html")
	if err != nil {
		return false
	}
	defer file.Close()

	if info, err := file.Stat(); err != nil || !info.Mode().IsRegular() {
		return false
	}

	var body []byte
	if injectLiveReload && r.Method != http.MethodHead {
		body, err = io.ReadAll(file)
		if err != nil {
			return false
		}
		body = injectReloadSnippet(body, basePath)
	}

	header := w.Header()
	header.Del("Content-Length")
	header.Set("Content-Type", "text/html; charset=utf-8")
	header.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusNotFound)
	if r.Method != http.MethodHead {
		if injectLiveReload {
			_, _ = w.Write(body)
		} else {
			_, _ = io.Copy(w, file)
		}
	}
	return true
}

func injectReloadSnippet(body []byte, basePath string) []byte {
	snippet := []byte(`<script src="` + basePath + `/_nida/livereload.js"></script>`)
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
		_, _ = io.WriteString(w, strings.ReplaceAll(liveReloadScript, "{{BASE_PATH}}", basePath))
	}
}

const liveReloadScript = `
(() => {
  const source = new EventSource("{{BASE_PATH}}/_nida/livereload");
  source.onmessage = () => window.location.reload();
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
	if decoded, err := url.PathUnescape(basePath); err == nil {
		basePath = decoded
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rest, ok := strings.CutPrefix(r.URL.Path, basePath)
		if !ok || (rest != "" && !strings.HasPrefix(rest, "/")) {
			handler.ServeHTTP(w, r)
			return
		}
		clone := r.Clone(r.Context())
		clone.URL.Path = cmp.Or(rest, "/")
		clone.URL.RawPath = ""
		handler.ServeHTTP(w, clone)
	})
}

type reloadBroker struct {
	mu          sync.Mutex
	subscribers map[chan string]struct{}
}

func newReloadBroker() *reloadBroker {
	return &reloadBroker{subscribers: map[chan string]struct{}{}}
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

	ch := make(chan string, 1)
	b.mu.Lock()
	b.subscribers[ch] = struct{}{}
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		delete(b.subscribers, ch)
		b.mu.Unlock()
	}()

	ticker := time.NewTicker(20 * time.Second)
	defer ticker.Stop()

	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
			_, _ = io.WriteString(w, ": keepalive\n\n")
			flusher.Flush()
		case msg := <-ch:
			_, _ = io.WriteString(w, "data: "+msg+"\n\n")
			flusher.Flush()
		}
	}
}

func (b *reloadBroker) Reload() {
	b.mu.Lock()
	defer b.mu.Unlock()
	for ch := range b.subscribers {
		select {
		case ch <- "reload":
		default:
		}
	}
}
