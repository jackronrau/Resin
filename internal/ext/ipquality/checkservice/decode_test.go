package checkservice

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestResponseSourceFields(t *testing.T) {
	tests := []struct {
		name   string
		fields string
		want   Source
	}{
		{name: "error string", fields: `,"error":"bad gateway"`, want: Source{Error: "bad gateway"}},
		{name: "error code", fields: `,"error":{"code":"UPSTREAM"}`, want: Source{Error: "UPSTREAM"}},
		{name: "error code and message", fields: `,"error":{"code":"UPSTREAM","message":"bad gateway"}`, want: Source{Error: "UPSTREAM: bad gateway"}},
		{name: "error message only", fields: `,"error":{"code":7,"message":"bad gateway"}`, want: Source{Error: "bad gateway"}},
		{name: "error object fallback", fields: `,"error":{ "code": "", "message": 7, "detail": "too  slow" }`, want: Source{Error: `{"code":"","message":7,"detail":"too  slow"}`}},
		{name: "error null", fields: `,"error":null`},
		{name: "error absent"},
		{name: "error number", fields: `,"error":502`, want: Source{Error: "502"}},
		{name: "error boolean", fields: `,"error":false`, want: Source{Error: "false"}},
		{name: "error array", fields: `,"error":[ 1, "bad gateway" ]`, want: Source{Error: `[1,"bad gateway"]`}},
		{name: "status string", fields: `,"status":"200","ms":12`, want: Source{MS: 12}},
		{name: "ms string", fields: `,"status":200,"ms":"12"`, want: Source{Status: 200}},
		{name: "fractional numbers", fields: `,"status":200.5,"ms":12.5`},
		{name: "via number", fields: `,"via":12`},
		{name: "data preserved", fields: `,"via":"direct","data":{ "value": [1, 2] }`, want: Source{Via: "direct", Data: json.RawMessage(`{ "value": [1, 2] }`)}},
		{name: "null data preserved", fields: `,"data":null`, want: Source{Data: json.RawMessage(`null`)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := `{"ok":true,"sources":{"ippure":{"ok":"true"` + tt.fields + `}}}`
			var resp Response
			if err := json.Unmarshal([]byte(body), &resp); err != nil {
				t.Fatal(err)
			}
			if got, exists := resp.Sources["ippure"]; !exists || !reflect.DeepEqual(got, tt.want) {
				t.Errorf("ippure = %+v, present=%t; want %+v", got, exists, tt.want)
			}
		})
	}
}

func TestResponseTopLevelFields(t *testing.T) {
	tests := []struct {
		name string
		body string
		want Response
	}{
		{
			name: "wrong field types",
			body: `{"ok":"true","complete":1,"schema":false,"ip":[],"requested":"ippure","sources":[1]}`,
			want: Response{Sources: map[string]Source{}},
		},
		{
			name: "mixed sources and requested entries",
			body: `{"ok":true,"requested":["ippure",null,2,false,{},[],"","ipsuper"],"sources":{"ippure":[ 1, true ],"ipsuper":{"ok":true},"net_coffee":null,"extra":"offline"}}`,
			want: Response{
				OK:        true,
				Requested: []string{"ippure", "", "ipsuper"},
				Sources: map[string]Source{
					"ippure":     {Error: `[1,true]`},
					"ipsuper":    {OK: true},
					"net_coffee": {Error: "null"},
					"extra":      {Error: `"offline"`},
				},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var resp Response
			if err := json.Unmarshal([]byte(tt.body), &resp); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(resp, tt.want) {
				t.Errorf("response = %+v; want %+v", resp, tt.want)
			}
		})
	}
}

func TestResponseSummaryFields(t *testing.T) {
	tests := []struct {
		name    string
		summary string
		want    Summary
		score   *int
	}{
		{
			name:    "wrong field types",
			summary: `{"risk":"79","risk_level":2,"risk_source":false,"trust":{},"network_type":[],"asn":"15169","asn_org":1,"country_code":false,"verdict":[],"flags":{"vpn":"true","native":false}}`,
			want:    Summary{Flags: Flags{Native: new(false)}},
		},
		{
			name:    "fractional ASN and non-object flags",
			summary: `{"asn":15169.5,"flags":[true]}`,
		},
		{
			name:    "risk takes precedence over trust",
			summary: `{"risk":10,"trust":50}`,
			want:    Summary{Risk: new(10.0), Trust: new(50.0)},
			score:   new(90),
		},
		{
			name:    "trust fallback for a mistyped risk",
			summary: `{"risk":"10","trust":50}`,
			want:    Summary{Trust: new(50.0)},
			score:   new(50),
		},
		{name: "summary null", summary: `null`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := json.RawMessage(`{"ok":true,"summary":` + tt.summary + `}`)
			var resp Response
			if err := json.Unmarshal(body, &resp); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(resp.Summary, tt.want) {
				t.Errorf("summary = %+v; want %+v", resp.Summary, tt.want)
			}
			if got := Map(resp, body).Score; !reflect.DeepEqual(got, tt.score) {
				gotJSON, _ := json.Marshal(got)
				wantJSON, _ := json.Marshal(tt.score)
				t.Errorf("mapped score = %s; want %s", gotJSON, wantJSON)
			}
		})
	}
}
