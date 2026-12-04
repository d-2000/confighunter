package configmanager

import "testing"

func TestNormalizeTags(t *testing.T) {
	got, err := NormalizeTags([]string{"  Speed ", "speed", "IRAN-vps", "stable_1"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0] != "speed" || got[1] != "iran-vps" || got[2] != "stable_1" {
		t.Fatalf("unexpected normalized tags: %#v", got)
	}
}

func TestNormalizeTagsRejectsUnsafeValues(t *testing.T) {
	for _, tags := range [][]string{{""}, {"tag with spaces"}, {"bad/tag"}, {string(make([]byte, 33))}} {
		if _, err := NormalizeTags(tags); err == nil {
			t.Errorf("expected invalid tags to be rejected: %#v", tags)
		}
	}
}

func TestManagedConfigStatusDoesNotAllowManualVerification(t *testing.T) {
	for _, status := range []string{"candidate", "disabled", "rejected"} {
		if !validManagedConfigStatus(status) {
			t.Errorf("manager status %q was rejected", status)
		}
	}
	for _, status := range []string{"new", "verified", "stale", "public"} {
		if validManagedConfigStatus(status) {
			t.Errorf("system-controlled status %q was accepted for manual editing", status)
		}
	}
}
