package egress

import (
	"testing"
	"time"
)

func TestRegistryRemovesExpiredUnusedGrants(t *testing.T) {
	registry := NewRegistry()
	grant := validGrant()
	grant.ExpiresAt = time.Now().Add(10 * time.Millisecond)
	token, err := registry.Issue(grant)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond)
	if _, err := registry.acquire(token, grant.TargetIP, grant.TargetPort); err == nil {
		t.Fatal("acquire accepted an expired grant")
	}
	registry.mu.Lock()
	count := len(registry.grants)
	registry.mu.Unlock()
	if count != 0 {
		t.Fatalf("expired grant registry entries = %d, want 0", count)
	}

	grant.ExpiresAt = time.Now().Add(time.Minute)
	if _, err := registry.Issue(grant); err != nil {
		t.Fatalf("Issue after expiry cleanup: %v", err)
	}
}
