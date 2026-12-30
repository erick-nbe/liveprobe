package hls

import (
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// InterstitialAsset is one entry of an X-ASSET-LIST JSON "ASSETS" array
// (RFC 8216bis Appendix D.2).
type InterstitialAsset struct {
	URI      string  `json:"URI"`
	Duration float64 `json:"DURATION"`
}

// InterstitialSkipControl models the optional "SKIP-CONTROL" JSON object.
type InterstitialSkipControl struct {
	Offset   *int   `json:"OFFSET,omitempty"`
	Duration *int   `json:"DURATION,omitempty"`
	LabelID  string `json:"LABEL-ID,omitempty"`
}

// InterstitialAssetList is a parsed X-ASSET-LIST JSON document.
type InterstitialAssetList struct {
	Assets      []InterstitialAsset      `json:"ASSETS"`
	SkipControl *InterstitialSkipControl `json:"SKIP-CONTROL,omitempty"`
}

var interstitialSkipLabelIDRe = regexp.MustCompile(`^[A-Za-z_-]+$`)

func parseJSONNumber(raw json.RawMessage) (string, bool) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || (trimmed[0] != '-' && (trimmed[0] < '0' || trimmed[0] > '9')) {
		return "", false
	}
	var num json.Number
	if err := json.Unmarshal(raw, &num); err != nil {
		return "", false
	}
	s := strings.TrimSpace(num.String())
	// RFC 8216bis decimal-floating-point has no exponent or leading plus.
	if strings.ContainsAny(s, "eE+") {
		return "", false
	}
	return s, true
}

func parseNonNegativeJSONInt(raw json.RawMessage) (int, bool) {
	s, ok := parseJSONNumber(raw)
	if !ok || s == "" || strings.ContainsAny(s, ".eE+-") {
		return 0, false
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 {
		return 0, false
	}
	return n, true
}

// ParseInterstitialAssetList parses and validates an HLS Interstitial Asset
// List JSON document. Keys are matched case-sensitively per RFC 8216bis
// Appendix D.2. It returns the parsed document (possibly partial on schema
// errors) plus human-readable validation issues; a syntax/root error returns
// a nil document.
func ParseInterstitialAssetList(data []byte) (*InterstitialAssetList, []string) {
	var issues []string
	var top map[string]json.RawMessage
	if err := json.Unmarshal(data, &top); err != nil {
		return nil, []string{fmt.Sprintf("invalid JSON: %v", err)}
	}
	if top == nil {
		return nil, []string{"asset list must be a JSON object"}
	}
	out := &InterstitialAssetList{}
	rawAssets, ok := top["ASSETS"]
	if !ok {
		issues = append(issues, `missing required "ASSETS" member (keys are case-sensitive)`)
	} else {
		var arr []json.RawMessage
		if err := json.Unmarshal(rawAssets, &arr); err != nil {
			issues = append(issues, `"ASSETS" must be a JSON array`)
		} else {
			for i, raw := range arr {
				ac := fmt.Sprintf("ASSETS[%d]", i)
				var obj map[string]json.RawMessage
				if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
					issues = append(issues, ac+" must be a JSON object")
					continue
				}
				var asset InterstitialAsset
				if rawURI, ok := obj["URI"]; !ok {
					issues = append(issues, ac+` missing required "URI" member`)
				} else {
					var u string
					if err := json.Unmarshal(rawURI, &u); err != nil {
						issues = append(issues, ac+` "URI" must be a string`)
					} else if parsed, err := url.Parse(strings.TrimSpace(u)); err != nil || !parsed.IsAbs() {
						issues = append(issues, fmt.Sprintf("%s URI %q must be an absolute URI", ac, u))
					} else {
						asset.URI = strings.TrimSpace(u)
					}
				}
				if rawDur, ok := obj["DURATION"]; !ok {
					issues = append(issues, ac+` missing required "DURATION" member`)
				} else {
					s, okNum := parseJSONNumber(rawDur)
					if !okNum {
						issues = append(issues, ac+` "DURATION" must be a decimal number`)
					} else if f, err := strconv.ParseFloat(s, 64); err != nil || math.IsNaN(f) || math.IsInf(f, 0) || f < 0 {
						issues = append(issues, fmt.Sprintf("%s DURATION %q must be a non-negative decimal-floating-point", ac, s))
					} else {
						asset.Duration = f
					}
				}
				out.Assets = append(out.Assets, asset)
			}
		}
	}
	if rawSC, ok := top["SKIP-CONTROL"]; ok {
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(rawSC, &obj); err != nil || obj == nil {
			issues = append(issues, `"SKIP-CONTROL" must be a JSON object`)
		} else {
			sc := &InterstitialSkipControl{}
			if rawOff, ok := obj["OFFSET"]; ok {
				if n, okNum := parseNonNegativeJSONInt(rawOff); !okNum {
					issues = append(issues, "SKIP-CONTROL.OFFSET must be a non-negative integer")
				} else {
					sc.Offset = &n
				}
			}
			if rawDur, ok := obj["DURATION"]; ok {
				if n, okNum := parseNonNegativeJSONInt(rawDur); !okNum {
					issues = append(issues, "SKIP-CONTROL.DURATION must be a non-negative integer")
				} else {
					sc.Duration = &n
				}
			}
			if rawLabel, ok := obj["LABEL-ID"]; ok {
				var label string
				if err := json.Unmarshal(rawLabel, &label); err != nil {
					issues = append(issues, "SKIP-CONTROL.LABEL-ID must be a string")
				} else if !interstitialSkipLabelIDRe.MatchString(label) {
					issues = append(issues, fmt.Sprintf("SKIP-CONTROL.LABEL-ID %q must use [A-Za-z_-]", label))
				} else {
					sc.LabelID = label
				}
			}
			out.SkipControl = sc
		}
	}
	return out, issues
}
