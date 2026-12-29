package engine

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"liveprobe/internal/model"
)

// TestLHLSMock exercises LHLS EXT-X-PREFETCH handling, X-Prefetch header
// detection, retry of not-yet-available prefetched segments, dedupe between a
// prefetched item and its later playlist entry, and progressive chunk analysis.
func TestLHLSMock(t *testing.T) {
	seg1, err := os.ReadFile("testdata/ts/seg1.ts")
	if err != nil {
		t.Fatal(err)
	}
	seg2, err := os.ReadFile("testdata/ts/seg2.ts")
	if err != nil {
		t.Fatal(err)
	}
	var seg2Hits, seg3Hits, playlistHits atomic.Int64

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/live.m3u8":
			playlistHits.Add(1)
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			w.Header().Set("X-Prefetch", "part,full")
			var body string
			if seg2Hits.Load() < 3 {
				body = "#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:1\n#EXT-X-MEDIA-SEQUENCE:1\n" +
					"#EXTINF:1.0,\n/seg1.ts\n#EXT-X-PREFETCH:/seg2.ts\n"
			} else {
				body = "#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:1\n#EXT-X-MEDIA-SEQUENCE:1\n" +
					"#EXTINF:1.0,\n/seg1.ts\n#EXTINF:1.0,\n/seg2.ts\n#EXT-X-PREFETCH:/seg3.ts\n"
			}
			fmt.Fprint(w, body)
		case "/seg1.ts":
			w.Header().Set("Content-Type", "video/mp2t")
			w.Header().Set("Content-Length", fmt.Sprintf("%d", len(seg1)))
			w.Write(seg1)
		case "/seg2.ts":
			n := seg2Hits.Add(1)
			if n < 3 {
				w.Header().Set("Cache-Control", "no-store")
				http.Error(w, "not ready yet", http.StatusNotFound)
				return
			}
			serveChunked(w, seg2, 24*1024, 25*time.Millisecond)
		case "/seg3.ts":
			seg3Hits.Add(1)
			serveChunked(w, seg2, 24*1024, 25*time.Millisecond)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cfg := DefaultConfig()
	cfg.URL = srv.URL + "/live.m3u8"
	cfg.Segments = 2
	cfg.Concurrency = 8
	cfg.Poll = 60 * time.Millisecond
	cfg.Duration = 1600 * time.Millisecond
	cfg.PlaylistTimeout = 2 * time.Second
	cfg.RequestTimeout = 3 * time.Second
	eng := New(cfg)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	eng.Start(ctx)
	eng.Wait()
	snap := eng.Snapshot()
	if snap.Status != "complete" {
		t.Fatalf("status=%s err=%s", snap.Status, snap.Error)
	}
	if snap.Head.Protocol != "LHLS" {
		t.Errorf("protocol=%q want LHLS", snap.Head.Protocol)
	}
	if !snap.Head.LowLatency || !snap.Head.Chunked || !snap.Head.Live {
		t.Errorf("head flags lowLatency=%v chunked=%v live=%v", snap.Head.LowLatency, snap.Head.Chunked, snap.Head.Live)
	}
	hasPrefetch := false
	for _, f := range snap.Features {
		if f.Name == "LHLS Prefetch" && f.Status == "yes" && contains(f.Detail, "X-Prefetch header") {
			hasPrefetch = true
		}
	}
	if !hasPrefetch {
		t.Errorf("LHLS Prefetch feature missing/wrong: %+v", snap.Features)
	}
	if got := seg2Hits.Load(); got != 3 {
		t.Errorf("seg2 hits=%d want 3 (two 404 + one streaming success, no duplicate after playlist lists it)", got)
	}
	if got := seg3Hits.Load(); got < 1 {
		t.Errorf("seg3 hits=%d want >=1", got)
	}
	if playlistHits.Load() < 3 {
		t.Errorf("playlist fetched %d times", playlistHits.Load())
	}
	foundSeg2, foundSeg3, foundSeg1 := false, false, false
	for _, r := range snap.Segments {
		switch {
		case r.URL == srv.URL+"/seg2.ts" && r.Valid:
			foundSeg2 = true
			if r.Kind != "prefetch" {
				t.Errorf("seg2 success kind=%s want prefetch", r.Kind)
			}
			if !r.Streaming {
				t.Errorf("seg2 success should be streaming=true")
			}
			if r.Bytes != int64(len(seg2)) {
				t.Errorf("seg2 bytes=%d want %d", r.Bytes, len(seg2))
			}
			if len(r.ChunkEvents) < 2 {
				t.Errorf("seg2 chunk events=%d want >=2 (progressive analysis)", len(r.ChunkEvents))
			}
			if r.VideoSamples != 25 {
				t.Errorf("seg2 video samples=%d want 25", r.VideoSamples)
			}
			if !r.KeyframeFirst || r.Keyframes != 1 {
				t.Errorf("seg2 keyframe stats first=%v kf=%d", r.KeyframeFirst, r.Keyframes)
			}
			if r.Valid && len(r.Warnings) > 0 {
				t.Errorf("seg2 unexpected warnings: %v", r.Warnings)
			}
		case r.URL == srv.URL+"/seg3.ts" && r.Valid:
			foundSeg3 = true
			if r.Kind != "prefetch" || !r.Streaming {
				t.Errorf("seg3 success kind=%s streaming=%v", r.Kind, r.Streaming)
			}
		case r.URL == srv.URL+"/seg1.ts" && r.Valid:
			foundSeg1 = true
			if r.Kind != "segment" || r.Streaming {
				t.Errorf("seg1 kind=%s streaming=%v", r.Kind, r.Streaming)
			}
		}
	}
	if !foundSeg1 || !foundSeg2 || !foundSeg3 {
		t.Errorf("missing valid results seg1=%v seg2=%v seg3=%v (results=%d)", foundSeg1, foundSeg2, foundSeg3, len(snap.Segments))
		for _, r := range snap.Segments {
			t.Logf("res kind=%s valid=%v bytes=%d err=%s url=%s", r.Kind, r.Valid, r.Bytes, r.Error, r.URL)
		}
	}
	// seg1 initial backfill only (one segment, no parts).
	if snap.Stats.Valid < 3 {
		t.Errorf("valid=%d want >=3", snap.Stats.Valid)
	}
	if snap.Stats.Failed != 0 {
		t.Errorf("retried prefetch attempts must not count as final failures: failed=%d", snap.Stats.Failed)
	}
	// Health should not be perfect because initial prefetch attempts failed 404.
	if snap.Health.Errors != 0 {
		t.Errorf("health errors=%d want 0", snap.Health.Errors)
	}
}

func serveChunked(w http.ResponseWriter, data []byte, chunk int, delay time.Duration) {
	w.Header().Set("Content-Type", "video/mp2t")
	// No Content-Length: HTTP/1.1 chunked transfer via flushing.
	w.WriteHeader(http.StatusOK)
	fl, _ := w.(http.Flusher)
	for off := 0; off < len(data); off += chunk {
		end := off + chunk
		if end > len(data) {
			end = len(data)
		}
		if _, err := w.Write(data[off:end]); err != nil {
			return
		}
		if fl != nil {
			fl.Flush()
		}
		time.Sleep(delay)
	}
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (func() bool {
		for i := 0; i+len(sub) <= len(s); i++ {
			if s[i:i+len(sub)] == sub {
				return true
			}
		}
		return false
	})()
}

// TestHLSMasterRefreshAndIFrame validates live master playlist refresh adding
// new variants/renditions and probing EXT-X-I-FRAME-STREAM-INF playlists.
func TestHLSMasterRefreshAndIFrame(t *testing.T) {
	seg1, err := os.ReadFile("testdata/ts/seg1.ts")
	if err != nil {
		t.Fatal(err)
	}
	var masterHits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/master.m3u8":
			n := masterHits.Add(1)
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			// Rotating query tokens mimic signed CDN URLs: logical identity is
			// stable while the raw playlist URI changes on every master refresh.
			body := "#EXTM3U\n#EXT-X-VERSION:7\n#EXT-X-INDEPENDENT-SEGMENTS\n" +
				fmt.Sprintf("#EXT-X-STREAM-INF:BANDWIDTH=1000000,RESOLUTION=320x180,CODECS=\"avc1.42c00d,mp4a.40.2\"\n/live.m3u8?token=%d\n", n)
			if n >= 3 {
				body += fmt.Sprintf("#EXT-X-STREAM-INF:BANDWIDTH=500000,RESOLUTION=160x90,CODECS=\"avc1.42c00d\"\n/live2.m3u8?token=%d\n", n)
			}
			body += fmt.Sprintf("#EXT-X-I-FRAME-STREAM-INF:BANDWIDTH=100000,RESOLUTION=320x180,CODECS=\"avc1.42c00d\",URI=\"/iframe.m3u8?token=%d\"\n", n)
			fmt.Fprint(w, body)
		case "/live.m3u8", "/live2.m3u8":
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			fmt.Fprint(w, "#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:1\n#EXT-X-MEDIA-SEQUENCE:1\n#EXTINF:1.0,\n/seg1.ts\n")
		case "/iframe.m3u8":
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			// Byte range 564..9399 of seg1.ts contains only the first video PES
			// (SPS/PPS + IDR) and no PAT/PMT, mimicking real I-frame playlists.
			fmt.Fprint(w, "#EXTM3U\n#EXT-X-VERSION:7\n#EXT-X-TARGETDURATION:1\n#EXT-X-PLAYLIST-TYPE:VOD\n#EXT-X-I-FRAMES-ONLY\n#EXTINF:1.0,\n#EXT-X-BYTERANGE:8836@564\n/iframe_seg.ts\n#EXT-X-ENDLIST\n")
		case "/seg1.ts":
			w.Header().Set("Content-Type", "video/mp2t")
			w.Write(seg1)
		case "/iframe_seg.ts":
			w.Header().Set("Content-Type", "video/mp2t")
			if r.Header.Get("Range") != "bytes=564-9399" {
				http.Error(w, "expected I-frame byte range", http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Range", fmt.Sprintf("bytes 564-9399/%d", len(seg1)))
			w.WriteHeader(http.StatusPartialContent)
			w.Write(seg1[564:9400])
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cfg := DefaultConfig()
	cfg.URL = srv.URL + "/master.m3u8"
	cfg.Segments = 1
	cfg.Concurrency = 8
	cfg.Poll = 60 * time.Millisecond
	cfg.Duration = 1300 * time.Millisecond
	eng := New(cfg)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	eng.Start(ctx)
	eng.Wait()
	snap := eng.Snapshot()
	if snap.Status != "complete" {
		t.Fatalf("status=%s err=%s", snap.Status, snap.Error)
	}
	if masterHits.Load() < 4 {
		t.Fatalf("master refresh hits=%d want >=4", masterHits.Load())
	}
	names := map[string]modelVariant{}
	iframeCount := 0
	for _, v := range snap.Variants {
		// URLs must have been refreshed to the latest master token, without
		// creating duplicate variants when tokens rotate.
		u := v.URL
		if i := strings.IndexByte(u, '?'); i >= 0 {
			u = u[:i]
		}
		names[u] = modelVariant{name: v.Name, kind: v.Kind, status: v.Status, valid: v.Valid, sched: v.Scheduled}
		if v.Kind == "iframe" {
			iframeCount++
			if !strings.Contains(v.URL, "token=") {
				t.Errorf("iframe URL lost token: %s", v.URL)
			}
		}
	}
	if len(snap.Variants) != 3 {
		t.Errorf("variants=%d want 3 (no duplicates from rotating URLs): %+v", len(snap.Variants), snap.Variants)
	}
	live1, ok := names[srv.URL+"/live.m3u8"]
	if !ok || live1.status != "live" {
		t.Errorf("live1 variant missing/wrong: %+v all=%+v", live1, names)
	}
	live2, ok := names[srv.URL+"/live2.m3u8"]
	if !ok {
		t.Errorf("live2 variant added by master refresh missing; variants=%+v", names)
	} else if live2.valid < 1 {
		t.Errorf("live2 valid=%d want >=1", live2.valid)
	}
	ifr, ok := names[srv.URL+"/iframe.m3u8"]
	if !ok {
		t.Fatalf("iframe variant missing; variants=%+v", names)
	}
	if ifr.kind != "iframe" || ifr.valid < 1 || ifr.status != "done" || iframeCount != 1 {
		t.Errorf("iframe variant wrong: %+v iframeCount=%d", ifr, iframeCount)
	}
	hasIFrameFeature, hasUpdateIssue, iframeSeg := false, false, false
	for _, f := range snap.Features {
		if f.Name == "I-frame playlists" && f.Status == "yes" {
			hasIFrameFeature = true
		}
	}
	for _, is := range snap.Issues {
		if is.Code == "master-update" {
			hasUpdateIssue = true
		}
	}
	for _, r := range snap.Segments {
		if r.URL == srv.URL+"/iframe_seg.ts" && r.Range == "bytes=564-9399" && r.Valid && r.Kind == "segment" {
			if r.VideoSamples < 1 || r.Keyframes < 1 || r.PATSeen || r.PMTSeen {
				t.Errorf("I-frame byte-range analysis wrong: samples=%d keys=%d pat=%v pmt=%v warnings=%v",
					r.VideoSamples, r.Keyframes, r.PATSeen, r.PMTSeen, r.Warnings)
			}
			iframeSeg = true
		}
	}
	if !hasIFrameFeature || !hasUpdateIssue || !iframeSeg {
		t.Errorf("features=%v issues=%v iframeSeg=%v", hasIFrameFeature, hasUpdateIssue, iframeSeg)
	}
	// Root manifest summary should reflect multiple refreshes.
	if len(snap.Manifests) == 0 || snap.Manifests[0].RefreshNum < 2 {
		t.Errorf("root manifest refresh info missing")
	}
}

type modelVariant struct {
	name   string
	kind   string
	status string
	valid  int
	sched  int
}

// TestTwitchPrefetchAlias verifies Twitch's EXT-X-TWITCH-PREFETCH alias is
// scheduled as LHLS prefetch and surfaced with the actual tag name.
func TestTwitchPrefetchAlias(t *testing.T) {
	seg1, err := os.ReadFile("testdata/ts/seg1.ts")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/live.m3u8":
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			fmt.Fprint(w, "#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:2\n#EXT-X-MEDIA-SEQUENCE:10\n"+
				"#EXT-X-TWITCH-LIVE-SEQUENCE:10\n#EXT-X-TWITCH-ELAPSED-SECS:20.0\n#EXT-X-TWITCH-TOTAL-SECS:22.0\n"+
				"#EXTINF:2.0,live\n/seg1.ts\n#EXT-X-TWITCH-PREFETCH:/seg2.ts\n")
		case "/seg1.ts", "/seg2.ts":
			w.Header().Set("Content-Type", "video/mp2t")
			w.Write(seg1)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	cfg := DefaultConfig()
	cfg.URL = srv.URL + "/live.m3u8"
	cfg.Segments = 1
	cfg.Concurrency = 4
	cfg.Poll = 60 * time.Millisecond
	cfg.Duration = 700 * time.Millisecond
	eng := New(cfg)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	eng.Start(ctx)
	eng.Wait()
	snap := eng.Snapshot()
	if snap.Head.Protocol != "LHLS" {
		t.Errorf("protocol=%q want LHLS", snap.Head.Protocol)
	}
	foundPrefetch := false
	for _, r := range snap.Segments {
		if r.URL == srv.URL+"/seg2.ts" && r.Kind == "prefetch" && r.Valid {
			foundPrefetch = true
		}
	}
	if !foundPrefetch {
		t.Errorf("Twitch prefetch task missing/invalid: %+v", snap.Segments)
	}
	foundFeature := false
	for _, f := range snap.Features {
		if f.Name == "LHLS Prefetch" && f.Status == "yes" && strings.Contains(f.Detail, "#EXT-X-TWITCH-PREFETCH") {
			foundFeature = true
		}
	}
	if !foundFeature {
		t.Errorf("LHLS Prefetch feature missing Twitch tag: %+v", snap.Features)
	}
	for _, is := range snap.Issues {
		if strings.Contains(strings.ToLower(is.Message), "unknown") && strings.Contains(is.Message, "TWITCH") {
			t.Errorf("Twitch tag flagged unknown: %s", is.Message)
		}
	}
}

// TestLiveRetryNotCountedAsFailure checks transient live HTTP 425 retries do
// not inflate final failed counters or leave error issues once the segment is
// successfully retried.
func TestLiveRetryNotCountedAsFailure(t *testing.T) {
	seg1, err := os.ReadFile("testdata/ts/seg1.ts")
	if err != nil {
		t.Fatal(err)
	}
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/live.m3u8":
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			fmt.Fprint(w, "#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:1\n#EXT-X-MEDIA-SEQUENCE:1\n#EXTINF:1.0,\n/seg.ts\n")
		case "/seg.ts":
			if hits.Add(1) <= 2 {
				w.Header().Set("Retry-After", "0.1")
				http.Error(w, "too early", http.StatusTooEarly)
				return
			}
			w.Header().Set("Content-Type", "video/mp2t")
			w.Write(seg1)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	cfg := DefaultConfig()
	cfg.URL = srv.URL + "/live.m3u8"
	cfg.Segments = 1
	cfg.Concurrency = 4
	cfg.Poll = 70 * time.Millisecond
	cfg.Duration = 1100 * time.Millisecond
	eng := New(cfg)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	eng.Start(ctx)
	eng.Wait()
	snap := eng.Snapshot()
	if hits.Load() < 3 {
		t.Fatalf("segment hits=%d want >=3 (two 425 + success)", hits.Load())
	}
	validSeg := false
	for _, r := range snap.Segments {
		if r.URL == srv.URL+"/seg.ts" && r.Valid && r.HTTPStatus == 200 {
			validSeg = true
		}
		if r.HTTPStatus == 425 {
			t.Errorf("transient 425 retry should not be retained as a result record: %+v", r)
		}
	}
	if !validSeg {
		t.Fatalf("valid retried segment missing: %+v", snap.Segments)
	}
	if snap.Stats.Failed != 0 {
		t.Errorf("stats failed=%d want 0", snap.Stats.Failed)
	}
	sawPending := false
	for _, is := range snap.Issues {
		if is.Severity == model.SevError {
			t.Errorf("unexpected error issue: %s %s", is.Code, is.Message)
		}
		if is.Code == "retry-pending" {
			sawPending = true
		}
	}
	if !sawPending {
		t.Errorf("retry-pending info issue missing: %+v", snap.Issues)
	}
}

func TestLCEVCSEISuppressesResolutionMismatch(t *testing.T) {
	e := New(DefaultConfig())
	vs := newVariantState("v1", "1080p30", "hls", "video", "https://cdn.example/v.m3u8")
	vs.snap.Declared.Width, vs.snap.Declared.Height = 1920, 1080
	res := &model.SegmentResult{
		Valid: true, LCEVC: true,
		Tracks: []model.Track{{Kind: "video", Codec: "avc1.64001f", Width: 960, Height: 540, LCEVC: true}},
	}
	e.mu.Lock()
	e.checkDeclaredLocked(vs, res)
	e.mu.Unlock()
	for _, is := range e.issues {
		if is.Code == "resolution-mismatch" {
			t.Errorf("LCEVC SEI still raised resolution mismatch: %s", is.Message)
		}
	}
	// Without LCEVC SEI the same difference must still be reported.
	e2 := New(DefaultConfig())
	vs2 := newVariantState("v2", "1080p30", "hls", "video", "https://cdn.example/v.m3u8")
	vs2.snap.Declared.Width, vs2.snap.Declared.Height = 1920, 1080
	res2 := &model.SegmentResult{
		Valid:  true,
		Tracks: []model.Track{{Kind: "video", Codec: "avc1.64001f", Width: 960, Height: 540}},
	}
	e2.mu.Lock()
	e2.checkDeclaredLocked(vs2, res2)
	e2.mu.Unlock()
	found := false
	for _, is := range e2.issues {
		if is.Code == "resolution-mismatch" {
			found = true
		}
	}
	if !found {
		t.Errorf("non-LCEVC resolution mismatch not reported: %+v", e2.issues)
	}
}

// TestHLS_AES128Decryption validates HLS AES-128-CBC segment decryption with
// the key fetched from EXT-X-KEY before native TS analysis.
func TestHLS_AES128Decryption(t *testing.T) {
	seg, err := os.ReadFile("testdata/ts/seg1.ts")
	if err != nil {
		t.Fatal(err)
	}
	key := []byte{0x10, 0x11, 0x12, 0x13, 0x14, 0x15, 0x16, 0x17, 0x18, 0x19, 0x1a, 0x1b, 0x1c, 0x1d, 0x1e, 0x1f}
	iv := []byte{0x00, 0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08, 0x09, 0x0a, 0x0b, 0x0c, 0x0d, 0x0e, 0x0f}
	pad := aes.BlockSize - len(seg)%aes.BlockSize
	plain := append(append([]byte(nil), seg...), bytes.Repeat([]byte{byte(pad)}, pad)...)
	enc := make([]byte, len(plain))
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	cipher.NewCBCEncrypter(block, iv).CryptBlocks(enc, plain)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/live.m3u8":
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			fmt.Fprint(w, "#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:1\n#EXT-X-MEDIA-SEQUENCE:1\n#EXT-X-PLAYLIST-TYPE:VOD\n#EXT-X-KEY:METHOD=AES-128,URI=\"/key.bin\",IV=0x000102030405060708090a0b0c0d0e0f\n#EXTINF:1.0,\n/seg.ts\n#EXT-X-ENDLIST\n")
		case "/key.bin":
			w.Write(key)
		case "/seg.ts":
			w.Write(enc)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	cfg := DefaultConfig()
	cfg.URL = srv.URL + "/live.m3u8"
	cfg.Segments = 1
	cfg.Concurrency = 4
	eng := New(cfg)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	eng.Start(ctx)
	eng.Wait()
	snap := eng.Snapshot()
	if snap.Status != "complete" || snap.Error != "" {
		t.Fatalf("status=%s err=%s", snap.Status, snap.Error)
	}
	if len(snap.Segments) != 1 || !snap.Segments[0].Valid || snap.Segments[0].Container != "MPEG-TS" || snap.Segments[0].VideoSamples == 0 {
		t.Fatalf("AES-128 segment not decrypted/analyzed: %+v issues=%+v", snap.Segments, snap.Issues)
	}
	if snap.Segments[0].Encryption != "AES-128" {
		t.Errorf("encryption=%q want AES-128", snap.Segments[0].Encryption)
	}
}

// TestHLS_SAMPLE_AES_FMP4 validates sample-level SAMPLE-AES decryption for an
// fMP4 HLS playlist holding a CENC-encrypted init/segment pair and identity key.
func TestHLS_SAMPLE_AES_FMP4(t *testing.T) {
	initData, err := os.ReadFile("testdata/cenc/init.mp4")
	if err != nil {
		t.Fatal(err)
	}
	segData, err := os.ReadFile("testdata/cenc/seg1.m4s")
	if err != nil {
		t.Fatal(err)
	}
	key, _ := hex.DecodeString("00112233445566778899aabbccddeeff")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/live.m3u8":
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			fmt.Fprint(w, "#EXTM3U\n#EXT-X-VERSION:7\n#EXT-X-TARGETDURATION:1\n#EXT-X-MEDIA-SEQUENCE:1\n#EXT-X-PLAYLIST-TYPE:VOD\n#EXT-X-MAP:URI=\"/init.mp4\"\n#EXT-X-KEY:METHOD=SAMPLE-AES,URI=\"/key.bin\"\n#EXTINF:0.5,\n/seg1.m4s\n#EXT-X-ENDLIST\n")
		case "/key.bin":
			w.Write(key)
		case "/init.mp4":
			w.Header().Set("Content-Type", "video/mp4")
			w.Write(initData)
		case "/seg1.m4s":
			w.Header().Set("Content-Type", "video/iso.segment")
			w.Write(segData)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	cfg := DefaultConfig()
	cfg.URL = srv.URL + "/live.m3u8"
	cfg.Segments = 1
	cfg.Concurrency = 4
	eng := New(cfg)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	eng.Start(ctx)
	eng.Wait()
	snap := eng.Snapshot()
	if snap.Status != "complete" || snap.Error != "" {
		t.Fatalf("status=%s err=%s", snap.Status, snap.Error)
	}
	if len(snap.Variants) != 1 || snap.Variants[0].Valid < 2 {
		t.Fatalf("sample-AES variant wrong: %+v issues=%+v", snap.Variants, snap.Issues)
	}
	found := false
	for _, r := range snap.Segments {
		if r.Kind == "segment" {
			if !r.Valid || r.DecryptedSamples != 5 || r.VideoSamples != 5 || r.BFrames != 3 {
				t.Errorf("SAMPLE-AES segment decryption wrong: valid=%v decrypted=%d video=%d B=%d notes=%v",
					r.Valid, r.DecryptedSamples, r.VideoSamples, r.BFrames, r.Notes)
			} else {
				found = true
			}
			if r.Encryption != "SAMPLE-AES" {
				t.Errorf("segment encryption=%q want SAMPLE-AES", r.Encryption)
			}
		}
	}
	if !found {
		t.Errorf("decrypted SAMPLE-AES segment missing: %+v", snap.Segments)
	}
	feat := map[string]string{}
	for _, f := range snap.Features {
		feat[f.Name] = f.Status + "|" + f.Detail
	}
	if !strings.HasPrefix(feat["Encryption"], "yes|SAMPLE-AES") {
		t.Errorf("Encryption feature=%q", feat["Encryption"])
	}
	for _, is := range snap.Issues {
		if is.Severity == model.SevError || is.Severity == model.SevWarn {
			t.Errorf("unexpected issue: %s %s", is.Code, is.Message)
		}
	}
}

// TestHLS_SAMPLE_AES_TS validates SAMPLE-AES sample-level decryption for an
// MPEG-TS HLS segment with identity key (H.264 NAL 1:9 pattern + ADTS/AAC).
// The playlist omits IV, so the default media-sequence IV (MSN 1) is used.
func TestHLS_SAMPLE_AES_TS(t *testing.T) {
	segData, err := os.ReadFile("testdata/sample_aes/seg1.ts")
	if err != nil {
		t.Fatal(err)
	}
	key, _ := hex.DecodeString("00112233445566778899aabbccddeeff")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/live.m3u8":
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			fmt.Fprint(w, "#EXTM3U\n#EXT-X-VERSION:5\n#EXT-X-TARGETDURATION:1\n#EXT-X-MEDIA-SEQUENCE:1\n#EXT-X-PLAYLIST-TYPE:VOD\n#EXT-X-KEY:METHOD=SAMPLE-AES,URI=\"/key.bin\",KEYFORMAT=\"identity\"\n#EXTINF:1.0,\n/seg1.ts\n#EXT-X-ENDLIST\n")
		case "/key.bin":
			w.Write(key)
		case "/seg1.ts":
			w.Header().Set("Content-Type", "video/mp2t")
			w.Write(segData)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	cfg := DefaultConfig()
	cfg.URL = srv.URL + "/live.m3u8"
	cfg.Segments = 1
	cfg.Concurrency = 4
	eng := New(cfg)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	eng.Start(ctx)
	eng.Wait()
	snap := eng.Snapshot()
	if snap.Status != "complete" || snap.Error != "" {
		t.Fatalf("status=%s err=%s", snap.Status, snap.Error)
	}
	found := false
	for _, r := range snap.Segments {
		if r.Kind != "segment" {
			continue
		}
		found = true
		if !r.Valid || r.DecryptedSamples != 72 || r.VideoSamples != 25 || r.AudioSamples != 47 ||
			r.Keyframes != 1 || r.IDRFrames != 1 {
			t.Errorf("SAMPLE-AES TS segment wrong: valid=%v dec=%d video=%d audio=%d key=%d idr=%d notes=%v warns=%v",
				r.Valid, r.DecryptedSamples, r.VideoSamples, r.AudioSamples, r.Keyframes, r.IDRFrames, r.Notes, r.Warnings)
		}
		if r.Encryption != "SAMPLE-AES" {
			t.Errorf("segment encryption=%q want SAMPLE-AES", r.Encryption)
		}
	}
	if !found {
		t.Fatalf("no segment result: %+v", snap.Segments)
	}
	feat := map[string]string{}
	for _, f := range snap.Features {
		feat[f.Name] = f.Status + "|" + f.Detail
	}
	if !strings.HasPrefix(feat["SAMPLE-AES decryption"], "yes|72") {
		t.Errorf("SAMPLE-AES decryption feature=%q", feat["SAMPLE-AES decryption"])
	}
	if !strings.HasPrefix(feat["Encryption"], "yes|SAMPLE-AES") {
		t.Errorf("Encryption feature=%q", feat["Encryption"])
	}
	for _, is := range snap.Issues {
		if is.Severity == model.SevError || is.Severity == model.SevWarn {
			t.Errorf("unexpected issue: %s %s", is.Code, is.Message)
		}
	}
}
