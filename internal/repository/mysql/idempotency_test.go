package mysql_test

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	mysqlrepo "ngo-notification/internal/repository/mysql"
	"ngo-notification/internal/testutil/mysqltest"
)

func TestIdempotencyRepo_ClaimCompleteReplay(t *testing.T) {
	db := mysqltest.Open(t)
	repo := mysqlrepo.NewIdempotencyRepo(db)
	tenant := mysqltest.CreateTenant(t, db, true)
	expiresAt := time.Now().UTC().Add(time.Hour)
	key := "key-1"
	hash := "hash-1"

	rec, claimed, err := repo.Claim(context.Background(), tenant.ID, key, hash, expiresAt)
	if err != nil {
		t.Fatalf("Claim: %v", err)
	}
	if !claimed || rec.Status != "in_progress" || rec.RequestHash != hash {
		t.Fatalf("unexpected claim: %+v claimed=%v", rec, claimed)
	}

	rec, claimed, err = repo.Claim(context.Background(), tenant.ID, key, hash, expiresAt)
	if err != nil {
		t.Fatalf("second Claim: %v", err)
	}
	if claimed || rec.Status != "in_progress" {
		t.Fatalf("unexpected second claim: %+v claimed=%v", rec, claimed)
	}

	if err := repo.Complete(context.Background(), tenant.ID, key, "outbox-1", []byte(`{"inbox_id":"msg-1"}`)); err != nil {
		t.Fatalf("Complete: %v", err)
	}

	rec, claimed, err = repo.Claim(context.Background(), tenant.ID, key, hash, expiresAt)
	if err != nil {
		t.Fatalf("third Claim: %v", err)
	}
	var response map[string]string
	if err := json.Unmarshal(rec.ResponseJSON, &response); err != nil {
		t.Fatalf("unmarshal response: %v (%s)", err, rec.ResponseJSON)
	}
	if claimed || rec.Status != "completed" || rec.OutboxID != "outbox-1" || response["inbox_id"] != "msg-1" {
		t.Fatalf("unexpected completed record: %+v claimed=%v response=%+v", rec, claimed, response)
	}
}

func TestIdempotencyRepo_DifferentHashReturnsExisting(t *testing.T) {
	db := mysqltest.Open(t)
	repo := mysqlrepo.NewIdempotencyRepo(db)
	tenant := mysqltest.CreateTenant(t, db, true)
	expiresAt := time.Now().UTC().Add(time.Hour)

	if _, claimed, err := repo.Claim(context.Background(), tenant.ID, "key-1", "hash-a", expiresAt); err != nil || !claimed {
		t.Fatalf("Claim: %v claimed=%v", err, claimed)
	}
	rec, claimed, err := repo.Claim(context.Background(), tenant.ID, "key-1", "hash-b", expiresAt)
	if err != nil {
		t.Fatalf("second Claim: %v", err)
	}
	if claimed || rec.RequestHash != "hash-a" {
		t.Fatalf("expected existing hash-a, got %+v claimed=%v", rec, claimed)
	}
}

func TestIdempotencyRepo_ConcurrentClaim(t *testing.T) {
	db := mysqltest.Open(t)
	repo := mysqlrepo.NewIdempotencyRepo(db)
	tenant := mysqltest.CreateTenant(t, db, true)
	expiresAt := time.Now().UTC().Add(time.Hour)

	const workers = 8
	start := make(chan struct{})
	results := make(chan bool, workers)
	errs := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, claimed, err := repo.Claim(context.Background(), tenant.ID, "key-concurrent", "hash", expiresAt)
			if err != nil {
				errs <- err
				return
			}
			results <- claimed
		}()
	}
	close(start)
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		t.Fatalf("Claim: %v", err)
	}

	claimedCount := 0
	for claimed := range results {
		if claimed {
			claimedCount++
		}
	}
	if claimedCount != 1 {
		t.Fatalf("expected exactly one claim, got %d", claimedCount)
	}
}

func TestIdempotencyRepo_ExpiredReclaim(t *testing.T) {
	db := mysqltest.Open(t)
	repo := mysqlrepo.NewIdempotencyRepo(db)
	tenant := mysqltest.CreateTenant(t, db, true)

	expiredAt := time.Now().UTC().Add(-time.Minute)
	if _, claimed, err := repo.Claim(context.Background(), tenant.ID, "key-expired", "hash-old", expiredAt); err != nil || !claimed {
		t.Fatalf("first Claim: %v claimed=%v", err, claimed)
	}

	newExpiry := time.Now().UTC().Add(time.Hour)
	rec, claimed, err := repo.Claim(context.Background(), tenant.ID, "key-expired", "hash-new", newExpiry)
	if err != nil {
		t.Fatalf("reclaim: %v", err)
	}
	if !claimed || rec.RequestHash != "hash-new" {
		t.Fatalf("expected reclaim with new hash, got %+v claimed=%v", rec, claimed)
	}
}

func TestIdempotencyRepo_ReleaseAndDeleteExpired(t *testing.T) {
	db := mysqltest.Open(t)
	repo := mysqlrepo.NewIdempotencyRepo(db)
	tenant := mysqltest.CreateTenant(t, db, true)
	expiresAt := time.Now().UTC().Add(time.Hour)

	if _, claimed, err := repo.Claim(context.Background(), tenant.ID, "key-release", "hash", expiresAt); err != nil || !claimed {
		t.Fatalf("Claim: %v claimed=%v", err, claimed)
	}
	if err := repo.Release(context.Background(), tenant.ID, "key-release"); err != nil {
		t.Fatalf("Release: %v", err)
	}
	if _, claimed, err := repo.Claim(context.Background(), tenant.ID, "key-release", "hash", expiresAt); err != nil || !claimed {
		t.Fatalf("Claim after release: %v claimed=%v", err, claimed)
	}

	if err := repo.Complete(context.Background(), tenant.ID, "key-release", "", nil); err != nil {
		t.Fatalf("Complete: %v", err)
	}
	deleted, err := repo.DeleteExpired(context.Background(), time.Now().UTC().Add(2*time.Hour), 100)
	if err != nil {
		t.Fatalf("DeleteExpired: %v", err)
	}
	if deleted < 1 {
		t.Fatalf("expected at least 1 deleted row, got %d", deleted)
	}
}
