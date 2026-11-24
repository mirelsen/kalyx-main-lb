package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestTelegramRetryable(t *testing.T) {
	if telegramRetryable(context.Canceled, 0) {
		t.Fatal("canceled requests must not retry")
	}
	if !telegramRetryable(errors.New("timeout"), 0) {
		t.Fatal("transport errors should retry")
	}
	if !telegramRetryable(nil, http.StatusBadGateway) {
		t.Fatal("502 should retry")
	}
	if telegramRetryable(nil, http.StatusForbidden) {
		t.Fatal("403 must not retry")
	}
}

func TestTelegramSendMessageRetriesOnce(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := hits.Add(1)
		body, _ := io.ReadAll(r.Body)
		if len(body) == 0 {
			t.Errorf("empty body on attempt %d", n)
		}
		if n == 1 {
			hj, ok := w.(http.Hijacker)
			if !ok {
				t.Fatal("hijack unsupported")
			}
			conn, _, err := hj.Hijack()
			if err != nil {
				t.Fatal(err)
			}
			_ = conn.Close()
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	previous := telegramAPIBase
	telegramAPIBase = srv.URL
	t.Cleanup(func() { telegramAPIBase = previous })

	sender := &httpTelegramSender{client: srv.Client()}
	if err := sender.SendMessage(context.Background(), "token", 1, "Kalyx code: 000000"); err != nil {
		t.Fatalf("retry should succeed: %v", err)
	}
	if hits.Load() != 2 {
		t.Fatalf("hits=%d want 2", hits.Load())
	}
}

func TestTelegramSendMessageDoesNotRetryForbidden(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"ok":false}`))
	}))
	defer srv.Close()

	previous := telegramAPIBase
	telegramAPIBase = srv.URL
	t.Cleanup(func() { telegramAPIBase = previous })

	sender := &httpTelegramSender{client: srv.Client()}
	if err := sender.SendMessage(context.Background(), "token", 1, "Kalyx code: 000000"); err == nil {
		t.Fatal("expected send failure")
	}
	if hits.Load() != 1 {
		t.Fatalf("hits=%d want 1", hits.Load())
	}
}
