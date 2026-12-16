package storage

import "testing"

func TestMergeBouquetStreamOrderKeepsImportOrderThenLeftovers(t *testing.T) {
	got := mergeBouquetStreamOrder([]int64{10, 20, 30, 40}, []int64{30, 10, 99})
	want := []int64{30, 10, 20, 40}
	if !sameIDs(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestMergeBouquetStreamOrderDropsDuplicates(t *testing.T) {
	got := mergeBouquetStreamOrder([]int64{1, 2}, []int64{2, 2, 1})
	want := []int64{2, 1}
	if !sameIDs(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestMergeBouquetItemOrderFollowsStreams(t *testing.T) {
	items := []BouquetItem{
		{ContentType: "live", ContentID: 10},
		{ContentType: "live", ContentID: 20},
		{ContentType: "vod", ContentID: 7},
	}
	got := mergeBouquetItemOrder(items, []int64{20, 10, 30})
	if len(got) != 3 {
		t.Fatalf("len %d", len(got))
	}
	if got[0].ContentID != 20 || got[1].ContentID != 10 || got[2].ContentID != 7 || got[2].ContentType != "vod" {
		t.Fatalf("got %+v", got)
	}
}

func sameIDs(got []int64, want []int64) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}
