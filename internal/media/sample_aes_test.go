package media

import (
	"encoding/hex"
	"testing"

	"liveprobe/internal/model"
)

// TestSampleAESMPEGTS validates Apple HLS SAMPLE-AES sample-level decryption
// for MPEG-TS elementary streams using a valid TS fixture (private stream
// types 0xDB/0xCF) encrypted per the Apple MPEG-2 Stream Encryption Format.
func TestSampleAESMPEGTS(t *testing.T) {
	key, _ := hex.DecodeString("00112233445566778899aabbccddeeff")
	iv := make([]byte, 16)
	iv[15] = 1 // default HLS media-sequence IV for MSN 1
	plain := mustRead(t, "../engine/testdata/ts/seg1.ts")
	enc := mustRead(t, "../engine/testdata/sample_aes/seg1.ts")

	run := func(data []byte, init *InitData) *model.SegmentResult {
		inc := NewIncremental(init, "ts")
		inc.Feed(data)
		res := &model.SegmentResult{}
		inc.Finish(res)
		return res
	}
	clearRes := run(plain, nil)
	if !clearRes.Valid || clearRes.VideoSamples != 25 || clearRes.AudioSamples != 47 || clearRes.DecryptedSamples != 0 {
		t.Fatalf("clear baseline: valid=%v video=%d audio=%d dec=%d", clearRes.Valid, clearRes.VideoSamples, clearRes.AudioSamples, clearRes.DecryptedSamples)
	}
	// Without keys the TS is still structurally valid, but no samples decrypt.
	noKey := run(enc, nil)
	if noKey.DecryptedSamples != 0 {
		t.Fatalf("encrypted TS decrypted without key: %d", noKey.DecryptedSamples)
	}
	withKey := run(enc, &InitData{SampleAESKey: key, SampleAESIV: iv})
	if !withKey.Valid {
		t.Fatalf("encrypted TS invalid: warnings=%v", withKey.Warnings)
	}
	if withKey.DecryptedSamples != 72 {
		t.Errorf("decrypted samples=%d want 72 (25 video + 47 audio), notes=%v", withKey.DecryptedSamples, withKey.Notes)
	}
	if withKey.VideoSamples != clearRes.VideoSamples || withKey.AudioSamples != clearRes.AudioSamples ||
		withKey.Keyframes != clearRes.Keyframes || withKey.IDRFrames != clearRes.IDRFrames ||
		withKey.BFrames != clearRes.BFrames {
		t.Errorf("decrypted stats differ from clear: got video=%d audio=%d key=%d idr=%d B=%d; clear video=%d audio=%d key=%d idr=%d B=%d",
			withKey.VideoSamples, withKey.AudioSamples, withKey.Keyframes, withKey.IDRFrames, withKey.BFrames,
			clearRes.VideoSamples, clearRes.AudioSamples, clearRes.Keyframes, clearRes.IDRFrames, clearRes.BFrames)
	}
	if len(withKey.Tracks) != 2 || len(clearRes.Tracks) != 2 {
		t.Fatalf("tracks got=%d clear=%d", len(withKey.Tracks), len(clearRes.Tracks))
	}
	for i := range clearRes.Tracks {
		ct, dt := clearRes.Tracks[i], withKey.Tracks[i]
		if ct.Kind != dt.Kind || ct.Codec != dt.Codec || ct.Width != dt.Width || ct.Height != dt.Height ||
			ct.SampleRate != dt.SampleRate || ct.Channels != dt.Channels || ct.Family != dt.Family {
			t.Errorf("track %d differs: decrypted=%+v clear=%+v", i, dt, ct)
		}
	}
	foundNote := false
	for _, n := range withKey.Notes {
		if n == "72 SAMPLE-AES sample(s) decrypted" {
			foundNote = true
		}
	}
	if !foundNote {
		t.Errorf("missing SAMPLE-AES decrypted note: %v", withKey.Notes)
	}
}
