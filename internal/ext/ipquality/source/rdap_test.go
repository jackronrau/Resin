package source

import "testing"

func TestRDAPParse(t *testing.T) {
	s := NewRDAP()
	for _, tc := range []struct {
		file    string
		country string
	}{
		{"rdap_top_level.json", "us"},
		{"rdap_entity_vcard.json", "ca"},
		{"rdap_entity_vcard_cc.json", "de"},
	} {
		t.Run(tc.file, func(t *testing.T) {
			body := sample(t, tc.file)
			assertResult(t, query(t, s, body), Result{
				Source:            "rdap",
				RegisteredCountry: &tc.country,
				Raw:               body,
			})
		})
	}
}

func TestRDAPRequestURL(t *testing.T) {
	f := &recordingFetcher{body: sample(t, "rdap_top_level.json")}
	if _, err := NewRDAP().Query(t.Context(), f, sampleIP); err != nil {
		t.Fatal(err)
	}
	const want = "https://rdap.org/ip/192.0.2.42"
	if len(f.requests) != 1 || f.requests[0].url != want {
		t.Fatalf("requests = %v, want one request to %s", f.requests, want)
	}
}
