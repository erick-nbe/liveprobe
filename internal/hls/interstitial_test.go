package hls

import (
	"strings"
	"testing"
)

func TestParseInterstitialAssetList(t *testing.T) {
	valid := `{
	  "ASSETS": [
	    {"URI": "https://cdn.example/ad1.m3u8", "DURATION": 5.5},
	    {"URI": "https://cdn.example/ad2.m3u8", "DURATION": 3}
	  ],
	  "SKIP-CONTROL": {"OFFSET": 5, "DURATION": 10, "LABEL-ID": "Skip_One"}
	}`
	list, issues := ParseInterstitialAssetList([]byte(valid))
	if len(issues) != 0 || list == nil || len(list.Assets) != 2 {
		t.Fatalf("valid asset list: list=%+v issues=%v", list, issues)
	}
	if list.Assets[0].URI != "https://cdn.example/ad1.m3u8" || list.Assets[0].Duration != 5.5 ||
		list.Assets[1].URI != "https://cdn.example/ad2.m3u8" || list.Assets[1].Duration != 3 {
		t.Errorf("parsed assets=%+v", list.Assets)
	}
	sc := list.SkipControl
	if sc == nil || sc.Offset == nil || *sc.Offset != 5 || sc.Duration == nil || *sc.Duration != 10 || sc.LabelID != "Skip_One" {
		t.Errorf("skip control=%+v", sc)
	}

	// Minimal document without SKIP-CONTROL.
	if l, is := ParseInterstitialAssetList([]byte(`{"ASSETS":[{"URI":"https://x/a","DURATION":0}]}`)); l == nil || len(is) != 0 || len(l.Assets) != 1 || l.SkipControl != nil {
		t.Errorf("minimal asset list: list=%+v issues=%v", l, is)
	}

	badCases := []struct {
		name    string
		json    string
		want    []string
		nilList bool
	}{
		{"syntax", `{bad`, []string{"invalid JSON"}, true},
		{"null", `null`, []string{"JSON object"}, true},
		{"missing-assets", `{"assets":[]}`, []string{`"ASSETS"`, "case-sensitive"}, false},
		{"assets-not-array", `{"ASSETS":{}}`, []string{"must be a JSON array"}, false},
		{"asset-not-object", `{"ASSETS":["x"]}`, []string{"must be a JSON object"}, false},
		{"asset-missing-uri", `{"ASSETS":[{"DURATION":1}]}`, []string{"URI"}, false},
		{"asset-relative-uri", `{"ASSETS":[{"URI":"ad.m3u8","DURATION":1}]}`, []string{"absolute URI"}, false},
		{"asset-uri-number", `{"ASSETS":[{"URI":1,"DURATION":1}]}`, []string{"must be a string"}, false},
		{"asset-missing-duration", `{"ASSETS":[{"URI":"https://x/a"}]}`, []string{"DURATION"}, false},
		{"asset-negative-duration", `{"ASSETS":[{"URI":"https://x/a","DURATION":-1}]}`, []string{"non-negative decimal"}, false},
		{"asset-string-duration", `{"ASSETS":[{"URI":"https://x/a","DURATION":"1"}]}`, []string{"decimal number"}, false},
		{"asset-exponent-duration", `{"ASSETS":[{"URI":"https://x/a","DURATION":1e2}]}`, []string{"decimal number"}, false},
		{"skip-not-object", `{"ASSETS":[],"SKIP-CONTROL":5}`, []string{"JSON object"}, false},
		{"skip-bad-offset", `{"ASSETS":[],"SKIP-CONTROL":{"OFFSET":1.5}}`, []string{"OFFSET"}, false},
		{"skip-negative-duration", `{"ASSETS":[],"SKIP-CONTROL":{"DURATION":-2}}`, []string{"DURATION"}, false},
		{"skip-bad-label", `{"ASSETS":[],"SKIP-CONTROL":{"LABEL-ID":"bad id!"}}`, []string{"LABEL-ID"}, false},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			l, issues := ParseInterstitialAssetList([]byte(tc.json))
			if tc.nilList != (l == nil) {
				t.Errorf("nilList=%v want %v", l == nil, tc.nilList)
			}
			joined := strings.Join(issues, " | ")
			for _, want := range tc.want {
				if !strings.Contains(joined, want) {
					t.Errorf("issues %q missing %q", joined, want)
				}
			}
		})
	}
}
