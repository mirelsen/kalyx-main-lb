package storage

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestShouldCreateBootstrapAdmin(t *testing.T) {
	if shouldCreateBootstrapAdmin(1, false) {
		t.Fatal("existing admin must block bootstrap even when the username is free")
	}
	if shouldCreateBootstrapAdmin(1, true) {
		t.Fatal("existing admin must block bootstrap when the username is taken")
	}
	if shouldCreateBootstrapAdmin(0, true) {
		t.Fatal("taken username must not be converted into an admin")
	}
	if !shouldCreateBootstrapAdmin(0, false) {
		t.Fatal("empty database should allow the bootstrap admin")
	}
}

func TestConcurrentAdminClaimAllowsOne(t *testing.T) {
	var mu sync.Mutex
	existing := 0
	var created int32
	var rejected int32
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < 40; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			mu.Lock()
			defer mu.Unlock()
			if err := errIfAdminExists(existing); err != nil {
				if !errors.Is(err, ErrAdminExists) {
					t.Errorf("unexpected error: %v", err)
				}
				atomic.AddInt32(&rejected, 1)
				return
			}
			existing++
			atomic.AddInt32(&created, 1)
		}()
	}
	close(start)
	wg.Wait()
	if created != 1 || existing != 1 || rejected != 39 {
		t.Fatalf("created=%d existing=%d rejected=%d", created, existing, rejected)
	}
}

func TestSingleAdminConstraintMapping(t *testing.T) {
	adminErr := &pgconn.PgError{Code: "23505", ConstraintName: "users_single_admin"}
	if !isSingleAdminConstraint(adminErr) {
		t.Fatal("single admin unique index was not recognized")
	}
	usernameErr := &pgconn.PgError{Code: "23505", ConstraintName: "users_username_key"}
	if isSingleAdminConstraint(usernameErr) {
		t.Fatal("username uniqueness was treated as the admin constraint")
	}
	if isSingleAdminConstraint(errors.New("23505")) {
		t.Fatal("plain error was treated as the admin constraint")
	}
}

func TestConcurrentUniqueAdminIndex(t *testing.T) {
	var mu sync.Mutex
	hasAdmin := false
	var created int32
	var rejected int32
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < 40; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			mu.Lock()
			var insertErr error
			if hasAdmin {
				insertErr = &pgconn.PgError{Code: "23505", ConstraintName: "users_single_admin"}
			} else {
				hasAdmin = true
			}
			mu.Unlock()
			if insertErr == nil {
				atomic.AddInt32(&created, 1)
				return
			}
			if !isSingleAdminConstraint(insertErr) {
				t.Errorf("unexpected insert error: %v", insertErr)
				return
			}
			atomic.AddInt32(&rejected, 1)
		}()
	}
	close(start)
	wg.Wait()
	if created != 1 || rejected != 39 || !hasAdmin {
		t.Fatalf("created=%d rejected=%d hasAdmin=%v", created, rejected, hasAdmin)
	}
}
