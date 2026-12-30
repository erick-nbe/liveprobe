package engine

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"liveprobe/internal/model"
)

type deltaServerState struct {
	mu          sync.Mutex
	requests    int
	skipValues  []string
	firstNoSkip int
}

func serveDeltaTS(w http.ResponseWriter, r *http.Request, seg1, seg2 []byte) bool {
	switch r.URL.Path {
	case "/seg1.ts":
		w.Header().Set("Content-Type", "video/mp2t")
		w.Write(seg1)
		return true
	case "/seg2.ts":
		w.Header().Set("Content-Type", "video/mp2t")
		w.Write(seg2)
		return true
	}
	return false
}

func TestHLSPlaylistDeltaUpdates(t *testing.T) {
	seg1, err := os.ReadFile("testdata/ts/seg1.ts")
	if err != nil {
		t.Fatal(err)
	}
	seg2, err := os.ReadFile("testdata/ts/seg2.ts")
	if err != nil {
		t.Fatal(err)
	}
	fullLive := `#EXTM3U
#EXT-X-VERSION:10
#EXT-X-TARGETDURATION:1
#EXT-X-MEDIA-SEQUENCE:10
#EXT-X-SERVER-CONTROL:CAN-SKIP-UNTIL=6,CAN-SKIP-DATERANGES=YES,HOLD-BACK=3
#EXT-X-PROGRAM-DATE-TIME:2026-01-01T00:00:00.000Z
#EXT-X-DATERANGE:ID="ad-1",CLASS="com.example.ad",START-DATE="2026-01-01T00:00:01.000Z",DURATION=2
#EXTINF:1.0,
seg1.ts?n=10
#EXTINF:1.0,
seg2.ts?n=11
#EXTINF:1.0,
seg1.ts?n=12
`
	deltaV2 := `#EXTM3U
#EXT-X-VERSION:10
#EXT-X-TARGETDURATION:1
#EXT-X-MEDIA-SEQUENCE:10
#EXT-X-SERVER-CONTROL:CAN-SKIP-UNTIL=6,CAN-SKIP-DATERANGES=YES,HOLD-BACK=3
#EXT-X-SKIP:SKIPPED-SEGMENTS=2,RECENTLY-REMOVED-DATERANGES="ad-1"
#EXTINF:1.0,
seg1.ts?n=12
#EXTINF:1.0,
seg2.ts?n=13
`
	finalVOD := `#EXTM3U
#EXT-X-VERSION:3
#EXT-X-TARGETDURATION:1
#EXT-X-MEDIA-SEQUENCE:11
#EXTINF:1.0,
seg1.ts?n=11
#EXTINF:1.0,
seg2.ts?n=12
#EXT-X-ENDLIST
`
	st := &deltaServerState{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if serveDeltaTS(w, r, seg1, seg2) {
			return
		}
		if r.URL.Path != "/live.m3u8" {
			http.NotFound(w, r)
			return
		}
		skip := r.URL.Query().Get("_HLS_skip")
		st.mu.Lock()
		st.requests++
		n := st.requests
		st.skipValues = append(st.skipValues, skip)
		if skip == "" {
			st.firstNoSkip++
		}
		st.mu.Unlock()
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		switch {
		case skip != "" && skip == "v2" && n == 2:
			fmt.Fprint(w, deltaV2)
		case skip == "" && n == 1:
			fmt.Fprint(w, fullLive)
		default:
			fmt.Fprint(w, finalVOD)
		}
	}))
	defer srv.Close()
	cfg := DefaultConfig()
	cfg.URL = srv.URL + "/live.m3u8"
	cfg.Segments = 1
	cfg.Concurrency = 4
	cfg.Poll = 25 * time.Millisecond
	cfg.PlaylistTimeout = 2 * time.Second
	cfg.RequestTimeout = 3 * time.Second
	cfg.Duration = 3 * time.Second
	eng := New(cfg)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	eng.Start(ctx)
	eng.Wait()
	snap := eng.Snapshot()
	if snap.Status != "complete" || snap.Error != "" {
		t.Fatalf("status=%s err=%s issues=%+v", snap.Status, snap.Error, snap.Issues)
	}
	st.mu.Lock()
	vals := append([]string(nil), st.skipValues...)
	st.mu.Unlock()
	if len(vals) < 2 || vals[0] != "" || vals[1] != "v2" {
		t.Fatalf("skip query sequence=%v want [\"\" v2 ...]", vals)
	}
	foundFeat := false
	for _, f := range snap.Features {
		if f.Name == "Playlist Delta Updates" && f.Status == "yes" &&
			strings.Contains(f.Detail, "last skipped 2 segment(s)") && strings.Contains(f.Detail, "1 date range(s) removed") {
			foundFeat = true
		}
	}
	if !foundFeat {
		t.Errorf("Playlist Delta Updates feature wrong: %+v", snap.Features)
	}
	for _, is := range snap.Issues {
		if is.Code == "delta-fallback" || strings.HasPrefix(is.Code, "hls-spec-") || is.Code == "hls-holdback" || is.Code == "llhls-holdback" || is.Code == "llhls-partinf" {
			t.Errorf("unexpected issue: %+v", is)
		}
	}
	foundSeg13 := false
	for _, s := range snap.Segments {
		if s.Kind == model.KindSegment && strings.Contains(s.URL, "/seg2.ts?n=13") {
			foundSeg13 = true
		}
	}
	if !foundSeg13 {
		t.Errorf("delta new segment not probed: segs=%d stats=%+v variants=%+v issues=%+v", len(snap.Segments), snap.Stats, snap.Variants, snap.Issues)
	}
}

func TestHLSPlaylistDeltaFallbackFullPlaylist(t *testing.T) {
	seg1, err := os.ReadFile("testdata/ts/seg1.ts")
	if err != nil {
		t.Fatal(err)
	}
	seg2, err := os.ReadFile("testdata/ts/seg2.ts")
	if err != nil {
		t.Fatal(err)
	}
	fullLive := `#EXTM3U
#EXT-X-VERSION:9
#EXT-X-TARGETDURATION:1
#EXT-X-MEDIA-SEQUENCE:100
#EXT-X-SERVER-CONTROL:CAN-SKIP-UNTIL=6,HOLD-BACK=3
#EXTINF:1.0,
seg1.ts?n=100
#EXTINF:1.0,
seg2.ts?n=101
#EXTINF:1.0,
seg1.ts?n=102
`
	badDelta := `#EXTM3U
#EXT-X-VERSION:9
#EXT-X-TARGETDURATION:1
#EXT-X-MEDIA-SEQUENCE:90
#EXT-X-SERVER-CONTROL:CAN-SKIP-UNTIL=6,HOLD-BACK=3
#EXT-X-SKIP:SKIPPED-SEGMENTS=3
#EXTINF:1.0,
seg1.ts?n=93
#EXTINF:1.0,
seg2.ts?n=94
`
	fullFinal := `#EXTM3U
#EXT-X-VERSION:3
#EXT-X-TARGETDURATION:1
#EXT-X-MEDIA-SEQUENCE:101
#EXTINF:1.0,
seg1.ts?n=101
#EXTINF:1.0,
seg2.ts?n=102
#EXT-X-ENDLIST
`
	st := &deltaServerState{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if serveDeltaTS(w, r, seg1, seg2) {
			return
		}
		if r.URL.Path != "/live.m3u8" {
			http.NotFound(w, r)
			return
		}
		skip := r.URL.Query().Get("_HLS_skip")
		st.mu.Lock()
		st.requests++
		n := st.requests
		st.skipValues = append(st.skipValues, skip)
		if skip == "" {
			st.firstNoSkip++
		}
		st.mu.Unlock()
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		switch {
		case n == 1 && skip == "":
			fmt.Fprint(w, fullLive)
		case n == 2 && skip != "":
			fmt.Fprint(w, badDelta)
		default:
			fmt.Fprint(w, fullFinal)
		}
	}))
	defer srv.Close()
	cfg := DefaultConfig()
	cfg.URL = srv.URL + "/live.m3u8"
	cfg.Segments = 1
	cfg.Concurrency = 4
	cfg.Poll = 25 * time.Millisecond
	cfg.PlaylistTimeout = 2 * time.Second
	cfg.RequestTimeout = 3 * time.Second
	cfg.Duration = 3 * time.Second
	eng := New(cfg)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	eng.Start(ctx)
	eng.Wait()
	snap := eng.Snapshot()
	if snap.Status != "complete" || snap.Error != "" {
		t.Fatalf("status=%s err=%s issues=%+v", snap.Status, snap.Error, snap.Issues)
	}
	st.mu.Lock()
	vals := append([]string(nil), st.skipValues...)
	st.mu.Unlock()
	if len(vals) < 3 || vals[0] != "" || vals[1] != "YES" || vals[2] != "" {
		t.Fatalf("skip/fallback sequence=%v want [\"\" YES \"\" ...]", vals)
	}
	foundInfo := false
	for _, is := range snap.Issues {
		if is.Code == "delta-fallback" && is.Severity == model.SevInfo {
			foundInfo = true
		}
		if is.Code == "hls-spec-" || strings.HasPrefix(is.Code, "hls-spec-") || is.Code == "hls-holdback" {
			t.Errorf("unexpected structural issue: %+v", is)
		}
	}
	if !foundInfo {
		t.Errorf("delta-fallback info issue missing: %+v", snap.Issues)
	}
	for _, f := range snap.Features {
		if f.Name == "Playlist Delta Updates" && f.Status == "yes" {
			t.Errorf("delta update feature should not be set after fallback: %+v", f)
		}
	}
}
