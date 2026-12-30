package engine

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"liveprobe/internal/hls"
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

func TestHLSDeltQueryAndFreshness(t *testing.T) {
	pl := &hls.MediaPlaylist{ServerControl: &hls.ServerControl{CanSkipUntil: 10}, TargetDuration: 1}
	r := &hlsRunner{seenAny: true, seenFirst: 10, seenLast: 20}
	if !r.canRequestDelta(pl, time.Now()) {
		t.Errorf("fresh previous window should allow delta request")
	}
	if r.canRequestDelta(pl, time.Now().Add(-6*time.Second)) {
		t.Errorf("stale previous window (> half Skip Boundary) must not request delta")
	}
	if r.canRequestDelta(&hls.MediaPlaylist{EndList: true, ServerControl: pl.ServerControl}, time.Now()) {
		t.Errorf("ENDLIST playlist must not request delta")
	}
	if r.canRequestDelta(&hls.MediaPlaylist{ServerControl: &hls.ServerControl{CanSkipUntil: 0}}, time.Now()) {
		t.Errorf("missing CAN-SKIP-UNTIL must not request delta")
	}
	plSkip := &hls.MediaPlaylist{MediaSequence: 10, SkipSegments: 3}
	if (&hlsRunner{}).deltaBaseOK(plSkip) {
		t.Errorf("delta without previous window must be rejected")
	}
	if !r.deltaBaseOK(&hls.MediaPlaylist{MediaSequence: 15, SkipSegments: 3}) {
		t.Errorf("skipped prefix inside [10,20] should be accepted")
	}
	if r.deltaBaseOK(&hls.MediaPlaylist{MediaSequence: 19, SkipSegments: 3}) {
		t.Errorf("skipped prefix crossing end of previous window must be rejected")
	}

	plV2 := &hls.MediaPlaylist{ServerControl: &hls.ServerControl{CanSkipUntil: 10, CanSkipDateRanges: true}}
	u := addDeltaQuery("https://example.test/live.m3u8?_HLS_msn=5&_HLS_part=2", plV2)
	parsed, err := url.Parse(u)
	if err != nil {
		t.Fatal(err)
	}
	q := parsed.Query()
	if q.Get("_HLS_skip") != "v2" || q.Get("_HLS_msn") != "5" || q.Get("_HLS_part") != "2" {
		t.Errorf("addDeltaQuery v2 query=%v (%s)", q, u)
	}
	plain := addDeltaQuery("https://example.test/live.m3u8", pl)
	if !strings.Contains(plain, "_HLS_skip=YES") {
		t.Errorf("addDeltaQuery YES=%s", plain)
	}
	stripped := stripDeltaQuery(u)
	if strings.Contains(stripped, "_HLS_skip") || !strings.Contains(stripped, "_HLS_msn=5") || !strings.Contains(stripped, "_HLS_part=2") {
		t.Errorf("stripDeltaQuery=%s", stripped)
	}
}

func TestHLSBlockingReloadWithDeltaUpdate(t *testing.T) {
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
#EXT-X-MEDIA-SEQUENCE:10
#EXT-X-SERVER-CONTROL:CAN-BLOCK-RELOAD=YES,CAN-SKIP-UNTIL=6,HOLD-BACK=3
#EXTINF:1.0,
s10.ts
#EXTINF:1.0,
s11.ts
#EXTINF:1.0,
s12.ts
`
	delta := `#EXTM3U
#EXT-X-VERSION:9
#EXT-X-TARGETDURATION:1
#EXT-X-MEDIA-SEQUENCE:10
#EXT-X-SERVER-CONTROL:CAN-BLOCK-RELOAD=YES,CAN-SKIP-UNTIL=6,HOLD-BACK=3
#EXT-X-SKIP:SKIPPED-SEGMENTS=2
#EXTINF:1.0,
s12.ts
#EXTINF:1.0,
s13.ts
`
	finalVOD := `#EXTM3U
#EXT-X-VERSION:3
#EXT-X-TARGETDURATION:1
#EXT-X-MEDIA-SEQUENCE:11
#EXTINF:1.0,
s11.ts
#EXTINF:1.0,
s12.ts
#EXTINF:1.0,
s13.ts
#EXT-X-ENDLIST
`
	var mu sync.Mutex
	var queries []string
	blockingCount := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/s10.ts", "/s11.ts", "/s12.ts", "/s13.ts":
			w.Header().Set("Content-Type", "video/mp2t")
			if r.URL.Path == "/s10.ts" || r.URL.Path == "/s12.ts" || r.URL.Path == "/s13.ts" {
				w.Write(seg1)
			} else {
				w.Write(seg2)
			}
		case "/live.m3u8":
			q := r.URL.Query()
			mu.Lock()
			queries = append(queries, r.URL.RawQuery)
			isBlocking := q.Get("_HLS_msn") != ""
			if isBlocking {
				blockingCount++
			}
			bc := blockingCount
			mu.Unlock()
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			switch {
			case q.Get("_HLS_msn") == "" && len(queries) == 1:
				fmt.Fprint(w, fullLive)
			case isBlocking && bc == 1:
				fmt.Fprint(w, delta)
			default:
				fmt.Fprint(w, finalVOD)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	cfg := DefaultConfig()
	cfg.URL = srv.URL + "/live.m3u8"
	cfg.Segments = 1
	cfg.Concurrency = 4
	cfg.Poll = 0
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
	mu.Lock()
	qs := append([]string(nil), queries...)
	mu.Unlock()
	if len(qs) < 2 {
		t.Fatalf("queries=%v want initial + blocking", qs)
	}
	parsed, err := url.Parse("https://example.test/live.m3u8?" + qs[1])
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Query().Get("_HLS_msn") != "13" || parsed.Query().Get("_HLS_skip") != "YES" {
		t.Errorf("blocking reload query=%q want _HLS_msn=13&_HLS_skip=YES", qs[1])
	}
	foundFeat := false
	for _, f := range snap.Features {
		if f.Name == "Playlist Delta Updates" && f.Status == "yes" && strings.Contains(f.Detail, "last skipped 2 segment(s)") {
			foundFeat = true
		}
	}
	if !foundFeat {
		t.Errorf("Playlist Delta Updates feature wrong: %+v", snap.Features)
	}
	foundNew := false
	for _, s := range snap.Segments {
		if s.Kind == model.KindSegment && strings.Contains(s.URL, "/s13.ts") {
			foundNew = true
		}
	}
	if !foundNew {
		t.Errorf("new delta segment s13.ts not probed: %+v", snap.Segments)
	}
	for _, is := range snap.Issues {
		if is.Code == "delta-fallback" || strings.HasPrefix(is.Code, "hls-spec-") {
			t.Errorf("unexpected issue: %+v", is)
		}
	}
}
