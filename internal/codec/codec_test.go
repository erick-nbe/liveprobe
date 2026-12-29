package codec

import (
	"os"
	"strings"
	"testing"
)

func TestAudioSpecificConfigHEAAC(t *testing.T) {
	// AOT=5, sfIdx=6 (24k core), chCfg=2, extSfIdx=3 (48k), extAOT=2 (LC)
	cfg, ok := ParseAudioSpecificConfig([]byte{0x2b, 0x11, 0x88, 0x00})
	if !ok {
		t.Fatal("parse failed")
	}
	if cfg.AOT != 5 || cfg.SampleRate != 48000 || cfg.Channels != 2 || cfg.ExtendedAOT != 2 {
		t.Fatalf("got %+v", cfg)
	}
	if got := AACCodecString(cfg.AOT); got != "mp4a.40.5" {
		t.Fatalf("codec string=%s", got)
	}
}

func TestAudioSpecificConfigAACLC(t *testing.T) {
	// AOT=2, sfIdx=3 (48k), chCfg=2
	cfg, ok := ParseAudioSpecificConfig([]byte{0x11, 0x90})
	if !ok {
		t.Fatal("parse failed")
	}
	if cfg.AOT != 2 || cfg.SampleRate != 48000 || cfg.Channels != 2 {
		t.Fatalf("got %+v", cfg)
	}
	if got := AACCodecString(cfg.AOT); got != "mp4a.40.2" {
		t.Fatalf("codec string=%s", got)
	}
}

func TestADTSMP3AC3Headers(t *testing.T) {
	// ADTS: AAC-LC (profile=1 => AOT 2), 48kHz (sfIdx 3), stereo (chCfg 2), frameLen 100
	adts := []byte{0xFF, 0xF1, 0x4C, 0x80, 0x0C, 0x80, 0x00}
	h, ok := ParseADTS(adts)
	if !ok {
		t.Fatal("ADTS parse failed")
	}
	if h.ObjectType != 2 || h.SampleRate != 48000 || h.Channels != 2 || h.FrameLength != 100 || h.HeaderLength != 7 {
		t.Fatalf("ADTS got %+v", h)
	}
	// MP3 MPEG1 Layer III 128kbps 44.1kHz joint stereo, no padding.
	mp3 := []byte{0xFF, 0xFB, 0x90, 0x40}
	m, ok := ParseMP3Header(mp3)
	if !ok {
		t.Fatal("MP3 parse failed")
	}
	if m.BitrateKbps != 128 || m.SampleRate != 44100 || m.Channels != 2 || m.FrameLength != 417 || m.Samples != 1152 {
		t.Fatalf("MP3 got %+v", m)
	}
	// AC-3 48kHz, frmsizecod=0, acmod=2 (2/0 stereo), no LFE -> 64 byte frame, 32kbps.
	ac3 := []byte{0x0B, 0x77, 0x00, 0x00, 0x00, 0x40, 0x00}
	a, ok := ParseAC3(ac3)
	if !ok {
		t.Fatal("AC3 parse failed")
	}
	if a.SampleRate != 48000 || a.BitrateKbps != 32 || a.FrameSize != 64 || a.Channels != 2 {
		t.Fatalf("AC3 got %+v", a)
	}
}

func TestH264SPFFromFixture(t *testing.T) {
	data, err := os.ReadFile("../engine/testdata/ts/seg1.ts")
	if err != nil {
		t.Skip("fixture missing:", err)
	}
	// Recover the elementary stream by collecting PES payloads for the video PID.
	// Simpler: scan the whole TS byte stream for an Annex-B SPS NAL.
	for i := 0; i+4 < len(data); i++ {
		if data[i] == 0 && data[i+1] == 0 && data[i+2] == 1 {
			start := i + 3
			// find next start code
			end := start
			for end+3 < len(data) {
				if data[end] == 0 && data[end+1] == 0 && (data[end+2] == 1 || (end+3 < len(data) && data[end+2] == 0 && data[end+3] == 1)) {
					break
				}
				end++
			}
			if end > start && data[start]&0x1f == 7 && end-start > 4 {
				// Trim potential emulation/TS packet stuffing: take bytes until
				// the next start code; TS headers may appear at packet boundaries,
				// so validate by parsing.
				nal := append([]byte(nil), data[start:end]...)
				if s, ok := ParseH264SPS(nal); ok {
					if s.Width == 320 && s.Height == 180 {
						if s.FPS != 25 {
							t.Fatalf("fps=%v want 25", s.FPS)
						}
						if !strings.HasPrefix(s.Codec, "avc1.42") {
							t.Fatalf("codec=%s want avc1.42...", s.Codec)
						}
						if s.Profile != "Baseline" {
							t.Fatalf("profile=%s", s.Profile)
						}
						return
					}
				}
			}
		}
	}
	t.Fatal("no parsable SPS for 320x180 Baseline@25 found in fixture")
}

func TestCodecStringHelpers(t *testing.T) {
	if got := H264CodecString(0x64, 0x00, 0x2a); got != "avc1.64002a" {
		t.Errorf("H264 codec=%s", got)
	}
	if got := H264LevelName(9); got != "1b" {
		t.Errorf("level=%s", got)
	}
	// Main profile, compat flags 0x60000000 => reversed 0x6, level 93 => hvc1.1.6.L93.B0
	got := HEVCCodecString(0, 1, 0x60000000, false, 93, 0xB00000000000)
	if got != "hvc1.1.6.L93.B0" {
		t.Errorf("HEVC codec=%s want hvc1.1.6.L93.B0", got)
	}
	if got := ChromaName(1, false); got != "4:2:0" {
		t.Errorf("chroma=%s", got)
	}
	if got := HDRName(9, 16); got != "HDR10" {
		t.Errorf("hdr=%s", got)
	}
}

func TestLCEVCSEIDetection(t *testing.T) {
	payload := []byte{0xb4, 0x00, 0x50, 0x00, 0x00, 0x00, 0x01, 0x7b, 0xff}
	msg := append([]byte{4, byte(len(payload))}, payload...)
	// H.264 SEI NAL (type 6) with RBSP trailing bits.
	h264 := append([]byte{0x06}, msg...)
	h264 = append(h264, 0x80)
	if !H264SEIHasLCEVC(h264) {
		t.Errorf("H264 LCEVC SEI not detected")
	}
	// HEVC prefix SEI NAL (type 39, 2-byte NAL header).
	hevc := append([]byte{39 << 1, 1}, msg...)
	hevc = append(hevc, 0x80)
	if !HEVCSEIHasLCEVC(hevc) {
		t.Errorf("HEVC LCEVC SEI not detected")
	}
	// x264 user_data_unregistered must not be mistaken for LCEVC.
	x264Payload := append([]byte{0xdc, 0x45, 0xe9, 0xbd, 0xe6, 0xd9, 0x48, 0xb7, 0x96, 0x2c, 0xd8, 0x20, 0xd9, 0x23, 0xee, 0xef}, []byte("x264")...)
	xmsg := append([]byte{5, byte(len(x264Payload))}, x264Payload...)
	xnal := append([]byte{0x06}, xmsg...)
	xnal = append(xnal, 0x80)
	if H264SEIHasLCEVC(xnal) {
		t.Errorf("x264 SEI misclassified as LCEVC")
	}
}
