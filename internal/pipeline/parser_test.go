package pipeline

import (
	"strings"
	"testing"
)

func TestParseConfigsCanonicalizesAndDeduplicates(t *testing.T) {
	body := []byte("# feed\nVLESS://id@EXAMPLE.org:443?security=tls#node one\nvless://id@example.org:443?security=tls#node two\nnot-a-config\n")
	got, err := ParseConfigs(body)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("got %d configs, want 1", len(got))
	}
	if got[0].Protocol != "vless" {
		t.Fatalf("protocol = %q", got[0].Protocol)
	}
	if strings.Contains(string(got[0].Canonical), "#") {
		t.Fatalf("fragment must not affect canonical payload: %s", got[0].Canonical)
	}
}

func TestParseConfigsRejectsUnsupportedAndMalformedContent(t *testing.T) {
	for _, body := range [][]byte{
		[]byte("plain web page"),
		[]byte("ftp://example.org:21/path"),
		[]byte("vless://id@example.org:notaport"),
		[]byte("vless://id@example.org"),
	} {
		if _, err := ParseConfigs(body); err == nil {
			t.Errorf("expected parse rejection for %q", body)
		}
	}
}

func TestParseConfigsBoundsLineLength(t *testing.T) {
	body := "vless://" + strings.Repeat("a", maxConfigLine+1)
	if _, err := ParseConfigs([]byte(body)); err == nil {
		t.Fatal("expected oversized line rejection")
	}
}
