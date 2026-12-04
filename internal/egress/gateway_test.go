package egress

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"strings"
	"testing"
	"time"
)

type pipeDialer struct{}

func (pipeDialer) DialContext(context.Context, string, string) (net.Conn, error) {
	client, server := net.Pipe()
	go func() {
		defer server.Close()
		_, _ = io.Copy(server, server)
	}()
	return client, nil
}

func validGrant() Grant {
	return Grant{
		TargetIP: netip.MustParseAddr("8.8.8.8"), TargetPort: 443,
		ExpiresAt: time.Now().Add(time.Minute), MaxDuration: 5 * time.Second,
		MaxConnections: 2, MaxBytes: 1024,
	}
}

func TestIssueRejectsNonPublicAndUnboundedGrant(t *testing.T) {
	registry := NewRegistry()
	grant := validGrant()
	grant.TargetIP = netip.MustParseAddr("127.0.0.1")
	if _, err := registry.Issue(grant); !errors.Is(err, ErrInvalidGrant) {
		t.Fatalf("Issue() error = %v, want ErrInvalidGrant", err)
	}
	grant = validGrant()
	grant.MaxBytes = maxGrantBytes + 1
	if _, err := registry.Issue(grant); !errors.Is(err, ErrInvalidGrant) {
		t.Fatalf("Issue() error = %v, want ErrInvalidGrant", err)
	}
}

func TestGatewayRejectsWrongTargetAndMissingToken(t *testing.T) {
	registry := NewRegistry()
	token, err := registry.Issue(validGrant())
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(&Gateway{Registry: registry, Dialer: pipeDialer{}})
	defer server.Close()

	for _, tc := range []struct {
		name, target, authorization string
		want                        int
	}{
		{name: "missing token", target: "8.8.8.8:443", want: http.StatusUnauthorized},
		{name: "wrong pinned target", target: "1.1.1.1:443", authorization: "Bearer " + token, want: http.StatusForbidden},
		{name: "private target", target: "127.0.0.1:443", authorization: "Bearer " + token, want: http.StatusForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req, err := http.NewRequest(http.MethodConnect, server.URL, nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Host = tc.target
			req.Header.Set("Authorization", tc.authorization)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != tc.want {
				t.Fatalf("status = %d, want %d", resp.StatusCode, tc.want)
			}
		})
	}
}

func TestGatewayRelaysOnlyAuthorizedPinnedTCP(t *testing.T) {
	registry := NewRegistry()
	token, err := registry.Issue(validGrant())
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(&Gateway{Registry: registry, Dialer: pipeDialer{}})
	defer server.Close()

	address := strings.TrimPrefix(server.URL, "http://")
	conn, err := net.Dial("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_, _ = conn.Write([]byte("CONNECT 8.8.8.8:443 HTTP/1.1\r\nHost: 8.8.8.8:443\r\nAuthorization: Bearer " + token + "\r\n\r\n"))
	reader := bufio.NewReader(conn)
	line, err := reader.ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(line, "200 Connection Established") {
		t.Fatalf("CONNECT response = %q", line)
	}
	for {
		line, err = reader.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		if line == "\r\n" {
			break
		}
	}
	payload := "gateway-relay-check"
	if _, err := conn.Write([]byte(payload)); err != nil {
		t.Fatal(err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(time.Second))
	got := make([]byte, len(payload))
	if _, err := io.ReadFull(reader, got); err != nil {
		t.Fatal(err)
	}
	if string(got) != payload {
		t.Fatalf("echo = %q, want %q", got, payload)
	}
}

func TestRegistryEnforcesConnectionAndRevocation(t *testing.T) {
	registry := NewRegistry()
	grant := validGrant()
	grant.MaxConnections = 1
	token, err := registry.Issue(grant)
	if err != nil {
		t.Fatal(err)
	}
	first, err := registry.acquire(token, grant.TargetIP, grant.TargetPort)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := registry.acquire(token, grant.TargetIP, grant.TargetPort); !errors.Is(err, ErrGrantLimit) {
		t.Fatalf("second acquire error = %v, want ErrGrantLimit", err)
	}
	first.release()
	registry.Revoke(token)
	if _, err := registry.acquire(token, grant.TargetIP, grant.TargetPort); !errors.Is(err, ErrInvalidGrant) {
		t.Fatalf("acquire after revoke = %v, want ErrInvalidGrant", err)
	}
}

func TestParseTargetRequiresIPLiteralAndPort(t *testing.T) {
	for _, value := range []string{"example.com:443", "127.0.0.1:443", "8.8.8.8:0", "8.8.8.8"} {
		if _, _, err := parseTarget(value); err == nil {
			t.Errorf("parseTarget(%q) unexpectedly succeeded", value)
		}
	}
	ip, port, err := parseTarget(net.JoinHostPort("2001:4860:4860::8888", strconv.Itoa(443)))
	if err != nil || ip.String() != "2001:4860:4860::8888" || port != 443 {
		t.Fatalf("IPv6 parse = %v %d %v", ip, port, err)
	}
}

func TestGatewayCloseTerminatesActiveConnectTunnel(t *testing.T) {
	registry := NewRegistry()
	token, err := registry.Issue(validGrant())
	if err != nil {
		t.Fatal(err)
	}
	gateway := &Gateway{Registry: registry, Dialer: pipeDialer{}}
	server := httptest.NewServer(gateway)
	defer server.Close()

	address := strings.TrimPrefix(server.URL, "http://")
	conn, err := net.Dial("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_, _ = conn.Write([]byte("CONNECT 8.8.8.8:443 HTTP/1.1\r\nHost: 8.8.8.8:443\r\nAuthorization: Bearer " + token + "\r\n\r\n"))
	reader := bufio.NewReader(conn)
	line, err := reader.ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(line, "200 Connection Established") {
		t.Fatalf("CONNECT response = %q", line)
	}
	for {
		line, err = reader.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		if line == "\r\n" {
			break
		}
	}

	gateway.Close()
	_ = conn.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := reader.ReadByte(); err == nil {
		t.Fatal("expected gateway shutdown to close the CONNECT tunnel")
	}
}


func TestRegistryRevokeClosesActiveConnectTunnel(t *testing.T) {
	registry := NewRegistry()
	token, err := registry.Issue(validGrant())
	if err != nil {
		t.Fatal(err)
	}
	gateway := &Gateway{Registry: registry, Dialer: pipeDialer{}}
	server := httptest.NewServer(gateway)
	defer server.Close()
	address := strings.TrimPrefix(server.URL, "http://")
	conn, err := net.Dial("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_, _ = conn.Write([]byte("CONNECT 8.8.8.8:443 HTTP/1.1\\r\\nHost: 8.8.8.8:443\\r\\nAuthorization: Bearer " + token + "\\r\\n\\r\\n"))
	reader := bufio.NewReader(conn)
	line, err := reader.ReadString('\\n')
	if err != nil || !strings.Contains(line, "200 Connection Established") {
		t.Fatalf("CONNECT response = %q, err=%v", line, err)
	}
	for {
		line, err = reader.ReadString('\\n')
		if err != nil {
			t.Fatal(err)
		}
		if line == "\\r\\n" {
			break
		}
	}
	registry.Revoke(token)
	_ = conn.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := reader.ReadByte(); err == nil {
		t.Fatal("expected revocation to close the active CONNECT tunnel")
	}
}
