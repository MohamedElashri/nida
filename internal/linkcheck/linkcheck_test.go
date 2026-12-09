package linkcheck

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"testing"
	"time"
)

func TestCollectAndCheck(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok":
			w.WriteHeader(http.StatusOK)
		case "/no-head":
			if r.Method == http.MethodHead {
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	links := Collect([]Source{
		{Path: "a.md", HTML: `<a href="` + server.URL + `/ok">x</a> <a href="` + server.URL + `/missing#frag">y</a>`},
		{Path: "b.md", HTML: `<a href="` + server.URL + `/missing">z</a> <a href="` + server.URL + `/no-head">w</a> <a href="/local/">l</a>`},
	})
	if len(links) != 3 || len(links[server.URL+"/missing"]) != 2 {
		t.Fatalf("unexpected links %v", links)
	}

	problems := Check(context.Background(), links, server.Client())
	if len(problems) != 1 || problems[0].URL != server.URL+"/missing" || problems[0].Message != "HTTP 404" {
		t.Fatalf("unexpected problems %+v", problems)
	}
}

func TestPublicAddress(t *testing.T) {
	for _, address := range []string{"8.8.8.8", "2606:4700:4700::1111"} {
		if !publicAddress(netip.MustParseAddr(address)) {
			t.Errorf("public address rejected: %s", address)
		}
	}
	for _, address := range []string{"127.0.0.1", "10.0.0.1", "100.64.0.1", "169.254.1.1", "::ffff:127.0.0.1", "::1", "fc00::1", "64:ff9b::1"} {
		if publicAddress(netip.MustParseAddr(address)) {
			t.Errorf("non-public address accepted: %s", address)
		}
	}
}

func TestPublicDialBoundsDNSAndFallback(t *testing.T) {
	var dnsDeadline time.Time
	var attempts []string
	resolve := func(ctx context.Context, network, host string) ([]netip.Addr, error) {
		var ok bool
		dnsDeadline, ok = ctx.Deadline()
		if !ok || dnsDeadline.After(time.Now().Add(publicDialTimeout)) {
			t.Fatalf("resolver did not receive a bounded context")
		}
		return []netip.Addr{netip.MustParseAddr("8.8.8.8"), netip.MustParseAddr("1.1.1.1")}, nil
	}
	dial := func(ctx context.Context, network, address string) (net.Conn, error) {
		attempts = append(attempts, address)
		deadline, ok := ctx.Deadline()
		if !ok || deadline.After(dnsDeadline) || (len(attempts) == 1 && !deadline.Before(dnsDeadline)) {
			t.Fatalf("attempt %d exceeded its dial budget", len(attempts))
		}
		return nil, errors.New("unavailable")
	}
	if _, err := dialPublicWith(context.Background(), "tcp", "example.com:443", resolve, dial); err == nil {
		t.Fatal("expected connection error")
	}
	if !slices.Equal(attempts, []string{"8.8.8.8:443", "1.1.1.1:443"}) {
		t.Fatalf("unexpected attempts: %v", attempts)
	}
}

func TestCollectReadsActualHTMLLinks(t *testing.T) {
	links := Collect([]Source{{Path: "sample.md", HTML: "<a href='https://example.test/real?x=1&#38;y=2#section'>Read</a>" +
		"<span data-href=\"https://example.test/note\">Note</span><!-- <a href=\"https://example.test/comment\">Sample</a> -->"}})
	if len(links) != 1 || len(links["https://example.test/real?x=1&y=2"]) != 1 {
		t.Fatalf("unexpected links: %v", links)
	}
}
