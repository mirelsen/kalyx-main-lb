package storage

import "testing"

func TestIsAdultBouquetName(t *testing.T) {
	if !IsAdultBouquetName("🔞🔞🔞XXX+18🔞🔞🔞", "xxx-18") {
		t.Fatal("xxx-18 should be adult")
	}
	if !IsAdultBouquetName("Adult", "") {
		t.Fatal("adult name should be adult")
	}
	if IsAdultBouquetName("ROMANIA", "romania") {
		t.Fatal("romania should not be adult")
	}
	if IsAdultBouquetName("SPORT", "sport") {
		t.Fatal("sport should not be adult")
	}
}
