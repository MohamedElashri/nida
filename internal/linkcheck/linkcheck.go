// Package linkcheck verifies external links found in rendered pages.
package linkcheck

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"

	"golang.org/x/net/html"
)

var (
	errLinkUserInfo  = errors.New("links with URL credentials cannot be checked")
	errRedirectLimit = errors.New("stopped after 10 redirects")
)

// Source is one page's rendered HTML.
type Source struct {
	Path string
	HTML string
}

// Problem is a link that could not be fetched or returned an error status.
type Problem struct {
	URL     string
	Pages   []string
	Message string
}

// Collect maps external HTTP(S) links to the sources that use them. A link
// that supplies a host without a scheme uses the site's scheme.
func Collect(sources []Source, siteScheme string) map[string][]string {
	links := map[string][]string{}
	for _, source := range sources {
		tokens := html.NewTokenizer(strings.NewReader(source.HTML))
		for kind := tokens.Next(); kind != html.ErrorToken; kind = tokens.Next() {
			if kind != html.StartTagToken && kind != html.SelfClosingTagToken {
				continue
			}
			tag := tokens.Token()
			if tag.Data != "a" && tag.Data != "area" {
				continue
			}
			for _, attr := range tag.Attr {
				if attr.Key != "href" {
					continue
				}
				href, err := url.Parse(strings.TrimSpace(attr.Val))
				if err != nil || href.Host == "" {
					break
				}
				if href.Scheme == "" {
					href.Scheme = siteScheme
				}
				if href.Scheme != "http" && href.Scheme != "https" {
					break
				}
				href.Fragment, href.RawFragment = "", ""
				key := href.String()
				if !slices.Contains(links[key], source.Path) {
					links[key] = append(links[key], source.Path)
				}
				break
			}
		}
	}
	return links
}

// Check requests every link with a few concurrent workers. It tries HEAD
// first and falls back to GET, since some servers reject HEAD.
func Check(ctx context.Context, links map[string][]string, client *http.Client) []Problem {
	if client == nil {
		client = NewClient(false)
	}
	guarded := *client
	guarded.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if req.URL.User != nil {
			return errLinkUserInfo
		}
		if client.CheckRedirect != nil {
			if err := client.CheckRedirect(req, via); err != nil {
				return err
			}
		} else if len(via) >= 10 {
			return errRedirectLimit
		}
		// Redirected servers only need the new URL, not the previous query.
		req.Header.Del("Referer")
		return nil
	}
	urls := make([]string, 0, len(links))
	for url := range links {
		urls = append(urls, url)
	}
	slices.Sort(urls)

	problems := make([]Problem, len(urls))
	var wg sync.WaitGroup
	queue := make(chan int)
	for range min(8, len(urls)) {
		wg.Go(func() {
			for i := range queue {
				if label, msg := checkLink(ctx, &guarded, urls[i]); msg != "" {
					problems[i] = Problem{URL: label, Pages: links[urls[i]], Message: msg}
				}
			}
		})
	}
	for i := range urls {
		queue <- i
	}
	close(queue)
	wg.Wait()

	return slices.DeleteFunc(problems, func(problem Problem) bool { return problem.Message == "" })
}

func checkLink(ctx context.Context, client *http.Client, link string) (label, message string) {
	target, err := url.Parse(link)
	if err != nil || target.Hostname() == "" || (target.Scheme != "http" && target.Scheme != "https") {
		return "(invalid URL)", "expected an HTTP or HTTPS link"
	}
	display := *target
	display.User = nil
	display.RawQuery, display.ForceQuery = "", false
	display.Fragment, display.RawFragment = "", ""
	if target.User != nil {
		return display.String(), errLinkUserInfo.Error()
	}
	return display.String(), probe(ctx, client, target.String())
}

func probe(ctx context.Context, client *http.Client, url string) string {
	status, err := request(ctx, client, http.MethodHead, url)
	if err != nil || status == http.StatusMethodNotAllowed || status == http.StatusForbidden || status == http.StatusNotImplemented {
		if ctx.Err() == nil && !errors.Is(err, errLinkUserInfo) && !errors.Is(err, errRedirectLimit) {
			status, err = request(ctx, client, http.MethodGet, url)
		}
	}
	if err != nil {
		// net/http errors can carry the full URL or a redirect Location.
		var networkErr net.Error
		switch {
		case errors.Is(err, errLinkUserInfo):
			return errLinkUserInfo.Error()
		case errors.Is(err, errRedirectLimit):
			return errRedirectLimit.Error()
		case errors.Is(err, context.Canceled):
			return "request canceled"
		case errors.As(err, &networkErr) && networkErr.Timeout():
			return "request timed out"
		default:
			return "network request failed"
		}
	}
	if status >= 400 {
		return fmt.Sprintf("HTTP %d", status)
	}
	return ""
}

func request(ctx context.Context, client *http.Client, method, url string) (int, error) {
	req, err := http.NewRequestWithContext(ctx, method, url, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("User-Agent", "nida-linkcheck (+https://github.com/MohamedElashri/nida)")
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	_ = resp.Body.Close()
	return resp.StatusCode, nil
}
