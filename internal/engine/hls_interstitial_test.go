package engine

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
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
#EXT-X-DATERANGE:ID="pl1",CLASS="com.apple.hls.preload",START-DATE="2026-01-01T00:00:01.000Z",DURATION=2,X-URI="https://ads.example/ad.m3u8",X-TARGET-ID="ad1",X-TARGET-CLASS="com.apple.hls.interstitial"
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
			strings.Contains(f.Detail, "1 interstitial EXT-X-DATERANGE tag(s)") && strings.Contains(f.Detail, "1 preload tag(s)") {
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
		if strings.HasPrefix(is.Code, "hls-spec-") {
			t.Errorf("unexpected structural issue: %+v", is)
		}
	}
	for _, c := range snap.Conformance.Checks {
		if c.ID == "hls.playlist-structure" && c.Status != "pass" {
			t.Errorf("playlist-structure conformance=%+v want pass", c)
		}
	}
}
