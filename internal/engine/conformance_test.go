package engine

import (
	"strings"
	"testing"

	"liveprobe/internal/model"
)

func confSnap(proto string) model.Snapshot {
	return model.Snapshot{
		Status: "complete",
		Head:   model.StreamHead{Protocol: proto, Mode: "vod"},
		Stats:  model.Stats{Completed: 4, Valid: 4, Segments: 2, PlaylistFetches: 2},
		Health: model.Health{Score: 100, Label: "Excellent", Checks: 2, Passed: 2},
		Variants: []model.VariantSnapshot{
			{ID: "v", Name: "video", Kind: "video", Valid: 2, Status: "done"},
		},
		Segments: []model.SegmentResult{
			{ID: "s1", VariantID: "v", Kind: model.KindSegment, Valid: true, VideoSamples: 25, KeyframeFirst: true, MediaDuration: 2},
			{ID: "s2", VariantID: "v", Kind: model.KindSegment, Valid: true, VideoSamples: 25, KeyframeFirst: true, MediaDuration: 2},
		},
		Manifests: []*model.ManifestInfo{{ID: "root", Protocol: strings.ToLower(firstProto(proto)), Kind: "mpd"}},
		ABR:       model.ABRReport{Ladder: []model.ABRLadderEntry{{VariantID: "v"}}, TotalRungs: 1, Groups: 1, Score: 100, Summary: "1 rung · score 100"},
	}
}

func firstProto(p string) string {
	if strings.HasPrefix(p, "DASH") {
		return "DASH"
	}
	return "HLS"
}

func confFind(rep model.ConformanceReport, id string) *model.ConformanceCheck {
	for i := range rep.Checks {
		if rep.Checks[i].ID == id {
			return &rep.Checks[i]
		}
	}
	return nil
}

func TestConformanceHLSValidAndWarnings(t *testing.T) {
	s := confSnap("HLS")
	s.Features = []model.Feature{
		{Name: "Independent segments", Status: "yes"},
		{Name: "LL-HLS Parts", Status: "yes", Detail: "PART-TARGET=0.500s PART-HOLD-BACK=2.000s"},
		{Name: "Blocking Playlist Reload", Status: "yes", Detail: "CAN-BLOCK-RELOAD=YES"},
		{Name: "Preload Hints", Status: "yes", Detail: "EXT-X-PRELOAD-HINT"},
		{Name: "LHLS Prefetch", Status: "yes", Detail: "#EXT-X-PREFETCH"},
		{Name: "I-frame playlists", Status: "yes", Detail: "2"},
		{Name: "Content Steering", Status: "yes", Detail: "pathway=A · priority=A,B · ttl=60s · available=A,B"},
		{Name: "Images / Thumbnails", Status: "yes", Detail: "2 probed · tile 10x20,8x8"},
		{Name: "Subtitles", Status: "yes", Detail: "WebVTT"},
		{Name: "LCEVC Enhancement", Status: "yes", Detail: "lvc1 1920x1080 LCEVC Main L2 4:2:0 8-bit base-ref=[1] · 2 pictures / 1 IDR / 2 encoded block(s)"},
	}
	rep := analyzeConformance(s)
	if rep.Failed != 0 || rep.Warnings != 0 || len(rep.Checks) < 15 {
		t.Fatalf("valid HLS conformance: %s checks=%+v", rep.Summary, rep.Checks)
	}
	if rep.Score != 100 {
		t.Errorf("valid HLS score=%d want 100 (%s)", rep.Score, rep.Summary)
	}
	for _, id := range []string{"hls.master", "hls.playlist-structure", "hls.llhls-parts", "hls.blocking-reload", "hls.preload-hints", "hls.lhls-prefetch", "hls.iframe-playlists", "hls.steering", "hls.image-playlists", "hls.subtitles", "delivery.tasks", "segment.timeline", "abr.ladder", "lcevc.signalling"} {
		c := confFind(rep, id)
		if c == nil || c.Status != "pass" {
			t.Errorf("check %s=%+v want pass", id, c)
		}
	}
	// Issues degrade the corresponding checks.
	s.Issues = []model.Issue{
		{Severity: model.SevWarn, Code: "llhls-holdback", Message: "PART-HOLD-BACK too low"},
		{Severity: model.SevWarn, Code: "hls-spec-start", Message: "EXT-X-START requires TIME-OFFSET"},
		{Severity: model.SevWarn, Code: "codec-mismatch", Message: "manifest codec differs"},
		{Severity: model.SevWarn, Code: "keyframe-start", Message: "first frame not keyframe"},
		{Severity: model.SevWarn, Code: "timeline-gap", Message: "0.2s gap"},
		{Severity: model.SevWarn, Code: "lcevc-samples", Message: "malformed sample"},
	}
	rep = analyzeConformance(s)
	for _, id := range []string{"hls.llhls-parts", "hls.playlist-structure", "manifest.declared-vs-measured", "segment.random-access", "lcevc.signalling"} {
		c := confFind(rep, id)
		if c == nil || c.Status != "warn" {
			t.Errorf("check %s=%+v want warn", id, c)
		}
	}
	if c := confFind(rep, "segment.timeline"); c == nil || c.Status != "fail" {
		t.Errorf("timeline check=%+v want fail", c)
	}
	s.Issues = []model.Issue{{Severity: model.SevWarn, Code: "media-warning", Message: "trailing bytes"}}
	rep = analyzeConformance(s)
	if c := confFind(rep, "delivery.tasks"); c == nil || c.Status != "warn" {
		t.Errorf("delivery warning=%+v", c)
	}
	// DRM/encryption reporting.
	s.Features = append(s.Features, model.Feature{Name: "Encryption", Status: "warn", Detail: "DRM / non-identity KEYFORMAT (not decrypted)"})
	rep = analyzeConformance(s)
	if c := confFind(rep, "protection.decryption"); c == nil || c.Status != "warn" || !strings.Contains(c.Detail, "not available") {
		t.Errorf("DRM protection check=%+v", c)
	}
}

func TestConformanceDASHAndPending(t *testing.T) {
	s := confSnap("DASH")
	s.Head.Live = true
	s.Head.Mode = "live"
	s.Features = []model.Feature{
		{Name: "Dynamic MPD", Status: "yes", Detail: "minimumUpdatePeriod=2.0s"},
		{Name: "SegmentTemplate", Status: "yes", Detail: "SegmentTimeline"},
		{Name: "UTCTiming", Status: "yes", Detail: "http-xsdate (offset -54 ms)"},
		{Name: "LL-DASH Chunked", Status: "yes", Detail: "availabilityTimeComplete=false"},
		{Name: "Content Steering", Status: "yes", Detail: "pathway=beta · priority=beta,alpha · ttl=10s"},
		{Name: "MPD Patching", Status: "yes", Detail: "3 patch(es) applied"},
		{Name: "Images / Thumbnails", Status: "yes", Detail: "2 probed · tile 10x20,8x8"},
		{Name: "Multi-period", Status: "yes", Detail: "2 periods"},
	}
	rep := analyzeConformance(s)
	if rep.Failed != 0 || rep.Warnings != 0 {
		t.Fatalf("valid DASH conformance: %s checks=%+v", rep.Summary, rep.Checks)
	}
	for _, id := range []string{"dash.mpd", "dash.mpd-structure", "dash.segment-addressing", "dash.dynamic-refresh", "dash.utc-timing", "dash.availability", "dash.multi-period", "dash.steering", "dash.mpd-patch", "dash.thumbnails", "delivery.tasks", "abr.ladder"} {
		c := confFind(rep, id)
		if c == nil || (c.Status != "pass" && c.Status != "info") {
			t.Errorf("DASH check %s=%+v", id, c)
		}
	}
	// Missing UTCTiming becomes informational; steering failure warns; MPD structural issue warns.
	s.Features[2] = model.Feature{Name: "UTCTiming", Status: "no", Detail: "using local clock"}
	s.Features[4] = model.Feature{Name: "Content Steering", Status: "warn", Detail: "steering fetch failed: HTTP 500"}
	s.Issues = append(s.Issues, model.Issue{Severity: model.SevWarn, Code: "dash-spec-mpd-duration", Message: "MPD requires mediaPresentationDuration"})
	rep = analyzeConformance(s)
	if c := confFind(rep, "dash.mpd-structure"); c == nil || c.Status != "warn" || !strings.Contains(c.Detail, "dash-spec-mpd-duration") {
		t.Errorf("mpd structure=%+v", c)
	}
	if c := confFind(rep, "dash.utc-timing"); c == nil || c.Status != "info" {
		t.Errorf("missing UTCTiming=%+v", c)
	}
	if c := confFind(rep, "dash.steering"); c == nil || c.Status != "warn" {
		t.Errorf("failed steering=%+v", c)
	}
	// ClearKey decryption passes protection check.
	s.Features = append(s.Features,
		model.Feature{Name: "ClearKey keys", Status: "yes", Detail: "1 key(s) loaded from license"},
		model.Feature{Name: "CENC decryption", Status: "yes", Detail: "120 sample(s) decrypted (ClearKey/CENC)"})
	rep = analyzeConformance(s)
	if c := confFind(rep, "protection.decryption"); c == nil || c.Status != "pass" {
		t.Errorf("decrypted protection=%+v", c)
	}
	// Pending before any task completes.
	p := model.Snapshot{Status: "running", Head: model.StreamHead{Protocol: "DASH", Mode: "live"}, Manifests: []*model.ManifestInfo{{ID: "root", Protocol: "dash"}}, Variants: []model.VariantSnapshot{{ID: "v", Kind: "video"}}}
	pr := analyzeConformance(p)
	if pr.Pending == 0 {
		t.Errorf("expected pending checks for running snapshot: %s", pr.Summary)
	}
	if c := confFind(pr, "delivery.tasks"); c == nil || c.Status != "pending" {
		t.Errorf("delivery pending=%+v", c)
	}
}
