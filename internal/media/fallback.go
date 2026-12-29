package media

import (
	"bytes"
	"fmt"
	"strings"

	"liveprobe/internal/codec"
	"liveprobe/internal/model"
)

// fallbackAnalyzer handles raw ADTS/MP3/AC-3 audio, WebVTT, ID3 and unknown
// payloads. Audio formats are parsed incrementally frame by frame.
type fallbackAnalyzer struct {
	maxBuf int
	hint   string
	kind   string

	buf     []byte // raw text / unknown data (bounded)
	pending []byte // audio bytes waiting for a complete frame

	frames     int
	errors     int
	sr         int
	channels   int
	aot        int
	bitrate    int
	mp3Samples float64
	durSec     float64
	truncated  bool
	notes      []string
	warnings   []string

	// WebVTT
	vttCues int
	vttHead bool
}

func (f *fallbackAnalyzer) Feed(p []byte) {
	if f.kind == "" {
		f.kind = f.detect(p)
	}
	switch f.kind {
	case "adts", "mp3", "ac3":
		f.pending = append(f.pending, p...)
		f.parseAudioFrames()
	default:
		if len(f.buf) < f.maxBuf {
			n := f.maxBuf - len(f.buf)
			if n > len(p) {
				n = len(p)
			}
			f.buf = append(f.buf, p[:n]...)
			if n < len(p) {
				f.truncated = true
			}
		}
		if f.kind == "vtt" {
			f.vttCues = countVTTCues(f.buf)
			head := bytes.TrimSpace(bytes.TrimPrefix(f.buf, []byte{0xef, 0xbb, 0xbf}))
			if bytes.HasPrefix(head, []byte("WEBVTT")) {
				f.vttHead = true
			}
		}
	}
}

func (f *fallbackAnalyzer) detect(p []byte) string {
	switch {
	case len(p) >= 2 && p[0] == 0x0B && p[1] == 0x77:
		return "ac3"
	case len(p) >= 7 && p[0] == 0xFF && (p[1]&0xF6) == 0xF0 && codec.LooksLikeADTS(p):
		return "adts"
	case len(p) >= 4 && p[0] == 0xFF && (p[1]&0xE0) == 0xE0:
		return "mp3"
	case len(p) >= 3 && string(p[:3]) == "ID3":
		// Could be ID3-tagged MP3. Decide at Finish; buffer it.
		return "id3"
	}
	if len(p) >= 3 && p[0] == 0xff && p[1] == 0xd8 && p[2] == 0xff {
		return "jpeg"
	}
	if len(p) >= 8 && string(p[:8]) == "\x89PNG\r\n\x1a\n" {
		return "png"
	}
	if len(p) >= 6 && (string(p[:6]) == "GIF87a" || string(p[:6]) == "GIF89a") {
		return "gif"
	}
	if len(p) >= 12 && string(p[:4]) == "RIFF" && string(p[8:12]) == "WEBP" {
		return "webp"
	}
	head := bytes.TrimPrefix(p, []byte{0xef, 0xbb, 0xbf})
	if len(head) >= 6 && string(head[:6]) == "WEBVTT" {
		return "vtt"
	}
	return "unknown"
}

func (f *fallbackAnalyzer) parseAudioFrames() {
	for len(f.pending) > 0 {
		switch f.kind {
		case "adts":
			if len(f.pending) < 7 {
				return
			}
			if f.pending[0] != 0xFF || (f.pending[1]&0xF6) != 0xF0 {
				idx := findADTS(f.pending)
				if idx < 0 {
					// Keep last 6 bytes in case sync spans chunks.
					keep := len(f.pending) - 6
					if keep > 0 {
						f.errors++
						f.pending = append(f.pending[:0], f.pending[keep:]...)
					}
					return
				}
				f.errors++
				f.pending = append(f.pending[:0], f.pending[idx:]...)
				continue
			}
			h, ok := codec.ParseADTS(f.pending)
			if !ok {
				f.errors++
				f.pending = f.pending[1:]
				continue
			}
			if len(f.pending) < h.FrameLength {
				return
			}
			f.frames++
			f.sr = h.SampleRate
			f.channels = h.Channels
			f.aot = h.ObjectType
			f.durSec += float64(h.Samples) / float64(h.SampleRate)
			f.pending = f.pending[h.FrameLength:]
		case "mp3":
			if len(f.pending) < 10 && bytes.HasPrefix(f.pending, []byte("ID3")) {
				return
			}
			if bytes.HasPrefix(f.pending, []byte("ID3")) {
				if len(f.pending) < 10 {
					return
				}
				sz := int(f.pending[6]&0x7f)<<21 | int(f.pending[7]&0x7f)<<14 | int(f.pending[8]&0x7f)<<7 | int(f.pending[9]&0x7f)
				total := 10 + sz
				if f.pending[5]&0x10 != 0 {
					total += 10
				}
				if len(f.pending) < total {
					return
				}
				f.notes = append(f.notes, "ID3v2 tag skipped")
				f.pending = f.pending[total:]
				continue
			}
			if len(f.pending) < 4 {
				return
			}
			h, ok := codec.ParseMP3Header(f.pending)
			if !ok {
				idx := findMP3(f.pending)
				if idx < 0 {
					keep := len(f.pending) - 3
					if keep > 0 {
						f.errors++
						f.pending = append(f.pending[:0], f.pending[keep:]...)
					}
					return
				}
				if idx > 0 {
					f.errors++
				}
				f.pending = append(f.pending[:0], f.pending[idx:]...)
				continue
			}
			if len(f.pending) < h.FrameLength {
				return
			}
			f.frames++
			f.sr = h.SampleRate
			f.channels = h.Channels
			f.bitrate = h.BitrateKbps
			f.mp3Samples += float64(h.Samples)
			f.durSec += float64(h.Samples) / float64(h.SampleRate)
			f.pending = f.pending[h.FrameLength:]
		case "ac3":
			if len(f.pending) < 7 {
				return
			}
			h, ok := codec.ParseAC3(f.pending)
			if !ok || h.FrameSize <= 0 {
				idx := -1
				for i := 1; i+7 <= len(f.pending); i++ {
					if f.pending[i] == 0x0B && f.pending[i+1] == 0x77 {
						if _, ok := codec.ParseAC3(f.pending[i:]); ok {
							idx = i
							break
						}
					}
				}
				if idx < 0 {
					keep := len(f.pending) - 6
					if keep > 0 {
						f.errors++
						f.pending = append(f.pending[:0], f.pending[keep:]...)
					}
					return
				}
				f.errors++
				f.pending = append(f.pending[:0], f.pending[idx:]...)
				continue
			}
			if len(f.pending) < h.FrameSize {
				return
			}
			f.frames++
			f.sr = h.SampleRate
			f.channels = h.Channels
			f.bitrate = h.BitrateKbps
			f.aot = 0
			if h.Enhanced {
				f.kind = "eac3"
			}
			f.durSec += float64(h.Samples) / float64(h.SampleRate)
			f.pending = f.pending[h.FrameSize:]
		default:
			return
		}
	}
}

func findADTS(b []byte) int {
	for i := 1; i+7 <= len(b); i++ {
		if b[i] == 0xFF && b[i+1]&0xF6 == 0xF0 {
			if _, ok := codec.ParseADTS(b[i:]); ok {
				return i
			}
		}
	}
	return -1
}

func findMP3(b []byte) int {
	for i := 1; i+4 <= len(b); i++ {
		if b[i] == 0xFF && b[i+1]&0xE0 == 0xE0 {
			if _, ok := codec.ParseMP3Header(b[i:]); ok {
				return i
			}
		}
	}
	return -1
}

func countVTTCues(b []byte) int {
	n := 0
	for _, line := range bytes.Split(b, []byte("\n")) {
		if bytes.Contains(line, []byte("-->")) {
			n++
		}
	}
	return n
}

func (f *fallbackAnalyzer) Progress() Progress {
	switch f.kind {
	case "adts", "mp3", "ac3", "eac3":
		return Progress{Samples: f.frames, AudioFrames: f.frames}
	case "vtt":
		return Progress{Samples: f.vttCues}
	}
	return Progress{}
}

func (f *fallbackAnalyzer) Finish(res *model.SegmentResult) {
	switch f.kind {
	case "adts":
		if len(f.pending) > 0 {
			f.errors++
			if !f.truncated {
				f.warnings = append(f.warnings, fmt.Sprintf("truncated ADTS frame (%d trailing bytes)", len(f.pending)))
			}
		}
		res.Container, res.Mime = "ADTS/AAC", "audio/aac"
		res.ADTSFrames, res.ADTSErrors = f.frames, f.errors
		res.AudioSamples, res.AudioFrames, res.AudioFrameErrors = f.frames, f.frames, f.errors
		res.SampleCount = f.frames
		res.MediaDuration = round3(f.durSec)
		if f.frames > 0 {
			tr := model.Track{Kind: "audio", Family: "aac", Codec: codec.AACCodecString(f.aot), Profile: codec.AACProfileName(f.aot), SampleRate: f.sr, Channels: f.channels, Mime: "audio/aac"}
			res.Tracks = append(res.Tracks, tr)
		}
		res.Valid = f.frames > 0 && f.errors <= 2 && !f.truncated
		if f.errors > 0 {
			f.warnings = append(f.warnings, fmt.Sprintf("%d ADTS resync/truncation errors", f.errors))
		}
	case "mp3":
		if len(f.pending) > 0 && f.frames > 0 {
			f.warnings = append(f.warnings, fmt.Sprintf("truncated MP3 frame (%d trailing bytes)", len(f.pending)))
		}
		res.Container, res.Mime = "MP3", "audio/mpeg"
		res.AudioSamples, res.AudioFrames = f.frames, f.frames
		res.SampleCount = f.frames
		res.MediaDuration = round3(f.durSec)
		if f.frames > 0 {
			res.Tracks = append(res.Tracks, model.Track{Kind: "audio", Family: "mp3", Codec: "mp3", Profile: "MPEG Audio Layer III", SampleRate: f.sr, Channels: f.channels, BitrateKbps: f.bitrate, Mime: "audio/mpeg"})
		}
		res.Valid = f.frames > 0
		if f.errors > 0 {
			f.warnings = append(f.warnings, fmt.Sprintf("%d MP3 sync errors", f.errors))
		}
	case "ac3", "eac3":
		enh := f.kind == "eac3"
		res.Container, res.Mime = "AC-3", "audio/ac3"
		codecStr, family, profile := "ac-3", "ac3", "Dolby Digital"
		if enh {
			res.Container, res.Mime = "E-AC-3", "audio/eac3"
			codecStr, family, profile = "ec-3", "eac3", "Dolby Digital Plus"
		}
		res.AudioSamples, res.AudioFrames, res.AudioFrameErrors = f.frames, f.frames, f.errors
		res.SampleCount = f.frames
		res.MediaDuration = round3(f.durSec)
		if f.frames > 0 {
			res.Tracks = append(res.Tracks, model.Track{Kind: "audio", Family: family, Codec: codecStr, Profile: profile, SampleRate: f.sr, Channels: f.channels, BitrateKbps: f.bitrate, Mime: res.Mime})
		}
		res.Valid = f.frames > 0
		if f.errors > 0 {
			f.warnings = append(f.warnings, fmt.Sprintf("%d AC-3 sync errors", f.errors))
		}
	case "vtt":
		res.Container, res.Mime = "WebVTT", "text/vtt"
		res.SubtitleSamples = f.vttCues
		res.SampleCount = f.vttCues
		if f.vttHead {
			res.Tracks = append(res.Tracks, model.Track{Kind: "subtitle", Family: "wvtt", Codec: "wvtt", Profile: "WebVTT", Mime: "text/vtt"})
		}
		// A WebVTT segment with a valid WEBVTT header and no cues is legal
		// (e.g. silence/no dialogue during that interval).
		res.Valid = f.vttHead
		if !f.vttHead {
			f.warnings = append(f.warnings, "WebVTT header missing")
		} else if f.vttCues == 0 {
			f.notes = append(f.notes, "WebVTT segment has no cues")
		}
		if f.truncated {
			f.warnings = append(f.warnings, "WebVTT truncated to buffer limit")
		}
	case "jpeg", "png", "gif", "webp":
		finishImage(f, res, f.kind)
		return
	case "id3":
		// ID3-prefixed data: try parsing the remainder as MP3, otherwise report ID3.
		f.parseID3AndMaybeMP3(res)
		return
	default:
		trimmed := bytes.TrimSpace(bytes.TrimPrefix(f.buf, []byte{0xef, 0xbb, 0xbf}))
		lower := strings.ToLower(string(trimmed))
		// TTML / DASH subtitle sidecar files are XML documents rooted at <tt>.
		if strings.Contains(lower, "<tt") && (strings.Contains(lower, "</tt>") || strings.Contains(lower, "xmlns")) && !strings.Contains(lower, "<html") {
			res.Container, res.Mime = "TTML", "application/ttml+xml"
			cues := countTTMLCues(f.buf)
			res.SubtitleSamples, res.SampleCount = cues, cues
			if cues > 0 {
				res.Tracks = append(res.Tracks, model.Track{Kind: "subtitle", Family: "stpp", Codec: "stpp", Profile: "TTML", Mime: "application/ttml+xml"})
			}
			res.Valid = cues > 0
			if cues == 0 {
				f.warnings = append(f.warnings, "TTML document has no <p> cues")
			}
			if f.truncated {
				f.warnings = append(f.warnings, "TTML payload exceeded buffer limit")
			}
		} else {
			res.Container = "Unknown"
			res.Mime = "application/octet-stream"
			switch {
			case strings.HasPrefix(lower, "<!doctype") || strings.HasPrefix(lower, "<html") || strings.HasPrefix(lower, "<?xml"):
				res.Warnings = append(res.Warnings, fmt.Sprintf("payload is text/XML/HTML, not media: %.80q", string(trimmed)))
			case strings.HasPrefix(lower, "{") || strings.HasPrefix(lower, "["):
				res.Warnings = append(res.Warnings, fmt.Sprintf("payload looks like JSON, not media: %.80q", string(trimmed)))
			case len(f.buf) == 0:
				res.Warnings = append(res.Warnings, "empty payload")
			default:
				res.Warnings = append(res.Warnings, fmt.Sprintf("unrecognised container (magic % x)", firstBytes(f.buf, 8)))
			}
			if f.truncated {
				res.Warnings = append(res.Warnings, "payload exceeded buffer limit")
			}
			res.Valid = false
		}
	}
	res.Warnings = append(res.Warnings, f.warnings...)
	res.Notes = append(res.Notes, f.notes...)
}

func (f *fallbackAnalyzer) parseID3AndMaybeMP3(res *model.SegmentResult) {
	// Skip leading ID3v2 tags and see if MP3 frames follow.
	b := f.buf
	tags := 0
	var id3Text []string
	for len(b) >= 10 && bytes.HasPrefix(b, []byte("ID3")) {
		ver := b[3]
		sz := int(b[6]&0x7f)<<21 | int(b[7]&0x7f)<<14 | int(b[8]&0x7f)<<7 | int(b[9]&0x7f)
		total := 10 + sz
		if b[5]&0x10 != 0 {
			total += 10
		}
		if total > len(b) {
			total = len(b)
		}
		tags++
		payload := b[10:total]
		if ver >= 3 {
			// Scan for TXXX/PRIV/WXXX frame ids.
			for i := 0; i+10 < len(payload); i++ {
				id := string(payload[i : i+4])
				if id == "PRIV" || id == "TXXX" || id == "WXXX" || id == "TIT2" || id == "TSSE" || id == "comment" {
					if len(id3Text) < 6 {
						id3Text = append(id3Text, id)
					}
					i += 9
				}
			}
		}
		b = b[total:]
		if ver < 4 && len(b) > 0 {
			break
		}
	}
	if tags > 0 && len(b) >= 4 {
		if _, ok := codec.ParseMP3Header(b); ok {
			// Parse as MP3.
			f2 := &fallbackAnalyzer{kind: "mp3", pending: append([]byte(nil), b...), notes: f.notes, errors: f.errors}
			f2.parseAudioFrames()
			cp := *res
			f2.Finish(&cp)
			*res = cp
			res.Notes = append(res.Notes, fmt.Sprintf("%d ID3v2 tag(s) skipped", tags))
			return
		}
	}
	res.Container, res.Mime = "ID3", "application/octet-stream"
	if tags > 0 {
		res.Valid = true
		res.Tracks = append(res.Tracks, model.Track{Kind: "metadata", Family: "id3", Codec: "ID3", Profile: "ID3v2 metadata"})
		res.Notes = append(res.Notes, fmt.Sprintf("%d ID3v2 tag(s), %d bytes", tags, len(f.buf)))
		if len(id3Text) > 0 {
			res.Notes = append(res.Notes, "ID3 frames: "+strings.Join(id3Text, ","))
		}
	} else {
		res.Valid = false
		res.Warnings = append(res.Warnings, "unrecognised ID3 payload")
	}
	res.Warnings = append(res.Warnings, f.warnings...)
}

func countTTMLCues(b []byte) int {
	n := 0
	for i := 0; i+1 < len(b); i++ {
		if b[i] == '<' && (b[i+1] == 'p' || b[i+1] == 'P') {
			if i+2 >= len(b) || b[i+2] == ' ' || b[i+2] == '>' || b[i+2] == '\t' || b[i+2] == '\n' || b[i+2] == '\r' {
				n++
			}
		}
	}
	return n
}

func firstBytes(b []byte, n int) []byte {
	if len(b) < n {
		return b
	}
	return b[:n]
}
