package media

import (
	"encoding/binary"
	"fmt"
	"math"
	"strings"

	"liveprobe/internal/codec"
	"liveprobe/internal/model"
)

const tsPacketSize = 188

type pesState struct {
	active   bool
	buf      []byte
	need     int // 0 = unbounded
	pts, dts int64
	hasPTS   bool
	hasDTS   bool
	rai      bool
	hdrDone  bool
	pesLen   int
	overflow bool
}

type videoFrameState struct {
	active   bool
	key      bool
	bframe   bool
	slices   []string
	pts      int64
	dts      int64
	hasTS    bool
	srcPES   int
	nals     []string
	pesIndex int
}

type tsTrack struct {
	pid       int
	streamTyp int
	kind      string
	info      model.Track
	pes       pesState
	pesCount  int
	// bitstream persistence
	vframe     videoFrameState
	lastRawDTS int64
	hasLastDTS bool
	lastDelta  int64
	frameNo    int
	// MP4-like SPS cache
	spsFPS float64
	// PTS/DTS aggregates (90kHz)
	firstDTS int64
	lastDTS  int64
	dtsSet   bool
	firstPTS int64
	lastPTS  int64
	ptsSet   bool
	// audio duration accumulators
	audioSamples  int
	audioDurTicks float64
	audioRate     int
	// key timestamps
	keyDTS []int64
}

// TSIncremental is an incremental MPEG-TS analyser.
type TSIncremental struct {
	buf        []byte
	synced     bool
	syncSearch int
	pktCount   int
	ccErrors   int
	syncLoss   int
	ccLast     map[int]int
	ccValid    map[int]bool
	pcrCount   int
	pcrFirst   int64
	pcrLast    int64
	pcrSet     bool

	patSeen bool
	pmtSeen bool
	pmtPIDs map[int]bool

	tracks     map[int]*tsTrack
	trackOrder []int
	pesCount   int
	pesSeq     int

	truncatedPackets int
	badHeaders       int
	raiSeen          int
	scrambledPackets int
	discontinuities  int
	caPresent        bool
	ccDetected       bool
	lcevc            bool
	sampleAES        *sampleAES
	sampleDecrypted  int
	scteEvents       int
	id3Events        int
	adtsFrames       int
	adtsErrors       int
	mp3Frames        int
	ac3Frames        int
	ac3Errors        int
	videoSamples     int
	audioFrames      int
	subtitleFrames   int
	keyframes        int
	idrFrames        int
	craFrames        int
	bframes          int
	pframes          int
	iframes          int
	spsFPS           float64
	hasIDR           bool
	hasCRA           bool
	firstFrameSet    bool
	keyframeFirst    bool
	firstVideoDTS    int64
	lastVideoDTS     int64
	videoDTSet       bool
	keyDTS           []int64
	keyDTSAll        []int64
	frames           []model.SampleInfo
	warnings         []string
	notes            []string
	warned           map[string]bool

	// I-frame playlist byte-range support: ranges may contain PES packets for
	// an IDR without any PAT/PMT. In that mode unknown PIDs are inferred from
	// PES stream_id and validated as video if Annex-B NALs are recognisable.
	iframeOnly    bool
	inferredPIDs  map[int]bool
	inferredMedia bool
}

// NewTSIncremental creates an MPEG-TS incremental analyser.
func NewTSIncremental() *TSIncremental {
	return &TSIncremental{
		pmtPIDs:      map[int]bool{},
		ccLast:       map[int]int{},
		ccValid:      map[int]bool{},
		tracks:       map[int]*tsTrack{},
		warned:       map[string]bool{},
		inferredPIDs: map[int]bool{},
	}
}

// SetIFrameOnly enables validation of EXT-X-I-FRAMES-ONLY byte-range segments
// that contain only PES packets (no PAT/PMT).
func (t *TSIncremental) SetIFrameOnly(v bool) { t.iframeOnly = v }

// SetSampleAES enables HLS SAMPLE-AES sample-level decryption for TS PES
// payloads using the provided 16-byte key and IV.
func (t *TSIncremental) SetSampleAES(key, iv []byte) {
	t.sampleAES = newSampleAES(key, iv)
}

func (t *TSIncremental) warnOnce(msg string) {
	if t.warned[msg] {
		return
	}
	t.warned[msg] = true
	t.warnings = append(t.warnings, msg)
}

func (t *TSIncremental) noteOnce(msg string) {
	if t.warned["note:"+msg] {
		return
	}
	t.warned["note:"+msg] = true
	t.notes = append(t.notes, msg)
}

func (t *TSIncremental) Feed(p []byte) {
	if len(p) == 0 {
		return
	}
	t.buf = append(t.buf, p...)
	off := 0
	if !t.synced {
		// Find a sync byte followed by another sync 188 bytes later.
		found := -1
		limit := len(t.buf) - tsPacketSize - 1
		if limit > 4096 {
			limit = 4096
		}
		for i := 0; i <= limit; i++ {
			if t.buf[i] == 0x47 && t.buf[i+tsPacketSize] == 0x47 {
				found = i
				break
			}
		}
		if found < 0 {
			if len(t.buf) > 65536 {
				// Give up on sync; drop all but the tail.
				t.syncLoss += len(t.buf) - 1024
				t.buf = append(t.buf[:0], t.buf[len(t.buf)-1024:]...)
			}
			return
		}
		if found > 0 {
			t.syncLoss += found
			t.noteOnce(fmt.Sprintf("skipped %d leading bytes before TS sync", found))
			t.buf = append(t.buf[:0], t.buf[found:]...)
		}
		t.synced = true
	}
	// Process full 188-byte packets.
	for len(t.buf)-off >= tsPacketSize {
		pkt := t.buf[off : off+tsPacketSize]
		if pkt[0] != 0x47 {
			// Lost sync: search forward for next sync.
			next := -1
			for i := 1; i+tsPacketSize < len(t.buf)-off; i++ {
				if t.buf[off+i] == 0x47 && t.buf[off+i+tsPacketSize] == 0x47 {
					next = i
					break
				}
			}
			if next < 0 {
				t.syncLoss += len(t.buf) - off
				off = len(t.buf)
				break
			}
			t.syncLoss += next
			t.warnOnce(fmt.Sprintf("TS sync loss (%d bytes skipped)", next))
			off += next
			continue
		}
		t.processPacket(pkt)
		off += tsPacketSize
	}
	if off > 0 {
		t.buf = append(t.buf[:0], t.buf[off:]...)
	}
}

func (t *TSIncremental) processPacket(pkt []byte) {
	t.pktCount++
	tei := pkt[1]&0x80 != 0
	pusi := pkt[1]&0x40 != 0
	pid := int(pkt[1]&0x1f)<<8 | int(pkt[2])
	scrambling := pkt[3] >> 6
	afc := (pkt[3] >> 4) & 3
	cc := int(pkt[3] & 0x0f)
	if pid == 0x1fff {
		return
	}
	if tei {
		t.warnOnce("transport_error_indicator set (corrupt TS packet)")
	}
	if scrambling != 0 {
		t.scrambledPackets++
	}
	payloadStart := 4
	rai := false
	disc := false
	if afc&2 != 0 {
		adaptLen := int(pkt[4])
		if adaptLen > 183 || 5+adaptLen > 188 {
			t.badHeaders++
			return
		}
		if adaptLen >= 1 {
			flags := pkt[5]
			if flags&0x10 != 0 && adaptLen >= 7 {
				// PCR: 33-bit base + 6-bit reserved + 9-bit extension.
				base := int64(pkt[6])<<25 | int64(pkt[7])<<17 | int64(pkt[8])<<9 | int64(pkt[9])<<1 | int64(pkt[10]>>7)
				ext := int64(pkt[10]&1)<<8 | int64(pkt[11])
				pcr := base*300 + ext
				if !t.pcrSet {
					t.pcrFirst = pcr
					t.pcrSet = true
				}
				t.pcrLast = pcr
				t.pcrCount++
			}
			if flags&0x40 != 0 {
				rai = true
				t.raiSeen++
			}
			if flags&0x80 != 0 {
				disc = true
				t.discontinuities++
				delete(t.ccValid, pid)
			}
		}
		payloadStart = 5 + adaptLen
	}
	hasPayload := afc&1 != 0
	if hasPayload && payloadStart < 188 {
		if t.ccValid[pid] {
			expected := (t.ccLast[pid] + 1) & 0x0f
			if cc != expected && !disc {
				t.ccErrors++
				t.warnOnce(fmt.Sprintf("TS continuity errors detected (first on PID %d: got %d expected %d)", pid, cc, expected))
			}
		}
		t.ccLast[pid] = cc
		t.ccValid[pid] = true
	}
	if !hasPayload || payloadStart >= 188 {
		return
	}
	payload := pkt[payloadStart:]
	if len(payload) == 0 {
		return
	}
	if pid == 0 {
		t.parsePAT(payload, pusi)
		return
	}
	if t.pmtPIDs[pid] {
		t.parsePMT(payload, pusi)
		return
	}
	if tr, ok := t.tracks[pid]; ok {
		t.handleTrackPacket(tr, payload, pusi, rai)
		return
	}
	if t.iframeOnly && pusi && len(payload) >= 9 && payload[0] == 0 && payload[1] == 0 && payload[2] == 1 {
		if tr := t.inferPESTrack(pid, payload); tr != nil {
			t.handleTrackPacket(tr, payload, pusi, rai)
		}
		return
	}
	// If no PAT/PMT yet, we cannot classify; ignore silently.
}

func (t *TSIncremental) inferPESTrack(pid int, payload []byte) *tsTrack {
	sid := payload[3]
	kind := ""
	switch {
	case sid >= 0xE0 && sid <= 0xEF:
		kind = "video"
	case sid >= 0xC0 && sid <= 0xDF:
		kind = "audio"
	default:
		return nil
	}
	if t.inferredPIDs == nil {
		t.inferredPIDs = map[int]bool{}
	}
	tr := &tsTrack{pid: pid, kind: kind}
	tr.info = model.Track{Kind: kind, PID: pid, Mime: tsMime(kind)}
	if kind == "audio" {
		// Without descriptors only generic audio can be reported; let the
		// existing audio parser/sniffers fill details.
		tr.info.Family = "unknown"
		tr.info.Codec = "unknown"
		tr.info.Profile = "Audio"
	}
	t.tracks[pid] = tr
	t.trackOrder = append(t.trackOrder, pid)
	t.inferredPIDs[pid] = true
	return tr
}

func (t *TSIncremental) parsePAT(payload []byte, pusi bool) {
	if !pusi || len(payload) < 8 {
		return
	}
	ptr := int(payload[0])
	if 1+ptr+8 > len(payload) {
		return
	}
	sec := payload[1+ptr:]
	if sec[0] != 0x00 {
		return
	}
	secLen := int(sec[1]&0x0f)<<8 | int(sec[2])
	if secLen < 9 || 3+secLen > len(sec) {
		return
	}
	t.patSeen = true
	// Skip table header (8 bytes) up to section_length - 4 (CRC).
	pos := 8
	end := 3 + secLen - 4
	for pos+4 <= end {
		prog := int(binary.BigEndian.Uint16(sec[pos : pos+2]))
		pid := int(binary.BigEndian.Uint16(sec[pos+2:pos+4]) & 0x1fff)
		pos += 4
		if prog == 0 {
			continue // NIT
		}
		if !t.pmtPIDs[pid] {
			t.pmtPIDs[pid] = true
		}
	}
}

func (t *TSIncremental) parsePMT(payload []byte, pusi bool) {
	if !pusi || len(payload) < 12 {
		return
	}
	ptr := int(payload[0])
	if 1+ptr+12 > len(payload) {
		return
	}
	sec := payload[1+ptr:]
	if sec[0] != 0x02 {
		return
	}
	secLen := int(sec[1]&0x0f)<<8 | int(sec[2])
	if secLen < 13 || 3+secLen > len(sec) {
		return
	}
	t.pmtSeen = true
	end := 3 + secLen - 4
	progInfoLen := int(sec[10]&0x0f)<<8 | int(sec[11])
	pos := 12 + progInfoLen
	if pos > end {
		return
	}
	for pos+5 <= end {
		streamType := int(sec[pos])
		esPID := int(binary.BigEndian.Uint16(sec[pos+1:pos+3]) & 0x1fff)
		esInfoLen := int(binary.BigEndian.Uint16(sec[pos+3:pos+5]) & 0x0fff)
		pos += 5
		if pos+esInfoLen > len(sec) {
			break
		}
		desc := sec[pos : pos+esInfoLen]
		pos += esInfoLen
		t.ensureTrack(esPID, streamType, desc)
	}
}

func (t *TSIncremental) ensureTrack(pid, streamType int, desc []byte) *tsTrack {
	kind, family, codecStr, profile := classifyStreamType(streamType, desc)
	if tr, ok := t.tracks[pid]; ok {
		if tr.streamTyp != streamType {
			tr.streamTyp = streamType
			tr.kind = kind
			tr.info.Kind = kind
			tr.info.Family = family
			tr.info.Codec = codecStr
			tr.info.Profile = profile
		}
		applyESDescriptors(tr, desc)
		return tr
	}
	tr := &tsTrack{pid: pid, streamTyp: streamType, kind: kind}
	tr.info = model.Track{Kind: kind, Family: family, Codec: codecStr, Profile: profile, PID: pid, StreamType: streamType, Mime: tsMime(kind)}
	applyESDescriptors(tr, desc)
	t.tracks[pid] = tr
	t.trackOrder = append(t.trackOrder, pid)
	return tr
}

func tsMime(kind string) string {
	switch kind {
	case "video":
		return "video/mp2t"
	case "audio":
		return "audio/mp2t"
	}
	return "video/mp2t"
}

func classifyStreamType(st int, desc []byte) (kind, family, codecStr, profile string) {
	switch st {
	case 0xDB:
		return "video", "h264", "avc1", "H.264"
	case 0xCF:
		return "audio", "aac", "mp4a.40.2", "AAC"
	case 0xC1:
		return "audio", "ac3", "ac-3", "Dolby Digital"
	case 0xC2:
		return "audio", "eac3", "ec-3", "Dolby Digital Plus"
	case 0x01:
		return "video", "mpeg1video", "mpv", "MPEG-1 Video"
	case 0x02:
		return "video", "mpeg2video", "mp2v", "MPEG-2 Video"
	case 0x1b:
		return "video", "h264", "avc1", "H.264"
	case 0x24:
		return "video", "hevc", "hvc1", "H.265"
	case 0x0f:
		return "audio", "aac", "mp4a.40.2", "AAC"
	case 0x11:
		return "audio", "aac-latm", "mp4a.40.2", "AAC LATM"
	case 0x03:
		return "audio", "mp3", "mp3", "MP3"
	case 0x04:
		return "audio", "mp3", "mp3", "MP3"
	case 0x81:
		return "audio", "ac3", "ac-3", "Dolby Digital"
	case 0x87:
		return "audio", "eac3", "ec-3", "Dolby Digital Plus"
	case 0x15:
		return "metadata", "id3", "ID3", "Timed ID3"
	case 0x86:
		return "metadata", "scte35", "SCTE-35", "SCTE-35"
	case 0x06:
		// Private data: inspect descriptors.
		reg := ""
		hasAC3, hasEAC3, hasSub := false, false, false
		for i := 0; i+2 <= len(desc); i++ {
			tag := desc[i]
			l := int(desc[i+1])
			if i+2+l > len(desc) {
				break
			}
			body := desc[i+2 : i+2+l]
			switch tag {
			case 0x6a:
				hasAC3 = true
			case 0x7a:
				hasEAC3 = true
			case 0x59, 0x56:
				hasSub = true
			case 0x05:
				if len(body) >= 4 {
					reg = string(body[:4])
				}
			case 0x26, 0x25, 0x27:
				hasSub = true
			}
			i += 1 + l
		}
		switch {
		case hasAC3 || reg == "AC-3":
			return "audio", "ac3", "ac-3", "Dolby Digital"
		case hasEAC3 || reg == "EAC3":
			return "audio", "eac3", "ec-3", "Dolby Digital Plus"
		case reg == "ID3 " || reg == "ID3":
			return "metadata", "id3", "ID3", "Timed ID3"
		case hasSub:
			return "subtitle", "dvb-sub", "dvb_subtitle", "DVB Subtitle"
		case reg == "Opus":
			return "audio", "opus", "opus", "Opus"
		default:
			return "metadata", "private", "private", fmt.Sprintf("Private 0x%02x", st)
		}
	}
	if st >= 0x80 && st <= 0x8f {
		return "audio", "ac3", "ac-3", "Dolby Digital"
	}
	return "metadata", fmt.Sprintf("type_%02x", st), fmt.Sprintf("0x%02x", st), fmt.Sprintf("Stream type 0x%02x", st)
}

func applyESDescriptors(tr *tsTrack, desc []byte) {
	reg := ""
	ac3, eac3 := false, false
	for i := 0; i+2 <= len(desc); i++ {
		tag := desc[i]
		l := int(desc[i+1])
		if i+2+l > len(desc) {
			break
		}
		body := desc[i+2 : i+2+l]
		switch tag {
		case 0x6a:
			ac3 = true
		case 0x7a:
			eac3 = true
		case 0x05:
			if len(body) >= 4 {
				reg = string(body[:4])
			}
		case 0x09:
			// CA descriptor
		}
		i += 1 + l
	}
	if (ac3 || reg == "AC-3") && tr.kind == "audio" && tr.info.Family != "ac3" {
		tr.info.Family, tr.info.Codec, tr.info.Profile = "ac3", "ac-3", "Dolby Digital"
	}
	if (eac3 || reg == "EAC3") && tr.kind == "audio" && tr.info.Family != "eac3" {
		tr.info.Family, tr.info.Codec, tr.info.Profile = "eac3", "ec-3", "Dolby Digital Plus"
	}
}

func (t *TSIncremental) handleTrackPacket(tr *tsTrack, payload []byte, pusi, rai bool) {
	if tr.streamTyp == 0x86 {
		if pusi {
			t.scteEvents++
		}
		tr.pesCount++
		return
	}
	if tr.streamTyp == 0x15 {
		if pusi {
			t.id3Events++
			tr.pesCount++
		}
		return
	}
	if pusi {
		if tr.pes.active {
			t.finishPES(tr)
		}
		t.pesSeq++
		tr.pes = pesState{active: true, rai: rai}
	}
	if !tr.pes.active {
		return
	}
	tr.pes.buf = append(tr.pes.buf, payload...)
	if len(tr.pes.buf) > 32<<20 {
		tr.pes.buf = tr.pes.buf[:0]
		tr.pes.active = false
		t.warnOnce("PES larger than 32 MB dropped")
		return
	}
	if !tr.pes.hdrDone {
		t.tryParsePESHeader(tr)
	}
	if tr.pes.active && tr.pes.hdrDone && tr.pes.pesLen > 0 {
		if len(tr.pes.buf) >= 6+tr.pes.pesLen {
			t.finishPES(tr)
		}
	}
}

func (t *TSIncremental) tryParsePESHeader(tr *tsTrack) {
	ps := &tr.pes
	b := ps.buf
	if len(b) < 9 {
		return
	}
	// Some PES streams include leading 00 00 01 prefix only.
	if b[0] != 0 || b[1] != 0 || b[2] != 1 {
		// Not a PES start; maybe padding. Drop bad state.
		ps.active = false
		t.badHeaders++
		return
	}
	if b[3] == 0xbe || b[3] == 0xbf { // padding/private_2
		ps.active = false
		return
	}
	ps.pesLen = int(binary.BigEndian.Uint16(b[4:6]))
	flags := b[7]
	hdrLen := int(b[8])
	if flags&0x80 != 0 {
		// MPEG-2 PES header with optional fields ('10' marker bits; PTS_DTS
		// flags 0b10 = PTS only, 0b11 = PTS+DTS).
		if len(b) < 9+hdrLen {
			return
		}
		opt := b[9 : 9+hdrLen]
		ptsDts := (flags >> 6) & 3
		switch ptsDts {
		case 2:
			if len(opt) >= 5 {
				ps.pts = parseTS(opt[0:5])
				ps.dts = ps.pts
				ps.hasPTS = true
			}
		case 3:
			if len(opt) >= 10 {
				ps.pts = parseTS(opt[0:5])
				ps.dts = parseTS(opt[5:10])
				ps.hasPTS, ps.hasDTS = true, true
			}
		}
		ps.hdrDone = true
		ps.need = 9 + hdrLen
	} else {
		// MPEG-1 PES header: skip stuffing 0xff, optional STD buffer, PTS/DTS.
		pos := 6
		for pos < len(b) && b[pos] == 0xff {
			pos++
		}
		if pos < len(b) && b[pos]&0xc0 == 0x40 {
			pos += 2
		}
		if pos < len(b) {
			switch b[pos] & 0xf0 {
			case 0x20:
				if pos+5 <= len(b) {
					ps.pts = parseTS(b[pos : pos+5])
					ps.dts = ps.pts
					ps.hasPTS = true
					pos += 5
				}
			case 0x30:
				if pos+10 <= len(b) {
					ps.pts = parseTS(b[pos : pos+5])
					ps.dts = parseTS(b[pos+5 : pos+10])
					ps.hasPTS, ps.hasDTS = true, true
					pos += 10
				}
			case 0x0f:
				pos++
			}
		}
		ps.hdrDone = true
		ps.need = pos
	}
}

func parseTS(b []byte) int64 {
	if len(b) < 5 {
		return 0
	}
	return int64(b[0]>>1&0x07)<<30 | int64(b[1])<<22 | int64(b[2]>>1)<<15 | int64(b[3])<<7 | int64(b[4]>>1)
}

func (t *TSIncremental) finishPES(tr *tsTrack) {
	ps := &tr.pes
	if !ps.active {
		return
	}
	if !ps.hdrDone {
		t.tryParsePESHeader(tr)
		if !ps.active {
			tr.pes = pesState{}
			return
		}
		if !ps.hdrDone {
			// Incomplete PES header at end of stream.
			tr.pes = pesState{}
			return
		}
	}
	b := ps.buf
	start := ps.need
	if start > len(b) {
		tr.pes = pesState{}
		return
	}
	payload := b[start:]
	if ps.pesLen > 0 {
		want := 6 + ps.pesLen - start
		if want >= 0 && want < len(payload) {
			payload = payload[:want]
		}
	}
	if ps.hasPTS {
		// Copy timestamp fields before resetting the assembler.
		psCopy := pesState{hasPTS: ps.hasPTS, hasDTS: ps.hasDTS, pts: ps.pts, dts: ps.dts, rai: ps.rai}
		ps = &psCopy
	}
	tr.pesCount++
	t.pesCount++
	psCopy := *ps
	tr.pes = pesState{}
	ps = &psCopy
	if ps.hasPTS {
		if !tr.ptsSet {
			tr.firstPTS = ps.pts
			tr.ptsSet = true
		}
		tr.lastPTS = ps.pts
	}
	if ps.hasDTS || ps.hasPTS {
		dts := ps.dts
		if !ps.hasDTS {
			dts = ps.pts
		}
		if !tr.dtsSet {
			tr.firstDTS = dts
			tr.dtsSet = true
		}
		tr.lastDTS = dts
	}
	switch tr.kind {
	case "video":
		t.parseVideoPES(tr, payload, ps)
	case "audio":
		t.parseAudioPES(tr, payload, ps)
	case "subtitle":
		if len(payload) > 0 {
			t.subtitleFrames++
			tr.audioSamples++
		}
	case "metadata":
		if len(payload) > 0 {
			t.noteOnce("timed metadata track present")
		}
	}
}

// detectAnnexBFamily distinguishes H.264 from HEVC using SPS/PPS and IDR/IRAP
// slice NAL headers. It returns "" when no reliable signature is found.
func detectAnnexBFamily(nals [][]byte) string {
	for _, nal := range nals {
		if len(nal) < 2 {
			continue
		}
		b0 := nal[0]
		if b0&0x80 != 0 {
			continue
		}
		// H.264 SPS (type 7) vs HEVC SPS (type 33).
		if b0&0x1f == 7 {
			if _, ok := codec.ParseH264SPS(nal); ok {
				return "h264"
			}
		}
		if (b0>>1)&0x3f == 33 {
			if _, ok := codec.ParseHEVCSPS(nal); ok {
				return "hevc"
			}
		}
	}
	// No SPS: use IDR/IRAP slice headers. HEVC types 16..23 start at 0x20..0x2f
	// while H.264 IDR type 5 starts at 0x05/0x25/0x45/0x65; try the less
	// ambiguous signatures first.
	for _, nal := range nals {
		if len(nal) < 3 {
			continue
		}
		b0 := nal[0]
		if b0&0x80 != 0 {
			continue
		}
		hevcType := (b0 >> 1) & 0x3f
		if hevcType >= 16 && hevcType <= 23 {
			if _, _, ok := codec.HEVCSliceInfo(nal); ok {
				return "hevc"
			}
		}
		if b0&0x1f == 5 {
			if _, _, ok := codec.H264SliceInfo(nal); ok {
				return "h264"
			}
		}
	}
	for _, nal := range nals {
		if len(nal) < 3 || nal[0]&0x80 != 0 {
			continue
		}
		if nal[0]&0x1f == 1 {
			if _, _, ok := codec.H264SliceInfo(nal); ok {
				return "h264"
			}
		}
		if (nal[0]>>1)&0x3f <= 9 {
			if _, _, ok := codec.HEVCSliceInfo(nal); ok {
				return "hevc"
			}
		}
	}
	return ""
}

func (t *TSIncremental) parseVideoPES(tr *tsTrack, payload []byte, ps *pesState) {
	fam := tr.info.Family
	if t.sampleAES != nil && len(payload) > 0 {
		if fam == "h264" {
			var n int
			payload, n = t.sampleAES.decryptVideoAnnexB(payload, false)
			t.sampleDecrypted += n
		} else if fam == "hevc" {
			var n int
			payload, n = t.sampleAES.decryptVideoAnnexB(payload, true)
			t.sampleDecrypted += n
		}
	}
	if fam == "" {
		fam = detectAnnexBFamily(codec.SplitAnnexB(payload))
		if fam != "" {
			tr.info.Family = fam
			if fam == "h264" {
				tr.info.Codec, tr.info.Profile = "avc1", "H.264"
			} else {
				tr.info.Codec, tr.info.Profile = "hvc1", "H.265"
			}
			if t.inferredPIDs[tr.pid] {
				t.inferredMedia = true
			}
		}
	}
	if fam == "mpeg2video" || fam == "mpeg1video" {
		// Count picture start codes (00 00 01 00).
		for i := 0; i+3 < len(payload); i++ {
			if payload[i] == 0 && payload[i+1] == 0 && payload[i+2] == 1 && payload[i+3] == 0 {
				t.startNewVideoFrame(tr, ps)
				tr.vframe.slices = append(tr.vframe.slices, "I")
				if i+5 < len(payload) && payload[i+5]&0x07 == 1 {
					tr.vframe.key = true
				}
				// MPEG-2 picture_coding_type: 1=I, 2=P, 3=B.
				if i+5 < len(payload) {
					switch (payload[i+5] >> 3) & 0x07 {
					case 1:
						tr.vframe.key = true
					case 3:
						tr.vframe.bframe = true
					}
				}
			}
		}
		return
	}
	if fam != "h264" && fam != "hevc" {
		if len(payload) > 0 {
			t.videoSamples++
		}
		return
	}
	nals := codec.SplitAnnexB(payload)
	for _, nal := range nals {
		if len(nal) == 0 {
			continue
		}
		if fam == "h264" {
			nt := nal[0] & 0x1f
			switch nt {
			case 7:
				if s, ok := codec.ParseH264SPS(nal); ok {
					if tr.spsFPS == 0 && s.FPS > 0 {
						tr.spsFPS = s.FPS
						if t.spsFPS == 0 {
							t.spsFPS = s.FPS
						}
					}
					t.applyH264SPS(tr, s)
				}
			case 8:
				// PPS
			case 6:
				if codec.H264SEIHasClosedCaptions(nal) {
					t.ccDetected = true
				}
				if codec.H264SEIHasLCEVC(nal) {
					t.lcevc = true
				}
			case 1, 2, 3, 4, 5:
				fmb, st, ok := codec.H264SliceInfo(nal)
				if !ok {
					continue
				}
				name := codec.H264SliceTypeName(st)
				if fmb == 0 {
					t.startNewVideoFrame(tr, ps)
				} else if !tr.vframe.active {
					t.startNewVideoFrame(tr, ps)
				}
				if nt == 5 {
					tr.vframe.key = true
				}
				if name == "B" {
					tr.vframe.bframe = true
				}
				tr.vframe.slices = append(tr.vframe.slices, name)
			}
		} else {
			if len(nal) < 2 {
				continue
			}
			nt := (nal[0] >> 1) & 0x3f
			switch {
			case nt == 33:
				if s, ok := codec.ParseHEVCSPS(nal); ok {
					if tr.spsFPS == 0 && s.FPS > 0 {
						tr.spsFPS = s.FPS
						if t.spsFPS == 0 {
							t.spsFPS = s.FPS
						}
					}
					t.applyHEVCSPS(tr, s)
				}
			case nt == 39, nt == 40:
				if codec.HEVCSEIHasLCEVC(nal) {
					t.lcevc = true
				}
			case nt < 32:
				first, st, ok := codec.HEVCSliceInfo(nal)
				if ok && first {
					t.startNewVideoFrame(tr, ps)
					if codec.HEVCIsIRAP(nt) {
						tr.vframe.key = true
					}
					switch st {
					case 0:
						tr.vframe.bframe = true
						tr.vframe.slices = append(tr.vframe.slices, "B")
					case 1:
						tr.vframe.slices = append(tr.vframe.slices, "P")
					case 2:
						tr.vframe.slices = append(tr.vframe.slices, "I")
					}
				} else if !tr.vframe.active {
					t.startNewVideoFrame(tr, ps)
					if codec.HEVCIsIRAP(nt) {
						tr.vframe.key = true
					}
				} else if codec.HEVCIsIRAP(nt) {
					tr.vframe.key = true
				}
			}
		}
	}
}

func (t *TSIncremental) startNewVideoFrame(tr *tsTrack, ps *pesState) {
	if tr.vframe.active {
		t.finalizeVideoFrame(tr, tr.vframe)
	}
	nf := videoFrameState{active: true, srcPES: t.pesSeq}
	if ps.hasPTS || ps.hasDTS {
		nf.hasTS = true
		nf.pts = ps.pts
		if ps.hasDTS {
			nf.dts = ps.dts
		} else {
			nf.dts = ps.pts
		}
	} else if tr.hasLastDTS {
		nf.hasTS = true
		nf.dts = tr.lastRawDTS + tr.lastDelta
		nf.pts = nf.dts
	}
	tr.vframe = nf
}

func (t *TSIncremental) finalizeVideoFrame(tr *tsTrack, f videoFrameState) {
	if !f.active {
		return
	}
	if f.hasTS {
		if tr.hasLastDTS {
			d := f.dts - tr.lastRawDTS
			if d > 0 && d < 90000*2 {
				tr.lastDelta = d
			}
		} else {
			tr.hasLastDTS = true
		}
		tr.lastRawDTS = f.dts
		if !t.videoDTSet {
			t.firstVideoDTS = f.dts
			t.videoDTSet = true
			t.firstFrameSet = true
			t.keyframeFirst = f.key
		}
		t.lastVideoDTS = f.dts
	} else if !t.videoDTSet {
		t.keyframeFirst = f.key
	}
	bf := f.bframe
	slice := dominantSlice(f.slices)
	if tr.info.Kind == "video" && f.key {
		// Distinguish IDR/CRA is not tracked per frame here; count IDR for H264
		// and IRAP for HEVC as keyframes.
	}
	t.videoSamples++
	tr.frameNo++
	if f.key {
		t.keyframes++
		if tr.info.Family == "h264" {
			t.idrFrames++
			t.hasIDR = true
		} else {
			t.hasCRA = true
		}
		if f.hasTS {
			t.keyDTS = append(t.keyDTS, f.dts)
			t.keyDTSAll = append(t.keyDTSAll, f.dts)
		}
	}
	if bf {
		t.bframes++
	} else if strings.HasPrefix(slice, "I") {
		t.iframes++
	} else if strings.HasPrefix(slice, "P") {
		t.pframes++
	}
	if f.hasTS {
		if tr.hasLastDTS {
			// already handled
		}
	}
	idx := len(t.frames)
	if idx < maxFrameStore {
		t.frames = append(t.frames, model.SampleInfo{
			Index: idx, PTS: f.pts, DTS: f.dts, Keyframe: f.key, BFrames: bf, SliceType: slice,
		})
	}
	_ = tr.ptsSet
}

func dominantSlice(s []string) string {
	for _, x := range s {
		if x == "B" {
			return "B"
		}
	}
	for _, x := range s {
		if x == "P" {
			return "P"
		}
	}
	if len(s) > 0 {
		return s[0]
	}
	return ""
}

// keyDTSAll holds keyframe DTS across all tracks for interval calculation.
// (Declared here to keep the struct patch local.)
func (t *TSIncremental) vframesAppend(tr *tsTrack, key, b bool, slice string, pts, dts int64) {
	t.finalizeVideoFrame(tr, videoFrameState{active: true, key: key, bframe: b, slices: []string{slice}, pts: pts, dts: dts, hasTS: pts != 0 || dts != 0})
}

func (t *TSIncremental) applyH264SPS(tr *tsTrack, s *codec.H264SPS) {
	tr.info.Kind = "video"
	tr.info.Family = "h264"
	tr.info.Codec = s.Codec
	tr.info.Profile = s.Profile
	tr.info.Level = s.Level
	if tr.info.Width == 0 {
		tr.info.Width, tr.info.Height = s.Width, s.Height
	}
	tr.info.BitDepth = s.BitDepthLuma
	tr.info.Chroma = codec.ChromaName(s.ChromaFormatIDC, s.SeparateColour)
	tr.info.ColorPrim = codec.ColorPrimariesName(s.ColorPrimaries)
	tr.info.Transfer = codec.TransferName(s.TransferChar)
	tr.info.Matrix = codec.MatrixName(s.MatrixCoeffs)
	tr.info.HDR = codec.HDRName(s.ColorPrimaries, s.TransferChar)
	if tr.info.FPS == 0 {
		tr.info.FPS = s.FPS
	}
	tr.info.Duration = 0
}

func (t *TSIncremental) applyHEVCSPS(tr *tsTrack, s *codec.HEVCSPS) {
	tr.info.Kind = "video"
	tr.info.Family = "hevc"
	tr.info.Codec = s.Codec
	tr.info.Profile = s.Profile
	tr.info.Level = s.Level
	if tr.info.Width == 0 {
		tr.info.Width, tr.info.Height = s.Width, s.Height
	}
	tr.info.BitDepth = s.BitDepthLuma
	tr.info.Chroma = codec.ChromaName(s.ChromaFormatIDC, s.SeparateColour)
	tr.info.ColorPrim = codec.ColorPrimariesName(s.ColorPrimaries)
	tr.info.Transfer = codec.TransferName(s.TransferChar)
	tr.info.Matrix = codec.MatrixName(s.MatrixCoeffs)
	tr.info.HDR = codec.HDRName(s.ColorPrimaries, s.TransferChar)
	if tr.info.FPS == 0 {
		tr.info.FPS = s.FPS
	}
}

func (t *TSIncremental) parseAudioPES(tr *tsTrack, payload []byte, ps *pesState) {
	if len(payload) == 0 {
		return
	}
	if t.sampleAES != nil {
		if dec, n := t.sampleAES.decryptAudio(payload, tr.info.Family); n > 0 {
			payload = dec
			t.sampleDecrypted += n
		}
	}
	switch tr.info.Family {
	case "ac3", "eac3":
		t.parseAC3Payload(tr, payload)
	case "mp3":
		t.parseMP3Payload(tr, payload)
	case "aac":
		t.parseADTSPayload(tr, payload)
	case "aac-latm":
		// Count PES frames carrying LOAS sync (0x56E); deep LATM parsing is out of scope.
		frames := 0
		for i := 0; i+1 < len(payload); i++ {
			if payload[i] == 0x56 && payload[i+1]&0xE0 == 0xE0 {
				frames++
				i++
			}
		}
		if frames == 0 {
			frames = 1
		}
		tr.audioSamples += frames
		t.audioFrames += frames
		if tr.info.SampleRate == 0 {
			tr.info.SampleRate = 48000
		}
		t.noteOnce("AAC LATM stream (frame headers counted)")
	default:
		tr.audioSamples++
		t.audioFrames++
	}
	if ps.hasPTS {
		// audio timeline handled from duration/first PTS
	}
}

func (t *TSIncremental) parseADTSPayload(tr *tsTrack, payload []byte) {
	off := 0
	for off < len(payload) {
		// Skip ID3 tag if present.
		if off+10 <= len(payload) && string(payload[off:off+3]) == "ID3" {
			sz := int(payload[off+6]&0x7f)<<21 | int(payload[off+7]&0x7f)<<14 | int(payload[off+8]&0x7f)<<7 | int(payload[off+9]&0x7f)
			next := off + 10 + sz
			if next > len(payload) {
				break
			}
			off = next
			continue
		}
		h, ok := codec.ParseADTS(payload[off:])
		if !ok {
			// Resync: search for 0xFF F? sync.
			found := -1
			for i := off + 1; i+7 <= len(payload); i++ {
				if _, ok := codec.ParseADTS(payload[i:]); ok {
					found = i
					break
				}
			}
			t.adtsErrors++
			if found < 0 {
				break
			}
			off = found
			continue
		}
		if off+h.FrameLength > len(payload) {
			// PES payload truncated or ADTS frame spans PES packets (rare).
			t.adtsErrors++
			break
		}
		t.adtsFrames++
		tr.audioSamples++
		tr.info.SampleRate = h.SampleRate
		tr.info.Channels = h.Channels
		tr.info.Family = "aac"
		tr.info.Codec = codec.AACCodecString(h.ObjectType)
		tr.info.Profile = codec.AACProfileName(h.ObjectType)
		tr.audioDurTicks += float64(h.Samples)
		tr.audioRate = h.SampleRate
		off += h.FrameLength
	}
	t.audioFrames = t.adtsFrames
}

func (t *TSIncremental) parseMP3Payload(tr *tsTrack, payload []byte) {
	off := 0
	for off+4 <= len(payload) {
		if off+10 <= len(payload) && string(payload[off:off+3]) == "ID3" {
			sz := int(payload[off+6]&0x7f)<<21 | int(payload[off+7]&0x7f)<<14 | int(payload[off+8]&0x7f)<<7 | int(payload[off+9]&0x7f)
			next := off + 10 + sz
			if next > len(payload) {
				break
			}
			off = next
			continue
		}
		h, ok := codec.ParseMP3Header(payload[off:])
		if !ok {
			found := -1
			for i := off + 1; i+4 <= len(payload); i++ {
				if _, ok := codec.ParseMP3Header(payload[i:]); ok {
					found = i
					break
				}
			}
			if found < 0 {
				break
			}
			off = found
			continue
		}
		if off+h.FrameLength > len(payload) {
			break
		}
		t.mp3Frames++
		tr.audioSamples++
		tr.info.SampleRate = h.SampleRate
		tr.info.Channels = h.Channels
		tr.info.BitrateKbps = h.BitrateKbps
		tr.audioDurTicks += float64(h.Samples)
		tr.audioRate = h.SampleRate
		off += h.FrameLength
	}
	t.audioFrames = t.adtsFrames + t.mp3Frames + t.ac3Frames
}

func (t *TSIncremental) parseAC3Payload(tr *tsTrack, payload []byte) {
	off := 0
	for off+7 <= len(payload) {
		h, ok := codec.ParseAC3(payload[off:])
		if !ok || h.FrameSize <= 0 {
			found := -1
			for i := off + 1; i+7 <= len(payload); i++ {
				if payload[i] == 0x0B && payload[i+1] == 0x77 {
					if _, ok := codec.ParseAC3(payload[i:]); ok {
						found = i
						break
					}
				}
			}
			t.ac3Errors++
			if found < 0 {
				break
			}
			off = found
			continue
		}
		if off+h.FrameSize > len(payload) {
			break
		}
		t.ac3Frames++
		tr.audioSamples++
		tr.info.SampleRate = h.SampleRate
		tr.info.Channels = h.Channels
		if h.Enhanced {
			tr.info.Family, tr.info.Codec, tr.info.Profile = "eac3", "ec-3", "Dolby Digital Plus"
		} else if tr.info.Family == "" || tr.info.Family == "ac3" {
			tr.info.Family, tr.info.Codec, tr.info.Profile = "ac3", "ac-3", "Dolby Digital"
		}
		tr.info.BitrateKbps = h.BitrateKbps
		tr.audioDurTicks += float64(h.Samples)
		tr.audioRate = h.SampleRate
		off += h.FrameSize
	}
	t.audioFrames = t.adtsFrames + t.mp3Frames + t.ac3Frames
}

// keyDTSAll is embedded via this helper field; Go requires it in the struct.
// (Added below via struct definition edit.)

// Progress returns live analysis counters.
func (t *TSIncremental) Progress() Progress {
	return Progress{Samples: t.videoSamples + t.audioFrames, Keyframes: t.keyframes, BFrames: t.bframes, AudioFrames: t.audioFrames, Frames: t.videoSamples}
}

// Finish finalises the MPEG-TS analysis into res.
func (t *TSIncremental) Finish(res *model.SegmentResult) {
	// Flush active PES for every track.
	for _, pid := range t.trackOrder {
		tr := t.tracks[pid]
		if tr.pes.active {
			t.finishPES(tr)
		}
		if tr.kind == "video" && tr.vframe.active {
			t.finalizeVideoFrame(tr, tr.vframe)
			tr.vframe.active = false
		}
	}
	if len(t.buf) > 0 {
		if len(t.buf) >= tsPacketSize {
			t.truncatedPackets++
		}
		t.warnOnce(fmt.Sprintf("trailing %d incomplete TS bytes", len(t.buf)))
	}
	res.Container = "MPEG-TS"
	res.Mime = "video/mp2t"
	res.TSPackets = t.pktCount
	res.PATSeen = t.patSeen
	res.PMTSeen = t.pmtSeen
	res.ContinuityErrors = t.ccErrors
	res.PCRCount = t.pcrCount
	res.PESCount = t.pesCount
	res.SyncLossBytes = t.syncLoss
	res.SCTEEvents = t.scteEvents
	res.CCDetected = t.ccDetected
	res.LCEVC = t.lcevc
	res.DecryptedSamples = t.sampleDecrypted
	res.ADTSFrames = t.adtsFrames
	res.ADTSErrors = t.adtsErrors
	res.AudioFrameErrors = t.ac3Errors
	res.VideoSamples = t.videoSamples
	res.AudioSamples = t.adtsFrames + t.mp3Frames + t.ac3Frames
	res.AudioFrames = res.AudioSamples
	res.SubtitleSamples = t.subtitleFrames
	res.SampleCount = t.videoSamples + res.AudioSamples + t.subtitleFrames
	res.Keyframes = t.keyframes
	res.KeyframeFirst = t.keyframeFirst
	res.HasIDR = t.hasIDR
	res.HasCRA = t.hasCRA
	if t.idrFrames > 0 {
		res.IDRFrames = t.idrFrames
	} else if t.hasIDR {
		res.IDRFrames = t.keyframes
	}
	if t.hasCRA {
		res.CRAFrames = 1
	}
	res.BFrames = t.bframes
	res.HasBFrames = t.bframes > 0
	res.PFrames = t.pframes
	res.IFrames = t.iframes
	res.Brand = ""

	// Tracks and timing.
	var videoTrack, primaryAudio *tsTrack
	for _, pid := range t.trackOrder {
		tr := t.tracks[pid]
		cp := tr.info
		if cp.TrackID == 0 {
			cp.TrackID = uint32(pid)
		}
		if cp.PID == 0 {
			cp.PID = pid
		}
		if cp.StreamType == 0 {
			cp.StreamType = tr.streamTyp
		}
		if t.lcevc && cp.Kind == "video" {
			cp.LCEVC = true
		}
		res.Tracks = append(res.Tracks, cp)
		if tr.kind == "video" && videoTrack == nil && (tr.frameNo > 0 || tr.info.Codec != "") {
			videoTrack = tr
		}
		if tr.kind == "audio" && primaryAudio == nil && tr.audioSamples > 0 {
			primaryAudio = tr
		}
	}
	if videoTrack != nil {
		vt := &videoTrack.info
		if vt.Family == "" {
			vt.Family = videoTrack.info.Family
		}
		// Ensure codec string is complete for H264/HEVC even when SPS missing.
		if vt.Codec == "avc1" && vt.Family == "h264" {
			vt.Codec = "avc1"
		}
		// FPS from measured DTS span if enough frames, else SPS.
		n := videoTrack.frameNo
		ts := 90000.0
		fpsMeasured := 0.0
		if n >= 2 && t.videoDTSet {
			span := float64(t.lastVideoDTS - t.firstVideoDTS)
			if span > 0 {
				avg := span / float64(n-1)
				if avg > 0 {
					fpsMeasured = ts / avg
				}
				dur := (span + avg) / ts
				res.MediaDuration = round3(dur)
				res.TimelineStart = float64(t.firstVideoDTS) / ts
				res.TimelineEnd = float64(t.lastVideoDTS)/ts + avg/ts
			}
		}
		res.FPSMethod = ""
		if fpsMeasured >= 1 && fpsMeasured <= 240 {
			res.FPS = round2(fpsMeasured)
			res.FPSMethod = "dts"
		} else if videoTrack.spsFPS > 0 {
			res.FPS = round2(videoTrack.spsFPS)
			res.FPSMethod = "sps"
		} else if vt.FPS > 0 {
			res.FPS = round2(vt.FPS)
			res.FPSMethod = "sps"
		}
		if res.FPS > 0 && videoTrack.spsFPS > 0 {
			// Prefer signalled FPS when it agrees closely; DTS-derived FPS can
			// jitter at segment edges.
			if math.Abs(res.FPS-videoTrack.spsFPS) <= videoTrack.spsFPS*0.02 {
				res.FPS = round2(videoTrack.spsFPS)
				res.FPSMethod = "sps+dts"
			}
		}
		if res.MediaDuration == 0 && res.FPS > 0 && n > 0 {
			res.MediaDuration = round3(float64(n) / res.FPS)
		}
		if videoTrack.ptsSet {
			res.PTSStart = float64(videoTrack.firstPTS) / ts
			res.PTSEnd = float64(videoTrack.lastPTS) / ts
		}
		if videoTrack.dtsSet {
			res.DTSStart = float64(videoTrack.firstDTS) / ts
			res.DTSEnd = float64(videoTrack.lastDTS) / ts
		}
		if res.TimelineStart == 0 && videoTrack.dtsSet {
			res.TimelineStart = float64(videoTrack.firstDTS) / ts
			res.TimelineEnd = float64(videoTrack.lastDTS)/ts + 1.0/math.Max(res.FPS, 1)
		}
		// Keyframe interval from DTS.
		if len(t.keyDTSAll) >= 2 {
			maxI, sum := 0.0, 0.0
			cnt := 0
			for i := 1; i < len(t.keyDTSAll); i++ {
				d := float64(t.keyDTSAll[i]-t.keyDTSAll[i-1]) / ts
				if d < 0 {
					continue
				}
				if d > maxI {
					maxI = d
				}
				sum += d
				cnt++
			}
			if cnt > 0 {
				res.KFIntervalMax = round3(maxI)
				res.KFIntervalAvg = round3(sum / float64(cnt))
			}
		}
		if vt.Family == "h264" || vt.Family == "hevc" {
			// already set by SPS
		}
	}
	if primaryAudio != nil {
		at := &primaryAudio.info
		if primaryAudio.audioRate > 0 && primaryAudio.audioDurTicks > 0 {
			ad := primaryAudio.audioDurTicks / float64(primaryAudio.audioRate)
			if res.MediaDuration == 0 {
				res.MediaDuration = round3(ad)
			}
			if res.TimelineStart == 0 && primaryAudio.ptsSet {
				res.TimelineStart = float64(primaryAudio.firstPTS) / 90000.0
				res.TimelineEnd = res.TimelineStart + ad
			}
		}
		if at.SampleRate > 0 && at.Channels > 0 {
			res.Notes = append(res.Notes, fmt.Sprintf("audio: %s %dHz %dch", at.Codec, at.SampleRate, at.Channels))
		}
	}
	if t.pcrCount >= 2 {
		// PCR based duration (27MHz); useful cross-check.
		pcrDur := float64(t.pcrLast-t.pcrFirst) / 27000000.0
		if pcrDur > 0 && res.MediaDuration == 0 {
			res.MediaDuration = round3(pcrDur)
		}
	}
	if t.scrambledPackets > 0 {
		res.Notes = append(res.Notes, fmt.Sprintf("%d scrambled TS packets", t.scrambledPackets))
		res.Encryption = "TS scrambling"
	}
	if t.id3Events > 0 {
		res.Notes = append(res.Notes, fmt.Sprintf("%d timed ID3 metadata PES", t.id3Events))
	}
	if t.discontinuities > 0 {
		res.Notes = append(res.Notes, fmt.Sprintf("%d discontinuity_indicator flags", t.discontinuities))
	}
	if t.raiSeen > 0 {
		res.Notes = append(res.Notes, fmt.Sprintf("%d random_access_indicator flags", t.raiSeen))
	}
	if t.scteEvents > 0 {
		res.Notes = append(res.Notes, fmt.Sprintf("%d SCTE-35 sections", t.scteEvents))
	}
	if res.PCRCount >= 2 {
		res.Notes = append(res.Notes, fmt.Sprintf("PCR span %.3fs", float64(t.pcrLast-t.pcrFirst)/27000000.0))
	}
	if t.adtsErrors > 0 {
		res.Notes = append(res.Notes, fmt.Sprintf("%d ADTS sync/length errors", t.adtsErrors))
	}
	if t.ac3Errors > 0 {
		res.Notes = append(res.Notes, fmt.Sprintf("%d AC-3 sync errors", t.ac3Errors))
	}

	// Validity.
	hasMedia := res.VideoSamples > 0 || res.AudioSamples > 0 || res.SubtitleSamples > 0
	inferredOK := t.iframeOnly && t.inferredMedia
	psiOK := t.patSeen && t.pmtSeen
	res.Valid = t.pktCount > 0 && (psiOK || inferredOK) && hasMedia && t.syncLoss < 188*4 && t.truncatedPackets == 0
	if t.pktCount == 0 {
		t.warnOnce("no TS packets found")
	}
	if !t.patSeen && !inferredOK {
		t.warnOnce("PAT not found")
	}
	if !t.pmtSeen && !inferredOK {
		t.warnOnce("PMT not found")
	}
	if inferredOK && !psiOK {
		t.noteOnce("I-frame byte-range without PAT/PMT; PES video track inferred")
	}
	if !hasMedia {
		t.warnOnce("no audio/video/subtitle samples in TS")
	}
	if t.lcevc {
		res.Notes = append(res.Notes, "LCEVC SEI detected (base layer resolution may differ from enhanced output)")
	}
	if t.sampleDecrypted > 0 {
		res.Notes = append(res.Notes, fmt.Sprintf("%d SAMPLE-AES sample(s) decrypted", t.sampleDecrypted))
	}
	if t.ccErrors > 0 {
		t.warnOnce(fmt.Sprintf("%d continuity counter errors", t.ccErrors))
	}
	if t.badHeaders > 0 {
		t.warnOnce(fmt.Sprintf("%d malformed adaptation/PES headers", t.badHeaders))
	}
	if t.pmtSeen && len(t.trackOrder) == 0 {
		t.warnOnce("PMT has no elementary streams")
	}
	res.Warnings = append(res.Warnings, t.warnings...)
	res.Notes = append(res.Notes, t.notes...)
	if len(t.frames) > 0 {
		res.Frames = append([]model.SampleInfo(nil), t.frames...)
	}
	if !res.Valid && len(res.Warnings) == 0 {
		res.Warnings = append(res.Warnings, "invalid MPEG-TS segment")
	}
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }
