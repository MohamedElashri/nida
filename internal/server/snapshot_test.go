package server

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/MohamedElashri/nida/internal/config"
	"github.com/MohamedElashri/nida/internal/output"
)

func TestPreviewReadsCompleteGenerationsDuringPublication(t *testing.T) {
	handler, publish := publicationPreview(t)
	ctx, cancel := context.WithCancel(t.Context())
	var readers sync.WaitGroup
	failures := make(chan error, 4)
	for range cap(failures) {
		readers.Go(func() {
			for ctx.Err() == nil {
				resp := httptest.NewRecorder()
				handler.ServeHTTP(resp, httptest.NewRequestWithContext(ctx, http.MethodGet, "/", nil))
				if ctx.Err() == nil && (resp.Code != http.StatusOK ||
					!strings.HasPrefix(resp.Body.String(), "<body>Generation ") ||
					!strings.HasSuffix(resp.Body.String(), "</body>")) {
					failures <- fmt.Errorf("preview during publication returned %d and %q", resp.Code, resp.Body)
					return
				}
			}
		})
	}
	defer func() {
		cancel()
		readers.Wait()
	}()
	for i := 1; i <= 20; i++ {
		if err := publish(fmt.Sprint(i)); err != nil {
			t.Fatal(err)
		}
		select {
		case err := <-failures:
			t.Fatal(err)
		default:
		}
	}
	cancel()
	readers.Wait()
	select {
	case err := <-failures:
		t.Fatal(err)
	default:
	}
}

func TestPreviewReleasesSnapshotWhileStreaming(t *testing.T) {
	handler, publish := publicationPreview(t)
	resp := &pausedPreviewResponse{
		ResponseRecorder: httptest.NewRecorder(),
		started:          make(chan struct{}),
		resume:           make(chan struct{}),
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		handler.ServeHTTP(resp, httptest.NewRequest(http.MethodGet, "/asset.txt", nil))
	}()
	resume := sync.OnceFunc(func() { close(resp.resume) })
	defer func() {
		resume()
		<-done
	}()
	select {
	case <-resp.started:
	case <-time.After(5 * time.Second):
		t.Fatal("preview did not begin streaming")
	}

	published := make(chan error, 1)
	go func() { published <- publish("next") }()
	select {
	case err := <-published:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("publishing waited for the preview client")
	}
	resume()
	<-done
	if resp.Code != http.StatusOK || resp.Body.String() != "initial" {
		t.Fatalf("streamed snapshot returned %d and %q", resp.Code, resp.Body)
	}
}

func publicationPreview(t *testing.T) (http.Handler, func(string) error) {
	t.Helper()
	root := t.TempDir()
	cfg := config.DefaultSiteConfig()
	cfg.BaseURL = "https://example.test/"
	outputDir := filepath.Join(root, cfg.OutputDir)
	value := output.PreviewMarker(root, cfg)
	var marker atomic.Pointer[string]
	marker.Store(&value)
	broker := newReloadBroker()
	handler, err := fileHandlerWithBasePath(root, outputDir, "", true, broker, &marker)
	if err != nil {
		t.Fatal(err)
	}
	publish := func(generation string) error {
		// Change the marker on every publication as a config rebuild can.
		cfg.Drafts = !cfg.Drafts
		return output.PublishWithNotification(root, cfg, "", func(plan *output.Plan, _ string) error {
			body := "<body>Generation " + generation + "</body>"
			if err := plan.Emit("index.html", "page", strings.NewReader(body)); err != nil {
				return err
			}
			return plan.Emit("asset.txt", "asset", strings.NewReader(generation))
		}, func(value string) {
			marker.Store(&value)
			broker.Reload()
		})
	}
	if err := publish("initial"); err != nil {
		t.Fatal(err)
	}
	return handler, publish
}

type pausedPreviewResponse struct {
	*httptest.ResponseRecorder
	started chan struct{}
	resume  chan struct{}
	once    sync.Once
}

func (w *pausedPreviewResponse) Write(body []byte) (int, error) {
	w.once.Do(func() {
		close(w.started)
		<-w.resume
	})
	return w.ResponseRecorder.Write(body)
}
