package ratelimit_test

import (
	"context"
	"database/sql"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"ngo-notification/internal/ratelimit"
	"ngo-notification/internal/testutil/mysqltest"
)

func newLimiterTest(t *testing.T) (*ratelimit.MySQLLimiter, string, *sql.DB) {
	t.Helper()
	db := mysqltest.Open(t)
	bucket := "test:" + uuid.NewString()
	t.Cleanup(func() {
		_, _ = db.Exec(`DELETE FROM rate_limits WHERE bucket = ?`, bucket)
	})
	return ratelimit.NewMySQLLimiter(db), bucket, db
}

func TestMySQLLimiter_AllowAndWindowReset(t *testing.T) {
	limiter, bucket, _ := newLimiterTest(t)
	now := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	window := time.Minute

	for i := 0; i < 2; i++ {
		allowed, _, err := limiter.Allow(context.Background(), bucket, 2, window, now)
		if err != nil {
			t.Fatalf("Allow %d: %v", i, err)
		}
		if !allowed {
			t.Fatalf("request %d should be allowed", i)
		}
	}
	allowed, retryAfter, err := limiter.Allow(context.Background(), bucket, 2, window, now)
	if err != nil {
		t.Fatalf("Allow blocked: %v", err)
	}
	if allowed {
		t.Fatal("third request should be blocked")
	}
	if retryAfter <= 0 || retryAfter > window {
		t.Fatalf("unexpected retry after: %v", retryAfter)
	}
	if count, err := limiter.Count(context.Background(), bucket, window, now); err != nil || count != 3 {
		t.Fatalf("count: %d err=%v", count, err)
	}

	allowed, _, err = limiter.Allow(context.Background(), bucket, 2, window, now.Add(2*window))
	if err != nil {
		t.Fatalf("Allow new window: %v", err)
	}
	if !allowed {
		t.Fatal("expected new window to allow request")
	}
	if count, err := limiter.Count(context.Background(), bucket, window, now.Add(2*window)); err != nil || count != 1 {
		t.Fatalf("count new window: %d err=%v", count, err)
	}
}

func TestMySQLLimiter_BucketsIndependent(t *testing.T) {
	limiter, bucketA, db := newLimiterTest(t)
	bucketB := bucketA + ":b"
	now := time.Now().UTC()
	t.Cleanup(func() {
		_, _ = db.Exec(`DELETE FROM rate_limits WHERE bucket = ?`, bucketB)
	})

	if allowed, _, err := limiter.Allow(context.Background(), bucketA, 1, time.Minute, now); err != nil || !allowed {
		t.Fatalf("bucket A first: %v %v", allowed, err)
	}
	if allowed, _, err := limiter.Allow(context.Background(), bucketA, 1, time.Minute, now); err != nil || allowed {
		t.Fatalf("bucket A second should block: %v %v", allowed, err)
	}
	if allowed, _, err := limiter.Allow(context.Background(), bucketB, 1, time.Minute, now); err != nil || !allowed {
		t.Fatalf("bucket B should allow: %v %v", allowed, err)
	}
}

func TestMySQLLimiter_ConcurrentLimit(t *testing.T) {
	limiter, bucket, _ := newLimiterTest(t)
	now := time.Now().UTC()

	const workers = 20
	var allowedCount atomic.Int64
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			allowed, _, err := limiter.Allow(context.Background(), bucket, 5, time.Minute, now)
			if err != nil {
				t.Errorf("Allow: %v", err)
				return
			}
			if allowed {
				allowedCount.Add(1)
			}
		}()
	}
	wg.Wait()
	if allowedCount.Load() != 5 {
		t.Fatalf("expected 5 allowed, got %d", allowedCount.Load())
	}
}

func TestMySQLLimiter_CountAndDisabled(t *testing.T) {
	limiter, bucket, _ := newLimiterTest(t)
	now := time.Now().UTC()

	if count, err := limiter.Count(context.Background(), bucket, time.Minute, now); err != nil || count != 0 {
		t.Fatalf("missing bucket count: %d err=%v", count, err)
	}
	if allowed, retry, err := limiter.Allow(context.Background(), bucket, 0, time.Minute, now); err != nil || !allowed || retry != 0 {
		t.Fatalf("limit 0 should allow: %v %v %v", allowed, retry, err)
	}
	if count, err := limiter.Count(context.Background(), bucket, 0, now); err != nil || count != 0 {
		t.Fatalf("window 0 count: %d err=%v", count, err)
	}
}
