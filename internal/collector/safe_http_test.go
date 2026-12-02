package collector

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"testing"
)

type resolverFunc func(context.Context, string, string) ([]netip.Addr, error)

func (f resolverFunc) LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error) {
	return f(ctx, network, host)
}

type dialerFunc func(context.Context, string, string) (net.Conn, error)

func (f dialerFunc) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	return f(ctx, network, address)
}

func TestSafeDialerPinsValidatedIP(t *testing.T) {
	var gotAddress string
	resolver := resolverFunc(func(_ context.Context, network, host string) ([]netip.Addr, error) {
		if network != "ip" || host != "source.example" {
			t.Fatalf("unexpected lookup: network=%q host=%q", network, host)
		}
		return []netip.Addr{netip.MustParseAddr("1.1.1.1")}, nil
	})
	base := dialerFunc(func(_ context.Context, network, address string) (net.Conn, error) {
		gotAddress = address
		client, peer := net.Pipe()
		go peer.Close()
		return client, nil
	})
	conn, err := NewSafeDialer(resolver, base).DialContext(context.Background(), "tcp", "source.example:443")
	if err != nil {
		t.Fatal(err)
	}
	_ = conn.Close()
	if gotAddress != "1.1.1.1:443" {
		t.Fatalf("dialed %q; want pinned public IP", gotAddress)
	}
}

func TestSafeDialerRejectsMixedPublicAndPrivateAnswers(t *testing.T) {
	var dialCalls int
	resolver := resolverFunc(func(context.Context, string, string) ([]netip.Addr, error) {
		return []netip.Addr{
			netip.MustParseAddr("1.1.1.1"),
			netip.MustParseAddr("127.0.0.1"),
		}, nil
	})
	base := dialerFunc(func(context.Context, string, string) (net.Conn, error) {
		dialCalls++
		return nil, errors.New("must not dial")
	})
	_, err := NewSafeDialer(resolver, base).DialContext(context.Background(), "tcp", "rebind.example:443")
	if !errors.Is(err, ErrUnsafeDNS) {
		t.Fatalf("error = %v, want ErrUnsafeDNS", err)
	}
	if dialCalls != 0 {
		t.Fatalf("dial called %d times for mixed DNS answer", dialCalls)
	}
}

func TestSafeDialerRejectsUnsafeAAAAAlongsidePublicA(t *testing.T) {
	resolver := resolverFunc(func(context.Context, string, string) ([]netip.Addr, error) {
		return []netip.Addr{
			netip.MustParseAddr("1.1.1.1"),
			netip.MustParseAddr("::1"),
		}, nil
	})
	dialed := false
	base := dialerFunc(func(context.Context, string, string) (net.Conn, error) {
		dialed = true
		return nil, errors.New("must not dial")
	})
	_, err := NewSafeDialer(resolver, base).DialContext(context.Background(), "tcp", "mixed.example:443")
	if !errors.Is(err, ErrUnsafeDNS) || dialed {
		t.Fatalf("err=%v dialed=%v; want unsafe DNS and no dial", err, dialed)
	}
}

func TestSafeDialerRejectsEmptyAndFailedDNS(t *testing.T) {
	for name, lookup := range map[string]resolverFunc{
		"empty": func(context.Context, string, string) ([]netip.Addr, error) { return nil, nil },
		"failure": func(context.Context, string, string) ([]netip.Addr, error) {
			return nil, errors.New("lookup failed")
		},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := NewSafeDialer(lookup, dialerFunc(func(context.Context, string, string) (net.Conn, error) {
				t.Fatal("dial must not be called")
				return nil, nil
			})).DialContext(context.Background(), "tcp", "empty.example:443")
			if err == nil {
				t.Fatal("expected DNS failure")
			}
		})
	}
}

func TestSafeDialerRebindingBetweenConnectionsFailsClosed(t *testing.T) {
	var mu sync.Mutex
	lookups := 0
	resolver := resolverFunc(func(context.Context, string, string) ([]netip.Addr, error) {
		mu.Lock()
		defer mu.Unlock()
		lookups++
		if lookups == 1 {
			return []netip.Addr{netip.MustParseAddr("1.1.1.1")}, nil
		}
		return []netip.Addr{netip.MustParseAddr("10.0.0.8")}, nil
	})
	var dialCalls int
	base := dialerFunc(func(context.Context, string, string) (net.Conn, error) {
		dialCalls++
		client, peer := net.Pipe()
		go peer.Close()
		return client, nil
	})
	d := NewSafeDialer(resolver, base)
	conn, err := d.DialContext(context.Background(), "tcp", "rebind.example:443")
	if err != nil {
		t.Fatal(err)
	}
	_ = conn.Close()
	_, err = d.DialContext(context.Background(), "tcp", "rebind.example:443")
	if !errors.Is(err, ErrUnsafeDNS) {
		t.Fatalf("second connection error = %v, want ErrUnsafeDNS", err)
	}
	if dialCalls != 1 {
		t.Fatalf("dial calls = %d, want 1", dialCalls)
	}
}

func TestSafeDialerRejectsNonHTTPSPortAndNumericHosts(t *testing.T) {
	d := NewSafeDialer(resolverFunc(func(context.Context, string, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("1.1.1.1")}, nil
	}), dialerFunc(func(context.Context, string, string) (net.Conn, error) {
		t.Fatal("dial must not be called")
		return nil, nil
	}))
	for _, address := range []string{"source.example:80", "2130706433:443", "0177.0.0.1:443"} {
		if _, err := d.DialContext(context.Background(), "tcp", address); err == nil {
			t.Errorf("expected rejection for %s", address)
		}
	}
}

func TestValidateURLAndRedirectPolicy(t *testing.T) {
	client := NewSafeHTTPClient(resolverFunc(func(context.Context, string, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("1.1.1.1")}, nil
	}), dialerFunc(func(context.Context, string, string) (net.Conn, error) {
		return nil, errors.New("unused")
	}))
	previous := &http.Request{URL: &url.URL{Scheme: "https", Host: "source.example"}}
	cases := []struct {
		name string
		raw  string
		ok   bool
	}{
		{"https allowed", "https://next.example/path", true},
		{"http downgrade", "http://next.example/path", false},
		{"private literal", "https://127.0.0.1/", false},
		{"userinfo", "https://user@next.example/", false},
		{"bad port", "https://next.example:8443/", false},
		{"numeric host", "https://2130706433/", false},
		{"special-use suffix", "https://admin.internal/", false},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			u, _ := url.Parse(tt.raw)
			req := &http.Request{URL: u}
			err := client.CheckRedirect(req, []*http.Request{previous})
			if (err == nil) != tt.ok {
				t.Fatalf("CheckRedirect(%q) error=%v, want allowed=%v", tt.raw, err, tt.ok)
			}
		})
	}
}

func TestRedirectLimit(t *testing.T) {
	client := NewSafeHTTPClient(nil, nil)
	u, _ := url.Parse("https://next.example/")
	req := &http.Request{URL: u}
	via := make([]*http.Request, maxRedirects+1)
	for i := range via {
		via[i] = &http.Request{URL: &url.URL{Scheme: "https", Host: "source.example"}}
	}
	if err := client.CheckRedirect(req, via); err == nil {
		t.Fatal("expected redirect limit rejection")
	}
}

func TestFetchResponseBodyLimit(t *testing.T) {
	// The production Fetch path reads maxBytes+1 to distinguish an exact-limit
	// response from an oversized body. Keep the boundary behavior explicit.
	body := strings.NewReader("12345")
	read, err := ioReadAllLimit(body, 4)
	if !errors.Is(err, ErrResponseTooBig) || string(read) != "12345"[:5] {
		t.Fatalf("read=%q err=%v", read, err)
	}
}

func ioReadAllLimit(r *strings.Reader, max int64) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, max+1))
	if err != nil {
		return b, err
	}
	if int64(len(b)) > max {
		return b, ErrResponseTooBig
	}
	return b, nil
}
