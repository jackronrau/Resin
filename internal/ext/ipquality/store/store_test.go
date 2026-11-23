package store_test

import (
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Resinat/Resin/internal/ext/ipquality/checkservice"
	"github.com/Resinat/Resin/internal/ext/ipquality/store"
)

func TestStoreCRUDAndMissingIPs(t *testing.T) {
	db := newStateDB(t)
	migrate(t, db, store.Migrate)
	s := store.New(db)
	const ip = "192.0.2.1"
	assertHas(t, s, ip, false)
	if got, err := s.Get(ip); got != nil || !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("missing record = %+v, err = %v", got, err)
	}

	pending := store.Record{IP: ip, Status: store.StatusPending, CheckedAtNS: 11, UpdatedAtNS: 12}
	seed(t, s, pending)
	assertHas(t, s, ip, true)
	pending.RiskScores.Sources = []checkservice.SourceStatus{}
	assertRecord(t, s, pending)
	if got, err := s.Stats(); err != nil || !maps.Equal(got, map[string]int{
		store.StatusPending: 1, store.StatusOK: 0, store.StatusInsufficientSources: 0, store.StatusFailed: 0,
	}) {
		t.Fatalf("pending stats = %v, err = %v", got, err)
	}

	complete := store.Record{
		IP: ip, Status: store.StatusOK, Score: new(76), Usage: new("residential"), UsageDisputed: true,
		IsNative: new(false), Country: new("us"), ASN: new(64510), ASOrg: new("Example"),
		BlacklistHits: new(0), SourceCount: 3, CheckedAtNS: 20, UpdatedAtNS: 21,
		RiskScores: store.RiskScores{
			Sources: []checkservice.SourceStatus{{Source: "ippure", OK: true, Status: 200, MS: 17}},
			Summary: &checkservice.ResultSummary{Risk: new(15.5)},
		},
		Raw: json.RawMessage(`{"ok":true}`),
	}
	seed(t, s, complete,
		store.Record{IP: "192.0.2.2", Status: store.StatusPending},
		store.Record{IP: "192.0.2.3", Status: store.StatusInsufficientSources},
		store.Record{IP: "192.0.2.4", Status: store.StatusFailed},
	)
	assertRecord(t, s, complete)
	assertHas(t, s, "192.0.2.4", true)
	assertHas(t, s, "192.0.2.5", false)

	missing, err := s.MissingIPs([]string{"192.0.2.6", ip, "192.0.2.2", "192.0.2.3", "192.0.2.4", "192.0.2.5"})
	if err != nil || !slices.Equal(missing, []string{"192.0.2.6", "192.0.2.5"}) {
		t.Fatalf("missing IPs = %v, err = %v", missing, err)
	}
	if got, err := s.MissingIPs(nil); err != nil || len(got) != 0 {
		t.Fatalf("missing IPs with empty input = %v, err = %v", got, err)
	}

	summaries, err := s.Summaries([]string{ip, "192.0.2.2", "192.0.2.5", ip})
	wantSummaries := map[string]store.Summary{
		ip:          {Score: complete.Score, Usage: complete.Usage, Native: complete.IsNative},
		"192.0.2.2": {},
	}
	if err != nil || !reflect.DeepEqual(summaries, wantSummaries) {
		t.Fatalf("summaries = %+v, want %+v, err = %v", summaries, wantSummaries, err)
	}
	if got, err := s.Stats(); err != nil || !maps.Equal(got, map[string]int{
		store.StatusPending: 1, store.StatusOK: 1, store.StatusInsufficientSources: 1, store.StatusFailed: 1,
	}) {
		t.Fatalf("stats = %v, err = %v", got, err)
	}

	if err := s.Upsert(store.Record{IP: ip, Status: "invalid"}); err == nil {
		t.Fatal("upsert accepted invalid status")
	}
	assertRecord(t, s, complete)
	seed(t, s, pending)
	assertRecord(t, s, pending)
}

func TestStoreRetryIPs(t *testing.T) {
	db := newStateDB(t)
	migrate(t, db, store.Migrate)
	s := store.New(db)
	seed(t, s,
		store.Record{IP: "192.0.2.6", Status: store.StatusFailed, CheckedAtNS: 9},
		store.Record{IP: "192.0.2.5", Status: store.StatusInsufficientSources, CheckedAtNS: 9},
		store.Record{IP: "192.0.2.4", Status: store.StatusFailed, CheckedAtNS: 11},
		store.Record{IP: "192.0.2.3", Status: store.StatusPending, CheckedAtNS: 11},
		store.Record{IP: "192.0.2.2", Status: store.StatusFailed, CheckedAtNS: 10},
		store.Record{IP: "192.0.2.1", Status: store.StatusOK, CheckedAtNS: 9},
	)
	if got, err := s.RetryIPs(); err != nil || !slices.Equal(got, []string{"192.0.2.2", "192.0.2.3", "192.0.2.4", "192.0.2.6"}) {
		t.Fatalf("startup retry IPs = %v, err = %v", got, err)
	}
	if got, err := s.ReconcileRetryIPs(new(int64(10))); err != nil || !slices.Equal(got, []string{"192.0.2.3", "192.0.2.6"}) {
		t.Fatalf("reconcile retry IPs with cutoff = %v, err = %v", got, err)
	}
	if got, err := s.ReconcileRetryIPs(nil); err != nil || !slices.Equal(got, []string{"192.0.2.3"}) {
		t.Fatalf("reconcile retry IPs with retries disabled = %v, err = %v", got, err)
	}
}

func TestStoreListFilters(t *testing.T) {
	s := listFixture(t)
	for _, tc := range []struct {
		name  string
		query store.ListQuery
		want  []string
	}{
		{"min_score", store.ListQuery{MinScore: new(70)}, []string{"192.0.2.1", "192.0.2.3", "192.0.2.4"}},
		{"max_score", store.ListQuery{MaxScore: new(70)}, []string{"192.0.2.1", "192.0.2.2", "192.0.2.3"}},
		{"usage", store.ListQuery{Usage: []string{"residential", "business"}}, []string{"192.0.2.1", "192.0.2.4"}},
		{"native_true", store.ListQuery{Native: new(true)}, []string{"192.0.2.1", "192.0.2.3"}},
		{"native_false", store.ListQuery{Native: new(false)}, []string{"192.0.2.2", "192.0.2.4"}},
		{"country", store.ListQuery{Country: "us"}, []string{"192.0.2.1", "192.0.2.4"}},
		{"asn", store.ListQuery{ASN: new(64503)}, []string{"192.0.2.2", "192.0.2.3"}},
		{"status", store.ListQuery{Status: store.StatusPending}, []string{"192.0.2.5"}},
		{"ip_set", store.ListQuery{IPs: []string{"192.0.2.4", "192.0.2.2", "192.0.2.4", "192.0.2.6"}}, []string{"192.0.2.2", "192.0.2.4"}},
		{"empty_ip_set", store.ListQuery{IPs: []string{}}, nil},
		{"combined", store.ListQuery{
			MinScore: new(50), MaxScore: new(75), Usage: []string{"hosting", "residential"}, Native: new(true),
			Country: "us", ASN: new(64502), Status: store.StatusOK, IPs: []string{"192.0.2.1", "192.0.2.3"},
		}, []string{"192.0.2.1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assertList(t, s, tc.query, tc.want, len(tc.want))
		})
	}
}

func TestStoreListSortAndPagination(t *testing.T) {
	s := listFixture(t)
	for _, tc := range []struct {
		key       string
		direction string
		want      []string
	}{
		{"score", "asc", []string{"192.0.2.2", "192.0.2.1", "192.0.2.3", "192.0.2.4", "192.0.2.5"}},
		{"score", "desc", []string{"192.0.2.4", "192.0.2.1", "192.0.2.3", "192.0.2.2", "192.0.2.5"}},
		{"checked_at", "asc", []string{"192.0.2.5", "192.0.2.1", "192.0.2.4", "192.0.2.3", "192.0.2.2"}},
		{"checked_at", "desc", []string{"192.0.2.2", "192.0.2.3", "192.0.2.1", "192.0.2.4", "192.0.2.5"}},
		{"country", "asc", []string{"192.0.2.2", "192.0.2.3", "192.0.2.1", "192.0.2.4", "192.0.2.5"}},
		{"country", "desc", []string{"192.0.2.1", "192.0.2.4", "192.0.2.3", "192.0.2.2", "192.0.2.5"}},
		{"asn", "asc", []string{"192.0.2.4", "192.0.2.1", "192.0.2.2", "192.0.2.3", "192.0.2.5"}},
		{"asn", "desc", []string{"192.0.2.2", "192.0.2.3", "192.0.2.1", "192.0.2.4", "192.0.2.5"}},
	} {
		t.Run(tc.key+"_"+tc.direction, func(t *testing.T) {
			assertList(t, s, store.ListQuery{SortBy: tc.key, SortOrder: tc.direction}, tc.want, 5)
		})
	}
	query := store.ListQuery{Status: store.StatusOK, SortBy: "score", SortOrder: "desc", Limit: 2, Offset: 1}
	assertList(t, s, query, []string{"192.0.2.1", "192.0.2.3"}, 4)
	query.Offset = 4
	assertList(t, s, query, nil, 4)
	assertList(t, s, store.ListQuery{Offset: 3}, []string{"192.0.2.4", "192.0.2.5"}, 5)
}

func TestStoreRawTruncation(t *testing.T) {
	db := newStateDB(t)
	migrate(t, db, store.Migrate)
	s := store.New(db)
	const capBytes = 64 * 1024
	inputs := map[string]json.RawMessage{
		"oversized":    json.RawMessage(`{"text":"` + strings.Repeat("a", capBytes) + `"}`),
		"escaped":      json.RawMessage(`"` + strings.Repeat("<", capBytes) + `"`),
		"utf8":         json.RawMessage(`"` + strings.Repeat("界", capBytes/2) + `"`),
		"exactly_cap":  json.RawMessage(`"` + strings.Repeat("b", capBytes-2) + `"`),
		"small_object": json.RawMessage(`{"ok":true}`),
	}
	const ip = "192.0.2.1"
	for name, input := range inputs {
		t.Run(name, func(t *testing.T) {
			seed(t, s, store.Record{IP: ip, Status: store.StatusOK, Raw: input})
			var stored []byte
			if err := db.QueryRow(`SELECT raw_json FROM ext_ip_quality WHERE ip = ?`, ip).Scan(&stored); err != nil {
				t.Fatal(err)
			}
			if len(input) <= capBytes {
				if !slices.Equal(stored, input) {
					t.Fatal("response was changed")
				}
			} else {
				if len(stored) > capBytes || len(stored) < capBytes-6 {
					t.Fatalf("stored response size = %d, want close to %d without exceeding it", len(stored), capBytes)
				}
				var preview struct {
					Truncated bool   `json:"truncated"`
					Prefix    string `json:"prefix"`
				}
				if err := json.Unmarshal(stored, &preview); err != nil {
					t.Fatal(err)
				}
				if !preview.Truncated || preview.Prefix == "" || !strings.HasPrefix(string(input), preview.Prefix) {
					t.Fatal("stored response is missing a marked prefix of the original value")
				}
			}
			record, err := s.Get(ip)
			if err != nil || !slices.Equal(record.Raw, stored) {
				t.Fatalf("Get did not return the stored response, err = %v", err)
			}
		})
	}
}

func listFixture(t *testing.T) *store.Store {
	t.Helper()
	db := newStateDB(t)
	migrate(t, db, store.Migrate)
	s := store.New(db)
	seed(t, s,
		store.Record{IP: "192.0.2.4", Status: store.StatusOK, Score: new(90), Usage: new("business"), IsNative: new(false), Country: new("us"), ASN: new(64501), CheckedAtNS: 20},
		store.Record{IP: "192.0.2.3", Status: store.StatusOK, Score: new(70), Usage: new("mobile"), IsNative: new(true), Country: new("gb"), ASN: new(64503), CheckedAtNS: 30},
		store.Record{IP: "192.0.2.2", Status: store.StatusOK, Score: new(45), Usage: new("hosting"), IsNative: new(false), Country: new("ca"), ASN: new(64503), CheckedAtNS: 40},
		store.Record{IP: "192.0.2.1", Status: store.StatusOK, Score: new(70), Usage: new("residential"), IsNative: new(true), Country: new("us"), ASN: new(64502), CheckedAtNS: 20},
		store.Record{IP: "192.0.2.5", Status: store.StatusPending, CheckedAtNS: 10},
	)
	return s
}

func seed(t *testing.T, s *store.Store, records ...store.Record) {
	t.Helper()
	for _, record := range records {
		if err := s.Upsert(record); err != nil {
			t.Fatalf("upsert %s: %v", record.IP, err)
		}
	}
}

func assertHas(t *testing.T, s *store.Store, ip string, want bool) {
	t.Helper()
	if got, err := s.Has(ip); err != nil || got != want {
		t.Fatalf("Has(%s) = %t, err = %v, want %t", ip, got, err, want)
	}
}

func assertRecord(t *testing.T, s *store.Store, want store.Record) {
	t.Helper()
	if got, err := s.Get(want.IP); err != nil || !reflect.DeepEqual(got, &want) {
		t.Fatalf("Get(%s) = %+v, err = %v, want %+v", want.IP, got, err, want)
	}
}

func assertList(t *testing.T, s *store.Store, query store.ListQuery, wantIPs []string, wantTotal int) {
	t.Helper()
	items, total, err := s.List(query)
	if err != nil {
		t.Fatal(err)
	}
	gotIPs := make([]string, 0, len(items))
	for _, record := range items {
		gotIPs = append(gotIPs, record.IP)
	}
	if !slices.Equal(gotIPs, wantIPs) || total != wantTotal {
		t.Fatalf("List = %v, total %d, want %v, total %d", gotIPs, total, wantIPs, wantTotal)
	}
}
