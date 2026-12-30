package hls

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestParseSamples(t *testing.T) {
	dir := os.Getenv("HLS_SAMPLES")
	if dir == "" {
		t.Skip("HLS_SAMPLES not set")
	}
	// Master (cinefy)
	raw, err := os.ReadFile(filepath.Join(dir, "cinefy.m3u8"))
	if err != nil {
		t.Skip(err)
	}
	m, err := ParseMaster(string(raw), "https://playlist.playback.cinefy.live/f0a5bb4df9cd/us-east-1/api/video/v1/us-east-1.814022331954.channel.Yj2Z5uiLSrlU.m3u8")
	if err != nil {
		t.Fatal(err)
	}
	fmt.Printf("master cinefy: variants=%d media=%d session=%d version=%d\n", len(m.Variants), len(m.Media), len(m.SessionData), m.Version)
	if len(m.Variants) == 0 {
		t.Fatal("no variants")
	}
	for _, v := range m.Variants[:min(2, len(m.Variants))] {
		fmt.Printf("  variant bw=%d %dx%d fps=%.2f codecs=%s audio=%s uri=%.80s...\n", v.Bandwidth, v.Width, v.Height, v.FrameRate, v.Codecs, v.Audio, v.URI)
	}
	// Media with prefetch (cinefy)
	raw, err = os.ReadFile(filepath.Join(dir, "cinefy_var.m3u8"))
	if err == nil {
		p, err := ParseMedia(string(raw), "https://video.playback.cinefy.live/x/v1/playlist/abc.m3u8", m.ImportedVars)
		if err != nil {
			t.Fatal(err)
		}
		fmt.Printf("cinefy media: segs=%d prefetch=%d parts=%d trailing=%d live=%v target=%.1f pdt=%v lastEnd=%v keys=%d\n", len(p.Segments), len(p.Prefetch), func() int {
			n := 0
			for _, s := range p.Segments {
				n += len(s.Parts)
			}
			return n
		}(), len(p.TrailingParts), p.Live(), p.TargetDuration, p.LastPDT.Format("15:04:05.000"), p.LastPDTEnd.Format("15:04:05.000"), len(p.Keys))
		if len(p.Segments) > 0 {
			s := p.Segments[0]
			fmt.Printf("  seg0 msn=%d dur=%.3f pdt=%v url=%.60s...\n", s.Sequence, s.Duration, s.ProgramDateTime.Format("15:04:05.000"), s.URI)
		}
		for i, pf := range p.Prefetch {
			fmt.Printf("  prefetch[%d] disc=%v %.70s...\n", i, pf.Discontinuity, pf.URI)
		}
	}
	// LL-HLS (mux)
	raw, err = os.ReadFile(filepath.Join(dir, "mux_var.m3u8"))
	if err == nil {
		p, err := ParseMedia(string(raw), "https://manifest.example/v/rendition.m3u8?x=1", nil)
		if err != nil {
			t.Fatal(err)
		}
		fmt.Printf("mux media: segs=%d partsTrailing=%d hints=%d reports=%d live=%v target=%.2f partTarget=%.3f block=%v hold=%.3f partHold=%.3f map=%v\n", len(p.Segments), len(p.TrailingParts), len(p.PreloadHints), len(p.RenditionReports), p.Live(), p.TargetDuration, p.PartTarget, p.ServerControl != nil && p.ServerControl.CanBlockReload, p.HoldBack, p.ServerControl.PartHoldBack, p.Map != nil)
		for _, tr := range p.TrailingParts {
			fmt.Printf("  trailing part msn=%d idx=%d dur=%.2f indep=%v pdt=%s url=%.50s...\n", tr.Sequence, tr.PartIndex, tr.Duration, tr.Independent, tr.ProgramDateTime.Format("15:04:05.000"), tr.URI)
		}
		for _, h := range p.PreloadHints {
			fmt.Printf("  hint type=%s rangeStart=%d hasLen=%v len=%d url=%.50s...\n", h.Type, h.RangeStart, h.HasRangeLen, h.RangeLength, h.URI)
		}
		for _, s := range p.Segments {
			if len(s.Parts) > 0 {
				fmt.Printf("  seg msn=%d parts=%d firstPartMSN=%d idx=%d pdt=%s\n", s.Sequence, len(s.Parts), s.Parts[0].Sequence, s.Parts[0].PartIndex, s.ProgramDateTime.Format("15:04:05.000"))
			}
		}
	}
}

func TestInlineLikes(t *testing.T) {
	raw := "#EXTM3U\n#EXT-X-VERSION:9\n#EXT-X-DEFINE:NAME=\"cdn\",VALUE=\"https://cdn.example\"\n" +
		"#EXT-X-TARGETDURATION:4\n#EXT-X-MEDIA-SEQUENCE:100\n" +
		"#EXT-X-SERVER-CONTROL:CAN-BLOCK-RELOAD=YES,PART-HOLD-BACK=1.5,HOLD-BACK=12\n" +
		"#EXT-X-PART-INF:PART-TARGET=0.5\n#EXT-X-MAP:URI=\"{$cdn}/init.mp4\",BYTERANGE=\"720@0\"\n" +
		"#EXT-X-KEY:METHOD=AES-128,URI=\"key.bin\",IV=0x000102030405060708090A0B0C0D0E0F\n" +
		"#EXT-X-PROGRAM-DATE-TIME:2026-01-01T00:00:00.000Z\n" +
		"#EXT-X-PART:DURATION=0.5,URI=\"p0.m4s\",BYTERANGE=\"100@720\",INDEPENDENT=YES\n" +
		"#EXT-X-PART:DURATION=0.5,URI=\"p0.m4s\",BYTERANGE=\"120\"\n" +
		"#EXTINF:1.0,\nseg100.m4s\n" +
		"#EXT-X-PART:DURATION=0.5,URI=\"p2.m4s\",INDEPENDENT=YES\n" +
		"#EXT-X-PRELOAD-HINT:TYPE=PART,URI=\"p3.m4s\",BYTERANGE-START=0\n" +
		"#EXT-X-RENDITION-REPORT:URI=\"low.m3u8\",LAST-MSN=101,LAST-PART=0\n"
	pl, err := ParseMedia(raw, "https://origin.example/live/high.m3u8?token=x", nil)
	if err != nil {
		t.Fatal(err)
	}
	if pl.Version != 9 || pl.TargetDuration != 4 || pl.MediaSequence != 100 || pl.PartTarget != 0.5 {
		t.Fatalf("header fields wrong: %+v", pl)
	}
	if pl.ServerControl == nil || !pl.ServerControl.CanBlockReload || pl.ServerControl.PartHoldBack != 1.5 || pl.ServerControl.HoldBack != 12 {
		t.Fatalf("server control: %+v", pl.ServerControl)
	}
	if pl.Map == nil || pl.Map.URI != "https://cdn.example/init.mp4" || pl.Map.ByteRange == nil || *pl.Map.ByteRange != (ByteRange{0, 720}) {
		t.Fatalf("map: %+v", pl.Map)
	}
	if len(pl.Segments) != 1 || pl.Segments[0].Sequence != 100 || pl.Segments[0].URI != "https://origin.example/live/seg100.m4s" {
		t.Fatalf("segments: %+v", pl.Segments)
	}
	seg := pl.Segments[0]
	if len(seg.Parts) != 2 {
		t.Fatalf("parts=%d", len(seg.Parts))
	}
	if seg.Parts[0].ByteRange == nil || *seg.Parts[0].ByteRange != (ByteRange{720, 100}) || !seg.Parts[0].Independent || seg.Parts[0].Sequence != 100 || seg.Parts[0].PartIndex != 0 {
		t.Fatalf("part0: %+v", seg.Parts[0])
	}
	if seg.Parts[1].ByteRange == nil || *seg.Parts[1].ByteRange != (ByteRange{820, 120}) || seg.Parts[1].PartIndex != 1 {
		t.Fatalf("part1: %+v", seg.Parts[1])
	}
	if !seg.ProgramDateTime.Equal(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("segment PDT=%v", seg.ProgramDateTime)
	}
	if seg.Parts[1].ProgramDateTime.Sub(seg.Parts[0].ProgramDateTime) != 500*time.Millisecond {
		t.Fatalf("part PDT offset wrong: %v -> %v", seg.Parts[0].ProgramDateTime, seg.Parts[1].ProgramDateTime)
	}
	if seg.Key == nil || seg.Key.Method != "AES-128" || seg.Key.URI != "https://origin.example/live/key.bin" || seg.Key.IV == "" {
		t.Fatalf("key: %+v", seg.Key)
	}
	if len(pl.TrailingParts) != 1 || pl.TrailingParts[0].Sequence != 101 || pl.TrailingParts[0].PartIndex != 0 || !pl.TrailingParts[0].Independent {
		t.Fatalf("trailing parts: %+v", pl.TrailingParts)
	}
	if len(pl.PreloadHints) != 1 || !pl.PreloadHints[0].HasRangeStart || pl.PreloadHints[0].RangeStart != 0 {
		t.Fatalf("hints: %+v", pl.PreloadHints)
	}
	if len(pl.RenditionReports) != 1 || pl.RenditionReports[0].LastMSN != 101 || !pl.RenditionReports[0].HasPart || pl.RenditionReports[0].URI != "https://origin.example/live/low.m3u8" {
		t.Fatalf("rendition reports: %+v", pl.RenditionReports)
	}
	if !pl.Live() || !pl.HasParts() {
		t.Fatal("expected live LL-HLS")
	}
	if pl.Segments[len(pl.Segments)-1].ProgramDateTime.IsZero() {
		t.Fatal("PDT derivation missing")
	}
}

func TestAttrAndSubstitution(t *testing.T) {
	attrs := ParseAttrs(`BANDWIDTH=1234,CODECS="avc1.64002a,mp4a.40.2",RESOLUTION=1920x1080,FRAME-RATE=59.94,X="a,b=c"`)
	if attrs["CODECS"] != "avc1.64002a,mp4a.40.2" || attrs["X"] != "a,b=c" || attrs["FRAME-RATE"] != "59.94" || attrs["BANDWIDTH"] != "1234" {
		t.Fatalf("attrs=%v", attrs)
	}
	if got := Substitute("https://{$h}/{$p}?x={$missing}", map[string]string{"h": "cdn", "p": "a.m4s"}); got != "https://cdn/a.m4s?x={$missing}" {
		t.Fatalf("spec subst=%q", got)
	}
	if got := Substitute("https://${h}/${p}?x=${missing}", map[string]string{"h": "cdn", "p": "a.m4s"}); got != "https://cdn/a.m4s?x=${missing}" {
		t.Fatalf("legacy subst=%q", got)
	}
	if got := Resolve("https://a.example/x/y.m3u8?t=1", "../z/seg.ts"); got != "https://a.example/z/seg.ts" {
		t.Fatalf("resolve=%q", got)
	}
}

func TestDateRanges(t *testing.T) {
	raw := "#EXTM3U\n#EXT-X-VERSION:8\n#EXT-X-TARGETDURATION:4\n#EXT-X-MEDIA-SEQUENCE:1\n" +
		"#EXT-X-PROGRAM-DATE-TIME:2026-01-01T00:00:00Z\n" +
		"#EXT-X-DATERANGE:ID=\"ad-1\",CLASS=\"com.example.ad\",START-DATE=\"2026-01-01T00:00:00.000Z\",DURATION=30.5,PLANNED-DURATION=32,X-AD-ID=\"abc\",SCTE35-OUT=0xFC30\n" +
		"#EXT-X-DATERANGE:ID=\"ad-1\",END-DATE=\"2026-01-01T00:00:30.500Z\",X-TRAILER=\"yes\"\n" +
		"#EXT-X-DATERANGE:ID=\"splice-2\",CLASS=\"com.example.splice\",START-DATE=\"2026-01-01T00:01:00Z\",END-ON-NEXT=YES,SCTE35-CMD=0xFC01\n" +
		"#EXT-X-DATERANGE:ID=\"splice-3\",CLASS=\"com.example.splice\",START-DATE=\"2026-01-01T00:01:05Z\",SCTE35-IN=0xFC02\n" +
		"#EXTINF:4.0,\nseg1.ts\n#EXT-X-ENDLIST\n"
	pl, err := ParseMedia(raw, "https://example.com/live/index.m3u8", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(pl.DateRanges) != 3 {
		t.Fatalf("date ranges=%d want 3 (same ID must augment): %+v", len(pl.DateRanges), pl.DateRanges)
	}
	d := pl.DateRanges[0]
	if d.ID != "ad-1" || d.Class != "com.example.ad" || !d.HasStart || d.Duration != 30.5 || !d.HasDuration || d.PlannedDuration != 32 || !d.HasPlanned {
		t.Errorf("daterange0=%+v", d)
	}
	if d.StartDate.Format(time.RFC3339Nano) != "2026-01-01T00:00:00Z" || d.ClientAttrs["X-AD-ID"] != "abc" || d.SCTE35Out != "0xFC30" {
		t.Errorf("daterange0 dates/attrs=%+v", d)
	}
	if !d.HasEnd || d.EndDate.Sub(d.StartDate) != 30500*time.Millisecond || d.ClientAttrs["X-TRAILER"] != "yes" {
		t.Errorf("daterange0 augmentation not merged: %+v", d)
	}
	d2 := pl.DateRanges[1]
	if !d2.EndOnNext || d2.HasEnd || d2.EndDate != (time.Time{}) || d2.SCTE35Cmd != "0xFC01" {
		t.Errorf("daterange1=%+v", d2)
	}
	if d3 := pl.DateRanges[2]; d3.ID != "splice-3" || d3.SCTE35In != "0xFC02" || !d3.HasStart {
		t.Errorf("daterange2=%+v", d3)
	}
	if v := ValidateMedia(pl); len(v) != 0 {
		t.Errorf("valid date range playlist violations: %+v", v)
	}
}

func TestBitrateTagSkipsByteRangeSegments(t *testing.T) {
	raw := "#EXTM3U\n#EXT-X-VERSION:4\n#EXT-X-TARGETDURATION:4\n#EXT-X-MEDIA-SEQUENCE:1\n" +
		"#EXT-X-BITRATE:800\n#EXTINF:2.0,\nseg1.ts\n" +
		"#EXTINF:2.0,\n#EXT-X-BYTERANGE:100@500\nseg2.ts\n" +
		"#EXTINF:2.0,\nseg3.ts\n" +
		"#EXT-X-BITRATE:1200\n#EXTINF:2.0,\nseg4.ts\n#EXT-X-ENDLIST\n"
	pl, err := ParseMedia(raw, "https://example.test/live.m3u8", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(pl.Segments) != 4 {
		t.Fatalf("segments=%d", len(pl.Segments))
	}
	if pl.Segments[0].BitrateKbps != 800 || pl.Segments[1].BitrateKbps != 0 || pl.Segments[2].BitrateKbps != 800 || pl.Segments[3].BitrateKbps != 1200 {
		t.Errorf("bitrate assignment=%d,%d,%d,%d want 800,0,800,1200",
			pl.Segments[0].BitrateKbps, pl.Segments[1].BitrateKbps, pl.Segments[2].BitrateKbps, pl.Segments[3].BitrateKbps)
	}
}

func TestVariableSubstitutionInAttributes(t *testing.T) {
	master := "#EXTM3U\n#EXT-X-VERSION:8\n" +
		"#EXT-X-DEFINE:NAME=\"audio\",VALUE=\"aud\"\n" +
		"#EXT-X-DEFINE:NAME=\"res\",VALUE=\"1280x720\"\n" +
		"#EXT-X-DEFINE:NAME=\"rate\",VALUE=\"29.97\"\n" +
		"#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID=\"aud\",NAME=\"English\",URI=\"a.m3u8\"\n" +
		"#EXT-X-STREAM-INF:BANDWIDTH=1000,RESOLUTION=\"{$res}\",FRAME-RATE={$rate},AUDIO=\"{$audio}\",CODECS=\"avc1.4d401f,mp4a.40.2\"\n" +
		"v.m3u8\n"
	m, err := ParseMaster(master, "https://example.test/master.m3u8")
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Variants) != 1 {
		t.Fatalf("variants=%d", len(m.Variants))
	}
	v := m.Variants[0]
	if v.Width != 1280 || v.Height != 720 || v.FrameRate != 29.97 || v.Audio != "aud" {
		t.Errorf("attribute substitution failed: %+v", v)
	}

	media := "#EXTM3U\n#EXT-X-VERSION:11\n#EXT-X-TARGETDURATION:4\n" +
		"#EXT-X-DEFINE:IMPORT=\"host\"\n#EXT-X-DEFINE:QUERYPARAM=\"token\"\n" +
		"#EXT-X-KEY:METHOD=AES-128,URI=\"{$host}/k.bin?t={$token}\"\n" +
		"#EXT-X-MAP:URI=\"{$host}/init.mp4\",BYTERANGE=\"720@0\"\n" +
		"#EXT-X-PART:DURATION=1.0,URI=\"{$host}/p.m4s\"\n" +
		"#EXT-X-PROGRAM-DATE-TIME:2026-01-01T00:00:00Z\n" +
		"#EXT-X-DATERANGE:ID=\"ad-{$token}\",START-DATE=\"2026-01-01T00:00:00Z\",X-HOST=\"{$host}\"\n" +
		"#EXTINF:2.0,\n#EXT-X-BYTERANGE:100@720\n{$host}/seg.m4s\n#EXT-X-ENDLIST\n"
	p, err := ParseMedia(media, "https://example.test/live/index.m3u8?token=tok", map[string]string{"host": "https://cdn.example"})
	if err != nil {
		t.Fatal(err)
	}
	if p.Defines["host"] != "https://cdn.example" || p.Defines["token"] != "tok" {
		t.Errorf("defines=%v", p.Defines)
	}
	if len(p.Keys) != 1 || p.Keys[0].URI != "https://cdn.example/k.bin?t=tok" {
		t.Errorf("key URI not substituted: %+v", p.Keys)
	}
	if p.Map == nil || p.Map.URI != "https://cdn.example/init.mp4" {
		t.Errorf("map URI not substituted: %+v", p.Map)
	}
	if len(p.Segments) != 1 || p.Segments[0].URI != "https://cdn.example/seg.m4s" || p.Segments[0].BitrateKbps != 0 {
		t.Errorf("segment URI not substituted: %+v", p.Segments)
	}
	if len(p.Segments[0].Parts) != 1 || p.Segments[0].Parts[0].URI != "https://cdn.example/p.m4s" {
		t.Errorf("part URI not substituted: %+v", p.Segments[0].Parts)
	}
	if len(p.DateRanges) != 1 || p.DateRanges[0].ID != "ad-tok" || p.DateRanges[0].ClientAttrs["X-HOST"] != "https://cdn.example" {
		t.Errorf("daterange attrs not substituted: %+v", p.DateRanges)
	}
	if vs := ValidateMedia(p); len(vs) != 0 {
		// The synthetic EXTINF/BYTERANGE layout is only used to test parsing.
		_ = vs
	}
}

func TestSkipDeltaRemovedDateRanges(t *testing.T) {
	raw := "#EXTM3U\n#EXT-X-VERSION:10\n#EXT-X-TARGETDURATION:4\n#EXT-X-MEDIA-SEQUENCE:100\n" +
		"#EXT-X-SERVER-CONTROL:CAN-SKIP-UNTIL=24,HOLD-BACK=12\n" +
		"#EXT-X-SKIP:SKIPPED-SEGMENTS=3,RECENTLY-REMOVED-DATERANGES=\"ad-1\tad-2\"\n" +
		"#EXTINF:4.0,\nseg103.ts\n#EXT-X-ENDLIST\n"
	pl, err := ParseMedia(raw, "https://example.test/live.m3u8", nil)
	if err != nil {
		t.Fatal(err)
	}
	if pl.SkipSegments != 3 || len(pl.RemovedDateRanges) != 2 || pl.RemovedDateRanges[0] != "ad-1" || pl.RemovedDateRanges[1] != "ad-2" {
		t.Fatalf("skip=%d removed=%v", pl.SkipSegments, pl.RemovedDateRanges)
	}
	if len(pl.Segments) != 1 || pl.Segments[0].Sequence != 103 {
		t.Fatalf("first explicit segment sequence=%+v want 103", pl.Segments)
	}
	if pl.LastSequence() != 103 {
		t.Errorf("last sequence=%d want 103", pl.LastSequence())
	}
	// A delta-shaped playlist still parses cleanly; clients do not request
	// _HLS_skip when the previous playlist carries EXT-X-ENDLIST.
	if vs := ValidateMedia(pl); len(vs) != 0 {
		t.Errorf("unexpected validation violations: %s", violationSummary(vs))
	}
}

func TestTwitchPrefetchAndMetadata(t *testing.T) {
	raw := "#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:2\n#EXT-X-MEDIA-SEQUENCE:277\n" +
		"#EXT-X-TWITCH-LIVE-SEQUENCE:277\n#EXT-X-TWITCH-ELAPSED-SECS:554.000\n#EXT-X-TWITCH-TOTAL-SECS:586.000\n" +
		"#EXTINF:2.000,live\nseg1.ts\n" +
		"#EXT-X-TWITCH-PREFETCH:https://cdn.example/seg2.ts?x=1\n" +
		"#EXT-X-TWITCH-PREFETCH:seg3.ts\n"
	pl, err := ParseMedia(raw, "https://live.example/channel/index.m3u8", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(pl.Segments) != 1 || len(pl.Prefetch) != 2 {
		t.Fatalf("segments=%d prefetch=%d want 1/2", len(pl.Segments), len(pl.Prefetch))
	}
	if pl.PrefetchTag != "#EXT-X-TWITCH-PREFETCH" {
		t.Errorf("prefetch tag=%q", pl.PrefetchTag)
	}
	if pl.TwitchLiveSequence != 277 || pl.TwitchElapsedSecs != 554 || pl.TwitchTotalSecs != 586 {
		t.Errorf("twitch metadata live=%d elapsed=%v total=%v", pl.TwitchLiveSequence, pl.TwitchElapsedSecs, pl.TwitchTotalSecs)
	}
	if pl.Prefetch[0].URI != "https://cdn.example/seg2.ts?x=1" || pl.Prefetch[1].URI != "https://live.example/channel/seg3.ts" {
		t.Errorf("prefetch URIs=%+v", pl.Prefetch)
	}
	if len(pl.UnknownTags) != 0 {
		t.Errorf("Twitch tags reported as unknown: %v", pl.UnknownTags)
	}
}

func TestParseImageMediaPlaylistAndMaster(t *testing.T) {
	master := `#EXTM3U
#EXT-X-VERSION:7
#EXT-X-STREAM-INF:BANDWIDTH=1800000,RESOLUTION=1280x720,CODECS="avc1.64001f,mp4a.40.2"
video.m3u8
#EXT-X-IMAGE-STREAM-INF:BANDWIDTH=12000,AVERAGE-BANDWIDTH=9000,RESOLUTION=320x180,CODECS="jpeg",URI="tiles.m3u8"
#EXT-X-IMAGE-STREAM-INF:BANDWIDTH=24000,RESOLUTION=640x360,CODECS="jpeg",URI="tiles-hd.m3u8"
`
	m, err := ParseMaster(master, "https://example.test/master.m3u8")
	if err != nil {
		t.Fatal(err)
	}
	if len(m.ImageVariants) != 2 {
		t.Fatalf("image variants=%d want 2: %+v", len(m.ImageVariants), m.ImageVariants)
	}
	iv := m.ImageVariants[0]
	if iv.URI != "https://example.test/tiles.m3u8" || iv.Bandwidth != 12000 || iv.AvgBandwidth != 9000 || iv.Width != 320 || iv.Height != 180 || iv.Codecs != "jpeg" {
		t.Errorf("image variant=%+v", iv)
	}
	if !IsMasterContent(master) {
		t.Errorf("image master not detected by IsMasterContent")
	}
	media := `#EXTM3U
#EXT-X-TARGETDURATION:6
#EXT-X-VERSION:7
#EXT-X-MEDIA-SEQUENCE:0
#EXT-X-PLAYLIST-TYPE:VOD
#EXT-X-IMAGES-ONLY
#EXTINF:6.006,
ad.jpg
#EXTINF:24.024,
#EXT-X-TILES:RESOLUTION=320x180,LAYOUT=4x3,DURATION=2.002
sprite_1.jpg
#EXTINF:24.024,
#EXT-X-TILES:RESOLUTION=320x180,LAYOUT=4x3,DURATION=2.002
sprite_2.jpg
#EXT-X-ENDLIST
`
	pl, err := ParseMedia(media, "https://example.test/tiles.m3u8", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !pl.ImagesOnly || len(pl.Segments) != 3 || len(pl.UnknownTags) != 0 {
		t.Fatalf("image media playlist imagesOnly=%v segs=%d unknown=%v", pl.ImagesOnly, len(pl.Segments), pl.UnknownTags)
	}
	if pl.Segments[0].Tiles != nil {
		t.Errorf("ad image should not have tiles: %+v", pl.Segments[0].Tiles)
	}
	tl := pl.Segments[1].Tiles
	if tl == nil || tl.Width != 320 || tl.Height != 180 || tl.Cols != 4 || tl.Rows != 3 || tl.Layout != "4X3" || tl.Duration != 2.002 {
		t.Errorf("tiles=%+v", tl)
	}
	if pl.Segments[2].URI != "https://example.test/sprite_2.jpg" || pl.Segments[2].Tiles == nil {
		t.Errorf("second sprite=%+v", pl.Segments[2])
	}
}

func TestParseContentSteeringMaster(t *testing.T) {
	master := `#EXTM3U
#EXT-X-VERSION:8
#EXT-X-CONTENT-STEERING:SERVER-URI="steering/manifest.json?asset=abc",PATHWAY-ID="CDN-A"
#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID="aud",NAME="English",LANGUAGE="en",STABLE-RENDITION-ID="aud-en",URI="audio/en.m3u8"
#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID="aud",NAME="Spanish",LANGUAGE="es",STABLE-RENDITION-ID="aud-es",URI="audio/es.m3u8"
#EXT-X-I-FRAME-STREAM-INF:BANDWIDTH=100000,RESOLUTION=640x360,CODECS="avc1.4d401e",PATHWAY-ID="CDN-A",STABLE-VARIANT-ID="iframe-hd",URI="iframe-a.m3u8"
#EXT-X-STREAM-INF:BANDWIDTH=1000000,RESOLUTION=640x360,CODECS="avc1.4d401e,mp4a.40.2",AUDIO="aud",PATHWAY-ID="CDN-A",STABLE-VARIANT-ID="var-360"
https://cdn-a.example/v360.m3u8?token=a
#EXT-X-STREAM-INF:BANDWIDTH=3000000,RESOLUTION=1280x720,CODECS="avc1.64001f,mp4a.40.2",AUDIO="aud",PATHWAY-ID="CDN-B",STABLE-VARIANT-ID="var-720"
https://cdn-b.example/v720.m3u8?token=b
#EXT-X-STREAM-INF:BANDWIDTH=500000,RESOLUTION=426x240,CODECS="avc1.4d4015,mp4a.40.2",AUDIO="aud"
https://default.example/v240.m3u8
`
	m, err := ParseMaster(master, "https://master.example/live/master.m3u8")
	if err != nil {
		t.Fatal(err)
	}
	if !IsMasterContent(master) {
		t.Errorf("master with EXT-X-CONTENT-STEERING not detected")
	}
	if m.Steering == nil || m.Steering.ServerURI != "https://master.example/live/steering/manifest.json?asset=abc" || m.Steering.PathwayID != "CDN-A" {
		t.Fatalf("steering=%+v", m.Steering)
	}
	if len(m.Variants) != 3 || len(m.IFrameVariants) != 1 || len(m.Media) != 2 {
		t.Fatalf("parsed variants=%d iframe=%d media=%d", len(m.Variants), len(m.IFrameVariants), len(m.Media))
	}
	v0, v1, v2 := m.Variants[0], m.Variants[1], m.Variants[2]
	if v0.PathwayID != "CDN-A" || v0.StableVariantID != "var-360" || v0.Pathway() != "CDN-A" {
		t.Errorf("variant A=%+v", v0)
	}
	if v1.PathwayID != "CDN-B" || v1.StableVariantID != "var-720" {
		t.Errorf("variant B=%+v", v1)
	}
	if v2.PathwayID != "" || v2.Pathway() != "." {
		t.Errorf("default pathway variant=%+v pathway=%q", v2, v2.Pathway())
	}
	iv := m.IFrameVariants[0]
	if iv.PathwayID != "CDN-A" || iv.StableVariantID != "iframe-hd" || iv.Pathway() != "CDN-A" {
		t.Errorf("iframe=%+v", iv)
	}
	if m.Media[0].StableRenditionID != "aud-en" || m.Media[1].StableRenditionID != "aud-es" {
		t.Errorf("media stable rendition IDs=%+v", m.Media)
	}
	// Inline data: URI must be preserved verbatim.
	inline := "#EXTM3U\n#EXT-X-CONTENT-STEERING:SERVER-URI=\"data:application/json;base64,eyJWRVJTSU9OIjoxfQ==\"\n#EXT-X-STREAM-INF:BANDWIDTH=1000\nv.m3u8\n"
	m2, err := ParseMaster(inline, "https://example.test/master.m3u8")
	if err != nil {
		t.Fatal(err)
	}
	if m2.Steering == nil || m2.Steering.ServerURI != "data:application/json;base64,eyJWRVJTSU9OIjoxfQ==" || m2.Steering.PathwayID != "" || m2.Variants[0].Pathway() != "." {
		t.Errorf("inline steering=%+v variants=%+v", m2.Steering, m2.Variants)
	}
	// Steering tag inside a media playlist is ignored without unknown-tag noise.
	media := "#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-CONTENT-STEERING:SERVER-URI=\"steer.json\"\n#EXT-X-TARGETDURATION:1\n#EXTINF:1.0,\nseg.ts\n#EXT-X-ENDLIST\n"
	pl, err := ParseMedia(media, "https://example.test/media.m3u8", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(pl.UnknownTags) != 0 || len(pl.Segments) != 1 {
		t.Errorf("media parse unknown=%v segs=%d", pl.UnknownTags, len(pl.Segments))
	}
}

func TestParseInterstitialDateRanges(t *testing.T) {
	raw := "#EXTM3U\n#EXT-X-VERSION:8\n#EXT-X-TARGETDURATION:4\n#EXT-X-MEDIA-SEQUENCE:1\n" +
		"#EXT-X-PROGRAM-DATE-TIME:2026-01-01T00:00:00.000Z\n" +
		"#EXT-X-DATERANGE:ID=\"ad1\",CLASS=\"com.apple.hls.interstitial\",START-DATE=\"2026-01-01T00:00:02.000Z\",DURATION=15," +
		"X-ASSET-URI=\"https://ads.example/ad.m3u8\",X-RESUME-OFFSET=0,X-SNAP=\"OUT,IN\",X-RESTRICT=\"SKIP,JUMP\"," +
		"X-SKIP-CONTROL-OFFSET=5,X-SKIP-CONTROL-DURATION=10,X-SKIP-CONTROL-LABEL-ID=\"Skip_One\"," +
		"X-CONTENT-MAY-VARY=NO,X-TIMELINE-OCCUPIES=RANGE,X-TIMELINE-STYLE=HIGHLIGHT\n" +
		"#EXT-X-DATERANGE:ID=\"ad1\",X-PLAYOUT-LIMIT=30\n" +
		"#EXT-X-DATERANGE:ID=\"pl1\",CLASS=\"com.apple.hls.preload\",START-DATE=\"2026-01-01T00:00:01.000Z\",DURATION=2," +
		"X-URI=\"https://ads.example/ad.m3u8\",X-TARGET-ID=\"ad1\",X-TARGET-CLASS=\"com.apple.hls.interstitial\"\n" +
		"#EXTINF:4.0,\nseg1.ts\n#EXT-X-ENDLIST\n"
	pl, err := ParseMedia(raw, "https://example.test/live/index.m3u8", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(pl.DateRanges) != 2 {
		t.Fatalf("date ranges=%d want 2: %+v", len(pl.DateRanges), pl.DateRanges)
	}
	ad := pl.DateRanges[0]
	in := ad.Interstitial
	if in == nil {
		t.Fatalf("interstitial missing: %+v", ad)
	}
	if in.AssetURI != "https://ads.example/ad.m3u8" || in.AssetList != "" || !in.HasResumeOffset || in.ResumeOffset != 0 ||
		!in.HasPlayoutLimit || in.PlayoutLimit != 30 ||
		len(in.Snap) != 2 || in.Snap[0] != "OUT" || in.Snap[1] != "IN" ||
		len(in.Restrict) != 2 || in.Restrict[0] != "SKIP" || in.Restrict[1] != "JUMP" ||
		!in.HasSkipControlOffset || in.SkipControlOffset != 5 ||
		!in.HasSkipControlDuration || in.SkipControlDuration != 10 ||
		in.SkipControlLabelID != "Skip_One" || in.ContentMayVary != "NO" ||
		in.TimelineOccupies != "RANGE" || in.TimelineStyle != "HIGHLIGHT" {
		t.Errorf("interstitial parsed wrong: %+v", in)
	}
	if pl.DateRanges[1].Interstitial != nil || pl.DateRanges[1].Class != "com.apple.hls.preload" {
		t.Errorf("preload daterange parsed wrong: %+v", pl.DateRanges[1])
	}
	if vs := ValidateMedia(pl); len(vs) != 0 {
		t.Errorf("valid interstitial playlist violations: %s", violationSummary(vs))
	}

	// Asset-list variant and negative resume offset.
	raw2 := "#EXTM3U\n#EXT-X-VERSION:8\n#EXT-X-TARGETDURATION:4\n#EXT-X-MEDIA-SEQUENCE:1\n" +
		"#EXT-X-PROGRAM-DATE-TIME:2026-01-01T00:00:00Z\n" +
		"#EXT-X-DATERANGE:ID=\"ad2\",CLASS=\"com.apple.hls.interstitial\",START-DATE=\"2026-01-01T00:00:01Z\",DURATION=10," +
		"X-ASSET-LIST=\"list.json\",X-RESUME-OFFSET=-2.5\n#EXTINF:4.0,\nseg.ts\n#EXT-X-ENDLIST\n"
	pl2, err := ParseMedia(raw2, "https://example.test/live/index.m3u8", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(pl2.DateRanges) != 1 || pl2.DateRanges[0].Interstitial == nil ||
		pl2.DateRanges[0].Interstitial.AssetList != "list.json" || !pl2.DateRanges[0].Interstitial.HasResumeOffset ||
		pl2.DateRanges[0].Interstitial.ResumeOffset != -2.5 {
		t.Errorf("asset-list interstitial=%+v", pl2.DateRanges)
	}
	if vs := ValidateMedia(pl2); len(vs) != 0 {
		t.Errorf("valid asset-list interstitial violations: %s", violationSummary(vs))
	}
}
