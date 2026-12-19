package api

import "testing"

func TestUniquePositivePorts(t *testing.T) {
	got := uniquePositivePorts(8088, 80, 8080, 80, 0, 70000, 443)
	want := []int{80, 443, 8080, 8088}
	if len(got) != len(want) {
		t.Fatalf("ports=%v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("ports=%v want=%v", got, want)
		}
	}
}

func TestParseMirrorBouquetIDs(t *testing.T) {
	got := parseMirrorBouquetIDs("4, 4, 9")
	if len(got) != 2 || got[0] != 4 || got[1] != 9 {
		t.Fatalf("ids=%v", got)
	}
}

func TestParseServerMetadataOnDemandAndMirror(t *testing.T) {
	md := parseServerMetadata(`{"streams_on_demand":true,"mirror_live":true,"mirror_bouquet_ids":[3,7]}`)
	if !md.StreamsOnDemand || !md.MirrorLive || len(md.MirrorBouquetIDs) != 2 {
		t.Fatalf("metadata=%+v", md)
	}
}
