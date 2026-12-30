package dash

import (
	"encoding/json"
	"fmt"
	"strings"
)

// URIReplacement holds the URI-REPLACEMENT values of a pathway clone. HOST
// and PARAMS are defined by the shared Content Steering specification used by
// DASH-IF and HLS; PER-VARIANT-URIS and PER-RENDITION-URIS are the HLS
// extensions (Steering Manifest VERSION 1+) keyed by STABLE-VARIANT-ID /
// STABLE-RENDITION-ID. PARAMS also accepts string and string-array forms for
// interoperability.
type URIReplacement struct {
	Host             string            `json:"HOST"`
	Params           map[string]string `json:"PARAMS,omitempty"`
	PerVariantURIs   map[string]string `json:"PER-VARIANT-URIS,omitempty"`
	PerRenditionURIs map[string]string `json:"PER-RENDITION-URIS,omitempty"`
}

func (u *URIReplacement) UnmarshalJSON(data []byte) error {
	var raw struct {
		Host             string            `json:"HOST"`
		Params           json.RawMessage   `json:"PARAMS"`
		PerVariantURIs   map[string]string `json:"PER-VARIANT-URIS"`
		PerRenditionURIs map[string]string `json:"PER-RENDITION-URIS"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	u.Host = raw.Host
	u.PerVariantURIs = raw.PerVariantURIs
	u.PerRenditionURIs = raw.PerRenditionURIs
	if len(raw.Params) == 0 || string(raw.Params) == "null" {
		return nil
	}
	var obj map[string]string
	if err := json.Unmarshal(raw.Params, &obj); err == nil {
		u.Params = obj
		return nil
	}
	var str string
	if err := json.Unmarshal(raw.Params, &str); err == nil {
		u.Params = parseParamString(str)
		return nil
	}
	var arr []string
	if err := json.Unmarshal(raw.Params, &arr); err == nil {
		m := map[string]string{}
		for _, item := range arr {
			for k, v := range parseParamString(item) {
				m[k] = v
			}
		}
		u.Params = m
		return nil
	}
	return nil
}

func parseParamString(s string) map[string]string {
	s = strings.TrimPrefix(strings.TrimSpace(s), "?")
	if s == "" {
		return nil
	}
	out := map[string]string{}
	for _, pair := range strings.Split(s, "&") {
		if pair == "" {
			continue
		}
		k, v, _ := strings.Cut(pair, "=")
		if k != "" {
			out[k] = v
		}
	}
	return out
}

// PathwayClone is a PATHWAY-CLONES entry from a Content Steering response.
type PathwayClone struct {
	BaseID         string         `json:"BASE-ID"`
	ID             string         `json:"ID"`
	URIReplacement URIReplacement `json:"URI-REPLACEMENT"`
}

// ContentSteeringResponse is the JSON document returned by a Content Steering
// server (shared by DASH-IF and HLS, version 1).
type ContentSteeringResponse struct {
	Version         int            `json:"VERSION"`
	TTL             float64        `json:"TTL"`
	ReloadURI       string         `json:"RELOAD-URI"`
	PathwayPriority []string       `json:"PATHWAY-PRIORITY"`
	PathwayClones   []PathwayClone `json:"PATHWAY-CLONES"`
}

// ParseContentSteeringResponse parses a Content Steering JSON response.
func ParseContentSteeringResponse(data []byte) (*ContentSteeringResponse, error) {
	trimmed := bytesTrimSpace(data)
	if len(trimmed) == 0 {
		return nil, fmt.Errorf("empty content steering response")
	}
	var resp ContentSteeringResponse
	if err := json.Unmarshal(trimmed, &resp); err != nil {
		return nil, fmt.Errorf("invalid content steering JSON: %w", err)
	}
	if resp.Version != 1 {
		return nil, fmt.Errorf("unsupported content steering version %d", resp.Version)
	}
	if resp.TTL < 0 {
		resp.TTL = 0
	}
	for i := range resp.PathwayPriority {
		resp.PathwayPriority[i] = strings.TrimSpace(resp.PathwayPriority[i])
	}
	return &resp, nil
}

// SelectServiceLocation chooses the first pathway/service location from the
// steering response that is present in the MPD BaseURL candidates, falling
// back to the MPD ContentSteering@defaultServiceLocation tokens.
func SelectServiceLocation(resp *ContentSteeringResponse, available []string, defaultLocation string) string {
	has := make(map[string]bool, len(available))
	for _, a := range available {
		if a = strings.TrimSpace(a); a != "" {
			has[a] = true
		}
	}
	if resp != nil {
		for _, p := range resp.PathwayPriority {
			if has[p] {
				return p
			}
		}
	}
	for _, d := range strings.FieldsFunc(defaultLocation, func(r rune) bool {
		return r == ',' || r == ' ' || r == '\t' || r == '\n'
	}) {
		if has[d] {
			return d
		}
	}
	return ""
}

// ServiceLocationsWithClones appends pathway clone IDs whose BASE-ID matches
// an existing BaseURL@serviceLocation.
func ServiceLocationsWithClones(base []string, clones []PathwayClone) []string {
	out := append([]string(nil), base...)
	has := map[string]bool{}
	for _, b := range out {
		has[strings.TrimSpace(b)] = true
	}
	for _, c := range clones {
		id := strings.TrimSpace(c.ID)
		baseID := strings.TrimSpace(c.BaseID)
		if id == "" || baseID == "" || !has[baseID] || has[id] {
			continue
		}
		if strings.TrimSpace(c.URIReplacement.Host) == "" {
			continue
		}
		has[id] = true
		out = append(out, id)
	}
	return out
}

func bytesTrimSpace(b []byte) []byte {
	return []byte(strings.TrimSpace(string(b)))
}
