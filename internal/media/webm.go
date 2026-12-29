package media

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"liveprobe/internal/codec"
	"liveprobe/internal/model"
)

// EBML element IDs used by WebM/Matroska.
const (
	ebmlIDHeader         = 0x1A45DFA3
	ebmlIDSegment        = 0x18538067
	ebmlIDDocType        = 0x4282
	ebmlIDInfo           = 0x1549A966
	ebmlIDTimecodeScale  = 0x2AD7B1
	ebmlIDDuration       = 0x4489
	ebmlIDTracks         = 0x1654AE6B
	ebmlIDTrackEntry     = 0xAE
	ebmlIDTrackNumber    = 0xD7
	ebmlIDTrackType      = 0x83
	ebmlIDCodecID        = 0x86
	ebmlIDCodecPrivate   = 0x63A2
	ebmlIDDefaultDur     = 0x23E383
	ebmlIDLanguage       = 0x22B59C
	ebmlIDVideo          = 0xE0
	ebmlIDPixelWidth     = 0xB0
	ebmlIDPixelHeight    = 0xBA
	ebmlIDAudio          = 0xE1
	ebmlIDSamplingFreq   = 0xB5
	ebmlIDChannels       = 0x9F
	ebmlIDBitDepth       = 0x6264
	ebmlIDColour         = 0x55B0
	ebmlIDColourMatrix   = 0x55B1
	ebmlIDColourBits     = 0x55B2
	ebmlIDColourRange    = 0x55B4
	ebmlIDColourTransfer = 0x55B5
	ebmlIDColourPrim     = 0x55B6
	ebmlIDCues           = 0x1C53BB6B
	ebmlIDCuePoint       = 0xBB
	ebmlIDCueTime        = 0xB3
	ebmlIDCueTrackPos    = 0xB7
	ebmlIDCueTrack       = 0xF7
	ebmlIDCueCluster     = 0xF1
	ebmlIDCueBlockNum    = 0x5378
	ebmlIDCluster        = 0x1F43B675
	ebmlIDTimecode       = 0xE7
	ebmlIDSimpleBlock    = 0xA3
	ebmlIDBlockGroup     = 0xA0
	ebmlIDBlock          = 0xA1
	ebmlIDBlockDur       = 0x9B
	ebmlIDReferenceBlock = 0xFB
)

var ebmlMagic = []byte{0x1a, 0x45, 0xdf, 0xa3}

type ebmlElem struct {
	ID        uint64
	Data      []byte
	DataStart int // offset of Data within the buffer passed to ebmlChildren
	End       int
	Unknown   bool
}

func ebmlVint(b []byte, pos int) (val uint64, length int, unknown bool, ok bool) {
	if pos < 0 || pos >= len(b) {
		return 0, 0, false, false
	}
	first := b[pos]
	var mask byte = 0x80
	l := 1
	for l <= 8 && first&mask == 0 {
		mask >>= 1
		l++
	}
	if l > 8 || mask == 0 || pos+l > len(b) {
		return 0, 0, false, false
	}
	v := uint64(first & (mask - 1))
	for i := 1; i < l; i++ {
		v = (v << 8) | uint64(b[pos+i])
	}
	allOnes := (uint64(1) << uint(7*l)) - 1
	return v, l, v == allOnes, true
}

func ebmlID(b []byte, pos int) (uint64, int, bool) {
	if pos < 0 || pos >= len(b) {
		return 0, 0, false
	}
	first := b[pos]
	var mask byte = 0x80
	l := 1
	for l <= 4 && first&mask == 0 {
		mask >>= 1
		l++
	}
	if l > 4 || mask == 0 || pos+l > len(b) {
		return 0, 0, false
	}
	var v uint64
	for i := 0; i < l; i++ {
		v = (v << 8) | uint64(b[pos+i])
	}
	return v, l, true
}

func ebmlChildren(b []byte) []ebmlElem {
	var out []ebmlElem
	pos := 0
	for pos+2 <= len(b) {
		id, idn, ok := ebmlID(b, pos)
		if !ok {
			break
		}
		size, szn, unknown, ok := ebmlVint(b, pos+idn)
		if !ok {
			break
		}
		ds := pos + idn + szn
		de := len(b)
		if !unknown {
			if size > uint64(len(b)-ds) {
				de = len(b) // truncated (common for Segment in init ranges)
			} else {
				de = ds + int(size)
			}
		}
		out = append(out, ebmlElem{ID: id, Data: b[ds:de], DataStart: ds, End: de, Unknown: unknown})
		pos = de
		if unknown {
			break
		}
	}
	return out
}

func ebmlUint(b []byte) uint64 {
	var v uint64
	for _, c := range b {
		v = (v << 8) | uint64(c)
	}
	return v
}

func ebmlFloat(b []byte) float64 {
	switch len(b) {
	case 4:
		return float64(math.Float32frombits(binary.BigEndian.Uint32(b)))
	case 8:
		return math.Float64frombits(binary.BigEndian.Uint64(b))
	}
	return 0
}

// WebMTrack describes one WebM TrackEntry.
type WebMTrack struct {
	Number          uint64
	Type            int
	CodecID         string
	CodecPrivate    []byte
	DefaultDuration uint64 // nanoseconds
	Language        string
	Width           int
	Height          int
	BitDepth        int
	SampleRate      float64
	Channels        int
	ColourMatrix    int
	ColourPrimaries int
	ColourTransfer  int
	ColourRange     int
}

// WebMInit is the parsed initialisation information from a WebM init range.
type WebMInit struct {
	DocType          string
	TimecodeScale    uint64 // nanoseconds per timecode tick (default 1_000_000)
	DurationTicks    float64
	DurationSec      float64
	SegmentDataStart int64 // absolute file offset of Segment payload
	Tracks           []WebMTrack
	ByNumber         map[uint64]*WebMTrack
}

func (t *WebMTrack) info() model.Track {
	tr := model.Track{Timescale: 1_000_000, Lang: defaultWebMStr(t.Language, "und"), TrackID: uint32(t.Number)}
	switch t.Type {
	case 1:
		tr.Kind = "video"
		tr.Width, tr.Height = t.Width, t.Height
		tr.BitDepth = t.BitDepth
		if tr.BitDepth == 0 {
			tr.BitDepth = 8
		}
		tr.Chroma = "4:2:0"
		tr.HDR = "SDR"
		cp, tc, mc, fr := 2, 2, 2, 0
		if t.ColourPrimaries > 0 {
			cp = t.ColourPrimaries
			tr.ColorPrim = codec.ColorPrimariesName(cp)
		}
		if t.ColourTransfer > 0 {
			tc = t.ColourTransfer
			tr.Transfer = codec.TransferName(tc)
		}
		if t.ColourMatrix > 0 {
			mc = t.ColourMatrix
			tr.Matrix = codec.MatrixName(mc)
		}
		if t.ColourRange == 2 {
			fr = 1
		}
		if t.ColourPrimaries > 0 || t.ColourTransfer > 0 {
			tr.HDR = codec.HDRName(cp, tc)
		}
		switch t.CodecID {
		case "V_VP9":
			tr.Family, tr.Codec, tr.Profile, tr.Mime = "vp9", "vp09", "VP9", "video/webm"
			if f, ok := parseVP9CodecFeatures(t.CodecPrivate); ok {
				profile := 0
				if f.hasProfile {
					profile = f.profile
				}
				level := 11
				if f.hasLevel {
					level = f.level
				}
				bd := tr.BitDepth
				if f.hasBitDepth {
					bd = f.bitDepth
					tr.BitDepth = bd
				}
				chroma := 0
				if f.hasChroma {
					chroma = f.chroma
					switch chroma {
					case 2:
						tr.Chroma = "4:2:2"
					case 3:
						tr.Chroma = "4:4:4"
					default:
						tr.Chroma = "4:2:0"
					}
				}
				tr.Codec = fmt.Sprintf("vp09.%02d.%02d.%02d.%02d.%02d.%02d.%02d.%02d", profile, level, bd, chroma, cp, tc, mc, fr)
				if f.hasProfile {
					tr.Profile = fmt.Sprintf("Profile %d", profile)
				}
				if f.hasLevel {
					tr.Level = strconv.Itoa(level)
				}
				tr.RawConfig = fmt.Sprintf("VP9 CodecPrivate profile=%d level=%d bitDepth=%d chroma=%d", profile, level, bd, chroma)
			}
		case "V_VP8":
			tr.Family, tr.Codec, tr.Profile, tr.Mime = "vp8", "vp8", "VP8", "video/webm"
		case "V_AV1":
			tr.Family, tr.Codec, tr.Profile, tr.Mime = "av1", "av01", "AV1", "video/webm"
			if c := parseAV1CodecPrivate(t.CodecPrivate); c.ok {
				tr.Profile = fmt.Sprintf("Profile %d", c.profile)
				tr.Level = fmt.Sprintf("%02d%s", c.level, c.tier)
				tr.BitDepth = c.bitDepth
				tr.Chroma = av1ChromaName(c)
				tr.Codec = av1CodecString(c, cp, tc, mc, fr)
				tr.RawConfig = fmt.Sprintf("AV1 av1C profile=%d level=%d%s bitDepth=%d chroma=%s", c.profile, c.level, c.tier, c.bitDepth, tr.Chroma)
			}
		case "V_MPEG4/ISO/AVC":
			tr.Family, tr.Codec, tr.Profile, tr.Mime = "h264", "avc1", "H.264", "video/webm"
			fillWebMH264Codec(&tr, t.CodecPrivate)
		case "V_MPEGH/ISO/HEVC":
			tr.Family, tr.Codec, tr.Profile, tr.Mime = "hevc", "hvc1", "HEVC", "video/webm"
			fillWebMHEVCCodec(&tr, t.CodecPrivate)
		default:
			tr.Family, tr.Codec, tr.Profile, tr.Mime = strings.ToLower(strings.TrimPrefix(t.CodecID, "V_")), t.CodecID, t.CodecID, "video/webm"
		}
	case 2:
		tr.Kind = "audio"
		tr.Mime = "audio/webm"
		tr.Channels = t.Channels
		tr.SampleRate = int(math.Round(t.SampleRate))
		switch t.CodecID {
		case "A_OPUS":
			tr.Family, tr.Codec, tr.Profile = "opus", "opus", "Opus"
			if oh := parseOpusHead(t.CodecPrivate); oh.ok {
				if oh.channels > 0 {
					tr.Channels = oh.channels
				}
				tr.SampleRate = 48000
				tr.RawConfig = fmt.Sprintf("OpusHead v%d · %dch · pre-skip %d · input %dHz · gain %d · mapping %d",
					oh.version, oh.channels, oh.preSkip, oh.inputRate, oh.outputGain, oh.mappingFamily)
				if oh.mappingFamily != 0 {
					tr.RawConfig += fmt.Sprintf(" streams=%d coupled=%d", oh.streams, oh.coupled)
				}
			}
		case "A_VORBIS":
			tr.Family, tr.Codec, tr.Profile = "vorbis", "vorbis", "Vorbis"
			if vi := parseVorbisPrivate(t.CodecPrivate); vi.ok {
				if vi.channels > 0 {
					tr.Channels = vi.channels
				}
				if vi.sampleRate > 0 {
					tr.SampleRate = vi.sampleRate
				}
				if vi.bitrateNominal > 0 {
					tr.BitrateKbps = vi.bitrateNominal / 1000
				}
				tr.RawConfig = fmt.Sprintf("Vorbis v%d · %dch · %dHz", vi.version, vi.channels, vi.sampleRate)
				if vi.bitrateNominal > 0 {
					tr.RawConfig += fmt.Sprintf(" · nominal %dkbps", vi.bitrateNominal/1000)
				}
				if vi.vendor != "" {
					tr.RawConfig += " · vendor " + vi.vendor
				}
			}
		case "A_AAC":
			tr.Family, tr.Codec, tr.Profile = "aac", "mp4a.40.2", "AAC-LC"
		case "A_MPEG/L3":
			tr.Family, tr.Codec, tr.Profile = "mp3", "mp3", "MP3"
		default:
			tr.Family, tr.Codec, tr.Profile = strings.ToLower(t.CodecID), t.CodecID, t.CodecID
		}
		if tr.SampleRate == 0 && tr.Family == "opus" {
			tr.SampleRate = 48000
		}
	case 17:
		tr.Kind = "subtitle"
		tr.Mime = "application/webm"
		tr.Family, tr.Codec = "wvtt", "wvtt"
		if strings.Contains(strings.ToUpper(t.CodecID), "WEBVTT") {
			tr.Profile = "WebVTT"
		} else {
			tr.Profile = t.CodecID
		}
	default:
		tr.Kind = "metadata"
		tr.Family, tr.Codec, tr.Mime = "webm", t.CodecID, "application/webm"
	}
	return tr
}

func defaultWebMStr(s, d string) string {
	if strings.TrimSpace(s) == "" {
		return d
	}
	return s
}

func (w *WebMInit) InitData() *InitData {
	mime := "video/webm"
	tracks := make([]model.Track, 0, len(w.Tracks))
	hasVideo := false
	for i := range w.Tracks {
		info := w.Tracks[i].info()
		if info.Kind == "video" {
			hasVideo = true
		}
		tracks = append(tracks, info)
	}
	if !hasVideo {
		mime = "audio/webm"
	}
	return &InitData{Container: "WebM init", Mime: mime, Brand: "webm", Tracks: tracks, WebM: w}
}

func parseWebMInitFromData(data []byte) *WebMInit {
	if len(data) < 4 || binary.BigEndian.Uint32(data[:4]) != ebmlIDHeader {
		return nil
	}
	wm := &WebMInit{TimecodeScale: 1_000_000, ByNumber: map[uint64]*WebMTrack{}}
	for _, e := range ebmlChildren(data) {
		switch e.ID {
		case ebmlIDHeader:
			for _, c := range ebmlChildren(e.Data) {
				if c.ID == ebmlIDDocType {
					wm.DocType = strings.TrimRight(string(c.Data), "\x00")
				}
			}
		case ebmlIDSegment:
			wm.SegmentDataStart = int64(e.DataStart)
			for _, c := range ebmlChildren(e.Data) {
				switch c.ID {
				case ebmlIDInfo:
					for _, f := range ebmlChildren(c.Data) {
						switch f.ID {
						case ebmlIDTimecodeScale:
							if v := ebmlUint(f.Data); v > 0 {
								wm.TimecodeScale = v
							}
						case ebmlIDDuration:
							wm.DurationTicks = ebmlFloat(f.Data)
						}
					}
				case ebmlIDTracks:
					for _, te := range ebmlChildren(c.Data) {
						if te.ID == ebmlIDTrackEntry {
							if tr := parseWebMTrackEntry(te.Data); tr != nil {
								wm.Tracks = append(wm.Tracks, *tr)
							}
						}
					}
				}
			}
		}
	}
	wm.DurationSec = wm.DurationTicks * float64(wm.TimecodeScale) / 1e9
	for i := range wm.Tracks {
		wm.ByNumber[wm.Tracks[i].Number] = &wm.Tracks[i]
	}
	if len(wm.Tracks) == 0 {
		return nil
	}
	return wm
}

func parseWebMTrackEntry(data []byte) *WebMTrack {
	tr := &WebMTrack{}
	for _, e := range ebmlChildren(data) {
		switch e.ID {
		case ebmlIDTrackNumber:
			tr.Number = ebmlUint(e.Data)
		case ebmlIDTrackType:
			tr.Type = int(ebmlUint(e.Data))
		case ebmlIDCodecID:
			tr.CodecID = strings.TrimRight(string(e.Data), "\x00")
		case ebmlIDCodecPrivate:
			tr.CodecPrivate = append([]byte(nil), e.Data...)
		case ebmlIDDefaultDur:
			tr.DefaultDuration = ebmlUint(e.Data)
		case ebmlIDLanguage:
			tr.Language = strings.TrimRight(string(e.Data), "\x00")
		case ebmlIDVideo:
			for _, v := range ebmlChildren(e.Data) {
				switch v.ID {
				case ebmlIDPixelWidth:
					tr.Width = int(ebmlUint(v.Data))
				case ebmlIDPixelHeight:
					tr.Height = int(ebmlUint(v.Data))
				case ebmlIDBitDepth:
					tr.BitDepth = int(ebmlUint(v.Data))
				case ebmlIDColour:
					for _, c := range ebmlChildren(v.Data) {
						switch c.ID {
						case ebmlIDColourMatrix:
							tr.ColourMatrix = int(ebmlUint(c.Data))
						case ebmlIDColourPrim:
							tr.ColourPrimaries = int(ebmlUint(c.Data))
						case ebmlIDColourTransfer:
							tr.ColourTransfer = int(ebmlUint(c.Data))
						case ebmlIDColourRange:
							tr.ColourRange = int(ebmlUint(c.Data))
						case ebmlIDColourBits:
							if bd := int(ebmlUint(c.Data)); bd > 0 && tr.BitDepth == 0 {
								tr.BitDepth = bd
							}
						}
					}
				}
			}
		case ebmlIDAudio:
			for _, a := range ebmlChildren(e.Data) {
				switch a.ID {
				case ebmlIDSamplingFreq:
					tr.SampleRate = ebmlFloat(a.Data)
				case ebmlIDChannels:
					tr.Channels = int(ebmlUint(a.Data))
				case ebmlIDBitDepth:
					tr.BitDepth = int(ebmlUint(a.Data))
				}
			}
		}
	}
	if tr.Number == 0 {
		return nil
	}
	if tr.DefaultDuration == 0 && tr.SampleRate == 0 {
		// DefaultDuration is in nanoseconds; SamplingFrequency for Opus is
		// often omitted in WebM.
		if tr.CodecID == "A_OPUS" {
			tr.SampleRate = 48000
		}
		if tr.CodecID == "A_OPUS" && tr.Channels == 0 {
			tr.Channels = 2
		}
	}
	return tr
}

// CuePoint is a WebM Cues entry pointing to a cluster.
type CuePoint struct {
	Time            uint64
	Track           uint64
	ClusterPosition uint64
	BlockNumber     uint64
}

// ParseWebMCues parses a WebM Cues element (or a buffer containing one under
// a Segment) into ordered cue points.
func ParseWebMCues(data []byte) ([]CuePoint, error) {
	var cuesElem *ebmlElem
	elems := ebmlChildren(data)
	for i := range elems {
		e := &elems[i]
		if e.ID == ebmlIDCues {
			cuesElem = e
			break
		}
		if e.ID == ebmlIDSegment {
			for _, c := range ebmlChildren(e.Data) {
				if c.ID == ebmlIDCues {
					cc := c
					cuesElem = &cc
					break
				}
			}
		}
	}
	if cuesElem == nil {
		return nil, fmt.Errorf("no Cues element found")
	}
	var out []CuePoint
	for _, cp := range ebmlChildren(cuesElem.Data) {
		if cp.ID != ebmlIDCuePoint {
			continue
		}
		c := CuePoint{}
		for _, f := range ebmlChildren(cp.Data) {
			switch f.ID {
			case ebmlIDCueTime:
				c.Time = ebmlUint(f.Data)
			case ebmlIDCueTrackPos:
				for _, p := range ebmlChildren(f.Data) {
					switch p.ID {
					case ebmlIDCueTrack:
						if c.Track == 0 {
							c.Track = ebmlUint(p.Data)
						}
					case ebmlIDCueCluster:
						c.ClusterPosition = ebmlUint(p.Data)
					case ebmlIDCueBlockNum:
						c.BlockNumber = ebmlUint(p.Data)
					}
				}
			}
		}
		out = append(out, c)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("Cues element has no CuePoint")
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].ClusterPosition == out[j].ClusterPosition {
			return out[i].Time < out[j].Time
		}
		return out[i].ClusterPosition < out[j].ClusterPosition
	})
	return out, nil
}

type vp9CodecFeatures struct {
	profile, level, bitDepth, chroma             int
	hasProfile, hasLevel, hasBitDepth, hasChroma bool
}

// parseVP9CodecFeatures decodes the WebM VP9 CodecPrivate feature list
// (feature_id, length, value): 1=profile, 2=level, 3=bit depth, 4=chroma
// subsampling. Other feature IDs are skipped.
func parseVP9CodecFeatures(cp []byte) (vp9CodecFeatures, bool) {
	var f vp9CodecFeatures
	if len(cp) == 0 {
		return f, false
	}
	pos := 0
	for pos < len(cp) {
		if pos+2 > len(cp) {
			return f, false
		}
		id := cp[pos]
		n := int(cp[pos+1])
		pos += 2
		if n <= 0 || n > 4 || pos+n > len(cp) {
			return f, false
		}
		val := 0
		for i := 0; i < n; i++ {
			val = (val << 8) | int(cp[pos+i])
		}
		pos += n
		switch id {
		case 1:
			f.profile, f.hasProfile = val, true
		case 2:
			f.level, f.hasLevel = val, true
		case 3:
			f.bitDepth, f.hasBitDepth = val, true
		case 4:
			f.chroma, f.hasChroma = val, true
		}
	}
	if !f.hasProfile && !f.hasLevel && !f.hasBitDepth && !f.hasChroma {
		return f, false
	}
	if f.hasProfile && f.profile > 3 {
		return f, false
	}
	if f.hasLevel && (f.level < 1 || f.level > 99) {
		return f, false
	}
	if f.hasBitDepth && f.bitDepth != 8 && f.bitDepth != 10 && f.bitDepth != 12 {
		return f, false
	}
	if f.hasChroma && f.chroma > 3 {
		return f, false
	}
	return f, true
}

// WebMIncremental analyses WebM/Matroska init sections and Cluster ranges.
type WebMIncremental struct {
	initData  *InitData
	buf       []byte
	maxBuf    int
	truncated bool
	warnings  []string
	notes     []string
}

// NewWebMIncremental creates a WebM analyser. initData may be nil for init
// sections.
func NewWebMIncremental(initData *InitData) *WebMIncremental {
	return &WebMIncremental{initData: initData, maxBuf: 64 << 20}
}

func (w *WebMIncremental) warn(msg string) { w.warnings = append(w.warnings, msg) }

func (w *WebMIncremental) Feed(p []byte) {
	if len(w.buf)+len(p) > w.maxBuf {
		w.truncated = true
		remain := w.maxBuf - len(w.buf)
		if remain > 0 {
			w.buf = append(w.buf, p[:remain]...)
		}
		return
	}
	w.buf = append(w.buf, p...)
}

func (w *WebMIncremental) Progress() Progress { return Progress{} }

type webmBlockRef struct {
	trackNum uint64
	relTC    int16
	flags    byte
	key      bool
	group    bool
	durTicks uint64
	data     []byte
	order    int
}

type webmVideoFrame struct {
	trackNum uint64
	timeUs   int64
	key      bool
	size     int
	label    string
}

type webmTrackStats struct {
	track       *WebMTrack
	samples     int
	audioFrames int
	subFrames   int
	videoFrames []webmVideoFrame
	allTimesUs  []int64
	keyTimesUs  []int64
	vp8OK       bool
	vp8W, vp8H  int
	vp8Version  int
	vp8ScaleH   int
	vp8ScaleV   int
}

func (w *WebMIncremental) Finish(res *model.SegmentResult) {
	data := w.buf
	res.Container = "WebM"
	res.Brand = "webm"
	if w.truncated {
		w.warn("WebM payload exceeded analyser buffer limit")
	}
	// Init section (EBML header present and no clusters) or combined init+media.
	initWM := (*WebMInit)(nil)
	if w.initData != nil {
		initWM = w.initData.WebM
	}
	parsedInit := (*WebMInit)(nil)
	if len(data) >= 4 && binary.BigEndian.Uint32(data[:4]) == ebmlIDHeader {
		parsedInit = parseWebMInitFromData(data)
	}
	// Locate top-level elements; if the buffer begins with EBML/Segment, descend.
	var top []ebmlElem
	hasHeader := len(data) >= 4 && binary.BigEndian.Uint32(data[:4]) == ebmlIDHeader
	if hasHeader {
		for _, e := range ebmlChildren(data) {
			if e.ID == ebmlIDSegment {
				top = append(top, ebmlChildren(e.Data)...)
			} else {
				top = append(top, e)
			}
		}
	} else {
		top = ebmlChildren(data)
	}
	hasCluster := false
	for _, e := range top {
		if e.ID == ebmlIDCluster {
			hasCluster = true
			break
		}
	}
	wm := initWM
	if wm == nil && parsedInit != nil {
		wm = parsedInit
	}
	res.Mime = "video/webm"
	if wm != nil {
		hasVideo := false
		for _, t := range wm.Tracks {
			info := t.info()
			if info.Kind == "video" {
				hasVideo = true
			}
			if info.Kind == "subtitle" {
				res.Mime = "application/webm"
			}
		}
		if !hasVideo && res.Mime == "video/webm" {
			res.Mime = "audio/webm"
		}
	}
	if parsedInit != nil && !hasCluster {
		// Initialisation range.
		res.Container = "WebM init"
		res.Mime = parsedInit.InitData().Mime
		hasVideo := false
		for i := range parsedInit.Tracks {
			info := parsedInit.Tracks[i].info()
			if info.Kind == "video" {
				hasVideo = true
			}
			res.Tracks = append(res.Tracks, info)
		}
		if !hasVideo {
			res.Mime = "audio/webm"
		}
		res.MediaDuration = round3(parsedInit.DurationSec)
		res.Valid = len(res.Tracks) > 0
		res.Warnings = append(res.Warnings, w.warnings...)
		res.Notes = append(res.Notes, fmt.Sprintf("WebM DocType=%s TimecodeScale=%dns tracks=%d", defaultWebMStr(parsedInit.DocType, "webm"), parsedInit.TimecodeScale, len(res.Tracks)))
		return
	}
	if wm == nil {
		w.warn("WebM tracks/init missing; cannot interpret cluster frames")
		res.Valid = false
		res.Warnings = append(res.Warnings, w.warnings...)
		return
	}
	// Export track info.
	for i := range wm.Tracks {
		res.Tracks = append(res.Tracks, wm.Tracks[i].info())
	}
	if !hasCluster {
		if hasHeader && parsedInit != nil {
			res.Valid = len(parsedInit.Tracks) > 0
		} else {
			w.warn("no WebM Cluster elements found")
			res.Valid = false
		}
		res.Warnings = append(res.Warnings, w.warnings...)
		return
	}
	scaleNs := wm.TimecodeScale
	if scaleNs == 0 {
		scaleNs = 1_000_000
	}
	stats := map[uint64]*webmTrackStats{}
	getStats := func(num uint64) *webmTrackStats {
		if s, ok := stats[num]; ok {
			return s
		}
		tr := wm.ByNumber[num]
		if tr == nil {
			return nil
		}
		s := &webmTrackStats{track: tr}
		stats[num] = s
		return s
	}
	order := 0
	for _, e := range top {
		if e.ID != ebmlIDCluster {
			continue
		}
		var clusterTC uint64
		var blocks []webmBlockRef
		for _, c := range ebmlChildren(e.Data) {
			switch c.ID {
			case ebmlIDTimecode:
				clusterTC = ebmlUint(c.Data)
			case ebmlIDSimpleBlock:
				if b, ok := parseWebMBlock(c.Data, true, 0, order); ok {
					order++
					b.order = order
					blocks = append(blocks, b)
				}
			case ebmlIDBlockGroup:
				var block webmBlockRef
				hasBlock := false
				hasRef := false
				var durTicks uint64
				for _, g := range ebmlChildren(c.Data) {
					switch g.ID {
					case ebmlIDBlock:
						if b, ok := parseWebMBlock(g.Data, false, 0, order); ok {
							block = b
							block.group = true
							hasBlock = true
						}
					case ebmlIDReferenceBlock:
						hasRef = true
					case ebmlIDBlockDur:
						durTicks = ebmlUint(g.Data)
					}
				}
				if hasBlock {
					order++
					block.order = order
					block.key = !hasRef
					block.durTicks = durTicks
					blocks = append(blocks, block)
				}
			}
		}
		for _, b := range blocks {
			processWebMBlock(wm, stats, getStats, clusterTC, b, scaleNs)
		}
	}
	if len(stats) == 0 {
		w.warn("WebM clusters contained no recognised tracks/frames")
		res.Valid = false
		res.Warnings = append(res.Warnings, w.warnings...)
		return
	}
	// Refresh exported track metadata with measured VP8 keyframe header info.
	res.Tracks = res.Tracks[:0]
	for i := range wm.Tracks {
		info := wm.Tracks[i].info()
		if st := stats[wm.Tracks[i].Number]; st != nil && st.vp8OK {
			info.Width, info.Height = st.vp8W, st.vp8H
			info.RawConfig = fmt.Sprintf("VP8 keyframe %dx%d version=%d scale=%dx%d",
				st.vp8W, st.vp8H, st.vp8Version, st.vp8ScaleH, st.vp8ScaleV)
		}
		res.Tracks = append(res.Tracks, info)
	}
	// Aggregate stats.
	var primaryVideo *webmTrackStats
	for _, s := range stats {
		switch s.track.Type {
		case 1:
			res.VideoSamples += s.samples
			if primaryVideo == nil {
				primaryVideo = s
			}
		case 2:
			res.AudioSamples += s.audioFrames
			res.AudioFrames += s.audioFrames
		case 17:
			res.SubtitleSamples += s.subFrames
		}
	}
	res.SampleCount = res.VideoSamples + res.AudioSamples + res.SubtitleSamples
	if primaryVideo != nil {
		n := len(primaryVideo.videoFrames)
		times := make([]int64, n)
		for i, f := range primaryVideo.videoFrames {
			times[i] = f.timeUs
		}
		// Average frame spacing (microseconds).
		avgUs := float64(0)
		if n >= 2 {
			span := float64(times[n-1] - times[0])
			if span > 0 {
				avgUs = span / float64(n-1)
			}
		}
		if avgUs <= 0 && primaryVideo.track.DefaultDuration > 0 {
			avgUs = float64(primaryVideo.track.DefaultDuration) / 1000.0
		}
		if avgUs <= 0 && res.DeclaredDuration > 0 && n > 0 {
			avgUs = res.DeclaredDuration * 1e6 / float64(n)
		}
		// Compute per-frame durations and total media duration.
		var totalUs float64
		dursUs := make([]uint32, n)
		for i := 0; i < n; i++ {
			var d float64
			if i+1 < n {
				d = float64(times[i+1] - times[i])
			}
			if d <= 0 {
				d = avgUs
			}
			if d <= 0 {
				d = 40000
			}
			totalUs += d
			dursUs[i] = uint32(math.Min(d, float64(math.MaxUint32)))
		}
		res.MediaDuration = round3(totalUs / 1e6)
		res.FPS = round3(float64(n) / (totalUs / 1e6))
		res.FPSMethod = "webm"
		res.TimelineStart = float64(times[0]) / 1e6
		res.TimelineEnd = float64(times[n-1])/1e6 + float64(dursUs[n-1])/1e6
		res.DTSStart = res.TimelineStart
		res.DTSEnd = res.TimelineEnd
		res.PTSStart = res.TimelineStart
		res.PTSEnd = res.TimelineEnd
		res.Keyframes = len(primaryVideo.keyTimesUs)
		res.KeyframeFirst = primaryVideo.videoFrames[0].key
		res.IFrames = res.Keyframes
		res.PFrames = res.VideoSamples - res.Keyframes
		if res.PFrames < 0 {
			res.PFrames = 0
		}
		res.HasIDR = res.Keyframes > 0
		res.IDRFrames = res.Keyframes
		if len(primaryVideo.keyTimesUs) >= 2 {
			maxI, sum := 0.0, 0.0
			for i := 1; i < len(primaryVideo.keyTimesUs); i++ {
				d := float64(primaryVideo.keyTimesUs[i]-primaryVideo.keyTimesUs[i-1]) / 1e6
				if d < 0 {
					continue
				}
				if d > maxI {
					maxI = d
				}
				sum += d
			}
			res.KFIntervalMax = round3(maxI)
			res.KFIntervalAvg = round3(sum / float64(len(primaryVideo.keyTimesUs)-1))
		}
		// Frame table (video samples).
		for i, f := range primaryVideo.videoFrames {
			if i >= maxFrameStore {
				break
			}
			res.Frames = append(res.Frames, model.SampleInfo{
				Index: i, Size: f.size, Duration: dursUs[i], DTS: f.timeUs, PTS: f.timeUs,
				Keyframe: f.key, SliceType: map[bool]string{true: "I", false: "P"}[f.key], NALSummary: f.label,
			})
		}
	}
	if primaryVideo == nil {
		// Audio-only / subtitle-only WebM timelines.
		for _, s := range stats {
			if len(s.allTimesUs) == 0 {
				continue
			}
			first, last := s.allTimesUs[0], s.allTimesUs[len(s.allTimesUs)-1]
			avg := 0.0
			if len(s.allTimesUs) >= 2 {
				avg = float64(last-first) / float64(len(s.allTimesUs)-1)
			} else if s.track.DefaultDuration > 0 {
				avg = float64(s.track.DefaultDuration) / 1000.0
			}
			if avg < 0 {
				avg = 0
			}
			dur := (float64(last-first) + avg) / 1e6
			if dur > res.MediaDuration {
				res.MediaDuration = round3(dur)
			}
			if res.TimelineEnd == 0 && dur > 0 {
				res.TimelineStart = float64(first) / 1e6
				res.TimelineEnd = res.TimelineStart + dur
				res.DTSStart, res.PTSStart = res.TimelineStart, res.TimelineStart
				res.DTSEnd, res.PTSEnd = res.TimelineEnd, res.TimelineEnd
			}
		}
	}
	res.Valid = res.SampleCount > 0 && res.MediaDuration >= 0
	if res.Valid && res.MediaDuration == 0 && res.SubtitleSamples > 0 {
		res.MediaDuration = res.DeclaredDuration
	}
	if primaryVideo != nil && len(primaryVideo.videoFrames) > 0 && res.Keyframes == 0 {
		w.warn("no keyframes detected in WebM video range")
	}
	if res.Valid {
		res.Notes = append(res.Notes, fmt.Sprintf("WebM %s · %d clusters parsed", defaultWebMStr(wm.DocType, "webm"), countClusters(top)))
	}
	res.Warnings = append(res.Warnings, w.warnings...)
	res.Notes = append(res.Notes, w.notes...)
}

func countClusters(elems []ebmlElem) int {
	n := 0
	for _, e := range elems {
		if e.ID == ebmlIDCluster {
			n++
		}
	}
	return n
}

func parseWebMBlock(data []byte, simple bool, durUs uint64, order int) (webmBlockRef, bool) {
	var b webmBlockRef
	track, tn, _, ok := ebmlVint(data, 0)
	if !ok {
		return b, false
	}
	if tn+3 > len(data) {
		return b, false
	}
	b.trackNum = track
	b.relTC = int16(binary.BigEndian.Uint16(data[tn : tn+2]))
	flags := data[tn+2]
	b.flags = flags
	if simple {
		b.key = flags&0x80 != 0
	}
	b.data = data[tn+3:]
	return b, true
}

func processWebMBlock(wm *WebMInit, stats map[uint64]*webmTrackStats, getStats func(uint64) *webmTrackStats, clusterTC uint64, b webmBlockRef, scaleNs uint64) {
	st := getStats(b.trackNum)
	if st == nil {
		return
	}
	frames := splitWebMFrames(b.data, (b.flags>>1)&3)
	absTC := int64(clusterTC) + int64(b.relTC)
	if absTC < 0 {
		absTC = 0
	}
	baseUs := int64(float64(absTC) * float64(scaleNs) / 1000.0)
	for fi, frame := range frames {
		timeUs := baseUs
		if fi > 0 {
			// Same-block laced frames: approximate using DefaultDuration.
			if st.track.DefaultDuration > 0 {
				timeUs += int64(fi) * int64(st.track.DefaultDuration/1000)
			} else if st.track.Type == 2 {
				timeUs += int64(fi) * 20000
			}
		}
		st.allTimesUs = append(st.allTimesUs, timeUs)
		switch st.track.Type {
		case 1:
			key := b.key
			switch st.track.CodecID {
			case "V_VP9":
				if k, ok := vp9Keyframe(frame); ok {
					key = k
				}
			case "V_VP8":
				// VP8 frame tag bit 0: 0 = key frame, 1 = inter frame.
				if !b.group && len(frame) > 0 {
					key = frame[0]&1 == 0
				}
				if key {
					if w, h, ver, sh, sv, ok := parseVP8KeyframeHeader(frame); ok {
						st.vp8OK = true
						st.vp8W, st.vp8H = w, h
						st.vp8Version, st.vp8ScaleH, st.vp8ScaleV = ver, sh, sv
					}
				}
			}
			st.samples++
			label := "VP9 key"
			if !key {
				label = "VP9 inter"
			}
			switch st.track.CodecID {
			case "V_VP9":
			case "V_VP8":
				label = "VP8 key"
				if !key {
					label = "VP8 inter"
				}
			case "V_AV1":
				label = "AV1 key"
				if !key {
					label = "AV1 inter"
				}
			default:
				label = st.track.CodecID + " key"
				if !key {
					label = st.track.CodecID + " inter"
				}
			}
			st.videoFrames = append(st.videoFrames, webmVideoFrame{trackNum: b.trackNum, timeUs: timeUs, key: key, size: len(frame), label: label})
			if key {
				st.keyTimesUs = append(st.keyTimesUs, timeUs)
			}
		case 2:
			st.audioFrames++
			st.samples++
		case 17:
			st.subFrames++
			st.samples++
		default:
			st.samples++
		}
	}
}

// splitWebMFrames handles no lacing, Xiph, fixed-size and EBML lacing.
func splitWebMFrames(data []byte, lacing byte) [][]byte {
	if lacing == 0 || len(data) == 0 {
		return [][]byte{data}
	}
	nFrames := int(data[0]) + 1
	if nFrames <= 1 {
		return [][]byte{data[1:]}
	}
	body := data[1:]
	sizes := make([]int, nFrames)
	switch lacing {
	case 1: // Xiph lacing
		pos := 0
		for i := 0; i < nFrames-1; i++ {
			sz := 0
			for pos < len(body) {
				c := body[pos]
				pos++
				sz += int(c)
				if c != 255 {
					break
				}
			}
			sizes[i] = sz
		}
		rem := len(body) - pos
		for i := 0; i < nFrames-1; i++ {
			rem -= sizes[i]
		}
		if rem < 0 {
			return [][]byte{data}
		}
		sizes[nFrames-1] = rem
		out := make([][]byte, 0, nFrames)
		for i, sz := range sizes {
			if pos+sz > len(body) {
				return [][]byte{data}
			}
			out = append(out, body[pos:pos+sz])
			pos += sz
			_ = i
		}
		return out
	case 2: // fixed-size lacing
		per := len(body) / nFrames
		if per*nFrames != len(body) {
			return [][]byte{data}
		}
		out := make([][]byte, 0, nFrames)
		for i := 0; i < nFrames; i++ {
			out = append(out, body[i*per:(i+1)*per])
		}
		return out
	case 3: // EBML lacing
		sz0, n0, _, ok := ebmlVint(body, 0)
		if !ok {
			return [][]byte{data}
		}
		pos := n0
		sizes[0] = int(sz0)
		prev := int(sz0)
		for i := 1; i < nFrames-1; i++ {
			raw, n, _, ok := ebmlVint(body, pos)
			if !ok {
				return [][]byte{data}
			}
			pos += n
			// Signed LEB128-ish: bias by half of range.
			bias := (int64(1) << uint(7*n-1)) - 1
			delta := int64(raw) - bias
			sz := prev + int(delta)
			if sz < 0 {
				return [][]byte{data}
			}
			sizes[i] = sz
			prev = sz
		}
		used := pos
		for i := 0; i < nFrames-1; i++ {
			used += sizes[i]
		}
		last := len(body) - used
		if last < 0 {
			return [][]byte{data}
		}
		sizes[nFrames-1] = last
		out := make([][]byte, 0, nFrames)
		for _, sz := range sizes {
			if pos+sz > len(body) {
				return [][]byte{data}
			}
			out = append(out, body[pos:pos+sz])
			pos += sz
		}
		return out
	}
	return [][]byte{data}
}

// vp9Keyframe inspects the VP9 uncompressed header's frame_type bit.
func vp9Keyframe(frame []byte) (bool, bool) {
	if len(frame) < 1 {
		return false, false
	}
	b0 := frame[0]
	if b0>>6 != 2 {
		return false, false
	}
	if b0&0x08 != 0 { // show_existing_frame
		return false, true
	}
	return b0&0x04 == 0, true
}

// ParseWebMInitFile parses a WebM init section into InitData (used by
// ParseInitFile).
func ParseWebMInitFile(data []byte) *InitData {
	wm := parseWebMInitFromData(data)
	if wm == nil {
		return nil
	}
	return wm.InitData()
}

var _ = bytes.Equal
