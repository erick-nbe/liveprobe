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
	"time"
)

func TestHLSEnginePreloadHintsPartAndMap(t *testing.T) {
	tsSeg, err := os.ReadFile("testdata/ts/seg1.ts")
	if err != nil {
		t.Fatal(err)
	}
	initData, err := os.ReadFile("testdata/fmp4/aes_cbc_init.mp4")
	if err != nil {
		t.Fatal(err)
	}
	playlist := `#EXTM3U
#EXT-X-VERSION:9
#EXT-X-TARGETDURATION:1
#EXT-X-MEDIA-SEQUENCE:1
#EXT-X-PART-INF:PART-TARGET=0.5
#EXT-X-SERVER-CONTROL:CAN-BLOCK-RELOAD=NO,HOLD-BACK=3,PART-HOLD-BACK=1.0
#EXTINF:1.0,
seg1.ts
#EXT-X-PRELOAD-HINT:TYPE=PART,URI="hint-part.ts"
#EXT-X-PRELOAD-HINT:TYPE=MAP,URI="hint-map.mp4"
#EXT-X-PRELOAD-HINT:TYPE=MAP,URI="hint-map-dup.mp4"
`
	var segHits, partHits, mapHits, mapDupHits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/live.m3u8":
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			fmt.Fprint(w, playlist)
		case "/seg1.ts":
			segHits.Add(1)
			w.Header().Set("Content-Type", "video/mp2t")
			w.Write(tsSeg)
		case "/hint-part.ts":
			partHits.Add(1)
			w.Header().Set("Content-Type", "video/mp2t")
			w.Write(tsSeg)
		case "/hint-map.mp4":
			mapHits.Add(1)
			w.Header().Set("Content-Type", "video/mp4")
			w.Write(initData)
		case "/hint-map-dup.mp4":
			mapDupHits.Add(1)
			w.Header().Set("Content-Type", "video/mp4")
			w.Write(initData)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	cfg := DefaultConfig()
	cfg.URL = srv.URL + "/live.m3u8"
	cfg.Segments = 1
	cfg.Concurrency = 2
	cfg.Poll = 50 * time.Millisecond
	cfg.Duration = 900 * time.Millisecond
	eng := New(cfg)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	eng.Start(ctx)
	eng.Wait()
	snap := eng.Snapshot()
	if snap.Status != "complete" || snap.Error != "" {
		t.Fatalf("status=%s err=%s issues=%+v", snap.Status, snap.Error, snap.Issues)
	}
	if segHits.Load() < 1 {
		t.Errorf("segment not fetched")
	}
	if got := partHits.Load(); got != 1 {
		t.Errorf("PART preload hint fetched %d times, want 1", got)
	}
	if got := mapHits.Load(); got != 1 {
		t.Errorf("MAP preload hint fetched %d times, want 1", got)
	}
	if got := mapDupHits.Load(); got != 0 {
		t.Errorf("duplicate MAP preload hint fetched %d times, want 0", got)
	}
	for _, is := range snap.Issues {
		if is.Code == "hint-attr" || strings.Contains(is.Code, "hint") && is.Severity == "error" {
			t.Errorf("unexpected hint issue: %+v", is)
		}
	}
	found := false
	for _, f := range snap.Features {
		if f.Name == "Preload Hints" && f.Status == "yes" {
			found = true
		}
	}
	if !found {
		t.Errorf("Preload Hints feature missing: %+v", snap.Features)
	}
}
