// Package media contains incremental container and elementary-stream analysers
// for MPEG-TS, fragmented MP4/CMAF, raw audio and subtitle resources.
package media

import (
	"bytes"
	"encoding/binary"
	"strings"

	"liveprobe/internal/model"
)

// Progress is a cheap snapshot of an in-flight analysis.
type Progress struct {
	Samples     int
	Keyframes   int
	BFrames     int
	AudioFrames int
	Frames      int
}

// Incremental analyses a resource as bytes arrive.
type Incremental interface {
	// Feed consumes bytes; it must not retain p after returning.
	Feed(p []byte)
	// Progress returns cheap counters for live display.
	Progress() Progress
	// Finish finalises analysis and writes all findings into res.
	Finish(res *model.SegmentResult)
}

// InitData carries parsed initialisation information (fMP4 moov etc.).
type InitData struct {
	Container string
	Mime      string
	Brand     string
	Tracks    []model.Track
	MP4       *MP4Init
	WebM      *WebMInit
	// Keys maps lowercase hex KID -> AES key bytes for CENC decryption.
	Keys map[string][]byte
	// HLS SAMPLE-AES (MPEG-TS) key/IV; used when applying SAMPLE-AES sample
	// decryption to TS PES payloads.
	SampleAESKey []byte
	SampleAESIV  []byte
}

// SniffKind guesses the container from the first bytes. It returns "" and
// needMore=true when more data is required to decide.
func SniffKind(b []byte, hint string) (kind string, needMore bool) {
	if len(b) == 0 {
		return "", true
	}
	if len(b) >= 4 {
		switch binary.BigEndian.Uint32(b[:4]) {
		case ebmlIDHeader, ebmlIDCluster:
			return "webm", false
		case ebmlIDCues:
			return "webm", false
		}
	}
	if looksLikeMP4(b) {
		return "mp4", false
	}
	// MPEG-TS sync at offset 0 or after one/two ID3 tags.
	if _, ok, need := findTSSync(b); ok {
		return "ts", false
	} else if need && !looksLikeOther(b) && len(b) < 1024 {
		return "", true
	}
	if k := otherKind(b); k != "" {
		return k, false
	}
	if len(b) < 12 {
		return "", true
	}
	if strings.HasPrefix(hint, "ts") {
		return "ts", false
	}
	if strings.HasPrefix(hint, "mp4") {
		return "mp4", false
	}
	if strings.HasPrefix(hint, "webm") {
		return "webm", false
	}
	return "unknown", false
}

func looksLikeMP4(b []byte) bool {
	if len(b) < 8 {
		return false
	}
	size := binary.BigEndian.Uint32(b[:4])
	typ := string(b[4:8])
	for _, c := range []byte(typ) {
		if c < 0x20 || c > 0x7e {
			return false
		}
	}
	if size == 1 && len(b) >= 16 {
		typ2 := string(b[4:8])
		return knownMP4Type(typ2)
	}
	if size != 0 && size < 8 {
		return false
	}
	return knownMP4Type(typ) || (size >= 8 && size <= 1<<20 && len(b) >= 8 && typ == "ftyp")
}

func knownMP4Type(t string) bool {
	switch t {
	case "ftyp", "styp", "moov", "moof", "mdat", "free", "skip", "sidx", "ssix", "prft", "emsg", "pdin", "mfra", "meta", "uuid":
		return true
	}
	return false
}

func trimUTF8BOM(b []byte) []byte {
	return bytes.TrimPrefix(b, []byte{0xef, 0xbb, 0xbf})
}

func looksLikeOther(b []byte) bool {
	return otherKind(b) != "" || bytes.HasPrefix(trimUTF8BOM(b), []byte("ID3"))
}

func otherKind(b []byte) string {
	b = trimUTF8BOM(b)
	switch {
	case len(b) >= 3 && b[0] == 0xff && b[1] == 0xd8 && b[2] == 0xff:
		return "jpeg"
	case len(b) >= 8 && string(b[:8]) == "\x89PNG\r\n\x1a\n":
		return "png"
	case len(b) >= 6 && (string(b[:6]) == "GIF87a" || string(b[:6]) == "GIF89a"):
		return "gif"
	case len(b) >= 12 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WEBP":
		return "webp"
	case len(b) >= 6 && string(b[:6]) == "WEBVTT":
		return "vtt"
	case len(b) >= 3 && b[0] == 'I' && b[1] == 'D' && b[2] == '3':
		return "id3"
	case len(b) >= 2 && b[0] == 0x0B && b[1] == 0x77:
		return "ac3"
	case len(b) >= 7 && b[0] == 0xFF && (b[1]&0xF6) == 0xF0:
		return "adts"
	case len(b) >= 2 && b[0] == 0xFF && (b[1]&0xE0) == 0xE0:
		return "mp3"
	case len(b) >= 4 && (string(b[:4]) == "fLaC" || string(b[:4]) == "OggS"):
		return "other"
	}
	// MPEG-TS with a short buffer where sync already checked.
	return ""
}

// findTSSync searches for 188-byte aligned sync bytes at offset 0, optionally
// after leading ID3 tags. Returns (offset, ok, needMore).
func findTSSync(b []byte) (int, bool, bool) {
	try := func(off int) (bool, bool) {
		if off >= len(b) {
			return false, true
		}
		if b[off] != 0x47 {
			return false, false
		}
		avail := len(b) - off
		if avail < 188 {
			return false, true
		}
		if b[off+188] != 0x47 {
			return false, false
		}
		if avail < 376 {
			return false, true
		}
		if b[off+376] == 0x47 {
			return true, false
		}
		return false, false
	}
	if ok, need := try(0); ok {
		return 0, true, false
	} else if need {
		// If the buffer starts with 0x47 but is too short, wait for more data.
		if len(b) > 0 && b[0] == 0x47 {
			return 0, false, true
		}
	}
	// Skip leading ID3 tags (HLS timed metadata can prefix TS segments).
	off := 0
	for off+10 <= len(b) && string(b[off:off+3]) == "ID3" {
		sz := int(b[off+6]&0x7f)<<21 | int(b[off+7]&0x7f)<<14 | int(b[off+8]&0x7f)<<7 | int(b[off+9]&0x7f)
		next := off + 10 + sz
		if b[off+5]&0x10 != 0 {
			next += 10
		}
		if next >= len(b) {
			return 0, false, true
		}
		off = next
		if ok, need := try(off); ok {
			return off, true, false
		} else if need {
			return 0, false, true
		}
		return 0, false, false
	}
	return 0, false, false
}

// NewIncremental returns an incremental analyser. initData may be nil; hint is
// an optional container hint ("ts", "mp4", "vtt", ...).
func NewIncremental(initData *InitData, hint string) Incremental {
	return &lazyIncremental{initData: initData, hint: hint, maxBuf: 24 << 20}
}

type lazyIncremental struct {
	initData *InitData
	hint     string
	maxBuf   int
	buf      []byte
	inner    Incremental
	kind     string
}

// Feed buffers bytes only until the container can be identified (at most a
// couple of KB), then hands everything to the selected incremental analyser.
func (l *lazyIncremental) Feed(p []byte) {
	if l.inner != nil {
		l.inner.Feed(p)
		return
	}
	// WebM media ranges are byte-range clusters without the EBML header; the
	// parsed init section unambiguously identifies them.
	if l.initData != nil && l.initData.WebM != nil {
		l.choose("webm")
		l.inner.Feed(p)
		return
	}
	l.buf = append(l.buf, p...)
	kind, needMore := SniffKind(l.buf, l.hint)
	if needMore && len(l.buf) < 2048 {
		return
	}
	if kind == "" {
		kind = "unknown"
	}
	l.choose(kind)
	if l.inner == nil {
		l.inner = &fallbackAnalyzer{maxBuf: l.maxBuf, hint: l.hint}
	}
	if len(l.buf) > 0 {
		l.inner.Feed(l.buf)
		l.buf = nil
	}
}

func (l *lazyIncremental) choose(kind string) {
	l.kind = kind
	switch kind {
	case "ts":
		ta := NewTSIncremental()
		if strings.Contains(l.hint, "iframe") {
			ta.SetIFrameOnly(true)
		}
		if l.initData != nil && len(l.initData.SampleAESKey) == 16 && len(l.initData.SampleAESIV) >= 16 {
			ta.SetSampleAES(l.initData.SampleAESKey, l.initData.SampleAESIV)
		}
		l.inner = ta
	case "mp4":
		l.inner = NewMP4Incremental(l.initData)
	case "webm":
		l.inner = NewWebMIncremental(l.initData)
	case "adts", "mp3", "ac3", "vtt", "id3", "jpeg", "png", "gif", "webp":
		l.inner = &fallbackAnalyzer{maxBuf: l.maxBuf, hint: kind}
	default:
		l.inner = &fallbackAnalyzer{maxBuf: l.maxBuf, hint: l.hint}
	}
}

func (l *lazyIncremental) Progress() Progress {
	if l.inner == nil {
		return Progress{}
	}
	return l.inner.Progress()
}

func (l *lazyIncremental) Finish(res *model.SegmentResult) {
	if l.inner == nil {
		kind, _ := SniffKind(l.buf, l.hint)
		if kind == "" {
			kind = "unknown"
		}
		l.choose(kind)
		if len(l.buf) > 0 {
			l.inner.Feed(l.buf)
			l.buf = nil
		}
	}
	l.inner.Finish(res)
}
