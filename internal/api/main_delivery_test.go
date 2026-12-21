package api

import (
	"testing"
	"time"

	"kalyx/internal/storage"
)

func TestIsMainDeliveryNodeByNameAndMetadata(t *testing.T) {
	if !isMainDeliveryNode(storage.LBNode{ID: 1, Name: "MAIN"}) {
		t.Fatal("MAIN name should be treated as main delivery")
	}
	if !isMainDeliveryNode(storage.LBNode{ID: 2, Name: "panel", Metadata: `{"is_main_delivery":true}`}) {
		t.Fatal("metadata flag should mark main delivery")
	}
	if isMainDeliveryNode(storage.LBNode{ID: 3, Name: "UK-EXTOSY", Metadata: `{"public_domain":"uk.example"}`}) {
		t.Fatal("regular LB should not be main delivery")
	}
}

func TestMainDeliveryNodeDoesNotAcceptHostCompose(t *testing.T) {
	node := storage.LBNode{
		ID:              1,
		Name:            "MAIN",
		Status:          "ONLINE",
		LastHeartbeatAt: time.Now().UTC().Format(time.RFC3339),
		Metadata:        `{"is_main_delivery":true}`,
	}
	if lbNodeAcceptsHostCompose(node) {
		t.Fatal("MAIN delivery must not receive remote LB compose")
	}
}

func TestDefaultStreamNodesForMainKeepsExplicitNodes(t *testing.T) {
	s := &Server{}
	in := []storage.StreamNode{{NodeID: 9, Role: "primary", IsEnabled: true}}
	got := s.defaultStreamNodesForMain(nil, in)
	if len(got) != 1 || got[0].NodeID != 9 {
		t.Fatalf("explicit nodes changed: %+v", got)
	}
}
