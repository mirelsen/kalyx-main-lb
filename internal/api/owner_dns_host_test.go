package api

import (
	"testing"

	"kalyx/internal/storage"
)

func TestPickOwnerAssignedDNSHostUsesAssignedEvenIfDisabled(t *testing.T) {
	owner := int64(10)
	entries := []storage.DNSEntry{
		{ID: 1, Hostname: "kalyx-panel.com", State: "DISABLED"},
		{ID: 3, Hostname: "k2026.eu", State: "ACTIVE"},
		{ID: 23, Hostname: "filmesiseriale.eu", State: "DISABLED", OwnerUserID: &owner},
	}
	got := pickOwnerAssignedDNSHost(entries, []int64{owner}, "kalyx-panel.com")
	if got != "filmesiseriale.eu" {
		t.Fatalf("got %q, want reseller dns even when DISABLED", got)
	}
}

func TestPickOwnerAssignedDNSHostPrefersActiveOwned(t *testing.T) {
	owner := int64(10)
	entries := []storage.DNSEntry{
		{ID: 23, Hostname: "old.example", State: "DISABLED", OwnerUserID: &owner},
		{ID: 24, Hostname: "live.example", State: "ACTIVE", OwnerUserID: &owner},
	}
	got := pickOwnerAssignedDNSHost(entries, []int64{owner}, "")
	if got != "live.example" {
		t.Fatalf("got %q, want active owned dns", got)
	}
}

func TestPickOwnerAssignedDNSHostFallsBackToParentReseller(t *testing.T) {
	parent := int64(10)
	child := int64(11)
	entries := []storage.DNSEntry{
		{ID: 23, Hostname: "filmesiseriale.eu", State: "DISABLED", OwnerUserID: &parent},
	}
	got := pickOwnerAssignedDNSHost(entries, []int64{child, parent}, "")
	if got != "filmesiseriale.eu" {
		t.Fatalf("got %q, want parent reseller dns", got)
	}
}
