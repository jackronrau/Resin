package ipquality

import (
	"context"
	"io"
	"net/http"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Resinat/Resin/internal/ext/ipquality/store"
)

func TestCheckMergesMetadataAndKeepsItOnFailure(t *testing.T) {
	const failedBody = `{"ok":false,"summary":{"risk":99,"country_code":"CA"},"sources":{"ippure":{"ok":false,"status":503,"error":"upstream unavailable"}}}`
	var check atomic.Int32
	s, records, db := newTestService(t, &fakeView{}, nil, func(w http.ResponseWriter, _ *http.Request) {
		switch check.Add(1) {
		case 1:
			io.WriteString(w, failedBody)
		case 2:
			io.WriteString(w, `{"ok":true,"summary":{"flags":{"native":true}},"sources":{"ipsuper":{"ok":true}}}`)
		case 3, 4, 5:
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
		}
	})
	must(t, store.Migrate(db))
	original := store.Record{
		IP: testIP.String(), Status: store.StatusOK, Score: new(82), Usage: new("hosting"), UsageDisputed: true,
		IsNative: new(false), Country: new("us"), ASN: new(64500), ASOrg: new("Example"),
		BlacklistHits: new(2), SourceCount: 3, CheckedAtNS: 1, UpdatedAtNS: 1,
	}
	must(t, records.Upsert(original))

	written, err := s.check(context.Background(), testIP)
	if !written || err == nil {
		t.Fatalf("service rejection = (%t, %v), want failed row and error", written, err)
	}
	failed, err := records.Get(original.IP)
	must(t, err)
	if failed.CheckedAtNS <= original.CheckedAtNS || failed.UpdatedAtNS != failed.CheckedAtNS ||
		string(failed.Raw) != failedBody || len(failed.RiskScores.Sources) != 1 ||
		failed.RiskScores.Sources[0].Error != "upstream unavailable" ||
		failed.RiskScores.Summary == nil || !reflect.DeepEqual(failed.RiskScores.Summary.Risk, new(99.0)) {
		t.Fatalf("rejected response did not update check details: %+v", failed)
	}
	assertCheckMetadata(t, failed, original, store.StatusFailed)

	written, err = s.check(context.Background(), testIP)
	must(t, err)
	if !written {
		t.Fatal("successful response was not written")
	}
	insufficient, err := records.Get(original.IP)
	must(t, err)
	want := original
	want.Score, want.IsNative, want.SourceCount = nil, new(true), 1
	assertCheckMetadata(t, insufficient, want, store.StatusInsufficientSources)

	written, err = s.check(context.Background(), testIP)
	if !written || err == nil || !strings.HasSuffix(err.Error(), "(after 3 attempts)") || check.Load() != 5 {
		t.Fatalf("HTTP error = (%t, %v), hits = %d; want failed row after 3 HTTP errors and 5 total hits", written, err, check.Load())
	}
	failed, err = records.Get(original.IP)
	must(t, err)
	if failed.Raw != nil || len(failed.RiskScores.Sources) != 0 || failed.RiskScores.Summary != nil {
		t.Fatalf("HTTP failure left previous check details: %+v", failed)
	}
	assertCheckMetadata(t, failed, want, store.StatusFailed)
}

func assertCheckMetadata(t *testing.T, got *store.Record, want store.Record, status string) {
	t.Helper()
	want.Status, want.CheckedAtNS, want.UpdatedAtNS = status, got.CheckedAtNS, got.UpdatedAtNS
	want.RiskScores, want.Raw = got.RiskScores, got.Raw
	if !reflect.DeepEqual(*got, want) {
		t.Fatalf("record = %+v, want %+v", *got, want)
	}
}
