package checkservice

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
)

// UnmarshalJSON decodes a check response, tolerating unexpected types in individual fields.
func (r *Response) UnmarshalJSON(data []byte) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	if fields == nil {
		return errors.New("check response must be a JSON object")
	}

	var summary Summary
	if raw := fields["summary"]; raw != nil {
		if err := json.Unmarshal(raw, &summary); err != nil {
			return fmt.Errorf("summary: %w", err)
		}
	}
	sources := decodeOptional[map[string]Source](fields["sources"])
	if sources == nil {
		sources = make(map[string]Source)
	}
	*r = Response{
		Schema:    decodeOptional[string](fields["schema"]),
		OK:        decodeOptional[bool](fields["ok"]),
		Complete:  decodeOptional[bool](fields["complete"]),
		IP:        decodeOptional[string](fields["ip"]),
		Requested: decodeRequested(fields["requested"]),
		Summary:   summary,
		Sources:   sources,
	}
	return nil
}

// UnmarshalJSON decodes nullable summary fields independently.
func (s *Summary) UnmarshalJSON(data []byte) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	*s = Summary{
		Risk:        decodeOptional[*float64](fields["risk"]),
		RiskLevel:   decodeOptional[*string](fields["risk_level"]),
		RiskSource:  decodeOptional[*string](fields["risk_source"]),
		Trust:       decodeOptional[*float64](fields["trust"]),
		NetworkType: decodeOptional[string](fields["network_type"]),
		ASN:         decodeOptional[*int](fields["asn"]),
		ASOrg:       decodeOptional[*string](fields["asn_org"]),
		CountryCode: decodeOptional[string](fields["country_code"]),
		Verdict:     decodeOptional[*string](fields["verdict"]),
		Flags:       decodeOptional[Flags](fields["flags"]),
	}
	return nil
}

// UnmarshalJSON decodes each flag as a nullable boolean.
func (f *Flags) UnmarshalJSON(data []byte) error {
	fields := decodeOptional[map[string]json.RawMessage](data)
	*f = Flags{
		Proxy:       decodeOptional[*bool](fields["proxy"]),
		VPN:         decodeOptional[*bool](fields["vpn"]),
		Tor:         decodeOptional[*bool](fields["tor"]),
		Datacenter:  decodeOptional[*bool](fields["datacenter"]),
		Residential: decodeOptional[*bool](fields["residential"]),
		Native:      decodeOptional[*bool](fields["native"]),
		Abuser:      decodeOptional[*bool](fields["abuser"]),
		Mobile:      decodeOptional[*bool](fields["mobile"]),
		Bogon:       decodeOptional[*bool](fields["bogon"]),
		Crawler:     decodeOptional[*bool](fields["crawler"]),
		Warp:        decodeOptional[*bool](fields["warp"]),
	}
	return nil
}

// UnmarshalJSON decodes source metadata and preserves unexpected source values as errors.
func (s *Source) UnmarshalJSON(data []byte) error {
	fields := decodeOptional[map[string]json.RawMessage](data)
	if fields == nil {
		*s = Source{Error: compactJSON(data)}
		return nil
	}
	*s = Source{
		OK:     decodeOptional[bool](fields["ok"]),
		Status: decodeOptional[int](fields["status"]),
		MS:     decodeOptional[int](fields["ms"]),
		Via:    decodeOptional[string](fields["via"]),
		Error:  decodeSourceError(fields["error"]),
		Data:   fields["data"],
	}
	return nil
}

// decodeOptional returns the zero value for missing or mismatched fields.
func decodeOptional[T any](raw json.RawMessage) T {
	var value T
	if raw != nil && json.Unmarshal(raw, &value) == nil {
		return value
	}
	var zero T
	return zero
}

func decodeRequested(raw json.RawMessage) []string {
	items := decodeOptional[[]json.RawMessage](raw)
	if items == nil {
		return nil
	}
	requested := make([]string, 0, len(items))
	for _, item := range items {
		if value := decodeOptional[*string](item); value != nil {
			requested = append(requested, *value)
		}
	}
	return requested
}

func decodeSourceError(raw json.RawMessage) string {
	if raw == nil || string(raw) == "null" {
		return ""
	}
	if value := decodeOptional[*string](raw); value != nil {
		return *value
	}
	fields := decodeOptional[map[string]json.RawMessage](raw)
	code := decodeOptional[string](fields["code"])
	message := decodeOptional[string](fields["message"])
	switch {
	case code != "" && message != "":
		return code + ": " + message
	case code != "":
		return code
	case message != "":
		return message
	default:
		return compactJSON(raw)
	}
}

func compactJSON(raw []byte) string {
	var compact bytes.Buffer
	// The enclosing json.Unmarshal has already validated the JSON.
	_ = json.Compact(&compact, raw)
	return compact.String()
}
