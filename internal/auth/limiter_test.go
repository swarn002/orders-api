package auth

import (
	"fmt"
	"testing"
	"time"
)

func TestLoginLimiterBlocksAfterMaxFailures(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	limiter := NewLoginLimiter(3, 10*time.Minute)
	limiter.now = func() time.Time { return now }

	key := "127.0.0.1|viewer@example.test"
	for i := 0; i < 3; i++ {
		if allowed, _ := limiter.Allow(key); !allowed {
			t.Fatalf("attempt %d blocked too early", i+1)
		}
		limiter.RecordFailure(key)
	}

	allowed, retryAfter := limiter.Allow(key)
	if allowed {
		t.Fatal("fourth attempt should be blocked")
	}
	if retryAfter != 10*time.Minute {
		t.Fatalf("retryAfter = %v, want 10m", retryAfter)
	}

	// Other accounts or clients are unaffected.
	other := "127.0.0.1|admin@example.test"
	if allowed, _ := limiter.Allow(other); !allowed {
		t.Fatal("a different key should not be blocked")
	}

	now = now.Add(10*time.Minute + time.Second)
	if allowed, _ := limiter.Allow(key); !allowed {
		t.Fatal("key should be allowed again after the window expires")
	}
	if allowed, _ := limiter.Allow(key); !allowed {
		t.Fatal("expired entry should be discarded")
	}
}

func TestLoginLimiterResetAndExpiry(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	limiter := NewLoginLimiter(2, time.Minute)
	limiter.now = func() time.Time { return now }

	key := "key"
	limiter.RecordFailure(key)
	limiter.RecordFailure(key)
	if allowed, _ := limiter.Allow(key); allowed {
		t.Fatal("key should be blocked after two failures")
	}

	limiter.Reset(key)
	if allowed, _ := limiter.Allow(key); !allowed {
		t.Fatal("key should be allowed after Reset")
	}

	// A failure in a new window replaces the stale record rather than extending it.
	limiter.RecordFailure(key)
	now = now.Add(2 * time.Minute)
	limiter.RecordFailure(key)
	allowed, retryAfter := limiter.Allow(key)
	if !allowed {
		t.Fatal("one failure in a new window must not block")
	}
	if retryAfter != 0 {
		t.Fatalf("retryAfter = %v, want 0", retryAfter)
	}
}

func TestLoginLimiterPrunesStaleEntries(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	limiter := NewLoginLimiter(1, time.Minute)
	limiter.now = func() time.Time { return now }

	for i := 0; i < 1100; i++ {
		limiter.RecordFailure(fmt.Sprintf("old-%d", i))
	}
	now = now.Add(2 * time.Minute)
	limiter.RecordFailure("new")

	if _, ok := limiter.entries["old-0"]; ok {
		t.Fatal("stale entries should have been pruned")
	}
	if _, ok := limiter.entries["new"]; !ok {
		t.Fatal("new entry should be present")
	}
}
