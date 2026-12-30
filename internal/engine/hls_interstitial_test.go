package engine

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"liveprobe/internal/model"
)

func TestHLSEngineInterstitialFeature(t *testing.T) {
	seg1, err := os.ReadFile("testdata/ts/seg1.ts")
	if err != nil {
		t.Fatal(err)
	}
	seg2, err := os.ReadFile("testdata/ts/seg2.ts")
	if err != nil {
		t.Fatal(err)
	}
	playlist := `#EXTM3U
#EXT-X-VERSION:8
#EXT-X-TARGETDURATION:1
#EXT-X-MEDIA-SEQUENCE:1
#EXT-X-PROGRAM-DATE-TIME:2026-01-01T00:00:00.000Z
#EXT-X-DATERANGE:ID="ad1",CLASS="com.apple.hls.interstitial",START-DATE="2026-01-01T00:00:02.000Z",DURATION=15,X-ASSET-URI="https://ads.example/ad.m3u8",X-RESUME-OFFSET=0,X-SNAP="OUT,IN",X-RESTRICT="SKIP,JUMP",X-SKIP-CONTROL-OFFSET=5,X-SKIP-CONTROL-DURATION=10,X-SKIP-CONTROL-LABEL-ID="Skip_One",X-CONTENT-MAY-VARY=NO,X-TIMELINE-OCCUPIES=RANGE,X-TIMELINE-STYLE=HIGHLIGHT
#EXT-X-DATERANGE:ID="pl1",CLASS="com.apple.hls.preload",START-DATE="2026-01-01T00:00:01.000Z",DURATION=2,X-URI="preload.m3u8",X-TARGET-ID="ad1",X-TARGET-CLASS="com.apple.hls.interstitial"
#EXTINF:1.0,
seg1.ts?n=1
#EXTINF:1.0,
seg2.ts?n=2
#EXT-X-ENDLIST
`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/live.m3u8":
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			fmt.Fprint(w, playlist)
		case "/seg1.ts":
			w.Header().Set("Content-Type", "video/mp2t")
			w.Write(seg1)
		case "/seg2.ts":
			w.Header().Set("Content-Type", "video/mp2t")
			w.Write(seg2)
		case "/preload.m3u8":
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			fmt.Fprint(w, "#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:1\n#EXT-X-MEDIA-SEQUENCE:1\n#EXTINF:1.0,\nseg1.ts?n=1\n#EXT-X-ENDLIST\n")
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	cfg := DefaultConfig()
	cfg.URL = srv.URL + "/live.m3u8"
	cfg.Segments = 2
	cfg.Concurrency = 2
	eng := New(cfg)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	eng.Start(ctx)
	eng.Wait()
	snap := eng.Snapshot()
	if snap.Status != "complete" || snap.Error != "" {
		t.Fatalf("status=%s err=%s issues=%+v", snap.Status, snap.Error, snap.Issues)
	}
	foundFeat := false
	for _, f := range snap.Features {
		if f.Name == "Interstitials" && f.Status == "yes" &&
			strings.Contains(f.Detail, "1 interstitial EXT-X-DATERANGE tag(s)") && strings.Contains(f.Detail, "1 preload tag(s)") &&
			strings.Contains(f.Detail, "1 preload(s) fetched") {
			foundFeat = true
		}
	}
	if !foundFeat {
		t.Errorf("Interstitials feature missing/wrong: %+v", snap.Features)
	}
	if len(snap.Variants) != 1 || snap.Variants[0].Playlist == nil {
		t.Fatalf("variant playlist missing: %+v", snap.Variants)
	}
	foundRow := false
	for _, sec := range snap.Variants[0].Playlist.Sections {
		if sec.Title != "Date ranges" {
			continue
		}
		for _, row := range sec.Rows {
			if strings.Contains(row.Value, "INTERSTITIAL=https://ads.example/ad.m3u8") &&
				strings.Contains(row.Value, "SNAP=OUT,IN") &&
				strings.Contains(row.Value, "SKIP-OFFSET=5") &&
				strings.Contains(row.Value, "SKIP-LABEL=Skip_One") {
				foundRow = true
			}
		}
	}
	if !foundRow {
		t.Errorf("interstitial details missing from Date ranges summary: %+v", snap.Variants[0].Playlist.Sections)
	}
	for _, is := range snap.Issues {
		if strings.HasPrefix(is.Code, "hls-spec-") || is.Code == "interstitial-asset-list" || is.Code == "interstitial-preload" {
			t.Errorf("unexpected structural/preload issue: %+v", is)
		}
	}
	for _, c := range snap.Conformance.Checks {
		if c.ID == "hls.playlist-structure" && c.Status != "pass" {
			t.Errorf("playlist-structure conformance=%+v want pass", c)
		}
	}
}

func runHLSProbe(t *testing.T, srv *httptest.Server) model.Snapshot {
	t.Helper()
	cfg := DefaultConfig()
	cfg.URL = srv.URL + "/live.m3u8"
	cfg.Segments = 2
	cfg.Concurrency = 2
	eng := New(cfg)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	eng.Start(ctx)
	eng.Wait()
	return eng.Snapshot()
}

func TestHLSEngineInterstitialAssetListValid(t *testing.T) {
	seg1, err := os.ReadFile("testdata/ts/seg1.ts")
	if err != nil {
		t.Fatal(err)
	}
	seg2, err := os.ReadFile("testdata/ts/seg2.ts")
	if err != nil {
		t.Fatal(err)
	}
	playlist := `#EXTM3U
#EXT-X-VERSION:8
#EXT-X-TARGETDURATION:1
#EXT-X-MEDIA-SEQUENCE:1
#EXT-X-PROGRAM-DATE-TIME:2026-01-01T00:00:00.000Z
#EXT-X-DATERANGE:ID="ad1",CLASS="com.apple.hls.interstitial",START-DATE="2026-01-01T00:00:01.000Z",DURATION=1,X-ASSET-LIST="assets.json",X-RESUME-OFFSET=0
#EXT-X-DATERANGE:ID="ad2",CLASS="com.apple.hls.interstitial",START-DATE="2026-01-01T00:00:02.000Z",DURATION=1,X-ASSET-LIST="assets.json",X-RESUME-OFFSET=0
#EXT-X-DATERANGE:ID="pl1",CLASS="com.apple.hls.preload",START-DATE="2026-01-01T00:00:01.000Z",DURATION=2,X-URI="preload.json",X-TARGET-ID="ad1",X-TARGET-CLASS="com.apple.hls.interstitial"
#EXTINF:1.0,
seg1.ts?n=1
#EXTINF:1.0,
seg2.ts?n=2
#EXT-X-ENDLIST
`
	var assetHits, preloadHits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/live.m3u8":
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			fmt.Fprint(w, playlist)
		case "/assets.json":
			assetHits.Add(1)
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"ASSETS":[{"URI":"https://ads.example/ad1.m3u8","DURATION":5},{"URI":"https://ads.example/ad2.m3u8","DURATION":3.5}],"SKIP-CONTROL":{"OFFSET":5,"DURATION":10,"LABEL-ID":"Skip_One"}}`)
		case "/preload.json":
			preloadHits.Add(1)
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"ASSETS":[{"URI":"https://ads.example/pre.m3u8","DURATION":1.5}]}`)
		case "/seg1.ts":
			w.Header().Set("Content-Type", "video/mp2t")
			w.Write(seg1)
		case "/seg2.ts":
			w.Header().Set("Content-Type", "video/mp2t")
			w.Write(seg2)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	snap := runHLSProbe(t, srv)
	if snap.Status != "complete" || snap.Error != "" {
		t.Fatalf("status=%s err=%s issues=%+v", snap.Status, snap.Error, snap.Issues)
	}
	if got := assetHits.Load(); got != 1 {
		t.Errorf("assets.json fetched %d times, want 1 (cache/dedupe)", got)
	}
	if got := preloadHits.Load(); got != 1 {
		t.Errorf("preload.json fetched %d times, want 1", got)
	}
	foundFeat := false
	for _, f := range snap.Features {
		if f.Name == "Interstitials" {
			if f.Status != "yes" {
				t.Errorf("Interstitials status=%q detail=%q", f.Status, f.Detail)
			}
			for _, want := range []string{
				"2 interstitial EXT-X-DATERANGE tag(s)",
				"1 preload tag(s)",
				"1 asset list(s) · 2 asset(s)",
				"1 preload(s) fetched",
			} {
				if !strings.Contains(f.Detail, want) {
					t.Errorf("Interstitials detail %q missing %q", f.Detail, want)
				}
			}
			foundFeat = true
		}
	}
	if !foundFeat {
		t.Errorf("Interstitials feature missing: %+v", snap.Features)
	}
	for _, is := range snap.Issues {
		if is.Code == "interstitial-asset-list" || is.Code == "interstitial-preload" {
			t.Errorf("unexpected interstitial issue: %+v", is)
		}
	}
	for _, c := range snap.Conformance.Checks {
		if c.ID == "hls.playlist-structure" && c.Status != "pass" {
			t.Errorf("playlist-structure conformance=%+v want pass", c)
		}
	}
}

func TestHLSEngineInterstitialResourceErrors(t *testing.T) {
	seg1, err := os.ReadFile("testdata/ts/seg1.ts")
	if err != nil {
		t.Fatal(err)
	}
	seg2, err := os.ReadFile("testdata/ts/seg2.ts")
	if err != nil {
		t.Fatal(err)
	}
	playlist := `#EXTM3U
#EXT-X-VERSION:8
#EXT-X-TARGETDURATION:1
#EXT-X-MEDIA-SEQUENCE:1
#EXT-X-PROGRAM-DATE-TIME:2026-01-01T00:00:00.000Z
#EXT-X-DATERANGE:ID="ad1",CLASS="com.apple.hls.interstitial",START-DATE="2026-01-01T00:00:01.000Z",DURATION=15,X-ASSET-LIST="assets.json",X-RESUME-OFFSET=0
#EXT-X-DATERANGE:ID="pl1",CLASS="com.apple.hls.preload",START-DATE="2026-01-01T00:00:01.000Z",DURATION=2,X-URI="preload.bin",X-TARGET-ID="ad1",X-TARGET-CLASS="com.apple.hls.interstitial"
#EXTINF:1.0,
seg1.ts?n=1
#EXTINF:1.0,
seg2.ts?n=2
#EXT-X-ENDLIST
`
	const validAsset = `{"ASSETS":[{"URI":"https://ads.example/ad1.m3u8","DURATION":5}]}`
	const validPreload = "#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:1\n#EXT-X-MEDIA-SEQUENCE:1\n#EXTINF:1.0,\nseg1.ts?n=1\n#EXT-X-ENDLIST\n"
	cases := []struct {
		name          string
		assetStatus   int
		assetBody     string
		preloadStatus int
		preloadBody   string
		wantCode      string
		wantMsg       string
	}{
		{"asset-invalid-json", 200, `{bad`, 200, validPreload, "interstitial-asset-list", "invalid JSON"},
		{"asset-schema-errors", 200, `{"ASSETS":[{"URI":"relative.m3u8","DURATION":"5"}]}`, 200, validPreload, "interstitial-asset-list", "absolute URI"},
		{"asset-missing-assets-key", 200, `{"assets":[]}`, 200, validPreload, "interstitial-asset-list", "ASSETS"},
		{"asset-http-500", 500, "oops", 200, validPreload, "interstitial-asset-list", "fetch failed"},
		{"asset-empty-body", 200, "", 200, validPreload, "interstitial-asset-list", "empty body"},
		{"preload-http-500", 200, validAsset, 500, "oops", "interstitial-preload", "fetch failed"},
		{"preload-invalid-playlist", 200, validAsset, 200, "#EXTM3U\n#EXTINF:1,\nseg.ts\n", "interstitial-preload", "playlist invalid"},
		{"preload-invalid-master", 200, validAsset, 200, "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=abc\nv.m3u8\n", "interstitial-preload", "playlist invalid"},
		{"preload-invalid-asset-list", 200, validAsset, 200, `{"ASSETS":[{"URI":1}]}`, "interstitial-preload", "asset list invalid"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/live.m3u8":
					w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
					fmt.Fprint(w, playlist)
				case "/assets.json":
					if tc.assetStatus != 0 && tc.assetStatus != 200 {
						http.Error(w, tc.assetBody, tc.assetStatus)
						return
					}
					w.Header().Set("Content-Type", "application/json")
					fmt.Fprint(w, tc.assetBody)
				case "/preload.bin":
					if tc.preloadStatus != 0 && tc.preloadStatus != 200 {
						http.Error(w, tc.preloadBody, tc.preloadStatus)
						return
					}
					w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
					fmt.Fprint(w, tc.preloadBody)
				case "/seg1.ts":
					w.Header().Set("Content-Type", "video/mp2t")
					w.Write(seg1)
				case "/seg2.ts":
					w.Header().Set("Content-Type", "video/mp2t")
					w.Write(seg2)
				default:
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()
			snap := runHLSProbe(t, srv)
			if snap.Status != "complete" || snap.Error != "" {
				t.Fatalf("status=%s err=%s issues=%+v", snap.Status, snap.Error, snap.Issues)
			}
			found := false
			for _, is := range snap.Issues {
				if is.Code == tc.wantCode && strings.Contains(is.Message, tc.wantMsg) {
					found = true
				}
			}
			if !found {
				t.Errorf("missing issue %s containing %q; issues=%+v", tc.wantCode, tc.wantMsg, snap.Issues)
			}
			featWarn := false
			for _, f := range snap.Features {
				if f.Name == "Interstitials" && f.Status == "warn" && strings.Contains(f.Detail, "error(s)") {
					featWarn = true
				}
			}
			if !featWarn {
				t.Errorf("Interstitials feature not warn with error count: %+v", snap.Features)
			}
			confWarn := false
			for _, c := range snap.Conformance.Checks {
				if c.ID == "hls.playlist-structure" && c.Status == "warn" && strings.Contains(c.Detail, tc.wantCode) {
					confWarn = true
				}
			}
			if !confWarn {
				t.Errorf("playlist-structure conformance not warn: %+v", snap.Conformance.Checks)
			}
		})
	}
}
