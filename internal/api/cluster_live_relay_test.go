package api

import (
	"context"
	"strings"
	"testing"

	"kalyx/internal/config"
	"kalyx/internal/storage"
)

func TestSourceLBIDFromRelayURL(t *testing.T) {
	raw := "https://zet10.k2026.eu/cluster-live/735/index.m3u8?internal_token=secret&k_source_lb_id=12"
	if got := sourceLBIDFromRelayURL(raw); got != 12 {
		t.Fatalf("source lb id=%d", got)
	}
	if got := sourceLBIDFromRelayURL("https://zet10.k2026.eu/cluster-live/735/index.m3u8"); got != 0 {
		t.Fatalf("missing marker id=%d", got)
	}
}

func TestPickSourceLBNodeIDPrefersPrimary(t *testing.T) {
	nodes := []storage.StreamNode{
		{NodeID: 14, Role: "backup", IsEnabled: true},
		{NodeID: 12, Role: "primary", IsEnabled: true},
		{NodeID: 4, Role: "backup", IsEnabled: true},
	}
	if got := pickSourceLBNodeID(nodes, 14); got != 12 {
		t.Fatalf("source lb=%d", got)
	}
}

func TestLBRelayHostPrefersPublicDomain(t *testing.T) {
	host := lbRelayHost(storage.LBNode{
		PublicIP: "95.133.247.158",
		Metadata: `{"public_domain":"ZET10.k2026.eu"}`,
	})
	if host != "zet10.k2026.eu" {
		t.Fatalf("host=%q", host)
	}
}

func TestResolveDynamicRelaySourceURLUsesCachedHost(t *testing.T) {
	s := &Server{cfg: config.Config{InternalAPIToken: "tok"}}
	raw := "https://{lb_host}/cluster-live/{stream_id}/index.m3u8?internal_token={internal_token}&k_source_lb_id=12"
	got := s.resolveDynamicRelaySourceURLWithHosts(context.Background(), raw, 735, map[int64]string{12: "zet10.k2026.eu"})
	if strings.Contains(got, "k_source_lb_id") {
		t.Fatalf("marker leaked: %s", got)
	}
	if !strings.Contains(got, "https://zet10.k2026.eu/cluster-live/735/index.m3u8") {
		t.Fatalf("resolved=%s", got)
	}
	if !strings.Contains(got, "internal_token=tok") {
		t.Fatalf("token missing: %s", got)
	}
}

func TestRewriteClusterLiveHostFromMarker(t *testing.T) {
	raw := "https://old-zet.example/cluster-live/735/index.m3u8?internal_token=tok&k_source_lb_id=12"
	marker := sourceLBIDFromRelayURL(raw)
	resolved := (&Server{cfg: config.Config{InternalAPIToken: "tok"}}).resolveDynamicRelaySourceURLWithHosts(context.Background(), raw, 735, map[int64]string{12: "zet10.k2026.eu"})
	if marker != 12 {
		t.Fatalf("marker=%d", marker)
	}
	got := rewriteURLHost(resolved, "zet10.k2026.eu")
	if !strings.HasPrefix(got, "https://zet10.k2026.eu/cluster-live/735/") {
		t.Fatalf("rewritten=%s", got)
	}
}
