package api

import (
	"fmt"
	"testing"
	"time"

	"kalyx/internal/storage"
)

func TestIsTransientSSHError(t *testing.T) {
	if isTransientSSHError(nil) {
		t.Fatal("nil should not be transient")
	}
	if !isTransientSSHError(fmt.Errorf("Connection reset by 45.132.182.97 port 22")) {
		t.Fatal("connection reset should be transient")
	}
	if !isTransientSSHError(fmt.Errorf("kex_exchange_identification: read: Connection reset by peer")) {
		t.Fatal("kex reset should be transient")
	}
	if isTransientSSHError(fmt.Errorf("Permission denied (publickey,password)")) {
		t.Fatal("permission denied is not transient")
	}
}

func TestLBHeartbeatStale(t *testing.T) {
	fresh := storage.LBNode{LastHeartbeatAt: time.Now().UTC().Format(time.RFC3339)}
	if lbHeartbeatStale(fresh, 90*time.Second) {
		t.Fatal("fresh heartbeat should not be stale")
	}
	old := storage.LBNode{LastHeartbeatAt: time.Now().UTC().Add(-10 * time.Minute).Format("2006-01-02T15:04:05Z")}
	if !lbHeartbeatStale(old, 90*time.Second) {
		t.Fatal("old heartbeat should be stale")
	}
	if !lbHeartbeatStale(storage.LBNode{}, 90*time.Second) {
		t.Fatal("missing heartbeat should be stale")
	}
}

func TestHostComposeSkippedWhileLBIsProvisioning(t *testing.T) {
	offline := storage.LBNode{
		ID:              11,
		Status:          "OFFLINE",
		LastHeartbeatAt: time.Now().UTC().Format(time.RFC3339),
	}
	if lbNodeAcceptsHostCompose(offline) {
		t.Fatal("provisioning/offline nodes must not get docker compose from MAIN")
	}
	online := storage.LBNode{
		ID:              11,
		Status:          "ONLINE",
		LastHeartbeatAt: time.Now().UTC().Format(time.RFC3339),
	}
	if !lbNodeAcceptsHostCompose(online) {
		t.Fatal("online nodes with a fresh heartbeat should accept compose")
	}
}
