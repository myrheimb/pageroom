package wordpress

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"testing"
	"time"
)

func lookupTo(address string) func(context.Context, string) ([]net.IPAddr, error) {
	return func(context.Context, string) ([]net.IPAddr, error) {
		return []net.IPAddr{{IP: net.ParseIP(address)}}, nil
	}
}

func proxyAt(t *testing.T, proxy *httptest.Server) func(*http.Request) (*url.URL, error) {
	t.Helper()
	proxyURL, err := url.Parse(proxy.URL)
	if err != nil {
		t.Fatal(err)
	}
	return func(*http.Request) (*url.URL, error) { return proxyURL, nil }
}

func noProxy(*http.Request) (*url.URL, error) { return nil, nil }

func TestHTTPFetcherDownloadsThroughAProxyOnLocalhost(t *testing.T) {
	var requested []string
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requested = append(requested, r.URL.String())
		_, _ = fmt.Fprint(w, "image bytes")
	}))
	defer proxy.Close()

	fetcher := newHTTPFetcher(proxyAt(t, proxy), lookupTo("93.184.216.34"), "")
	got, err := fetcher.Get(context.Background(), "http://bakery.example/wp-content/uploads/loaf.jpg")
	if err != nil {
		t.Fatal(err)
	}

	if string(got) != "image bytes" {
		t.Errorf("got %q", got)
	}
	if want := []string{"http://bakery.example/wp-content/uploads/loaf.jpg"}; !slices.Equal(requested, want) {
		t.Errorf("proxy was asked for %v, want %v", requested, want)
	}
}

func TestHTTPFetcherRefusesAPrivateAddress(t *testing.T) {
	var hits int
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits++ }))
	defer server.Close()
	proxy := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits++ }))
	defer proxy.Close()

	tests := []struct {
		name    string
		proxy   func(*http.Request) (*url.URL, error)
		address string
	}{
		{"direct", noProxy, server.URL},
		{"direct by name", noProxy, "http://localhost:" + mustPort(t, server.URL)},
		{"through a proxy, literal address", proxyAt(t, proxy), "http://10.0.0.5/loaf.jpg"},
		{"through a proxy, name that resolves to a private address", proxyAt(t, proxy), "http://intranet.example/loaf.jpg"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fetcher := newHTTPFetcher(test.proxy, lookupTo("192.168.1.20"), "")

			_, err := fetcher.Get(context.Background(), test.address)

			if !errors.Is(err, errPrivate) {
				t.Errorf("got %v, want errPrivate", err)
			}
		})
	}
	if hits != 0 {
		t.Errorf("%d requests reached a server", hits)
	}
}

func TestHTTPFetcherRefusesAProxiedNameThatDoesNotResolve(t *testing.T) {
	var hits int
	proxy := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits++ }))
	defer proxy.Close()
	unresolvable := func(context.Context, string) ([]net.IPAddr, error) {
		return nil, errors.New("no such host")
	}

	fetcher := newHTTPFetcher(proxyAt(t, proxy), unresolvable, "")
	_, err := fetcher.Get(context.Background(), "http://intranet.corp/loaf.jpg")

	if !errors.Is(err, errPrivate) {
		t.Errorf("got %v, want errPrivate", err)
	}
	if hits != 0 {
		t.Errorf("%d requests reached the proxy", hits)
	}
}

func TestHTTPFetcherRefusesAProxiedRedirectToAPrivateAddress(t *testing.T) {
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://10.0.0.5/secret", http.StatusFound)
	}))
	defer proxy.Close()

	fetcher := newHTTPFetcher(proxyAt(t, proxy), lookupTo("93.184.216.34"), "")
	_, err := fetcher.Get(context.Background(), "http://bakery.example/loaf.jpg")

	if !errors.Is(err, errPrivate) {
		t.Errorf("got %v, want errPrivate", err)
	}
}

func mustPort(t *testing.T, serverURL string) string {
	t.Helper()
	u, err := url.Parse(serverURL)
	if err != nil {
		t.Fatal(err)
	}
	return u.Port()
}

type refusingFetcher struct{}

func (refusingFetcher) Get(_ context.Context, rawURL string) ([]byte, error) {
	return nil, fmt.Errorf("%w: %s", errPrivate, rawURL)
}

func TestImportWarnsOnceWhyDownloadsWereRefused(t *testing.T) {
	s, _ := newBakerySite(t)
	export := &Export{Title: "Bakery", Link: "http://bakery.local/", Items: []Item{
		{ID: 1, Title: "Loaves", Type: "page", Status: "publish", Slug: "loaves", Content: `<p><img src="http://bakery.local/wp-content/uploads/loaf.jpg"></p><p><img src="http://bakery.local/wp-content/uploads/roll.jpg"></p>`},
	}}

	rep, err := Import(context.Background(), export, Options{Site: s, DownloadImages: true, Fetch: refusingFetcher{}})
	if err != nil {
		t.Fatal(err)
	}

	want := []Warning{{Key: "privateAddress", Detail: "bakery.local"}}
	if !slices.Equal(rep.Warnings, want) {
		t.Errorf("warnings %+v, want %+v", rep.Warnings, want)
	}
	if len(rep.FailedImages) != 2 {
		t.Errorf("failed images %v", rep.FailedImages)
	}
}

func TestImportWarnsWhenTheHomePageCouldNotBeFetched(t *testing.T) {
	s, _ := newBakerySite(t)
	export := &Export{Title: "Bakery", Link: "https://bakery.example/"}

	rep, err := Import(context.Background(), export, Options{Site: s, DownloadImages: true, Fetch: homepageFetcher{}})
	if err != nil {
		t.Fatal(err)
	}

	want := []Warning{{Key: "homePageFetch", Detail: "bakery.example"}}
	if !slices.Equal(rep.Warnings, want) {
		t.Errorf("warnings %+v, want %+v", rep.Warnings, want)
	}
}

func TestHTTPFetcherAllowsOnlyTheAllowedHost(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, "image bytes")
	}))
	defer server.Close()
	port := mustPort(t, server.URL)

	fetcher := newHTTPFetcher(noProxy, lookupTo("127.0.0.1"), "127.0.0.1")
	got, err := fetcher.Get(context.Background(), "http://127.0.0.1:"+port+"/loaf.jpg")
	if err != nil {
		t.Fatalf("allowed host: %v", err)
	}
	if string(got) != "image bytes" {
		t.Errorf("got %q", got)
	}

	_, err = fetcher.Get(context.Background(), "http://localhost:"+port+"/loaf.jpg")
	if !errors.Is(err, errPrivate) {
		t.Errorf("second private host: got %v, want errPrivate", err)
	}
}

func TestHTTPFetcherAllowsTheAllowedHostThroughAProxy(t *testing.T) {
	var requested []string
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requested = append(requested, r.URL.String())
		_, _ = fmt.Fprint(w, "image bytes")
	}))
	defer proxy.Close()

	fetcher := newHTTPFetcher(proxyAt(t, proxy), lookupTo("192.168.1.20"), "bakery.lan")
	if _, err := fetcher.Get(context.Background(), "http://bakery.lan/loaf.jpg"); err != nil {
		t.Fatalf("allowed host: %v", err)
	}

	_, err := fetcher.Get(context.Background(), "http://intranet.lan/loaf.jpg")
	if !errors.Is(err, errPrivate) {
		t.Errorf("second private host: got %v, want errPrivate", err)
	}
	if want := []string{"http://bakery.lan/loaf.jpg"}; !slices.Equal(requested, want) {
		t.Errorf("proxy was asked for %v, want %v", requested, want)
	}
}

func TestHTTPFetcherSaysWhenAProxiedNameDoesNotResolve(t *testing.T) {
	proxy := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer proxy.Close()
	unresolvable := func(context.Context, string) ([]net.IPAddr, error) {
		return nil, errors.New("no such host")
	}

	fetcher := newHTTPFetcher(proxyAt(t, proxy), unresolvable, "")
	_, err := fetcher.Get(context.Background(), "http://gone.example/loaf.jpg")

	if !errors.Is(err, errUnresolved) {
		t.Errorf("got %v, want errUnresolved", err)
	}
	if _, err := newHTTPFetcher(proxyAt(t, proxy), lookupTo("10.0.0.5"), "").Get(context.Background(), "http://intranet.example/loaf.jpg"); errors.Is(err, errUnresolved) {
		t.Errorf("a private name is not an unresolved one: %v", err)
	}
}

func TestImportWarnsWhenAProxiedNameCanNotBeLookedUp(t *testing.T) {
	s, _ := newBakerySite(t)
	export := &Export{Title: "Bakery", Link: "http://gone.example/", Items: []Item{
		{ID: 1, Title: "Loaves", Type: "page", Status: "publish", Slug: "loaves", Content: `<p><img src="http://gone.example/wp-content/uploads/loaf.jpg"></p>`},
	}}

	rep, err := Import(context.Background(), export, Options{Site: s, DownloadImages: true, Fetch: unresolvableFetcher{}})
	if err != nil {
		t.Fatal(err)
	}

	want := []Warning{{Key: "unresolvableHost", Detail: "gone.example"}}
	if !slices.Equal(rep.Warnings, want) {
		t.Errorf("warnings %+v, want %+v", rep.Warnings, want)
	}
}

type unresolvableFetcher struct{}

func (unresolvableFetcher) Get(_ context.Context, rawURL string) ([]byte, error) {
	return nil, fmt.Errorf("%w: %s", errUnresolved, rawURL)
}

func TestLocalHost(t *testing.T) {
	unresolvable := func(context.Context, string) ([]net.IPAddr, error) {
		return nil, errors.New("no such host")
	}
	tests := []struct {
		name   string
		link   string
		lookup func(context.Context, string) ([]net.IPAddr, error)
		want   string
	}{
		{"localhost", "http://localhost:8080/", lookupTo("127.0.0.1"), "localhost"},
		{"literal LAN address", "http://192.168.1.20/blog/", unresolvable, "192.168.1.20"},
		{"name on the local network", "http://bakery.local/", lookupTo("192.168.1.20"), "bakery.local"},
		{"public name", "https://bakery.example/", lookupTo("93.184.216.34"), ""},
		{"public literal address", "http://93.184.216.34/", unresolvable, ""},
		{"name that does not resolve", "https://gone.example/", unresolvable, ""},
		{"not a web address", "bakery", lookupTo("127.0.0.1"), ""},
		{"empty", "", lookupTo("127.0.0.1"), ""},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := LocalHost(context.Background(), test.link, test.lookup); got != test.want {
				t.Errorf("got %q, want %q", got, test.want)
			}
		})
	}
}

func TestLocalHostGivesUpOnASlowLookup(t *testing.T) {
	previous := localHostTimeout
	localHostTimeout = 50 * time.Millisecond
	defer func() { localHostTimeout = previous }()
	hangs := func(ctx context.Context, _ string) ([]net.IPAddr, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}

	started := time.Now()
	got := LocalHost(context.Background(), "http://bakery.local/", hangs)

	if got != "" {
		t.Errorf("got %q, want no host", got)
	}
	if elapsed := time.Since(started); elapsed > 2*time.Second {
		t.Errorf("took %v, want it to give up at the timeout", elapsed)
	}
}
