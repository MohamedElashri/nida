package cli

import (
	"bytes"
	"context"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MohamedElashri/nida/internal/output"
)

func TestServeKeepsEditPendingDuringPublicationContention(t *testing.T) {
	root := t.TempDir()
	stderr := new(bytes.Buffer)
	if code := run(io.Discard, stderr, []string{"init", root}); code != 0 {
		t.Fatalf("init failed: %s", stderr)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	opts := commandOptions{siteRoot: root, port: port}
	cfg, configPath, err := loadCommandConfig(opts)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	lines := make(chan string, 16)
	done := make(chan struct{})
	var result int
	go func() {
		defer close(done)
		result = serve(ctx, serveLog{ctx, lines}, stderr, opts)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
		if result != 0 {
			t.Errorf("serve exited %d: %s", result, stderr)
		}
	})
	waitForLog := func(fragment string) {
		t.Helper()
		for {
			select {
			case line := <-lines:
				if strings.Contains(line, fragment) {
					return
				}
			case <-done:
				t.Fatalf("serve stopped before logging %q: %s", fragment, stderr)
			case <-ctx.Done():
				t.Fatalf("serve did not log %q", fragment)
			}
		}
	}
	waitForLog("listening")

	holding, release := make(chan struct{}), make(chan struct{})
	published := make(chan error, 1)
	go func() {
		published <- output.Publish(root, cfg, configPath, func(plan *output.Plan, _ string) error {
			close(holding)
			select {
			case <-release:
				return plan.Emit("index.html", "older site", strings.NewReader("Older site"))
			case <-ctx.Done():
				return ctx.Err()
			}
		})
	}()
	select {
	case <-holding:
	case err := <-published:
		t.Fatalf("public build did not acquire the lock: %v", err)
	case <-ctx.Done():
		t.Fatal("public build did not acquire the lock")
	}
	post := filepath.Join(root, "content", "notice.md")
	if err := os.WriteFile(post, []byte("+++\ntitle = \"A new post\"\n+++\nThis edit must appear.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	waitForLog("waiting for active publication")
	close(release)
	if err := <-published; err != nil {
		t.Fatal(err)
	}
	waitForLog("rebuild complete")
	page := filepath.Join(root, cfg.OutputDir, "notice", "index.html")
	if html, err := os.ReadFile(page); err != nil || !strings.Contains(string(html), "This edit must appear.") {
		t.Fatalf("latest edit was not published: %q, %v", html, err)
	}
}

type serveLog struct {
	ctx   context.Context
	lines chan<- string
}

func (log serveLog) Write(p []byte) (int, error) {
	select {
	case log.lines <- string(p):
	case <-log.ctx.Done():
	}
	return len(p), nil
}
