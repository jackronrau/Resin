package store_test

import (
	"net/netip"
	"testing"

	"github.com/Resinat/Resin/internal/ext/ipquality/store"
)

func TestValidUsagesAndLoadQualitySnapshots(t *testing.T) {
	for _, u := range []string{"mobile", "hosting", "residential", "business"} {
		if !store.IsValidUsage(u) {
			t.Fatalf("expected %q to be valid usage", u)
		}
	}
	if store.IsValidUsage("datacenter") || store.IsValidUsage("") {
		t.Fatal("unexpected valid usage for invalid input")
	}

	db := newStateDB(t)
	migrate(t, db, store.Migrate)
	s := store.New(db)
	if err := s.Upsert(store.Record{
		IP: "198.51.100.1", Status: store.StatusOK,
		Score: new(88), Usage: new("Residential"), IsNative: new(true), BlacklistHits: new(0),
	}); err != nil {
		t.Fatalf("Upsert: %v", err)
	}

	snaps, err := s.LoadQualitySnapshots()
	if err != nil {
		t.Fatalf("LoadQualitySnapshots: %v", err)
	}
	got, ok := snaps[netip.MustParseAddr("198.51.100.1")]
	if !ok {
		t.Fatal("missing snapshot for 198.51.100.1")
	}
	if got.Status != store.StatusOK || !got.HasScore || got.Score != 88 ||
		got.Usage != "residential" || !got.HasNative || !got.IsNative ||
		!got.HasBlacklistHits || got.BlacklistHits != 0 {
		t.Fatalf("unexpected snapshot: %+v", got)
	}
}
