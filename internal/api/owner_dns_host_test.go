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

func TestFilterPlaylistDNSChoicesKeepsMainPoolSeparate(t *testing.T) {
	reseller := int64(10)
	entries := []storage.DNSEntry{
		{ID: 1, Hostname: "kalyx-panel.com", State: "ACTIVE"},
		{ID: 2, Hostname: "k2026.eu", State: "ACTIVE"},
		{ID: 3, Hostname: "old.example", State: "DISABLED"},
		{ID: 4, Hostname: "lb.example", State: "ACTIVE", LBNodeID: &reseller},
		{ID: 5, Hostname: "reseller.example", State: "ACTIVE", OwnerUserID: &reseller},
	}
	got := filterPlaylistDNSChoices(entries, nil, "kalyx-panel.com", true)
	if len(got) != 2 || got[0].Hostname != "k2026.eu" || !got[0].Active || got[1].Hostname != "old.example" {
		t.Fatalf("main choices = %+v", got)
	}
}

func TestFilterPlaylistDNSChoicesIgnoresTrailingSlashOnMainHost(t *testing.T) {
	entries := []storage.DNSEntry{
		{ID: 1, Hostname: "kalyx-panel.com/", State: "ACTIVE"},
		{ID: 2, Hostname: "k2026.eu/", State: "ACTIVE"},
	}
	got := filterPlaylistDNSChoices(entries, nil, "kalyx-panel.com", true)
	if len(got) != 1 || got[0].Hostname != "k2026.eu" {
		t.Fatalf("slash hosts = %+v", got)
	}
}

func TestFilterPlaylistDNSChoicesUsesOwnerBeforeParent(t *testing.T) {
	parent := int64(10)
	child := int64(11)
	entries := []storage.DNSEntry{
		{ID: 1, Hostname: "k2026.eu", State: "ACTIVE"},
		{ID: 2, Hostname: "parent.example", State: "ACTIVE", OwnerUserID: &parent},
		{ID: 3, Hostname: "child-old.example", State: "DISABLED", OwnerUserID: &child},
		{ID: 4, Hostname: "child.example", State: "ACTIVE", OwnerUserID: &child},
	}
	got := filterPlaylistDNSChoices(entries, []int64{child, parent}, "", false)
	if len(got) != 2 || got[0].Hostname != "child.example" || got[1].Hostname != "child-old.example" {
		t.Fatalf("child choices = %+v", got)
	}
	parentOnly := filterPlaylistDNSChoices(entries, []int64{child + 100, parent}, "", false)
	if len(parentOnly) != 1 || parentOnly[0].Hostname != "parent.example" {
		t.Fatalf("parent fallback = %+v", parentOnly)
	}
	if got := playlistDNSChoiceHost(got, "child-old.example"); got != "child-old.example" {
		t.Fatalf("request host = %q", got)
	}
	if got := playlistDNSChoiceHost(got, "kalyx-panel.com"); got != "child.example" {
		t.Fatalf("default host = %q", got)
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

func TestMergePlaylistDNSChoicesKeepsAssignedThenMain(t *testing.T) {
	owned := []playlistDNSChoice{{Hostname: "reseller.example", Note: "RO", Active: true}}
	main := []playlistDNSChoice{
		{Hostname: "reseller.example", Note: "ignored"},
		{Hostname: "k2026.eu", Note: "Italia", Active: true},
	}
	got := mergePlaylistDNSChoices(owned, main)
	if len(got) != 2 || got[0].Hostname != "reseller.example" || got[0].Note != "RO" || got[1].Hostname != "k2026.eu" || got[1].Note != "Italia" {
		t.Fatalf("merged = %+v", got)
	}
	if len(mergePlaylistDNSChoices(nil, main)) != 2 {
		t.Fatalf("main-only merge dropped a choice")
	}
}

func TestAllPlaylistDNSChoicesIncludesEveryOwner(t *testing.T) {
	reseller := int64(10)
	other := int64(20)
	lb := int64(4)
	entries := []storage.DNSEntry{
		{Hostname: "kalyx-panel.com", State: "ACTIVE"},
		{Hostname: "k2026.eu", State: "ACTIVE", Note: "Italia"},
		{Hostname: "reseller.example", State: "DISABLED", OwnerUserID: &reseller, OwnerUsername: "res1", Note: "RO"},
		{Hostname: "other.example", State: "ACTIVE", OwnerUserID: &other, OwnerUsername: "res2"},
		{Hostname: "lb.example", State: "ACTIVE", LBNodeID: &lb},
	}
	got := allPlaylistDNSChoices(entries, "kalyx-panel.com", []int64{reseller})
	if len(got) != 3 {
		t.Fatalf("len %d %+v", len(got), got)
	}
	if got[0].Hostname != "reseller.example" || got[0].Owner != "res1" || got[0].Note != "RO" {
		t.Fatalf("owner first = %+v", got[0])
	}
	if got[1].Hostname != "k2026.eu" || got[1].Note != "Italia" || got[1].Owner != "" {
		t.Fatalf("main = %+v", got[1])
	}
	if got[2].Hostname != "other.example" || got[2].Owner != "res2" {
		t.Fatalf("other = %+v", got[2])
	}
	if match := playlistDNSChoiceMatches(got, "other.example"); match != "other.example" {
		t.Fatalf("match = %q", match)
	}
}
