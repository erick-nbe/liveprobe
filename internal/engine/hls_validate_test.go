package engine

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"liveprobe/internal/hls"
	"liveprobe/internal/model"
)

func serveHLSFixtures(t *testing.T, master, media string) *httptest.Server {
	t.Helper()
	seg1, err := os.ReadFile("testdata/ts/seg1.ts")
	if err != nil {
		t.Fatal(err)
	}
	seg2, err := os.ReadFile("testdata/ts/seg2.ts")
	if err != nil {
		t.Fatal(err)
	}
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/master.m3u8":
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			fmt.Fprint(w, master)
		case "/media.m3u8":
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			fmt.Fprint(w, media)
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
}

const engineValidHLSMaster = `#EXTM3U
#EXT-X-VERSION:4
#EXT-X-STREAM-INF:BANDWIDTH=1000000,RESOLUTION=640x360,CODECS="avc1.42e01e,mp4a.40.2"
media.m3u8
`

const engineValidHLSMedia = `#EXTM3U
#EXT-X-VERSION:3
#EXT-X-TARGETDURATION:1
#EXT-X-MEDIA-SEQUENCE:1
#EXT-X-PLAYLIST-TYPE:VOD
#EXTINF:1.0,
seg1.ts
#EXTINF:1.0,
seg2.ts
#EXT-X-ENDLIST
`

func TestHLSEnginePlaylistValidationFeature(t *testing.T) {
	srv := serveHLSFixtures(t, engineValidHLSMaster, engineValidHLSMedia)
	defer srv.Close()
	cfg := DefaultConfig()
	cfg.URL = srv.URL + "/master.m3u8"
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
		if f.Name == "HLS validation" && f.Status == "yes" && strings.Contains(f.Detail, "RFC 8216bis") {
			foundFeat = true
		}
	}
	if !foundFeat {
		t.Errorf("HLS validation feature missing/wrong: %+v", snap.Features)
	}
	for _, is := range snap.Issues {
		if strings.HasPrefix(is.Code, "hls-spec-") || is.Code == "hls-holdback" || is.Code == "llhls-partinf" || is.Code == "llhls-holdback" {
			t.Errorf("unexpected structural issue: %+v", is)
		}
	}
	foundConf := false
	for _, c := range snap.Conformance.Checks {
		if c.ID == "hls.playlist-structure" {
			foundConf = true
			if c.Status != "pass" {
				t.Errorf("playlist structure conformance=%+v want pass", c)
			}
		}
	}
	if !foundConf {
		t.Errorf("missing hls.playlist-structure conformance check: %+v", snap.Conformance.Checks)
	}
}

func TestHLSEnginePlaylistValidationIssues(t *testing.T) {
	badMedia := `#EXTM3U
#EXT-X-VERSION:3
#EXT-X-TARGETDURATION:1
#EXT-X-MEDIA-SEQUENCE:1
#EXT-X-PLAYLIST-TYPE:LIVE
#EXT-X-START:PRECISE=YES
#EXT-X-PROGRAM-DATE-TIME:not-a-date
#EXTINF:1.0,
seg1.ts
#EXTINF:1.0,
seg2.ts
#EXT-X-ENDLIST
`
	srv := serveHLSFixtures(t, engineValidHLSMaster, badMedia)
	defer srv.Close()
	cfg := DefaultConfig()
	cfg.URL = srv.URL + "/media.m3u8"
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
	wantCodes := map[string]bool{"hls-spec-playlist-type": false, "hls-spec-start": false, "hls-spec-pdt": false}
	for _, is := range snap.Issues {
		if _, ok := wantCodes[is.Code]; ok {
			if is.Severity != model.SevWarn {
				t.Errorf("issue %s severity=%s want warn", is.Code, is.Severity)
			}
			wantCodes[is.Code] = true
		}
	}
	for code, ok := range wantCodes {
		if !ok {
			t.Errorf("missing issue %s; issues=%+v", code, snap.Issues)
		}
	}
	foundFeat := false
	for _, f := range snap.Features {
		if f.Name == "HLS validation" && f.Status == "warn" && strings.Contains(f.Detail, "structural violation") {
			foundFeat = true
		}
	}
	if !foundFeat {
		t.Errorf("HLS validation feature not warn: %+v", snap.Features)
	}
	foundConf := false
	for _, c := range snap.Conformance.Checks {
		if c.ID == "hls.playlist-structure" {
			foundConf = true
			if c.Status != "warn" || !strings.Contains(c.Detail, "hls-spec-") {
				t.Errorf("playlist structure conformance=%+v want warn with issue detail", c)
			}
		}
	}
	if !foundConf {
		t.Errorf("missing hls.playlist-structure conformance check")
	}
}

func TestSetHLSViolationsLockedReplacesPerVariant(t *testing.T) {
	e := &Engine{issueIdx: map[string]int{}}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.addIssueLocked(model.SevWarn, "hls-spec-old", "v1", "old", "old")
	e.addIssueLocked(model.SevWarn, "keep-code", "v1", "keep", "keep")
	e.addIssueLocked(model.SevWarn, "hls-spec-master", "", "master", "master")
	e.addIssueLocked(model.SevWarn, "llhls-holdback", "v1", "old-hb", "old hb")
	e.setHLSViolationsLocked("v1", "HLS media playlist: ", []hls.Violation{
		{Code: "version", Message: "declared version too low"},
		{Code: "llhls-holdback", Message: "PART-HOLD-BACK too low"},
	})
	var got []string
	for _, is := range e.issues {
		got = append(got, is.Code+"|"+is.VariantID+"|"+is.Message)
	}
	joined := strings.Join(got, "\n")
	for _, gone := range []string{"hls-spec-old", "old hb"} {
		if strings.Contains(joined, gone) {
			t.Errorf("stale issue %q not removed:\n%s", gone, joined)
		}
	}
	for _, want := range []string{"hls-spec-version|v1|HLS media playlist: declared version too low", "llhls-holdback|v1|HLS media playlist: PART-HOLD-BACK too low", "keep-code|v1|keep", "hls-spec-master||master"} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing issue %q in:\n%s", want, joined)
		}
	}
	// Replacing again with an empty list clears only that scope's spec issues.
	e.setHLSViolationsLocked("v1", "HLS media playlist: ", nil)
	joined = ""
	for _, is := range e.issues {
		joined += is.Code + "|" + is.VariantID + "\n"
	}
	if strings.Contains(joined, "hls-spec-version") || strings.Contains(joined, "llhls-holdback") {
		t.Errorf("spec issues not cleared: %s", joined)
	}
	if !strings.Contains(joined, "keep-code|v1") || !strings.Contains(joined, "hls-spec-master|") {
		t.Errorf("unrelated issues lost: %s", joined)
	}
}

func TestHLSBitrateWithinTolerance(t *testing.T) {
	cases := []struct {
		declared, measured float64
		want               bool
	}{
		{1000, 900, true}, {1000, 1100, true}, {1000, 899.9, false}, {1000, 1100.1, false},
		{0, 500, true}, {1000, 0, true}, {500, 499.9, true},
	}
	for _, tc := range cases {
		if got := bitrateWithinTolerance(tc.declared, tc.measured); got != tc.want {
			t.Errorf("bitrateWithinTolerance(%v,%v)=%v want %v", tc.declared, tc.measured, got, tc.want)
		}
	}
}

func TestHLSEngineBitrateMismatch(t *testing.T) {
	bad := `#EXTM3U
#EXT-X-VERSION:4
#EXT-X-TARGETDURATION:1
#EXT-X-MEDIA-SEQUENCE:1
#EXT-X-BITRATE:1
#EXTINF:1.0,
seg1.ts
#EXT-X-ENDLIST
`
	srv := serveHLSFixtures(t, engineValidHLSMaster, bad)
	defer srv.Close()
	cfg := DefaultConfig()
	cfg.URL = srv.URL + "/media.m3u8"
	cfg.Segments = 1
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
	found := false
	for _, is := range snap.Issues {
		if is.Code == "hls-spec-bitrate" && is.Severity == model.SevWarn && strings.Contains(is.Message, "EXT-X-BITRATE 1 kbps") && strings.Contains(is.Message, "outside 90%-110%") {
			found = true
		}
	}
	if !found {
		t.Errorf("missing hls-spec-bitrate mismatch issue: %+v", snap.Issues)
	}
	featWarn := false
	for _, f := range snap.Features {
		if f.Name == "HLS validation" && f.Status == "warn" {
			featWarn = true
		}
	}
	if !featWarn {
		t.Errorf("HLS validation feature not warn: %+v", snap.Features)
	}
	confWarn := false
	for _, c := range snap.Conformance.Checks {
		if c.ID == "hls.playlist-structure" && c.Status == "warn" && strings.Contains(c.Detail, "hls-spec-bitrate") {
			confWarn = true
		}
	}
	if !confWarn {
		t.Errorf("hls.playlist-structure not warn for bitrate mismatch: %+v", snap.Conformance.Checks)
	}
}
