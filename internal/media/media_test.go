package media

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"os"
	"strings"
	"testing"

	"liveprobe/internal/model"
)

func TestWebVTTEmptySegmentIsValid(t *testing.T) {
	inc := NewIncremental(nil, "")
	inc.Feed([]byte("WEBVTT\n\n"))
	res := &model.SegmentResult{}
	inc.Finish(res)
	if !res.Valid || res.Container != "WebVTT" || len(res.Warnings) != 0 {
		t.Fatalf("empty-cue WebVTT should be valid without warnings: %+v", res)
	}
	if len(res.Notes) == 0 || !strings.Contains(strings.Join(res.Notes, ";"), "no cues") {
		t.Errorf("expected informational no-cues note, got %v", res.Notes)
	}
	// Real cues still counted.
	inc2 := NewIncremental(nil, "")
	inc2.Feed([]byte("WEBVTT\n\n00:00.000 --> 00:02.000\nHello\n\n00:02.000 --> 00:04.000\nWorld\n"))
	res2 := &model.SegmentResult{}
	inc2.Finish(res2)
	if !res2.Valid || res2.SubtitleSamples != 2 {
		t.Fatalf("WebVTT cues: valid=%v cues=%d", res2.Valid, res2.SubtitleSamples)
	}
}

func TestTTMLSidecar(t *testing.T) {
	doc := `<?xml version="1.0" encoding="UTF-8"?>
<tt xmlns="http://www.w3.org/ns/ttml"><body><div>
<p begin="00:00:01.000" end="00:00:03.000">Hello</p>
<p begin="00:00:04.000" end="00:00:05.000">World</p>
</div></body></tt>`
	inc := NewIncremental(nil, "")
	inc.Feed([]byte(doc))
	res := &model.SegmentResult{}
	inc.Finish(res)
	if !res.Valid || res.Container != "TTML" || res.SubtitleSamples != 2 {
		t.Fatalf("TTML parse wrong: valid=%v container=%s cues=%d warnings=%v", res.Valid, res.Container, res.SubtitleSamples, res.Warnings)
	}
	if len(res.Tracks) != 1 || res.Tracks[0].Kind != "subtitle" || res.Tracks[0].Codec != "stpp" {
		t.Errorf("TTML track=%+v", res.Tracks)
	}
	// Generic XML that isn't TTML remains invalid.
	inc2 := NewIncremental(nil, "")
	inc2.Feed([]byte(`<?xml version="1.0"?><Error><Code>AccessDenied</Code></Error>`))
	res2 := &model.SegmentResult{}
	inc2.Finish(res2)
	if res2.Valid {
		t.Errorf("XML error document must be invalid")
	}
}

func TestMP4InitTrexBeforeTrak(t *testing.T) {
	data, err := os.ReadFile("../engine/testdata/fmp4/ondemand.mp4")
	if err != nil {
		t.Skip("fixture missing:", err)
	}
	// Init bytes 0..770 contain ftyp + moov; mvex/trex precedes trak there.
	init := data[:771]
	id := ParseInitFile(init)
	if id == nil || id.MP4 == nil || len(id.Tracks) != 1 {
		t.Fatalf("init parse failed: %+v", id)
	}
	if id.Tracks[0].Width != 160 || id.Tracks[0].Height != 90 || id.Tracks[0].Codec == "" {
		t.Errorf("track info wrong: %+v", id.Tracks[0])
	}
	// Analyze the full fragmented MP4 as a single resource: 4 fragments, 100 frames.
	inc := NewIncremental(id, "mp4")
	inc.Feed(data)
	res := &model.SegmentResult{}
	inc.Finish(res)
	if !res.Valid || res.VideoSamples != 100 || res.Moofs != 4 || res.MediaDuration < 3.95 || res.MediaDuration > 4.05 {
		t.Fatalf("mp4 analyze wrong: valid=%v frames=%d moofs=%d dur=%.3f fps=%.2f warnings=%v", res.Valid, res.VideoSamples, res.Moofs, res.MediaDuration, res.FPS, res.Warnings)
	}
	if res.KeyframeFirst != true || res.Keyframes != 4 {
		t.Errorf("keyframes=%d first=%v want 4/true", res.Keyframes, res.KeyframeFirst)
	}
}

func TestMP4TrexDefaultsAfterMvex(t *testing.T) {
	init, err := os.ReadFile("../engine/testdata/fmp4/aes_cbc_init.mp4")
	if err != nil {
		t.Skip("fixture missing:", err)
	}
	seg, err := os.ReadFile("../engine/testdata/fmp4/aes_cbc_seg.m4s")
	if err != nil {
		t.Skip("fixture missing:", err)
	}
	id := ParseInitFile(init)
	if id == nil || id.MP4 == nil || len(id.MP4.mp4Tracks) != 1 {
		t.Fatalf("init parse failed")
	}
	tr := id.MP4.mp4Tracks[0]
	// This init places mvex/trex before trak and omits trun sample durations:
	// durations must come from trex default_sample_duration (1000 @ 25000).
	if tr.DefDuration != 1000 || tr.DefFlags == 0 {
		t.Fatalf("trex defaults not applied: dur=%d flags=%x", tr.DefDuration, tr.DefFlags)
	}
	inc := NewIncremental(id, "mp4")
	// Feed in small chunks to exercise the incremental moof/mdat path.
	for i := 0; i < len(seg); i += 4096 {
		end := i + 4096
		if end > len(seg) {
			end = len(seg)
		}
		inc.Feed(seg[i:end])
	}
	res := &model.SegmentResult{}
	inc.Finish(res)
	if !res.Valid || res.VideoSamples != 100 || res.FPS != 25 || res.MediaDuration < 3.99 || res.MediaDuration > 4.01 {
		t.Fatalf("trex-duration segment analysis wrong: valid=%v samples=%d fps=%.2f dur=%.3f warnings=%v", res.Valid, res.VideoSamples, res.FPS, res.MediaDuration, res.Warnings)
	}
	if len(res.Frames) != 100 || len(res.Warnings) != 0 {
		t.Errorf("frames=%d warnings=%v", len(res.Frames), res.Warnings)
	}
}

func TestWebMFixture(t *testing.T) {
	data, err := os.ReadFile("../engine/testdata/webm/webm_test.webm")
	if err != nil {
		t.Skip("fixture missing:", err)
	}
	// Fixture layout: init/header 0..663, first cluster at 664, Cues 60366..60423.
	init := ParseInitFile(data[:664])
	if init == nil || init.WebM == nil || len(init.WebM.Tracks) != 2 {
		t.Fatalf("WebM init parse failed: %+v", init)
	}
	if init.WebM.SegmentDataStart != 48 || init.WebM.TimecodeScale != 1_000_000 {
		t.Errorf("WebM init meta: segStart=%d scale=%d", init.WebM.SegmentDataStart, init.WebM.TimecodeScale)
	}
	cues, err := ParseWebMCues(data[60366:60424])
	if err != nil || len(cues) < 2 {
		t.Fatalf("WebM cues parse: n=%d err=%v", len(cues), err)
	}
	if cues[0].ClusterPosition != 616 { // 664 - SegmentDataStart(48)
		t.Errorf("cue0 cluster pos=%d want 616", cues[0].ClusterPosition)
	}
	// Analyze the first cluster range (from cue0 to cue1).
	start := init.WebM.SegmentDataStart + int64(cues[0].ClusterPosition)
	end := init.WebM.SegmentDataStart + int64(cues[1].ClusterPosition) - 1
	inc := NewIncremental(init, "")
	inc.Feed(data[start : end+1])
	res := &model.SegmentResult{}
	inc.Finish(res)
	if !res.Valid || res.Container != "WebM" || res.VideoSamples == 0 || res.KeyframeFirst != true {
		t.Fatalf("WebM cluster analysis failed: valid=%v container=%s video=%d keyfirst=%v warnings=%v notes=%v", res.Valid, res.Container, res.VideoSamples, res.KeyframeFirst, res.Warnings, res.Notes)
	}
	if res.FPS <= 0 || res.MediaDuration <= 0 {
		t.Errorf("WebM timing: fps=%v dur=%v", res.FPS, res.MediaDuration)
	}
	if len(res.Tracks) != 2 || res.Tracks[0].Family != "vp9" || res.Tracks[1].Family != "opus" {
		t.Errorf("WebM tracks: %+v", res.Tracks)
	}
}

func TestIFrameTSWithoutPATPMT(t *testing.T) {
	data, err := os.ReadFile("../engine/testdata/ts/iframe_idr_only.ts")
	if err != nil {
		t.Fatal(err)
	}
	// Normal segments without PAT/PMT stay invalid.
	normal := NewTSIncremental()
	normal.Feed(data)
	res := &model.SegmentResult{}
	normal.Finish(res)
	if res.Valid {
		t.Errorf("TS without PAT/PMT should be invalid outside I-frame mode: valid=%v samples=%d warnings=%v", res.Valid, res.VideoSamples, res.Warnings)
	}
	foundPAT := false
	for _, w := range res.Warnings {
		if w == "PAT not found" {
			foundPAT = true
		}
	}
	if !foundPAT {
		t.Errorf("normal TS should warn PAT not found: %v", res.Warnings)
	}
	// I-frame-only byte-range segments are validated from PES stream_id and
	// Annex-B NAL signatures.
	inc := NewTSIncremental()
	inc.SetIFrameOnly(true)
	inc.Feed(data)
	res = &model.SegmentResult{}
	inc.Finish(res)
	if !res.Valid {
		t.Fatalf("I-frame TS without PAT/PMT should be valid: warnings=%v notes=%v", res.Warnings, res.Notes)
	}
	if res.PATSeen || res.PMTSeen {
		t.Errorf("fixture unexpectedly has PSI: pat=%v pmt=%v", res.PATSeen, res.PMTSeen)
	}
	if res.VideoSamples < 1 || res.Keyframes < 1 || !res.HasIDR {
		t.Errorf("I-frame analysis: samples=%d keyframes=%d idr=%v", res.VideoSamples, res.Keyframes, res.HasIDR)
	}
	if len(res.Tracks) != 1 || res.Tracks[0].Family != "h264" || res.Tracks[0].Kind != "video" {
		t.Errorf("I-frame inferred track wrong: %+v", res.Tracks)
	}
	for _, w := range res.Warnings {
		if w == "PAT not found" || w == "PMT not found" {
			t.Errorf("unexpected PSI warning in I-frame mode: %v", res.Warnings)
		}
	}
	foundNote := false
	for _, n := range res.Notes {
		if strings.Contains(n, "I-frame byte-range without PAT/PMT") {
			foundNote = true
		}
	}
	if !foundNote {
		t.Errorf("missing inferred I-frame note: %v", res.Notes)
	}
}

func TestWebMVP9CodecPrivateFeatures(t *testing.T) {
	// VP9 CodecPrivate from Shaka angel-one 240p (profile 0, level 11, 8-bit,
	// chroma 4:2:0), stored as a feature list.
	tr := WebMTrack{
		Number: 1, Type: 1, CodecID: "V_VP9", Width: 300, Height: 240,
		CodecPrivate: []byte{0x01, 0x01, 0x00, 0x02, 0x01, 0x0b, 0x03, 0x01, 0x08, 0x04, 0x01, 0x00},
	}
	info := tr.info()
	if info.Family != "vp9" || info.Codec != "vp09.00.11.08.00.02.02.02.00" {
		t.Errorf("VP9 codec/profile/level string wrong: %+v", info)
	}
	if info.Profile != "Profile 0" || info.Level != "11" || info.BitDepth != 8 || info.Chroma != "4:2:0" {
		t.Errorf("VP9 profile/level/bitdepth/chroma wrong: %+v", info)
	}
	// Malformed feature length is ignored, falling back to family-level info.
	bad := WebMTrack{Number: 1, Type: 1, CodecID: "V_VP9", CodecPrivate: []byte{0x01, 0x05, 0x00}}
	if bi := bad.info(); bi.Codec != "vp09" || bi.Profile != "VP9" {
		t.Errorf("malformed VP9 CodecPrivate should fall back: %+v", bi)
	}
}

func TestWebVTTUTF8BOM(t *testing.T) {
	data := append([]byte{0xef, 0xbb, 0xbf}, []byte("WEBVTT\n\n00:00.000 --> 00:02.000\nhello\n")...)
	inc := NewIncremental(nil, "")
	inc.Feed(data)
	res := &model.SegmentResult{}
	inc.Finish(res)
	if !res.Valid || res.Container != "WebVTT" || res.SubtitleSamples != 1 {
		t.Fatalf("BOM WebVTT failed: valid=%v container=%s cues=%d warnings=%v", res.Valid, res.Container, res.SubtitleSamples, res.Warnings)
	}
	if len(res.Tracks) != 1 || res.Tracks[0].Codec != "wvtt" {
		t.Errorf("BOM WebVTT track=%+v", res.Tracks)
	}
}

func TestEmsgBoxDetails(t *testing.T) {
	// version 0 emsg with schemeIdUri and value, followed by four uint32 fields.
	payload := []byte{0, 0, 0, 0}
	payload = append(payload, "urn:scte:scte35:2013:bin"...)
	payload = append(payload, 0)
	payload = append(payload, "splice"...)
	payload = append(payload, 0)
	payload = append(payload, 0, 0, 0x03, 0xe8) // timescale 1000
	payload = append(payload, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1)
	if got := parseEmsgDetails(Box{Type: "emsg", Data: payload}); got != "urn:scte:scte35:2013:bin=splice" {
		t.Errorf("emsg details=%q", got)
	}
}

func TestJPEGFixture(t *testing.T) {
	data, err := os.ReadFile("../engine/testdata/images/tile.jpg")
	if err != nil {
		t.Fatal(err)
	}
	inc := NewIncremental(nil, "")
	inc.Feed(data)
	res := &model.SegmentResult{}
	inc.Finish(res)
	if !res.Valid || res.Container != "JPEG" || res.Mime != "image/jpeg" {
		t.Fatalf("JPEG analysis failed: valid=%v container=%s mime=%s warnings=%v", res.Valid, res.Container, res.Mime, res.Warnings)
	}
	if len(res.Tracks) != 1 || res.Tracks[0].Kind != "image" || res.Tracks[0].Width != 64 || res.Tracks[0].Height != 36 {
		t.Errorf("JPEG track=%+v", res.Tracks)
	}
	if !strings.Contains(res.Tracks[0].Profile, "Baseline") {
		t.Errorf("JPEG profile=%q", res.Tracks[0].Profile)
	}
}

func TestImageHeaderParsers(t *testing.T) {
	// Minimal PNG: signature + IHDR (96x54, 8-bit RGB) + IEND.
	png := []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:4], 96)
	binary.BigEndian.PutUint32(ihdr[4:8], 54)
	ihdr[8], ihdr[9] = 8, 2
	png = append(png, 0, 0, 0, 13)
	png = append(png, "IHDR"...)
	png = append(png, ihdr...)
	png = append(png, 0, 0, 0, 0)
	png = append(png, 0, 0, 0, 0)
	png = append(png, "IEND"...)
	png = append(png, 0, 0, 0, 0)
	inc := NewIncremental(nil, "")
	inc.Feed(png)
	res := &model.SegmentResult{}
	inc.Finish(res)
	if !res.Valid || res.Container != "PNG" || len(res.Tracks) != 1 || res.Tracks[0].Width != 96 || res.Tracks[0].Height != 54 || res.Tracks[0].Chroma != "RGB" {
		t.Errorf("PNG analysis: valid=%v container=%s tracks=%+v warnings=%v", res.Valid, res.Container, res.Tracks, res.Warnings)
	}
	// Minimal GIF 32x18.
	gif := append([]byte("GIF89a"), 32, 0, 18, 0, 0, 0, 0, 0x3b)
	inc = NewIncremental(nil, "")
	inc.Feed(gif)
	res = &model.SegmentResult{}
	inc.Finish(res)
	if !res.Valid || res.Container != "GIF" || res.Tracks[0].Width != 32 || res.Tracks[0].Height != 18 {
		t.Errorf("GIF analysis: valid=%v container=%s tracks=%+v", res.Valid, res.Container, res.Tracks)
	}
	// Minimal VP8X WebP 120x90.
	webp := make([]byte, 30)
	copy(webp[0:4], "RIFF")
	copy(webp[8:12], "WEBP")
	copy(webp[12:16], "VP8X")
	webp[24], webp[25], webp[26] = 119, 0, 0
	webp[27], webp[28], webp[29] = 89, 0, 0
	inc = NewIncremental(nil, "")
	inc.Feed(webp)
	res = &model.SegmentResult{}
	inc.Finish(res)
	if !res.Valid || res.Container != "WebP" || res.Tracks[0].Width != 120 || res.Tracks[0].Height != 90 {
		t.Errorf("WebP analysis: valid=%v container=%s tracks=%+v warnings=%v", res.Valid, res.Container, res.Tracks, res.Warnings)
	}
	// Truncated JPEG must be invalid.
	inc = NewIncremental(nil, "")
	inc.Feed([]byte{0xff, 0xd8, 0xff, 0xe0, 0x00, 0x10})
	res = &model.SegmentResult{}
	inc.Finish(res)
	if res.Valid {
		t.Errorf("truncated JPEG marked valid: %+v", res)
	}
}

func TestWebMCodecPrivateParsing(t *testing.T) {
	// AV1 av1C: profile 0, level 8, main tier, 10-bit 4:2:0, mono=0.
	tr := WebMTrack{Number: 1, Type: 1, CodecID: "V_AV1", Width: 320, Height: 180,
		CodecPrivate: []byte{0x81, 0x08, 0x4c, 0x00}}
	info := tr.info()
	if info.Family != "av1" || info.Codec != "av01.0.08M.10.0.110.02.02.02.0" || info.Profile != "Profile 0" || info.Level != "08M" || info.BitDepth != 10 || info.Chroma != "4:2:0" {
		t.Errorf("AV1 WebM info=%+v", info)
	}
	if !strings.Contains(info.RawConfig, "AV1 av1C profile=0 level=8M bitDepth=10") {
		t.Errorf("AV1 raw config=%q", info.RawConfig)
	}
	// Vorbis CodecPrivate: Xiph-laced identification + comment headers.
	id := make([]byte, 30)
	id[0] = 1
	copy(id[1:7], "vorbis")
	id[11] = 2
	binary.LittleEndian.PutUint32(id[12:16], 44100)
	binary.LittleEndian.PutUint32(id[20:24], 128000)
	id[29] = 1
	comment := append([]byte{3}, []byte("vorbis")...)
	comment = binary.LittleEndian.AppendUint32(comment, 3)
	comment = append(comment, "abc"...)
	cp := []byte{2, byte(len(id)), byte(len(comment))}
	cp = append(cp, id...)
	cp = append(cp, comment...)
	cp = append(cp, 0x05, 0x01, 0x02) // dummy setup header
	vtr := WebMTrack{Number: 2, Type: 2, CodecID: "A_VORBIS", CodecPrivate: cp}
	vi := vtr.info()
	if vi.Family != "vorbis" || vi.Channels != 2 || vi.SampleRate != 44100 || vi.BitrateKbps != 128 {
		t.Errorf("Vorbis info=%+v", vi)
	}
	if !strings.Contains(vi.RawConfig, "Vorbis v0") || !strings.Contains(vi.RawConfig, "vendor abc") || !strings.Contains(vi.RawConfig, "nominal 128kbps") {
		t.Errorf("Vorbis raw config=%q", vi.RawConfig)
	}
	// OpusHead.
	opus := []byte{'O', 'p', 'u', 's', 'H', 'e', 'a', 'd', 1, 2, 0x38, 0x01, 0x80, 0xbb, 0, 0, 0, 0, 0}
	otr := WebMTrack{Number: 3, Type: 2, CodecID: "A_OPUS", CodecPrivate: opus}
	oi := otr.info()
	if oi.Family != "opus" || oi.Channels != 2 || oi.SampleRate != 48000 || !strings.Contains(oi.RawConfig, "OpusHead v1") || !strings.Contains(oi.RawConfig, "pre-skip 312") {
		t.Errorf("Opus info=%+v", oi)
	}
	// VP8 keyframe header: width 64, height 36, version 0.
	width, height, version, _, _, ok := parseVP8KeyframeHeader([]byte{0x10, 0x00, 0x00, 0x9d, 0x01, 0x2a, 64, 0, 36, 0})
	if !ok || width != 64 || height != 36 || version != 0 {
		t.Errorf("VP8 header w=%d h=%d v=%d ok=%v", width, height, version, ok)
	}
}

func TestWebMVP8Fixture(t *testing.T) {
	data, err := os.ReadFile("../engine/testdata/webm/webm_vp8.webm")
	if err != nil {
		t.Skip("fixture missing:", err)
	}
	inc := NewIncremental(nil, "webm")
	inc.Feed(data)
	res := &model.SegmentResult{}
	inc.Finish(res)
	if !res.Valid || res.Container != "WebM" || res.VideoSamples == 0 || res.Keyframes == 0 {
		t.Fatalf("VP8 WebM analysis failed: valid=%v container=%s video=%d key=%d warnings=%v notes=%v",
			res.Valid, res.Container, res.VideoSamples, res.Keyframes, res.Warnings, res.Notes)
	}
	if len(res.Tracks) == 0 || res.Tracks[0].Family != "vp8" || res.Tracks[0].Width != 64 || res.Tracks[0].Height != 36 {
		t.Errorf("VP8 track=%+v", res.Tracks)
	}
	if !strings.Contains(res.Tracks[0].RawConfig, "VP8 keyframe 64x36") {
		t.Errorf("VP8 RawConfig=%q", res.Tracks[0].RawConfig)
	}
}

func TestWebMH264HEVCCodecPrivate(t *testing.T) {
	cases := []struct {
		file, family, codecPrefix, profile string
	}{
		{"webm_h264.mkv", "h264", "avc1.", "Main"},
		{"webm_hevc.mkv", "hevc", "hvc1.", "Main"},
	}
	for _, tc := range cases {
		data, err := os.ReadFile("../engine/testdata/webm/" + tc.file)
		if err != nil {
			t.Fatalf("%s: %v", tc.file, err)
		}
		inc := NewIncremental(nil, "webm")
		inc.Feed(data)
		res := &model.SegmentResult{}
		inc.Finish(res)
		if !res.Valid || res.Container != "WebM" || len(res.Tracks) == 0 {
			t.Fatalf("%s analysis: valid=%v container=%s tracks=%+v warnings=%v", tc.file, res.Valid, res.Container, res.Tracks, res.Warnings)
		}
		tr := res.Tracks[0]
		if tr.Family != tc.family || !strings.HasPrefix(tr.Codec, tc.codecPrefix) || !strings.Contains(tr.Profile, tc.profile) {
			t.Errorf("%s track family/codec/profile=%+v", tc.file, tr)
		}
		if tr.Width != 64 || tr.Height != 36 || tr.RawConfig == "" || !strings.Contains(tr.RawConfig, "VPS=") && tc.family == "hevc" || !strings.Contains(tr.RawConfig, "SPS=") && tc.family == "h264" {
			t.Errorf("%s track dimensions/raw=%+v", tc.file, tr)
		}
	}
}

func TestCENCDecryptionClearKey(t *testing.T) {
	initBytes, err := os.ReadFile("../engine/testdata/cenc/init.mp4")
	if err != nil {
		t.Fatal(err)
	}
	segBytes, err := os.ReadFile("../engine/testdata/cenc/seg1.m4s")
	if err != nil {
		t.Fatal(err)
	}
	id := ParseInitFile(initBytes)
	if id == nil || id.MP4 == nil {
		t.Fatal("CENC init parse failed")
	}
	encs := id.MP4.Encryption()
	if len(encs) != 1 || encs[0].Scheme != "cenc" || encs[0].KID != "aabbccddeeff00112233445566778899" || encs[0].IVSize != 8 || !encs[0].Protected {
		t.Fatalf("CENC init encryption=%+v kids=%v", encs, id.MP4.KeyIDs())
	}
	key, _ := hex.DecodeString("00112233445566778899aabbccddeeff")
	// Without keys: valid structural MP4 but encrypted samples cannot be bitstream-parsed.
	inc := NewIncremental(id, "mp4")
	inc.Feed(segBytes)
	noKey := &model.SegmentResult{}
	inc.Finish(noKey)
	if noKey.DecryptedSamples != 0 || noKey.Keyframes == 0 {
		t.Errorf("without keys: decrypted=%d keyframes=%d", noKey.DecryptedSamples, noKey.Keyframes)
	}
	// With ClearKey: samples decrypt and real bitstream slices/B-frames are measured.
	idWithKey := *id
	idWithKey.Keys = map[string][]byte{"aabbccddeeff00112233445566778899": key}
	inc = NewIncremental(&idWithKey, "mp4")
	inc.Feed(segBytes)
	res := &model.SegmentResult{}
	inc.Finish(res)
	if !res.Valid || res.DecryptedSamples != 5 || res.VideoSamples != 5 || res.Keyframes != 1 || res.BFrames != 3 || res.IDRFrames != 1 {
		t.Fatalf("CENC decrypt result: valid=%v decrypted=%d video=%d key=%d B=%d IDR=%d notes=%v warnings=%v",
			res.Valid, res.DecryptedSamples, res.VideoSamples, res.Keyframes, res.BFrames, res.IDRFrames, res.Notes, res.Warnings)
	}
	foundIDR := false
	for _, f := range res.Frames {
		if f.SliceType == "I" && strings.Contains(f.NALSummary, "IDR") {
			foundIDR = true
		}
	}
	if !foundIDR {
		t.Errorf("decrypted IDR slice not detected: %+v", res.Frames)
	}
}

func TestCENCUnsupportedSchemeNote(t *testing.T) {
	initBytes, _ := os.ReadFile("../engine/testdata/cenc/init.mp4")
	segBytes, _ := os.ReadFile("../engine/testdata/cenc/seg1.m4s")
	id := ParseInitFile(initBytes)
	if id == nil || id.MP4 == nil || len(id.MP4.mp4Tracks) == 0 {
		t.Fatal("init parse")
	}
	id.MP4.mp4Tracks[0].EncScheme = "unknown"
	key, _ := hex.DecodeString("00112233445566778899aabbccddeeff")
	id.Keys = map[string][]byte{"aabbccddeeff00112233445566778899": key}
	inc := NewIncremental(id, "mp4")
	inc.Feed(segBytes)
	res := &model.SegmentResult{}
	inc.Finish(res)
	if res.DecryptedSamples != 0 {
		t.Errorf("unknown scheme should not be decrypted: %d", res.DecryptedSamples)
	}
	found := false
	for _, n := range res.Notes {
		if strings.Contains(n, "unsupported scheme or IV size") {
			found = true
		}
	}
	if !found {
		t.Errorf("missing unsupported scheme note: %v", res.Notes)
	}
}

func TestCENC_Schemes_CBCS_CBC1_CENS(t *testing.T) {
	key, _ := hex.DecodeString("00112233445566778899aabbccddeeff")
	kid := "aabbccddeeff00112233445566778899"
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	plain := make([]byte, 602)
	for i := range plain {
		plain[i] = byte(i*7 + 3)
	}
	subs := []sampleSubsample{{clear: 5, protected: 400}, {clear: 2, protected: 192}}
	iv16 := []byte{0x10, 0x11, 0x12, 0x13, 0x14, 0x15, 0x16, 0x17, 0x18, 0x19, 0x1a, 0x1b, 0x1c, 0x1d, 0x1e, 0x1f}
	iv8 := iv16[:8]
	// AES-CBC chain helper for encryption.
	encryptRangeCBC := func(out []byte, chain *[16]byte, crypt, skip int, patPos *int) {
		n := len(out) / 16 * 16
		for off := 0; off < n; off += 16 {
			isCrypt := true
			if crypt > 0 && skip > 0 {
				span := crypt + skip
				isCrypt = *patPos%span < crypt
				*patPos++
			}
			if !isCrypt {
				continue
			}
			var x, c [16]byte
			for i := 0; i < 16; i++ {
				x[i] = out[off+i] ^ chain[i]
			}
			block.Encrypt(c[:], x[:])
			copy(out[off:off+16], c[:])
			*chain = c
		}
	}
	encryptCBC := func(scheme string, crypt, skip int, resetPerSub bool) []byte {
		out := append([]byte(nil), plain...)
		chain := [16]byte{}
		copy(chain[:], iv16)
		patPos := 0
		pos := 0
		for _, sub := range subs {
			pos += int(sub.clear)
			if resetPerSub {
				chain = [16]byte{}
				copy(chain[:], iv16)
				patPos = 0
			}
			encryptRangeCBC(out[pos:pos+int(sub.protected)], &chain, crypt, skip, &patPos)
			pos += int(sub.protected)
		}
		return out
	}
	encryptCTR := func(crypt, skip int) []byte {
		out := append([]byte(nil), plain...)
		var counter [16]byte
		copy(counter[:8], iv8)
		stream := cipher.NewCTR(block, counter[:])
		patPos := 0
		pos := 0
		for _, sub := range subs {
			pos += int(sub.clear)
			r := out[pos : pos+int(sub.protected)]
			n := len(r) / 16 * 16
			for off := 0; off < n; off += 16 {
				span := crypt + skip
				isCrypt := crypt == 0 || skip == 0 || patPos%span < crypt
				patPos++
				if isCrypt {
					stream.XORKeyStream(r[off:off+16], r[off:off+16])
				}
			}
			pos += int(sub.protected)
		}
		return out
	}
	cases := []struct {
		scheme     string
		iv         []byte
		crypt      int
		skip       int
		constIV    bool
		ciphertext []byte
	}{
		{"cbcs", iv16, 1, 9, false, encryptCBC("cbcs", 1, 9, true)},
		{"cbcs", iv16, 1, 9, true, encryptCBC("cbcs", 1, 9, true)},
		{"cbc1", iv16, 0, 0, false, encryptCBC("cbc1", 0, 0, false)},
		{"cens", iv8, 1, 9, false, encryptCTR(1, 9)},
	}
	for _, tc := range cases {
		mt := &MP4Incremental{keys: map[string][]byte{kid: key}}
		tr := &MP4Track{Encrypted: true, EncScheme: tc.scheme, EncKID: kid, EncIVSize: len(tc.iv), EncCryptBlock: tc.crypt, EncSkipBlock: tc.skip}
		meta := sampleMeta{trackID: 1, size: uint32(len(plain)), enc: &sampleEncryption{iv: tc.iv, subsamples: subs}}
		if tc.constIV {
			tr.EncIVSize = 0
			tr.EncConstIV = append([]byte(nil), tc.iv...)
			meta.enc.iv = nil
		}
		got, ok, reason := mt.decryptCENCSample(tr, meta, tc.ciphertext)
		if !ok {
			t.Errorf("%s (constIV=%v): decrypt failed reason=%s", tc.scheme, tc.constIV, reason)
			continue
		}
		if !bytes.Equal(got, plain) {
			t.Errorf("%s (constIV=%v): decrypted data mismatch", tc.scheme, tc.constIV)
		}
		// Wrong key must fail cleanly.
		mtWrong := &MP4Incremental{keys: map[string][]byte{kid: append([]byte(nil), key...)}}
		mtWrong.keys[kid][0] ^= 0xff
		gotWrong, okWrong, _ := mtWrong.decryptCENCSample(tr, meta, tc.ciphertext)
		if !okWrong || bytes.Equal(gotWrong, plain) {
			t.Errorf("%s: wrong key unexpectedly produced plaintext", tc.scheme)
		}
	}
}

func TestTencParseEncryptionModes(t *testing.T) {
	kid, _ := hex.DecodeString("aabbccddeeff00112233445566778899")
	d := make([]byte, 24)
	d[0] = 1    // version 1
	d[5] = 0x19 // crypt 1, skip 9
	d[6] = 1
	d[7] = 0
	copy(d[8:24], kid)
	ti := parseTenc(Box{Data: d})
	if ti == nil || !ti.isProtected || ti.ivSize != 0 || ti.kid != "aabbccddeeff00112233445566778899" || ti.cryptBlocks != 1 || ti.skipBlocks != 9 {
		t.Errorf("tenc cbcs=%+v", ti)
	}
	// Constant IV appended after KID when IVSize == 0.
	iv := append([]byte(nil), kid...)
	d2 := append(append([]byte(nil), d...), 16)
	d2 = append(d2, iv...)
	ti2 := parseTenc(Box{Data: d2})
	if ti2 == nil || len(ti2.constIV) != 16 || !bytes.Equal(ti2.constIV, iv) {
		t.Errorf("tenc constant IV=%+v", ti2)
	}
	// cenc version 0 with 8-byte per-sample IV.
	d3 := append([]byte(nil), d...)
	d3[0] = 0
	d3[5] = 0
	d3[7] = 8
	ti3 := parseTenc(Box{Data: d3})
	if ti3 == nil || ti3.ivSize != 8 || !ti3.isProtected || ti3.cryptBlocks != 0 || ti3.skipBlocks != 0 {
		t.Errorf("tenc cenc=%+v", ti3)
	}
}

func TestLCEVCDualTrackLvcC(t *testing.T) {
	data, err := os.ReadFile("../engine/testdata/lcevc/init_lvc1.mp4")
	if err != nil {
		t.Fatal(err)
	}
	id := ParseInitFile(data)
	if id == nil || len(id.Tracks) != 1 {
		t.Fatalf("LCEVC init parse failed: %+v", id)
	}
	tr := id.Tracks[0]
	if tr.Family != "lcevc" || tr.Codec != "lvc1" || tr.Width != 1920 || tr.Height != 1080 || !tr.LCEVC {
		t.Errorf("LCEVC lvcC track=%+v", tr)
	}
	if len(tr.BaseTrackIDs) != 1 || tr.BaseTrackIDs[0] != 1 {
		t.Errorf("LCEVC sbas base track reference=%v want [1]", tr.BaseTrackIDs)
	}
	if tr.Profile != "LCEVC Main L2" || tr.BitDepth != 8 || tr.Chroma != "4:2:0" {
		t.Errorf("LCEVC lvcC profile/chroma/bitdepth=%q/%q/%d", tr.Profile, tr.Chroma, tr.BitDepth)
	}
	for _, want := range []string{"lvcC v1 Main L2 1920x1080", "chroma=4:2:0", "bit=8/8", "lengthSize=4", "sc=1 gc=1 ai=1 arrays=1", "type=28 n=2/2 bytes=15"} {
		if !strings.Contains(tr.RawConfig, want) {
			t.Errorf("LCEVC RawConfig=%q missing %q", tr.RawConfig, want)
		}
	}
	// Synthetic edge cases: truncated record and unsupported configurationVersion.
	tk := &MP4Track{}
	parseLvcCBox(Box{Data: []byte{1, 0, 2}}, tk, "lvc1")
	if tk.Info.Family != "lcevc" || tk.Info.Width != 0 || !strings.Contains(tk.Info.RawConfig, "truncated") {
		t.Errorf("truncated lvcC=%+v", tk.Info)
	}
	tk = &MP4Track{}
	parseLvcCBox(Box{Data: []byte{2, 0, 2, 0x40, 0xff, 0, 0, 7, 0x80, 0, 0, 4, 0x38, 0xff}}, tk, "lvc2")
	if tk.Info.Family != "lcevc" || tk.Info.Codec != "lvc2" || tk.Info.Width != 0 || !strings.Contains(tk.Info.RawConfig, "unsupported configurationVersion=2") {
		t.Errorf("unsupported lvcC version=%+v", tk.Info)
	}
}

// TestCENC_RealPackagerSchemes validates cenc, cens, cbc1 and cbcs decryption
// against fragmented MP4 fixtures produced independently by Shaka Packager
// v3.9.3 (raw key encryption, fixed key/KID/IV). Decrypted video and audio must
// match the clear baseline bitstream metadata for every scheme.
func TestCENC_RealPackagerSchemes(t *testing.T) {
	keyID := "00112233445566778899aabbccddeeff"
	key, _ := hex.DecodeString(keyID)
	constIV, _ := hex.DecodeString("0102030405060708090a0b0c0d0e0f10")
	type metrics struct {
		valid       bool
		decrypted   int
		video       int
		audio       int
		keyframes   int
		bframes     int
		idr         int
		frames      int
		width       int
		height      int
		codec       string
		sampleRate  int
		channels    int
		videoWallet string // serialized frame types/NAL summaries for comparison
	}
	run := func(scheme, track string, keys map[string][]byte) (*MP4Init, *model.SegmentResult) {
		dir := "testdata/cenc_schemes/" + scheme + "/"
		initBytes, err := os.ReadFile(dir + track + "_init.mp4")
		if err != nil {
			t.Fatalf("%s/%s init: %v", scheme, track, err)
		}
		segBytes, err := os.ReadFile(dir + track + "_1.m4s")
		if err != nil {
			t.Fatalf("%s/%s seg: %v", scheme, track, err)
		}
		id := ParseInitFile(initBytes)
		if id == nil || id.MP4 == nil {
			t.Fatalf("%s/%s init parse failed", scheme, track)
		}
		if keys != nil {
			id.Keys = keys
		}
		inc := NewIncremental(id, "mp4")
		inc.Feed(segBytes)
		res := &model.SegmentResult{}
		inc.Finish(res)
		return id.MP4, res
	}
	collect := func(res *model.SegmentResult) metrics {
		m := metrics{valid: res.Valid, decrypted: res.DecryptedSamples, video: res.VideoSamples, audio: res.AudioSamples,
			keyframes: res.Keyframes, bframes: res.BFrames, idr: res.IDRFrames, frames: len(res.Frames)}
		for _, tr := range res.Tracks {
			if tr.Kind == "video" {
				m.width, m.height, m.codec = tr.Width, tr.Height, tr.Codec
			}
			if tr.Kind == "audio" {
				m.sampleRate, m.channels = tr.SampleRate, tr.Channels
			}
		}
		var sb strings.Builder
		for _, f := range res.Frames {
			fmt.Fprintf(&sb, "%s:%v:%v:%s;", f.SliceType, f.Keyframe, f.BFrames, f.NALSummary)
		}
		m.videoWallet = sb.String()
		return m
	}
	// Clear baseline produced by the same packager without encryption.
	_, clearV := run("clear", "v", nil)
	_, clearA := run("clear", "a", nil)
	baseV, baseA := collect(clearV), collect(clearA)
	if !baseV.valid || baseV.video != 24 || baseV.keyframes != 1 || baseV.bframes != 15 || baseV.frames != 24 {
		t.Fatalf("clear video baseline unexpected: %+v", baseV)
	}
	if !baseA.valid || baseA.audio != 48 {
		t.Fatalf("clear audio baseline unexpected: %+v", baseA)
	}
	for _, scheme := range []string{"cenc", "cens", "cbc1", "cbcs"} {
		t.Run(scheme, func(t *testing.T) {
			// Video init metadata.
			idV := ParseInitFile(mustRead(t, "testdata/cenc_schemes/"+scheme+"/v_init.mp4"))
			if idV == nil || idV.MP4 == nil {
				t.Fatal("video init parse")
			}
			encs := idV.MP4.Encryption()
			if len(encs) != 1 || encs[0].Scheme != scheme || encs[0].KID != keyID || !encs[0].Protected {
				t.Fatalf("%s video encryption=%+v", scheme, encs)
			}
			switch scheme {
			case "cens":
				if encs[0].CryptBlocks != 1 || encs[0].SkipBlocks != 9 || encs[0].IVSize != 16 {
					t.Fatalf("cens tenc pattern=%+v", encs[0])
				}
			case "cbcs":
				if encs[0].CryptBlocks != 1 || encs[0].SkipBlocks != 9 || encs[0].IVSize != 0 {
					t.Fatalf("cbcs tenc pattern=%+v", encs[0])
				}
				tr := idV.MP4.mp4Tracks[0]
				if !bytes.Equal(tr.EncConstIV, constIV) {
					t.Fatalf("cbcs constant IV=%x want %x", tr.EncConstIV, constIV)
				}
			case "cbc1", "cenc":
				if encs[0].IVSize != 16 {
					t.Fatalf("%s tenc iv_size=%d want 16", scheme, encs[0].IVSize)
				}
			}
			keys := map[string][]byte{keyID: key}
			// Without keys decryption must not happen.
			_, noV := run(scheme, "v", nil)
			if noV.DecryptedSamples != 0 {
				t.Errorf("%s decrypted without key: %d", scheme, noV.DecryptedSamples)
			}
			// With keys: metadata and parsed bitstream must match clear.
			_, resV := run(scheme, "v", keys)
			mv := collect(resV)
			if !resV.Valid || resV.DecryptedSamples != 24 || mv.video != baseV.video || mv.keyframes != baseV.keyframes ||
				mv.bframes != baseV.bframes || mv.idr != baseV.idr || mv.width != baseV.width || mv.height != baseV.height ||
				mv.codec != baseV.codec || mv.videoWallet != baseV.videoWallet {
				t.Fatalf("%s video mismatch: got=%+v decrypted=%d clear=%+v notes=%v warns=%v", scheme, mv, resV.DecryptedSamples, baseV, resV.Notes, resV.Warnings)
			}
			_, resA := run(scheme, "a", keys)
			ma := collect(resA)
			if !resA.Valid || resA.DecryptedSamples != 48 || ma.audio != baseA.audio || ma.sampleRate != baseA.sampleRate || ma.channels != baseA.channels {
				t.Fatalf("%s audio mismatch: got=%+v decrypted=%d clear=%+v notes=%v warns=%v", scheme, ma, resA.DecryptedSamples, baseA, resA.Notes, resA.Warnings)
			}
		})
	}
}

func mustRead(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestLCEVCEnhancementLayerSamples(t *testing.T) {
	initBytes, err := os.ReadFile("../engine/testdata/lcevc/init_lvc1.mp4")
	if err != nil {
		t.Fatal(err)
	}
	segBytes, err := os.ReadFile("../engine/testdata/lcevc/seg1.m4s")
	if err != nil {
		t.Fatal(err)
	}
	id := ParseInitFile(initBytes)
	if id == nil || len(id.Tracks) != 1 {
		t.Fatalf("init parse failed: %+v", id)
	}
	inc := NewIncremental(id, "mp4")
	inc.Feed(segBytes)
	res := &model.SegmentResult{}
	inc.Finish(res)
	if !res.Valid || res.VideoSamples != 2 || res.Keyframes != 1 || res.IDRFrames != 1 {
		t.Fatalf("LCEVC segment base stats: valid=%v video=%d key=%d idr=%d warns=%v", res.Valid, res.VideoSamples, res.Keyframes, res.IDRFrames, res.Warnings)
	}
	if res.LCEVCNALs != 2 || res.LCEVCPictures != 2 || res.LCEVCKeyframes != 1 || res.LCEVCNoEnhancement != 0 ||
		res.LCEVCEncodedBlocks != 2 || res.LCEVCEncodedBytes != 1656 || res.LCEVCParamSets != 2 ||
		res.LCEVCConfigErrors != 0 || res.LCEVCSampleErrors != 0 {
		t.Errorf("LCEVC layer stats wrong: nals=%d pics=%d key=%d noenh=%d encB=%d encBytes=%d params=%d cfgErr=%d sampleErr=%d",
			res.LCEVCNALs, res.LCEVCPictures, res.LCEVCKeyframes, res.LCEVCNoEnhancement, res.LCEVCEncodedBlocks,
			res.LCEVCEncodedBytes, res.LCEVCParamSets, res.LCEVCConfigErrors, res.LCEVCSampleErrors)
	}
	if len(res.Warnings) != 0 {
		t.Errorf("valid LCEVC segment warnings=%v", res.Warnings)
	}
	if len(res.Frames) != 2 || res.Frames[0].SliceType != "I" || !res.Frames[0].Keyframe || !strings.Contains(res.Frames[0].NALSummary, "LCEVC IDR 5 block(s) 71B") ||
		res.Frames[1].SliceType != "P" || res.Frames[1].Keyframe || !strings.Contains(res.Frames[1].NALSummary, "LCEVC NON-IDR 2 block(s) 1647B") {
		t.Errorf("LCEVC frame summaries=%+v", res.Frames)
	}
	foundNote := false
	for _, n := range res.Notes {
		if strings.Contains(n, "LCEVC enhancement layer: 2 picture(s), 1 IDR, 2 encoded block(s), 1656 bytes") {
			foundNote = true
		}
	}
	if !foundNote {
		t.Errorf("LCEVC layer note missing: %v", res.Notes)
	}
}

func lcevcTestBlock(typ int, payload []byte) []byte {
	size := len(payload)
	var out []byte
	if size < 6 {
		out = append(out, byte((size<<5)|(typ&0x1f)))
	} else {
		out = append(out, byte((7<<5)|(typ&0x1f)))
		var groups []byte
		v := size
		for {
			groups = append([]byte{byte(v & 0x7f)}, groups...)
			v >>= 7
			if v == 0 {
				break
			}
		}
		for i := 0; i < len(groups)-1; i++ {
			groups[i] |= 0x80
		}
		out = append(out, groups...)
	}
	return append(out, payload...)
}

func lcevcTestSample(nt int, blocks ...[]byte) []byte {
	hdr := uint16(0x4000 | ((nt & 0x1f) << 9) | 0x1ff)
	body := []byte{byte(hdr >> 8), byte(hdr)}
	for _, b := range blocks {
		body = append(body, b...)
	}
	body = append(body, 0x80) // rbsp trailing byte
	sample := []byte{byte(len(body) >> 24), byte(len(body) >> 16), byte(len(body) >> 8), byte(len(body))}
	return append(sample, body...)
}

func TestLCEVCEnhancementParserEdgeCases(t *testing.T) {
	scPayload := []byte{0x02, 0x40}
	gcPayload := []byte{0x35, 0x43, 0xe0, 0x80, 0x00, 0x06, 0xd8, 0x39, 0x50, 0x0f, 0xd1, 0x02, 0x49}
	pcEnh := []byte{0x00, 0, 0, 0}
	ed := []byte{1, 2, 3, 4, 5, 6, 7}
	sample := lcevcTestSample(29,
		lcevcTestBlock(0, scPayload),
		lcevcTestBlock(1, gcPayload),
		lcevcTestBlock(2, pcEnh),
		lcevcTestBlock(3, ed),
	)
	p, err := parseLCEVCSampleData(sample, 4)
	if err != nil {
		t.Fatalf("parse synthetic LCEVC sample: %v", err)
	}
	if !p.keyframe || p.nals != 1 || p.pictures != 1 || p.noEnhancement != 0 || p.paramSetBlocks != 2 ||
		p.encodedBlocks != 1 || p.encodedBytes != len(ed) || p.totalBlocks != 4 {
		t.Errorf("parsed synthetic=%+v", p)
	}
	if !p.hasSC || p.scProfile != 0 || p.scLevel != 2 || !p.hasGC || p.gcWidth != 1920 || p.gcHeight != 1080 || p.gcChroma != 1 || p.gcBitDepth != 8 {
		t.Errorf("parsed parameter sets=%+v", p)
	}
	// No-enhancement picture carries only picture_config (no encoded data).
	skip := lcevcTestSample(28, lcevcTestBlock(2, []byte{0x80}))
	ps, err := parseLCEVCSampleData(skip, 4)
	if err != nil || ps.keyframe || ps.pictures != 1 || ps.noEnhancement != 1 || ps.encodedBlocks != 0 {
		t.Errorf("no-enhancement sample=%+v err=%v", ps, err)
	}
	// Malformed inputs fail closed.
	if _, err := parseLCEVCSampleData([]byte{0, 0, 0, 10, 0x7b, 0xff}, 4); err == nil {
		t.Errorf("truncated NAL length accepted")
	}
	if _, err := parseLCEVCSampleData([]byte{0, 0, 0, 3, 0x00, 0x00, 0x80}, 4); err == nil {
		t.Errorf("invalid NAL header accepted")
	}
	badSize := lcevcTestSample(28, []byte{0xc3, 0x00})
	if _, err := parseLCEVCSampleData(badSize, 4); err == nil || !strings.Contains(err.Error(), "size type 6") {
		t.Errorf("size type 6 accepted: %v", err)
	}
	badType := lcevcTestSample(28, []byte{(1 << 5) | 7, 0x00})
	if _, err := parseLCEVCSampleData(badType, 4); err == nil || !strings.Contains(err.Error(), "payload type 7") {
		t.Errorf("unknown payload type accepted: %v", err)
	}
	// Parameter-set mismatches against lvcC are counted and warned once.
	m := &MP4Incremental{warned: map[string]bool{}}
	tr := &MP4Track{LengthSize: 4, LCEVCHasConfig: true, LCEVCProfileIDC: 1, LCEVCLevelIDC: 2,
		LCEVCWidth: 1280, LCEVCHeight: 720, LCEVCChromaIDC: 1, LCEVCBitDepth: 10}
	key, _, _, slice, summary := m.parseLCEVCSample(tr, lcevcTestSample(29,
		lcevcTestBlock(0, scPayload), lcevcTestBlock(1, gcPayload),
		lcevcTestBlock(2, pcEnh), lcevcTestBlock(3, ed)))
	if !key || slice != "I" || !strings.Contains(summary, "LCEVC IDR") {
		t.Errorf("parseLCEVCSample key=%v slice=%q summary=%q", key, slice, summary)
	}
	if m.lcevcConfigErrors != 3 || len(m.warnings) == 0 {
		t.Errorf("config mismatches=%d warnings=%v", m.lcevcConfigErrors, m.warnings)
	}
	if m.lcevcPictures != 1 || m.lcevcEncodedBlocks != 1 || m.lcevcParamSets != 2 {
		t.Errorf("counters after mismatch=%+v", m)
	}
}

func TestMP4BrandsAndSidxAggregates(t *testing.T) {
	// ondemand.mp4 has ftyp brands and a 4-reference sidx with SAP_type 0.
	data, err := os.ReadFile("../engine/testdata/fmp4/ondemand.mp4")
	if err != nil {
		t.Skip("fixture missing:", err)
	}
	init := ParseInitFile(data[:771])
	inc := NewIncremental(init, "mp4")
	inc.Feed(data)
	res := &model.SegmentResult{}
	inc.Finish(res)
	if !res.Valid || len(res.Brands) == 0 {
		t.Fatalf("ondemand parse failed: valid=%v brands=%v", res.Valid, res.Brands)
	}
	hasBrand := func(want string) bool {
		for _, b := range res.Brands {
			if b == want {
				return true
			}
		}
		return false
	}
	for _, want := range []string{"iso5", "iso6", "mp41"} {
		if !hasBrand(want) {
			t.Errorf("Brands=%v missing %q", res.Brands, want)
		}
	}
	if res.SidxCount != 1 || res.SidxRefs != 4 || res.SidxBadSAPType != 4 || res.SidxNotSAP != 0 ||
		res.SidxBadRefType != 0 || res.SidxBadSAPDelta != 0 || res.SidxRefID != 1 || res.SidxTimescale != 12800 {
		t.Errorf("ondemand sidx aggregates wrong: count=%d refs=%d badRefType=%d notSAP=%d badSAPType=%d badSAPDelta=%d refID=%d timescale=%d",
			res.SidxCount, res.SidxRefs, res.SidxBadRefType, res.SidxNotSAP, res.SidxBadSAPType, res.SidxBadSAPDelta, res.SidxRefID, res.SidxTimescale)
	}

	// aes_cbc_seg.m4s has styp brands msdh/msix and a CMAF-valid sidx reference.
	initData, err := os.ReadFile("../engine/testdata/fmp4/aes_cbc_init.mp4")
	if err != nil {
		t.Skip("fixture missing:", err)
	}
	seg, err := os.ReadFile("../engine/testdata/fmp4/aes_cbc_seg.m4s")
	if err != nil {
		t.Skip("fixture missing:", err)
	}
	id := ParseInitFile(initData)
	inc2 := NewIncremental(id, "mp4")
	inc2.Feed(seg)
	res2 := &model.SegmentResult{}
	inc2.Finish(res2)
	if !res2.Valid || len(res2.Brands) == 0 {
		t.Fatalf("segment parse failed: valid=%v brands=%v", res2.Valid, res2.Brands)
	}
	found := map[string]bool{}
	for _, b := range res2.Brands {
		found[b] = true
	}
	if !found["msdh"] || !found["msix"] {
		t.Errorf("segment Brands=%v want msdh/msix", res2.Brands)
	}
	if res2.SidxCount != 1 || res2.SidxRefs != 1 || res2.SidxBadRefType != 0 || res2.SidxNotSAP != 0 || res2.SidxBadSAPType != 0 || res2.SidxBadSAPDelta != 0 || res2.SidxRefID != 1 || res2.SidxTimescale != 25000 {
		t.Errorf("segment sidx aggregates wrong: count=%d refs=%d badRefType=%d notSAP=%d badSAPType=%d badSAPDelta=%d refID=%d timescale=%d",
			res2.SidxCount, res2.SidxRefs, res2.SidxBadRefType, res2.SidxNotSAP, res2.SidxBadSAPType, res2.SidxBadSAPDelta, res2.SidxRefID, res2.SidxTimescale)
	}
}
