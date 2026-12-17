package api

import (
	"testing"

	"kalyx/internal/storage"
)

func TestMatchingBouquetIDUsesSlugWhenNameDiffers(t *testing.T) {
	bouquets := []storage.Bouquet{
		{ID: 7, Name: "2019-bun", URLName: "2019-bun", ContentType: "vod"},
	}
	id, ok := matchingBouquetID(bouquets, "2019 bun", "2019-bun")
	if !ok || id != 7 {
		t.Fatalf("id=%d ok=%v", id, ok)
	}
	if _, ok := matchingBouquetID(bouquets, "alt nume", "alt-nume"); ok {
		t.Fatal("unexpected match")
	}
}
