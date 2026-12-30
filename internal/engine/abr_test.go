package engine

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"liveprobe/internal/model"
)

func abrSeg(vid string, bytes int64, dur float64, kfMax float64) model.SegmentResult {
	return model.SegmentResult{
		VariantID: vid, Kind: model.KindSegment, Valid: true, Bytes: bytes,
		MediaDuration: dur, DeclaredDuration: dur, VideoSamples: 25, KeyframeFirst: true,
		KFIntervalMax: kfMax,
	}
}

func abrVariant(id, name string, kind string, w, h int, fps float64, codec string, bw int) model.VariantSnapshot {
	return model.VariantSnapshot{
		ID: id, Name: name, Kind: kind, Width: w, Height: h, FPS: fps, VideoCodec: codec,
		Declared: model.VariantSpec{Bandwidth: bw, Width: w, Height: h, FrameRate: fps, Codecs: codec},
		Status:   "done",
	}
}

func TestAnalyzeABRLadderValid(t *testing.T) {
	// 240p/300k, 360p/800k, 720p/2M, 1080p/4.5M; measured ~80% of declared.
	snap := model.Snapshot{
		Variants: []model.VariantSnapshot{
			abrVariant("v1", "240p", "video", 426, 240, 30, "avc1.640015", 300_000),
			abrVariant("v2", "360p", "video", 640, 360, 30, "avc1.64001e", 800_000),
			abrVariant("v3", "720p", "video", 1280, 720, 30, "avc1.64001f", 2_000_000),
			abrVariant("v4", "1080p", "video", 1920, 1080, 30, "avc1.640028", 4_500_000),
		},
	}
	for i, bw := range []int{300_000, 800_000, 2_000_000, 4_500_000} {
		vid := []string{"v1", "v2", "v3", "v4"}[i]
		bytes := int64(float64(bw) * 0.80 * 2 / 8) // 2s segment at 80% of declared
		snap.Segments = append(snap.Segments, abrSeg(vid, bytes, 2, 2.0))
	}
	rep := analyzeABR(snap)
	if rep.TotalRungs != 4 || rep.Groups != 1 || rep.Score != 100 || rep.Label != "Excellent" {
		t.Fatalf("valid ladder report=%+v checks=%+v", rep, rep.Checks)
	}
	if len(rep.Checks) != 0 {
		t.Errorf("valid ladder produced checks: %+v", rep.Checks)
	}
	if rep.Ladder[0].Rank != 1 || rep.Ladder[0].VariantID != "v1" || rep.Ladder[3].Rank != 4 || rep.Ladder[3].VariantID != "v4" {
		t.Errorf("ladder ordering wrong: %+v", rep.Ladder)
	}
	if rep.Ladder[0].MeasuredBitrateBps < 239_000 || rep.Ladder[0].MeasuredBitrateBps > 241_000 {
		t.Errorf("measured bitrate wrong: %+v", rep.Ladder[0])
	}
	if rep.Ladder[0].MeasuredRatio < 0.79 || rep.Ladder[0].MeasuredRatio > 0.81 {
		t.Errorf("measured ratio wrong: %v", rep.Ladder[0].MeasuredRatio)
	}
}

func TestAnalyzeABRDetectsAnomalies(t *testing.T) {
	snap := model.Snapshot{
		Variants: []model.VariantSnapshot{
			// h264 ladder: 1080p at 500k (measured over declared) then 360p at 1M (order inversion).
			abrVariant("a", "Low1080", "video", 1920, 1080, 30, "avc1.640028", 500_000),
			abrVariant("b", "Odd360", "video", 640, 360, 30, "avc1.64001e", 1_000_000),
			// hevc ladder: two near-duplicate 360p rungs (550k/560k) then a 4M 1080p
			// rung: 7x gap + large resolution step + keyframe interval mismatch.
			abrVariant("c", "Hevc360a", "video", 640, 360, 30, "hvc1.1.6.L120.90", 550_000),
			abrVariant("e", "Hevc360b", "video", 640, 360, 30, "hvc1.1.6.L120.90", 560_000),
			abrVariant("d", "High1080", "video", 1920, 1080, 30, "hvc1.1.6.L120.90", 4_000_000),
		},
	}
	// a measured 700kbps (> declared 500k -> over declared), others 70%.
	snap.Segments = []model.SegmentResult{
		abrSeg("a", int64(700_000*2/8), 2, 2.0),
		abrSeg("b", int64(1_000_000*0.7*2/8), 2, 2.0),
		abrSeg("c", int64(550_000*0.7*2/8), 2, 2.0),
		abrSeg("e", int64(560_000*0.7*2/8), 2, 4.2),
		abrSeg("d", int64(4_000_000*0.7*2/8), 2, 2.0),
	}
	rep := analyzeABR(snap)
	if rep.TotalRungs != 5 || rep.Warnings == 0 || rep.Score >= 90 {
		t.Fatalf("anomalies not penalized: %+v checks=%+v", rep, rep.Checks)
	}
	codes := map[string]int{}
	for _, c := range rep.Checks {
		codes[c.Code]++
	}
	for _, want := range []string{"abr-order", "abr-duplicate", "abr-spacing", "abr-bitrate-over", "abr-mixed-codec", "abr-keyframe", "abr-resolution-step"} {
		if codes[want] == 0 {
			t.Errorf("missing check %q; got %+v", want, rep.Checks)
		}
	}
}

func TestAnalyzeABRSingleRungAndAudioOnly(t *testing.T) {
	snap := model.Snapshot{
		Variants: []model.VariantSnapshot{abrVariant("v", "only", "video", 1280, 720, 30, "avc1", 2_000_000)},
	}
	snap.Segments = []model.SegmentResult{abrSeg("v", int64(2_000_000*0.8*2/8), 2, 2)}
	rep := analyzeABR(snap)
	if rep.TotalRungs != 1 || rep.Infos != 1 || rep.Checks[0].Code != "abr-single" {
		t.Fatalf("single rung=%+v", rep)
	}
	if got := abrFeature(nil, rep); len(got) != 1 || got[0].Name != "ABR ladder" || got[0].Status != "info" {
		t.Fatalf("single-rung feature=%+v", got)
	}
	audio := model.Snapshot{
		Variants: []model.VariantSnapshot{
			{ID: "a1", Name: "64k", Kind: "audio", AudioCodec: "mp4a.40.2", Declared: model.VariantSpec{Bandwidth: 64_000, Codecs: "mp4a.40.2"}},
			{ID: "a2", Name: "128k", Kind: "audio", AudioCodec: "mp4a.40.2", Declared: model.VariantSpec{Bandwidth: 128_000, Codecs: "mp4a.40.2"}},
		},
	}
	repA := analyzeABR(audio)
	if repA.TotalRungs != 2 || repA.Ladder[0].VariantID != "a1" || repA.Ladder[1].VariantID != "a2" {
		t.Fatalf("audio ladder=%+v", repA)
	}
	if !strings.Contains(repA.Summary, "2 rungs") {
		t.Errorf("summary=%q", repA.Summary)
	}
}

func TestEngineABRMock(t *testing.T) {
	seg, err := os.ReadFile("testdata/ts/seg1.ts")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/master.m3u8":
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			fmt.Fprint(w, "#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-STREAM-INF:BANDWIDTH=800000,RESOLUTION=640x360,CODECS=\"avc1.64001e,mp4a.40.2\"\n/low.m3u8\n#EXT-X-STREAM-INF:BANDWIDTH=1400000,RESOLUTION=1280x720,CODECS=\"avc1.64001f,mp4a.40.2\"\n/mid.m3u8\n#EXT-X-STREAM-INF:BANDWIDTH=2500000,RESOLUTION=1920x1080,CODECS=\"avc1.640028,mp4a.40.2\"\n/high.m3u8\n")
		case "/low.m3u8", "/mid.m3u8", "/high.m3u8":
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			fmt.Fprint(w, "#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:1\n#EXT-X-PLAYLIST-TYPE:VOD\n#EXTINF:1.0,\n/seg.ts\n#EXT-X-ENDLIST\n")
		case "/seg.ts":
			w.Header().Set("Content-Type", "video/mp2t")
			w.Write(seg)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	cfg := DefaultConfig()
	cfg.URL = srv.URL + "/master.m3u8"
	cfg.Segments = 1
	cfg.Concurrency = 6
	eng := New(cfg)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	eng.Start(ctx)
	eng.Wait()
	snap := eng.Snapshot()
	if snap.Status != "complete" || snap.Error != "" {
		t.Fatalf("status=%s err=%s", snap.Status, snap.Error)
	}
	if snap.ABR.TotalRungs != 3 || snap.ABR.Groups != 1 {
		t.Fatalf("ABR=%+v", snap.ABR)
	}
	if snap.ABR.Ladder[0].DeclaredBandwidth != 800000 || snap.ABR.Ladder[1].DeclaredBandwidth != 1400000 || snap.ABR.Ladder[2].DeclaredBandwidth != 2500000 {
		t.Errorf("ABR ladder ordering wrong: %+v", snap.ABR.Ladder)
	}
	for _, e := range snap.ABR.Ladder {
		if e.MeasuredBitrateBps <= 0 || e.Segments != 1 || e.DeclaredBandwidth == 0 {
			t.Errorf("ABR entry missing measurements: %+v", e)
		}
	}
	found := false
	for _, f := range snap.Features {
		if f.Name == "ABR ladder" && f.Status == "yes" && strings.Contains(f.Detail, "3 rungs") {
			found = true
		}
	}
	if !found {
		t.Errorf("ABR ladder feature missing: abr=%+v features=%+v", snap.ABR, snap.Features)
	}
}

func TestAnalyzeABRExtraHealthHDRAndFPS(t *testing.T) {
	snap := model.Snapshot{
		Variants: []model.VariantSnapshot{
			{ID: "a", Name: "720p30 SDR", Kind: "video", Width: 1280, Height: 720, FPS: 30, VideoCodec: "avc1.64001f", HDR: "SDR", Declared: model.VariantSpec{Bandwidth: 1_000_000, Width: 1280, Height: 720, FrameRate: 30, Codecs: "avc1.64001f"}, Status: "done"},
			{ID: "b", Name: "1080p60 HDR", Kind: "video", Width: 1920, Height: 1080, FPS: 60, VideoCodec: "hvc1.2.4.L150.90", HDR: "HDR10", Declared: model.VariantSpec{Bandwidth: 4_000_000, Width: 1920, Height: 1080, FrameRate: 60, Codecs: "hvc1"}, Failed: 2, Errors: 1, Valid: 2, Completed: 4, Status: "done"},
			{ID: "c", Name: "unknown-based", Kind: "video", FPS: 30, VideoCodec: "avc1.640028", HDR: "SDR", Declared: model.VariantSpec{Bandwidth: 2_000_000, FrameRate: 30}, Status: "done"},
		},
		Segments: []model.SegmentResult{
			abrSeg("a", int64(1_000_000*0.8*2/8), 2, 2.0),
			abrSeg("b", int64(4_000_000*0.8*2/8), 2, 2.0),
			abrSeg("c", int64(2_000_000*0.8*2/8), 2, 2.0),
		},
	}
	rep := analyzeABR(snap)
	codes := map[string]int{}
	for _, c := range rep.Checks {
		codes[c.Code]++
	}
	for _, want := range []string{"abr-rendition-health", "abr-mixed-hdr", "abr-variable-fps", "abr-no-resolution", "abr-mixed-codec"} {
		if codes[want] == 0 {
			t.Errorf("missing ABR check %q in %+v", want, rep.Checks)
		}
	}
	if rep.Warnings == 0 || rep.Score >= 95 {
		t.Errorf("extra factors should reduce score: %+v", rep)
	}
}
