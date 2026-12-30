package media

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/binary"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"liveprobe/internal/codec"
	"liveprobe/internal/model"
)

const (
	maxMoofSize   = 16 << 20
	maxMoovSize   = 32 << 20
	maxOtherBox   = 8 << 20
	maxFrameStore = 240
)

type sampleSubsample struct {
	clear     uint32
	protected uint32
}

type sampleEncryption struct {
	iv         []byte
	subsamples []sampleSubsample
}

type sampleMeta struct {
	trackID    uint32
	size       uint32
	duration   uint32
	flags      uint32
	flagsKnown bool
	cts        int32
	dts        int64
	fileOffset int64
	index      int
	enc        *sampleEncryption
}

func (s sampleMeta) sync() bool { return s.flags&0x00010000 == 0 }

// MP4Incremental parses fMP4/CMAF init and media fragments incrementally.
type MP4Incremental struct {
	init     *MP4Init
	initOwn  bool
	provided *InitData
	brand    string
	brands   []string

	// top-level box reader state
	absPos      int64
	hdr         []byte
	headerStart int64
	inPayload   bool
	inMdat      bool
	mdatUnknown bool
	mdatPos     int64
	mdatRemain  uint64
	mdatStart   int64
	mdatEnd     int64
	boxType     string
	boxStart    int64
	boxSize     int64
	boxHdr      int
	boxRemain   uint64
	boxUnknown  bool
	boxBuf      []byte
	boxOverflow bool
	boxLimit    int

	// pending samples and mdat streaming
	pending      []sampleMeta
	sampleActive bool
	sampleMeta   sampleMeta
	sampleBuf    []byte
	sampleIndex  int

	// findings
	boxCount          int
	topBoxes          []string
	moofs             int
	truns             int
	sidxCount         int
	sidxRefs          int
	sidxBadRefType    int
	sidxNotSAP        int
	sidxBadSAPType    int
	sidxBadSAPDelta   int
	sidxRefID         uint32
	sidxTimescale     uint32
	emsgCount         int
	emsgDetails       []string
	prftCount         int
	prftAgeMs         float64
	nanCount          int
	badBoxes          int
	warnings          []string
	notes             []string
	warned            map[string]bool
	missingInitWarned bool
	mdatBytes         int64
	mdatNoMoof        bool
	keys              map[string][]byte
	decryptedSamples  int
	decryptFailures   int
	decryptMissingKey bool
	decryptSchemeNote bool

	// sample stats
	videoSamples       int
	audioSamples       int
	subtitleSamples    int
	otherSamples       int
	keyframes          int
	idrFrames          int
	craFrames          int
	hasBLA             bool
	bframes            int
	pframes            int
	iframes            int
	hasBFrames         bool
	hasIDR             bool
	hasCRA             bool
	ccDetected         bool
	lcevc              bool
	lcevcTrack         bool
	lcevcNals          int
	lcevcPictures      int
	lcevcKeyframes     int
	lcevcNoEnhancement int
	lcevcEncodedBlocks int
	lcevcEncodedBytes  int
	lcevcParamSets     int
	lcevcConfigErrors  int
	lcevcSampleErrors  int
	audioFrameErrs     int
	audioFrames        int
	videoDurTicks      uint64
	audioDurTicks      uint64
	videoDurCount      int
	audioDurCount      int
	firstVideoSeen     bool
	keyframeFirst      bool
	timelineSet        bool
	videoTimelineSet   bool
	audioTimelineSet   bool
	timelineStart      float64
	timelineEnd        float64
	ptsStart           float64
	ptsEnd             float64
	ptsSet             bool
	dtsStart           float64
	dtsEnd             float64
	videoTimescale     uint32
	audioTimescale     uint32
	keyTimes           []float64
	firstPTS           float64
	lastPTS            float64
	frames             []model.SampleInfo
	videoTrackSeen     map[uint32]bool
	trackSamples       map[uint32]int
	trackDurations     map[uint32]uint64
	trackFirstDTS      map[uint32]float64
	trackEndDTS        map[uint32]float64
	trackPTSMin        map[uint32]float64
	trackPTSMax        map[uint32]float64
	trackSet           map[uint32]bool
	trackEndTicks      map[uint32]int64
	prftWall           time.Time
	prftHas            bool
}

// NewMP4Incremental creates an incremental fMP4 analyser. initData may be nil.
func NewMP4Incremental(initData *InitData) *MP4Incremental {
	m := &MP4Incremental{
		warned:         map[string]bool{},
		trackSamples:   map[uint32]int{},
		trackDurations: map[uint32]uint64{},
		trackFirstDTS:  map[uint32]float64{},
		trackEndDTS:    map[uint32]float64{},
		trackPTSMin:    map[uint32]float64{},
		trackPTSMax:    map[uint32]float64{},
		trackSet:       map[uint32]bool{},
		trackEndTicks:  map[uint32]int64{},
	}
	if initData != nil && initData.MP4 != nil {
		m.init = initData.MP4
		m.provided = initData
		m.brand = initData.Brand
	}
	if initData != nil && len(initData.Keys) > 0 {
		m.keys = make(map[string][]byte, len(initData.Keys))
		for k, v := range initData.Keys {
			nk := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(k), "-", ""))
			m.keys[nk] = v
		}
	}
	return m
}

func (m *MP4Incremental) warnOnce(msg string) {
	if m.warned[msg] {
		return
	}
	m.warned[msg] = true
	m.warnings = append(m.warnings, msg)
}

func (m *MP4Incremental) addTopBox(typ string) {
	m.boxCount++
	// Collapse consecutive duplicates (many mdat/traf boxes) but keep order.
	if n := len(m.topBoxes); n > 0 && m.topBoxes[n-1] == typ {
		return
	}
	if len(m.topBoxes) < 32 {
		m.topBoxes = append(m.topBoxes, typ)
	}
}

// Feed consumes bytes of the MP4 stream.
func (m *MP4Incremental) Feed(p []byte) {
	for len(p) > 0 {
		if m.inMdat {
			n := len(p)
			if !m.mdatUnknown && uint64(n) > m.mdatRemain {
				n = int(m.mdatRemain)
			}
			if n > 0 {
				m.streamSamples(m.mdatPos, p[:n])
				m.mdatPos += int64(n)
				m.absPos += int64(n)
				if !m.mdatUnknown {
					m.mdatRemain -= uint64(n)
				}
				p = p[n:]
			}
			if !m.mdatUnknown && m.mdatRemain == 0 {
				m.endMdat()
			}
			continue
		}
		if !m.inPayload {
			// Read box header.
			need := 8
			if len(m.hdr) == 0 {
				m.headerStart = m.absPos
			}
			if len(m.hdr) >= 8 && binary.BigEndian.Uint32(m.hdr[:4]) == 1 {
				need = 16
			}
			if len(m.hdr) < need {
				take := need - len(m.hdr)
				if take > len(p) {
					take = len(p)
				}
				m.hdr = append(m.hdr, p[:take]...)
				m.absPos += int64(take)
				p = p[take:]
				if len(m.hdr) < need {
					return
				}
			}
			m.parseHeader()
			if m.inMdat || m.inPayload || len(p) == 0 {
				continue
			}
			continue
		}
		// Payload of a regular box.
		n := len(p)
		if !m.boxUnknown && uint64(n) > m.boxRemain {
			n = int(m.boxRemain)
		}
		if !m.boxOverflow && n > 0 {
			if len(m.boxBuf)+n > m.boxLimit {
				m.boxOverflow = true
				m.warnOnce(fmt.Sprintf("box %s exceeds %d KB; skipped", m.boxType, m.boxLimit>>10))
			} else {
				m.boxBuf = append(m.boxBuf, p[:n]...)
			}
		}
		m.absPos += int64(n)
		if !m.boxUnknown {
			m.boxRemain -= uint64(n)
		}
		p = p[n:]
		if !m.boxUnknown && m.boxRemain == 0 {
			m.completeBox()
		}
	}
}

func (m *MP4Incremental) parseHeader() {
	if len(m.hdr) < 8 {
		m.hdr = m.hdr[:0]
		return
	}
	size32 := binary.BigEndian.Uint32(m.hdr[:4])
	typ := string(m.hdr[4:8])
	hdrLen := 8
	var size uint64
	unknown := false
	switch size32 {
	case 0:
		unknown = true
	case 1:
		if len(m.hdr) < 16 {
			return
		}
		size = binary.BigEndian.Uint64(m.hdr[8:16])
		hdrLen = 16
	default:
		size = uint64(size32)
	}
	if size32 == 1 && size < 16 {
		m.badBoxes++
		m.warnOnce("invalid large-size box header")
		m.hdr = m.hdr[:0]
		return
	}
	if size32 != 0 && size < uint64(hdrLen) {
		m.badBoxes++
		m.warnOnce("invalid box size < header")
		m.hdr = m.hdr[:0]
		return
	}
	payload := uint64(0)
	if !unknown {
		payload = size - uint64(hdrLen)
	}
	m.boxType = typ
	m.boxStart = m.headerStart
	m.boxSize = int64(size)
	m.boxHdr = hdrLen
	m.boxRemain = payload
	m.boxUnknown = unknown
	m.boxBuf = m.boxBuf[:0]
	m.boxOverflow = false
	m.hdr = m.hdr[:0]
	m.addTopBox(typ)
	// Reasonable size limits.
	switch typ {
	case "moof":
		m.boxLimit = maxMoofSize
	case "moov":
		m.boxLimit = maxMoovSize
	default:
		m.boxLimit = maxOtherBox
	}
	if typ == "mdat" {
		m.inMdat = true
		m.mdatUnknown = unknown
		m.mdatStart = m.boxStart + int64(hdrLen)
		m.mdatPos = m.mdatStart
		m.mdatRemain = payload
		m.mdatEnd = m.mdatStart
		if unknown {
			m.mdatEnd = math.MaxInt64
		} else {
			m.mdatEnd = m.mdatStart + int64(payload)
		}
		if !unknown && payload == 0 {
			m.endMdat()
		}
		return
	}
	m.inPayload = true
	if !unknown && payload == 0 {
		m.completeBox()
	}
	_ = m.mdatBytes
}

func (m *MP4Incremental) completeBox() {
	m.inPayload = false
	if m.boxOverflow || !m.inPayload && len(m.boxBuf) == 0 && !m.boxUnknown && m.boxRemain == 0 && m.boxType != "free" && m.boxType != "skip" && m.boxType != "mdat" {
		// zero-length boxes are still dispatched (some boxes are headers only)
	}
	if m.boxOverflow {
		m.boxBuf = m.boxBuf[:0]
		m.boxUnknown = false
		return
	}
	wrap := func() Box {
		return Box{Type: m.boxType, Start: m.boxStart, Size: m.boxSize, Hdr: m.boxHdr, Data: m.boxBuf}
	}
	b := wrap()
	switch m.boxType {
	case "ftyp", "styp":
		m.parseBrand(b)
	case "moov":
		if m.init == nil {
			init := &MP4Init{}
			parseInitMoov(b, init)
			m.init = init
			m.initOwn = true
		} else if m.initOwn {
			parseInitMoov(b, m.init)
		}
	case "moof":
		m.parseMoof(b)
	case "sidx":
		m.parseSidx(b)
	case "prft":
		m.parsePrft(b)
	case "emsg":
		m.emsgCount++
		if d := parseEmsgDetails(b); d != "" {
			seen := false
			for _, old := range m.emsgDetails {
				if old == d {
					seen = true
					break
				}
			}
			if !seen {
				m.emsgDetails = append(m.emsgDetails, d)
			}
		}
	case "mfra":
		m.notes = append(m.notes, "mfra box present (random access index)")
	}
	m.boxBuf = m.boxBuf[:0]
	m.boxUnknown = false
}

// parseEmsgDetails extracts schemeIdUri/value from an emsg box payload.
func parseEmsgDetails(b Box) string {
	d := b.Data
	if len(d) < 4 {
		return ""
	}
	version := d[0]
	d = d[4:]
	readCString := func() string {
		for i, c := range d {
			if c == 0 {
				s := string(d[:i])
				d = d[i+1:]
				return s
			}
		}
		return ""
	}
	scheme := readCString()
	value := readCString()
	if scheme == "" {
		return ""
	}
	if version == 0 {
		if len(d) < 16 {
			return scheme
		}
	} else if len(d) < 20 {
		return scheme
	}
	out := scheme
	if value != "" {
		out += "=" + value
	}
	return out
}

func (m *MP4Incremental) parseBrand(b Box) {
	if len(b.Data) < 4 {
		return
	}
	major := strings.TrimRight(string(b.Data[:4]), " \x00")
	if m.brand == "" {
		m.brand = major
	}
	if m.initOwn || m.init == nil {
		// keep parsed init's brands as well
	}
	if len(b.Data) >= 8 {
		for i := 8; i+4 <= len(b.Data); i += 4 {
			br := strings.TrimRight(string(b.Data[i:i+4]), " \x00")
			if br != "" {
				m.brands = appendUnique(m.brands, br)
			}
		}
	}
}

func (m *MP4Incremental) parseMoof(b Box) {
	m.moofs++
	trafBoxes := boxChildren(b, 0)
	for _, traf := range trafBoxes {
		if traf.Type != "traf" {
			continue
		}
		var (
			trackID           uint32
			tfhdFlags         uint32
			baseDataOffset    int64
			hasBaseDataOffset bool
			defaultBaseIsMoof bool
			defDur, defSize   uint32
			defFlags          uint32
			defFlagsSet       bool
			tfdt              int64
			tfdtSet           bool
			trunList          []Box
			sencBox           *Box
		)
		for _, c := range boxChildren(traf, 0) {
			switch c.Type {
			case "tfhd":
				if len(c.Data) < 8 {
					continue
				}
				tfhdFlags = binary.BigEndian.Uint32(c.Data[:4]) & 0x00ffffff
				trackID = binary.BigEndian.Uint32(c.Data[4:8])
				pos := 8
				if tfhdFlags&0x000001 != 0 {
					if pos+8 <= len(c.Data) {
						baseDataOffset = int64(binary.BigEndian.Uint64(c.Data[pos : pos+8]))
						hasBaseDataOffset = true
					}
					pos += 8
				}
				if tfhdFlags&0x000002 != 0 {
					pos += 4
				}
				if tfhdFlags&0x000008 != 0 && pos+4 <= len(c.Data) {
					defDur = binary.BigEndian.Uint32(c.Data[pos : pos+4])
					pos += 4
				}
				if tfhdFlags&0x000010 != 0 && pos+4 <= len(c.Data) {
					defSize = binary.BigEndian.Uint32(c.Data[pos : pos+4])
					pos += 4
				}
				if tfhdFlags&0x000020 != 0 && pos+4 <= len(c.Data) {
					defFlags = binary.BigEndian.Uint32(c.Data[pos : pos+4])
					defFlagsSet = true
					pos += 4
				}
				defaultBaseIsMoof = tfhdFlags&0x020000 != 0
			case "tfdt":
				if len(c.Data) < 8 {
					continue
				}
				ver := c.Data[0]
				if ver == 1 {
					if len(c.Data) >= 12 {
						tfdt = int64(binary.BigEndian.Uint64(c.Data[4:12]))
						tfdtSet = true
					}
				} else {
					tfdt = int64(binary.BigEndian.Uint32(c.Data[4:8]))
					tfdtSet = true
				}
			case "trun":
				trunList = append(trunList, c)
			case "senc":
				cc := c
				sencBox = &cc
			}
		}
		tr := m.init.Track(trackID)
		var encSamples []sampleEncryption
		if sencBox != nil && tr != nil && tr.Encrypted {
			encSamples = parseSencBox(*sencBox, tr.EncIVSize, tr.EncConstIV)
		}
		encIdx := 0
		if tr != nil {
			if !defFlagsSet && tr.DefFlags != 0 {
				defFlags = tr.DefFlags
				defFlagsSet = true
			}
			if defDur == 0 {
				defDur = tr.DefDuration
			}
			if defSize == 0 {
				defSize = tr.DefSize
			}
		}
		base := b.Start
		if hasBaseDataOffset {
			base = baseDataOffset
		} else if !defaultBaseIsMoof {
			base = b.Start
		}
		if !tfdtSet {
			// No tfdt: continue from where the previous fragment of this track
			// ended (if any), otherwise start at zero.
			tfdt = m.trackEndTicks[trackID]
		}
		var dts = tfdt
		nextOffset := b.Start + b.Size
		if hasBaseDataOffset {
			nextOffset = base + b.Size // not typical
		}
		anyDataOffset := false
		for _, tc := range trunList {
			m.truns++
			if len(tc.Data) < 8 {
				continue
			}
			ver := tc.Data[0]
			flags := binary.BigEndian.Uint32(tc.Data[:4]) & 0x00ffffff
			count := int(binary.BigEndian.Uint32(tc.Data[4:8]))
			if count < 0 || count > 1_000_000 {
				m.warnOnce("trun sample count unreasonable")
				continue
			}
			pos := 8
			offsetValid := false
			var dataOffset int64
			if flags&0x000001 != 0 {
				if pos+4 <= len(tc.Data) {
					dataOffset = int64(int32(binary.BigEndian.Uint32(tc.Data[pos : pos+4])))
					offsetValid = true
					anyDataOffset = true
				}
				pos += 4
			}
			var firstFlags uint32
			firstFlagsSet := false
			if flags&0x000004 != 0 {
				if pos+4 <= len(tc.Data) {
					firstFlags = binary.BigEndian.Uint32(tc.Data[pos : pos+4])
					firstFlagsSet = true
				}
				pos += 4
			}
			sampleOffset := nextOffset
			if offsetValid {
				sampleOffset = base + dataOffset
			} else if flags&0x000001 == 0 && !anyDataOffset {
				sampleOffset = nextOffset
			}
			for i := 0; i < count; i++ {
				dur := defDur
				size := defSize
				sflags := defFlags
				flagsKnown := defFlagsSet
				cts := int32(0)
				if flags&0x000100 != 0 {
					if pos+4 > len(tc.Data) {
						m.warnOnce("trun truncated (duration)")
						break
					}
					dur = binary.BigEndian.Uint32(tc.Data[pos : pos+4])
					pos += 4
				}
				if flags&0x000200 != 0 {
					if pos+4 > len(tc.Data) {
						m.warnOnce("trun truncated (size)")
						break
					}
					size = binary.BigEndian.Uint32(tc.Data[pos : pos+4])
					pos += 4
				}
				if flags&0x000400 != 0 {
					if pos+4 > len(tc.Data) {
						m.warnOnce("trun truncated (flags)")
						break
					}
					sflags = binary.BigEndian.Uint32(tc.Data[pos : pos+4])
					flagsKnown = true
					pos += 4
				}
				if flags&0x000800 != 0 {
					if pos+4 > len(tc.Data) {
						m.warnOnce("trun truncated (cts)")
						break
					}
					raw := binary.BigEndian.Uint32(tc.Data[pos : pos+4])
					if ver == 0 {
						cts = int32(raw)
					} else {
						cts = int32(raw)
					}
					pos += 4
				}
				if i == 0 && firstFlagsSet {
					sflags = firstFlags
					flagsKnown = true
				}
				if dur == 0 && defDur == 0 && tr != nil && tr.Kind == "video" {
					m.warnOnce("video sample without duration")
				}
				var enc *sampleEncryption
				if encIdx < len(encSamples) {
					enc = &encSamples[encIdx]
				}
				encIdx++
				meta := sampleMeta{
					trackID:    trackID,
					size:       size,
					duration:   dur,
					flags:      sflags,
					flagsKnown: flagsKnown,
					cts:        cts,
					dts:        dts,
					fileOffset: sampleOffset,
					index:      m.sampleIndex,
					enc:        enc,
				}
				m.sampleIndex++
				if tr != nil {
					m.trackEndDTS[trackID] = float64(dts+int64(dur)) / float64(maxu(tr.Timescale, 1))
				}
				dts += int64(dur)
				sampleOffset += int64(size)
				if size == 0 {
					// No payload: still process metadata (for encrypted/empty).
					m.processSample(meta, nil)
				} else {
					m.pending = append(m.pending, meta)
				}
			}
			nextOffset = sampleOffset
		}
		m.trackEndTicks[trackID] = dts
	}
	sort.SliceStable(m.pending, func(i, j int) bool {
		return m.pending[i].fileOffset < m.pending[j].fileOffset
	})
}

func maxu(a, b uint32) uint32 {
	if a > b {
		return a
	}
	return b
}

func (m *MP4Incremental) streamSamples(windowStart int64, data []byte) {
	pos := windowStart
	windowEnd := windowStart + int64(len(data))
	for pos < windowEnd && len(m.pending) > 0 {
		s := m.pending[0]
		if !m.sampleActive {
			if s.fileOffset < pos {
				m.warnOnce("sample offset before available mdat data")
				m.pending = m.pending[1:]
				continue
			}
			if s.fileOffset >= windowEnd {
				break
			}
			// Skip any gap bytes between pos and sample start.
			pos = s.fileOffset
			m.sampleActive = true
			m.sampleMeta = s
			m.sampleBuf = m.sampleBuf[:0]
		}
		end := m.sampleMeta.fileOffset + int64(m.sampleMeta.size)
		takeTo := end
		if takeTo > windowEnd {
			takeTo = windowEnd
		}
		needFrom := m.sampleMeta.fileOffset + int64(len(m.sampleBuf))
		if pos < needFrom {
			pos = needFrom
		}
		if pos < takeTo {
			m.sampleBuf = append(m.sampleBuf, data[pos-windowStart:takeTo-windowStart]...)
			pos = takeTo
		}
		if int64(len(m.sampleBuf)) >= int64(m.sampleMeta.size) {
			m.processSample(m.sampleMeta, m.sampleBuf)
			m.pending = m.pending[1:]
			m.sampleActive = false
			m.sampleBuf = m.sampleBuf[:0]
			m.sampleMeta = sampleMeta{}
		} else {
			break
		}
	}
}

func (m *MP4Incremental) endMdat() {
	if m.mdatUnknown {
		m.mdatEnd = m.mdatPos
	}
	if m.sampleActive {
		m.warnOnce(fmt.Sprintf("sample truncated at end of mdat (track %d, have %d/%d bytes)", m.sampleMeta.trackID, len(m.sampleBuf), m.sampleMeta.size))
		m.sampleActive = false
		m.sampleBuf = m.sampleBuf[:0]
		m.sampleMeta = sampleMeta{}
		if len(m.pending) > 0 {
			m.pending = m.pending[1:]
		}
	}
	// Any sample expected inside this mdat but not received is missing/truncated.
	for len(m.pending) > 0 && m.pending[0].fileOffset < m.mdatEnd {
		m.warnOnce(fmt.Sprintf("sample data missing/truncated in mdat (track %d at offset %d)", m.pending[0].trackID, m.pending[0].fileOffset))
		m.pending = m.pending[1:]
	}
	if m.moofs == 0 {
		m.mdatNoMoof = true
	}
	m.mdatBytes += m.mdatEnd - m.mdatStart
	m.inMdat = false
	m.mdatUnknown = false
}

func (m *MP4Incremental) trackFor(id uint32) *MP4Track {
	if m.init == nil {
		return nil
	}
	return m.init.ByID[id]
}

func (m *MP4Incremental) processSample(meta sampleMeta, data []byte) {
	tr := m.trackFor(meta.trackID)
	if tr == nil {
		if !m.missingInitWarned {
			m.missingInitWarned = true
			m.warnOnce("fragment track has no matching init/moov (init missing?)")
		}
		m.otherSamples++
		return
	}
	ts := tr.Timescale
	if ts == 0 {
		ts = 1
	}
	dtsSec := float64(meta.dts) / float64(ts)
	durSec := float64(meta.duration) / float64(ts)
	ptsSec := float64(meta.dts+int64(meta.cts)) / float64(ts)
	m.trackSamples[meta.trackID]++
	m.trackDurations[meta.trackID] += uint64(meta.duration)
	if !m.trackSet[meta.trackID] {
		m.trackSet[meta.trackID] = true
		m.trackFirstDTS[meta.trackID] = dtsSec
		m.trackPTSMin[meta.trackID] = ptsSec
		m.trackPTSMax[meta.trackID] = ptsSec
	} else {
		if v, ok := m.trackPTSMin[meta.trackID]; !ok || ptsSec < v {
			m.trackPTSMin[meta.trackID] = ptsSec
		}
		if ptsSec > m.trackPTSMax[meta.trackID] {
			m.trackPTSMax[meta.trackID] = ptsSec
		}
	}
	m.trackEndDTS[meta.trackID] = dtsSec + durSec

	decrypted := false
	if data != nil && tr.Encrypted {
		if plain, ok, reason := m.decryptCENCSample(tr, meta, data); ok {
			data = plain
			decrypted = true
			m.decryptedSamples++
		} else if reason == "missing-key" {
			m.decryptMissingKey = true
		} else if reason != "" {
			m.decryptFailures++
			if reason == "scheme" {
				m.decryptSchemeNote = true
			}
		}
	}

	flagsSync := meta.flagsKnown && meta.sync()
	switch tr.Kind {
	case "video":
		m.videoSamples++
		if m.videoTimescale == 0 {
			m.videoTimescale = ts
		}
		if meta.duration > 0 {
			m.videoDurTicks += uint64(meta.duration)
			m.videoDurCount++
		}
		if !m.firstVideoSeen {
			m.firstVideoSeen = true
			m.keyframeFirst = flagsSync
			m.firstPTS = ptsSec
		}
		// Track-level timeline (DTS is monotonic decode time).
		startT := dtsSec
		endT := dtsSec + durSec
		if m.init != nil && !m.timelineSet {
			// Timeline values are filled per track kind below; video wins.
		}
		m.updateTimeline(tr.Kind, startT, endT, ptsSec)
		// Parse bitstream.
		nalKey := false
		nalParsedVCL := false
		isB := false
		sliceName := ""
		nalSummary := ""
		if data != nil && (!tr.Encrypted || decrypted) {
			switch tr.Family {
			case "h264":
				nalKey, nalParsedVCL, isB, sliceName, nalSummary = m.parseH264Sample(tr, data)
			case "hevc":
				nalKey, nalParsedVCL, isB, sliceName, nalSummary = m.parseHEVCSample(tr, data)
			case "lcevc":
				nalKey, nalParsedVCL, isB, sliceName, nalSummary = m.parseLCEVCSample(tr, data)
			}
		}
		_ = nalParsedVCL
		key := nalKey || flagsSync
		if key {
			m.keyframes++
			m.keyTimes = append(m.keyTimes, dtsSec)
		}
		if isB {
			m.bframes++
			m.hasBFrames = true
		} else if strings.HasPrefix(sliceName, "I") {
			m.iframes++
		} else if strings.HasPrefix(sliceName, "P") {
			m.pframes++
		} else if !key && m.videoSamples > 1 && tr.Family != "h264" && tr.Family != "hevc" {
			m.pframes++
		}
		if m.videoSamples == 1 {
			m.keyframeFirst = key
		}
		if len(m.frames) < maxFrameStore {
			m.frames = append(m.frames, model.SampleInfo{
				Index: meta.index, Offset: meta.fileOffset, Size: int(meta.size), Duration: meta.duration,
				PTS: meta.dts + int64(meta.cts), DTS: meta.dts, Keyframe: key, BFrames: isB, SliceType: sliceName, NALSummary: nalSummary,
			})
		}
		m.lastPTS = ptsSec
	case "audio":
		m.audioSamples++
		m.audioFrames++
		if m.audioTimescale == 0 {
			m.audioTimescale = ts
		}
		if meta.duration > 0 {
			m.audioDurTicks += uint64(meta.duration)
			m.audioDurCount++
		}
		m.updateTimeline("audio", dtsSec, dtsSec+durSec, ptsSec)
		if data != nil {
			if tr.Family == "ac3" || tr.Family == "eac3" {
				if len(data) < 2 || data[0] != 0x0B || data[1] != 0x77 {
					m.audioFrameErrs++
				}
			}
		}
		m.lastPTS = ptsSec
	case "subtitle":
		m.subtitleSamples++
		m.updateTimeline("subtitle", dtsSec, dtsSec+durSec, ptsSec)
	default:
		m.otherSamples++
	}
}

func parseSencBox(b Box, defaultIVSize int, constIV []byte) []sampleEncryption {
	d := b.Data
	if len(d) < 8 {
		return nil
	}
	flags := binary.BigEndian.Uint32(d[:4]) & 0x00ffffff
	count := int(binary.BigEndian.Uint32(d[4:8]))
	if count < 0 || count > 2_000_000 {
		return nil
	}
	out := make([]sampleEncryption, 0, count)
	pos := 8
	for i := 0; i < count; i++ {
		var enc sampleEncryption
		if defaultIVSize > 0 {
			if pos+defaultIVSize > len(d) {
				break
			}
			enc.iv = append([]byte(nil), d[pos:pos+defaultIVSize]...)
			pos += defaultIVSize
		} else if len(constIV) > 0 {
			enc.iv = append([]byte(nil), constIV...)
		}
		if flags&0x02 != 0 {
			if pos+2 > len(d) {
				break
			}
			n := int(binary.BigEndian.Uint16(d[pos : pos+2]))
			pos += 2
			if n < 0 || pos+6*n > len(d) {
				break
			}
			enc.subsamples = make([]sampleSubsample, 0, n)
			for j := 0; j < n; j++ {
				clear := uint32(binary.BigEndian.Uint16(d[pos : pos+2]))
				prot := binary.BigEndian.Uint32(d[pos+2 : pos+6])
				pos += 6
				enc.subsamples = append(enc.subsamples, sampleSubsample{clear: clear, protected: prot})
			}
		}
		out = append(out, enc)
	}
	return out
}

type cbcChain struct {
	block cipher.Block
	iv    [16]byte
}

func (c *cbcChain) reset(iv []byte) {
	c.iv = [16]byte{}
	copy(c.iv[:], iv)
}

func (c *cbcChain) decryptBlock(dst, src []byte) {
	var tmp, ct [16]byte
	copy(ct[:], src)
	c.block.Decrypt(tmp[:], ct[:])
	for i := 0; i < 16; i++ {
		dst[i] = tmp[i] ^ c.iv[i]
	}
	c.iv = ct
}

type cencPattern struct {
	crypt, skip, pos int
}

func (p *cencPattern) enabled() bool { return p != nil && p.crypt > 0 && p.skip > 0 }

func (p *cencPattern) reset() { p.pos = 0 }

func (p *cencPattern) isCryptBlock() bool {
	if !p.enabled() {
		return true
	}
	span := p.crypt + p.skip
	crypt := p.pos%span < p.crypt
	p.pos++
	return crypt
}

func decryptCTRRange(out []byte, stream cipher.Stream, pat *cencPattern) {
	if len(out) == 0 {
		return
	}
	if !pat.enabled() {
		stream.XORKeyStream(out, out)
		return
	}
	n := (len(out) / 16) * 16
	for off := 0; off < n; off += 16 {
		if pat.isCryptBlock() {
			stream.XORKeyStream(out[off:off+16], out[off:off+16])
		}
	}
	// Trailing partial block remains in the clear for pattern modes.
}

func decryptCBCRange(out []byte, chain *cbcChain, pat *cencPattern) {
	if len(out) == 0 {
		return
	}
	n := (len(out) / 16) * 16
	if !pat.enabled() {
		for off := 0; off < n; off += 16 {
			chain.decryptBlock(out[off:off+16], out[off:off+16])
		}
		return
	}
	for off := 0; off < n; off += 16 {
		if pat.isCryptBlock() {
			chain.decryptBlock(out[off:off+16], out[off:off+16])
		}
	}
}

// decryptCENCSample decrypts a Common Encryption sample using the configured
// key. Supported schemes: cenc (AES-CTR), cens (pattern AES-CTR), cbc1
// (AES-CBC) and cbcs (pattern AES-CBC with per-subsample IV reset).
func (m *MP4Incremental) decryptCENCSample(tr *MP4Track, meta sampleMeta, data []byte) ([]byte, bool, string) {
	if !tr.Encrypted || tr.EncKID == "" {
		return nil, false, ""
	}
	scheme := strings.ToLower(strings.TrimSpace(tr.EncScheme))
	if scheme == "" {
		scheme = "cenc"
	}
	switch scheme {
	case "cenc", "cens", "cbc1", "cbcs":
	default:
		return nil, false, "scheme"
	}
	var key []byte
	if m.keys != nil {
		key = m.keys[strings.ToLower(tr.EncKID)]
	}
	if len(key) != 16 && len(key) != 24 && len(key) != 32 {
		return nil, false, "missing-key"
	}
	enc := meta.enc
	if enc == nil {
		if len(tr.EncConstIV) > 0 {
			enc = &sampleEncryption{iv: append([]byte(nil), tr.EncConstIV...)}
		} else {
			return nil, false, "no-senc"
		}
	}
	iv := enc.iv
	if len(iv) == 0 {
		iv = tr.EncConstIV
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, false, "cipher"
	}
	out := make([]byte, len(data))
	copy(out, data)
	pat := &cencPattern{crypt: tr.EncCryptBlock, skip: tr.EncSkipBlock}
	isCTR := scheme == "cenc" || scheme == "cens"
	if isCTR {
		var counter [16]byte
		switch len(iv) {
		case 8:
			copy(counter[:8], iv)
		case 16:
			copy(counter[:], iv)
		default:
			return nil, false, "iv-size"
		}
		stream := cipher.NewCTR(block, counter[:])
		if len(enc.subsamples) == 0 {
			decryptCTRRange(out, stream, pat)
			return out, true, ""
		}
		pos := 0
		for _, sub := range enc.subsamples {
			clear := int(sub.clear)
			prot := int(sub.protected)
			if clear < 0 || prot < 0 || pos+clear+prot > len(out) {
				return nil, false, "subsample-bounds"
			}
			pos += clear
			if prot > 0 {
				decryptCTRRange(out[pos:pos+prot], stream, pat)
			}
			pos += prot
		}
		return out, true, ""
	}
	// AES-CBC modes: cbc1 / cbcs.
	if len(iv) != 16 {
		return nil, false, "iv-size"
	}
	chain := &cbcChain{block: block}
	chain.reset(iv)
	if len(enc.subsamples) == 0 {
		decryptCBCRange(out, chain, pat)
		return out, true, ""
	}
	pos := 0
	resetPerSubsample := scheme == "cbcs"
	for _, sub := range enc.subsamples {
		clear := int(sub.clear)
		prot := int(sub.protected)
		if clear < 0 || prot < 0 || pos+clear+prot > len(out) {
			return nil, false, "subsample-bounds"
		}
		pos += clear
		if resetPerSubsample {
			chain.reset(iv)
			pat.reset()
		}
		if prot > 0 {
			decryptCBCRange(out[pos:pos+prot], chain, pat)
		}
		pos += prot
	}
	return out, true, ""
}

func (m *MP4Incremental) updateTimeline(kind string, startT, endT, pts float64) {
	if kind == "video" {
		if !m.videoTimelineSet {
			// First video sample defines the timeline (overrides audio-only).
			m.videoTimelineSet = true
			m.timelineSet = true
			m.timelineStart, m.timelineEnd = startT, endT
			m.dtsStart, m.dtsEnd = startT, endT
			m.ptsStart, m.ptsEnd = pts, pts
			m.ptsSet = true
			return
		}
	} else {
		if m.videoTimelineSet {
			return
		}
		if !m.audioTimelineSet {
			m.audioTimelineSet = true
			m.timelineSet = true
			m.timelineStart, m.timelineEnd = startT, endT
			m.dtsStart, m.dtsEnd = startT, endT
			m.ptsStart, m.ptsEnd = pts, pts
			m.ptsSet = true
			return
		}
	}
	if startT < m.timelineStart {
		m.timelineStart = startT
	}
	if endT > m.timelineEnd {
		m.timelineEnd = endT
	}
	if startT < m.dtsStart {
		m.dtsStart = startT
	}
	if endT > m.dtsEnd {
		m.dtsEnd = endT
	}
	if pts < m.ptsStart {
		m.ptsStart = pts
	}
	if pts > m.ptsEnd {
		m.ptsEnd = pts
	}
}

func (m *MP4Incremental) parseH264Sample(tr *MP4Track, data []byte) (key, parsedVCL, isB bool, sliceName, summary string) {
	nals := codec.SplitLengthPrefixed(data, tr.LengthSize)
	var parts []string
	for _, nal := range nals {
		if len(nal) == 0 {
			continue
		}
		nt := nal[0] & 0x1f
		switch nt {
		case 5:
			key = true
			parsedVCL = true
			m.idrFrames++
			m.hasIDR = true
			if sliceName == "" {
				_, st, ok := codec.H264SliceInfo(nal)
				if ok {
					sliceName = codec.H264SliceTypeName(st)
					if sliceName == "B" {
						isB = true
					}
				} else {
					sliceName = "I"
				}
			}
			parts = append(parts, "IDR")
		case 1, 2, 3, 4:
			parsedVCL = true
			if sliceName == "" {
				fmb, st, ok := codec.H264SliceInfo(nal)
				if ok {
					sliceName = codec.H264SliceTypeName(st)
					if sliceName == "B" {
						isB = true
					}
					_ = fmb
				}
			}
			if len(parts) < 6 {
				parts = append(parts, fmt.Sprintf("VCL(%d)", nt))
			}
		case 7:
			if len(parts) < 6 {
				parts = append(parts, "SPS")
			}
			if s, ok := codec.ParseH264SPS(nal); ok {
				// Update measured track info if missing.
				if tr.Info.Width == 0 {
					tr.Info.Width, tr.Info.Height = s.Width, s.Height
				}
			}
		case 8:
			if len(parts) < 6 {
				parts = append(parts, "PPS")
			}
		case 6:
			if len(parts) < 6 {
				parts = append(parts, "SEI")
			}
			if codec.H264SEIHasClosedCaptions(nal) {
				m.ccDetected = true
			}
			if codec.H264SEIHasLCEVC(nal) {
				m.lcevc = true
			}
		case 9:
			if len(parts) < 6 {
				parts = append(parts, "AUD")
			}
		default:
			if len(parts) < 6 {
				parts = append(parts, fmt.Sprintf("N%d", nt))
			}
		}
	}
	return key, parsedVCL, isB, sliceName, strings.Join(parts, " ")
}

func (m *MP4Incremental) parseHEVCSample(tr *MP4Track, data []byte) (key, parsedVCL, isB bool, sliceName, summary string) {
	nals := codec.SplitLengthPrefixed(data, tr.LengthSize)
	var parts []string
	for _, nal := range nals {
		if len(nal) < 2 {
			continue
		}
		nt := (nal[0] >> 1) & 0x3f
		if nt < 32 {
			parsedVCL = true
			first, st, ok := codec.HEVCSliceInfo(nal)
			if first && ok {
				switch st {
				case 0:
					isB = true
					sliceName = "B"
				case 1:
					if sliceName == "" {
						sliceName = "P"
					}
				case 2:
					if sliceName == "" {
						sliceName = "I"
					}
				}
			}
			if codec.HEVCIsIRAP(nt) {
				key = true
				if codec.HEVCIsCRA(nt) {
					m.hasCRA = true
					if first {
						m.craFrames++
					}
				} else if codec.HEVCIsIDR(nt) {
					m.hasIDR = true
					if first {
						m.idrFrames++
					}
				} else if nt >= 16 && nt <= 18 {
					m.hasIDR = true
					if first {
						m.idrFrames++
					}
				} else if first {
					m.craFrames++
				}
			}
			if len(parts) < 6 {
				switch {
				case nt >= 16 && nt <= 23:
					parts = append(parts, fmt.Sprintf("IRAP(%d)", nt))
				default:
					parts = append(parts, fmt.Sprintf("VCL(%d)", nt))
				}
			}
		} else {
			switch nt {
			case 32:
				if len(parts) < 6 {
					parts = append(parts, "VPS")
				}
			case 33:
				if len(parts) < 6 {
					parts = append(parts, "SPS")
				}
			case 34:
				if len(parts) < 6 {
					parts = append(parts, "PPS")
				}
			case 39, 40:
				if len(parts) < 6 {
					parts = append(parts, "SEI")
				}
				if codec.HEVCSEIHasLCEVC(nal) {
					m.lcevc = true
				}
			case 35:
				if len(parts) < 6 {
					parts = append(parts, "AUD")
				}
			default:
				if len(parts) < 6 {
					parts = append(parts, fmt.Sprintf("N%d", nt))
				}
			}
		}
	}
	return key, parsedVCL, isB, sliceName, strings.Join(parts, " ")
}

func (m *MP4Incremental) parseSidx(b Box) {
	info, ok := ParseSidxBox(b.Data)
	if !ok {
		m.warnOnce("invalid sidx box")
		return
	}
	m.sidxCount++
	if m.sidxRefID == 0 {
		m.sidxRefID = info.ReferenceID
	}
	if m.sidxTimescale == 0 {
		m.sidxTimescale = info.Timescale
	}
	m.sidxRefs += len(info.References)
	for _, ref := range info.References {
		if ref.Type != 0 {
			m.sidxBadRefType++
		}
		if !ref.StartsWithSAP {
			m.sidxNotSAP++
		}
		if ref.SAPType != 1 && ref.SAPType != 2 {
			m.sidxBadSAPType++
		}
		if ref.SAPDelta != 0 {
			m.sidxBadSAPDelta++
		}
	}
}

func (m *MP4Incremental) parsePrft(b Box) {
	if len(b.Data) < 20 {
		return
	}
	ver := b.Data[0]
	refTrack := binary.BigEndian.Uint32(b.Data[4:8])
	ntpSec := binary.BigEndian.Uint32(b.Data[8:12])
	ntpFrac := binary.BigEndian.Uint32(b.Data[12:16])
	var mediaTime int64
	if ver == 1 {
		if len(b.Data) < 28 {
			return
		}
		mediaTime = int64(binary.BigEndian.Uint64(b.Data[16:24]))
	} else {
		mediaTime = int64(binary.BigEndian.Uint32(b.Data[16:20]))
	}
	// NTP epoch (1900) to Unix epoch.
	sec := int64(ntpSec) - 2208988800
	nsec := int64(float64(ntpFrac) / 4294967296.0 * 1e9)
	wall := time.Unix(sec, nsec)
	ts := uint32(90000)
	if tr := m.trackFor(refTrack); tr != nil && tr.Timescale > 0 {
		ts = tr.Timescale
	}
	// Wall-clock moment mapped to the PRFT media time.
	wallAtMedia := wall.Add(time.Duration(float64(mediaTime) / float64(ts) * float64(time.Second)))
	// Estimate content age at the PRFT point (wall now - mapped wall time),
	// delayed by latency between the PRFT point and segment receipt.
	// Done at Finish using stored fields.
	m.prftWall = wallAtMedia
	m.prftHas = true
	m.prftCount++
}

// SidxReference is one sidx subsegment reference.
type SidxReference struct {
	Type          uint8
	Size          uint32
	Duration      uint32
	StartsWithSAP bool
	SAPType       uint8
	SAPDelta      uint32
}

// SidxInfo holds parsed sidx information.
type SidxInfo struct {
	Version     uint8
	ReferenceID uint32
	Timescale   uint32
	EarliestPTS uint64
	FirstOffset uint64
	References  []SidxReference
}

// ParseSidxBox parses a sidx box payload.
func ParseSidxBox(data []byte) (*SidxInfo, bool) {
	if len(data) < 12 {
		return nil, false
	}
	s := &SidxInfo{Version: data[0]}
	b := data[4:]
	if len(b) < 8 {
		return nil, false
	}
	s.ReferenceID = binary.BigEndian.Uint32(b[0:4])
	s.Timescale = binary.BigEndian.Uint32(b[4:8])
	pos := 8
	if s.Version == 0 {
		if len(b) < pos+8 {
			return nil, false
		}
		s.EarliestPTS = uint64(binary.BigEndian.Uint32(b[pos : pos+4]))
		s.FirstOffset = uint64(binary.BigEndian.Uint32(b[pos+4 : pos+8]))
		pos += 8
	} else {
		if len(b) < pos+16 {
			return nil, false
		}
		s.EarliestPTS = binary.BigEndian.Uint64(b[pos : pos+8])
		s.FirstOffset = binary.BigEndian.Uint64(b[pos+8 : pos+16])
		pos += 16
	}
	if len(b) < pos+4 {
		return nil, false
	}
	pos += 2 // reserved
	count := int(binary.BigEndian.Uint16(b[pos : pos+2]))
	pos += 2
	if count > 100000 {
		return nil, false
	}
	for i := 0; i < count; i++ {
		if pos+12 > len(b) {
			break
		}
		w0 := binary.BigEndian.Uint32(b[pos : pos+4])
		dur := binary.BigEndian.Uint32(b[pos+4 : pos+8])
		w2 := binary.BigEndian.Uint32(b[pos+8 : pos+12])
		pos += 12
		ref := SidxReference{
			Type:          uint8(w0 >> 31),
			Size:          w0 & 0x7fffffff,
			Duration:      dur,
			StartsWithSAP: (w2>>31)&1 == 1,
			SAPType:       uint8((w2 >> 28) & 7),
			SAPDelta:      w2 & 0x0fffffff,
		}
		s.References = append(s.References, ref)
	}
	return s, true
}

// ParseInitFile parses an fMP4/CMAF initialisation file for DASH/HLS.
func ParseInitFile(data []byte) *InitData {
	if len(data) >= 4 && binary.BigEndian.Uint32(data[:4]) == ebmlIDHeader {
		return ParseWebMInitFile(data)
	}
	return parseInitTopLevel(data)
}

// Progress returns live counters.
func (m *MP4Incremental) Progress() Progress {
	return Progress{Samples: m.videoSamples + m.audioSamples + m.subtitleSamples, Keyframes: m.keyframes, BFrames: m.bframes, AudioFrames: m.audioSamples, Frames: m.videoSamples}
}

type trackAccum struct {
	info                              model.Track
	tr                                *MP4Track
	frames, durTicks, durCount        int
	firstDTS, lastDTS, ptsMin, ptsMax float64
	dtsSet                            bool
}

// Finish writes the analysis into res.
func (m *MP4Incremental) Finish(res *model.SegmentResult) {
	// Trailing unknown-size boxes or incomplete header.
	if m.inPayload {
		if m.boxUnknown && len(m.boxBuf) > 0 && !m.boxOverflow {
			if m.boxType == "moov" {
				m.completeBox()
			} else if m.boxType == "moof" && len(m.boxBuf) > 0 {
				m.completeBox()
			} else {
				m.warnOnce(fmt.Sprintf("truncated box %s (%d bytes buffered)", m.boxType, len(m.boxBuf)))
				m.badBoxes++
			}
		} else if !m.boxUnknown && m.boxRemain > 0 {
			m.warnOnce(fmt.Sprintf("truncated box %s (%d payload bytes missing)", m.boxType, m.boxRemain))
			m.badBoxes++
		}
		m.inPayload = false
		m.boxBuf = m.boxBuf[:0]
	}
	if m.inMdat {
		if m.mdatUnknown {
			m.endMdat()
		} else {
			m.warnOnce(fmt.Sprintf("truncated mdat (%d bytes missing)", m.mdatRemain))
			m.badBoxes++
			m.endMdat()
		}
	}
	if len(m.hdr) > 0 {
		m.warnOnce(fmt.Sprintf("trailing %d bytes after last box", len(m.hdr)))
		m.badBoxes++
	}
	if m.sampleActive {
		m.warnOnce("trailing incomplete sample at end of stream")
		m.sampleActive = false
		m.sampleBuf = m.sampleBuf[:0]
	}
	if m.hdr == nil && m.init == nil {
		m.warnOnce("no moov/init found")
	}
	// Build result.
	res.Container = "fMP4"
	if m.init != nil {
		if m.moofs > 0 {
			if m.init.HasMoov && m.mdatBytes >= 0 {
				// init+media combined, still fMP4
			}
		}
	}
	res.Mime = "video/mp4"
	brand := m.brand
	if brand == "" && m.init != nil {
		brand = m.init.MajorBrand
	}
	res.Brand = brand
	res.Brands = append([]string(nil), m.brands...)
	res.BoxCount = m.boxCount
	res.TopBoxes = strings.Join(m.topBoxes, " ")
	res.Moofs = m.moofs
	res.Fragments = m.moofs
	res.Truns = m.truns
	res.SidxCount = m.sidxCount
	res.SidxRefs = m.sidxRefs
	res.SidxBadRefType = m.sidxBadRefType
	res.SidxNotSAP = m.sidxNotSAP
	res.SidxBadSAPType = m.sidxBadSAPType
	res.SidxBadSAPDelta = m.sidxBadSAPDelta
	res.SidxRefID = m.sidxRefID
	res.SidxTimescale = m.sidxTimescale
	res.EmsgCount = m.emsgCount
	res.PRFTCount = m.prftCount
	res.PRFTCount = m.prftCount
	res.HasBFrames = m.hasBFrames
	res.HasIDR = m.hasIDR
	res.HasCRA = m.hasCRA
	res.CCDetected = m.ccDetected
	res.LCEVC = m.lcevc
	res.LCEVCNALs = m.lcevcNals
	res.LCEVCPictures = m.lcevcPictures
	res.LCEVCKeyframes = m.lcevcKeyframes
	res.LCEVCNoEnhancement = m.lcevcNoEnhancement
	res.LCEVCEncodedBlocks = m.lcevcEncodedBlocks
	res.LCEVCEncodedBytes = m.lcevcEncodedBytes
	res.LCEVCParamSets = m.lcevcParamSets
	res.LCEVCConfigErrors = m.lcevcConfigErrors
	res.LCEVCSampleErrors = m.lcevcSampleErrors
	res.DecryptedSamples = m.decryptedSamples
	res.VideoSamples = m.videoSamples
	res.AudioSamples = m.audioSamples
	res.AudioFrames = m.audioSamples
	res.SubtitleSamples = m.subtitleSamples
	res.SampleCount = m.videoSamples + m.audioSamples + m.subtitleSamples + m.otherSamples
	res.Keyframes = m.keyframes
	res.IDRFrames = m.idrFrames
	res.CRAFrames = m.craFrames
	res.HasIDR = m.idrFrames > 0 || m.hasIDR
	res.HasCRA = m.craFrames > 0 || m.hasCRA
	res.BFrames = m.bframes
	res.PFrames = m.pframes
	res.IFrames = m.iframes
	if m.firstVideoSeen {
		res.KeyframeFirst = m.keyframeFirst
	}
	res.HasBFrames = m.hasBFrames
	// Keyframe intervals.
	if len(m.keyTimes) >= 2 {
		maxInt, sum := 0.0, 0.0
		for i := 1; i < len(m.keyTimes); i++ {
			d := m.keyTimes[i] - m.keyTimes[i-1]
			if d < 0 {
				continue
			}
			if d > maxInt {
				maxInt = d
			}
			sum += d
		}
		res.KFIntervalMax = round3(maxInt)
		res.KFIntervalAvg = round3(sum / float64(len(m.keyTimes)-1))
	}
	// FPS.
	if m.videoSamples > 0 {
		ts := float64(maxu(m.videoTimescale, 1))
		if m.videoDurCount > 0 && m.videoDurTicks > 0 {
			dur := float64(m.videoDurTicks) / ts
			res.FPS = round3(float64(m.videoSamples) / dur)
			res.FPSMethod = "trun"
		} else if m.timelineSet && m.timelineEnd > m.timelineStart {
			res.FPS = round3(float64(m.videoSamples) / (m.timelineEnd - m.timelineStart))
			res.FPSMethod = "tfdt"
		}
	}
	// Durations/timeline.
	if m.videoSamples > 0 {
		if m.videoDurCount > 0 && m.videoDurTicks > 0 {
			res.MediaDuration = round3(float64(m.videoDurTicks) / float64(maxu(m.videoTimescale, 1)))
		} else if m.timelineEnd > m.timelineStart {
			res.MediaDuration = round3(m.timelineEnd - m.timelineStart)
		}
		res.TimelineStart = m.timelineStart
		res.TimelineEnd = m.timelineEnd
		res.DTSStart = m.dtsStart
		res.DTSEnd = m.dtsEnd
		res.PTSStart = m.ptsStart
		res.PTSEnd = m.ptsEnd
	} else if m.audioSamples > 0 {
		if m.audioDurCount > 0 && m.audioDurTicks > 0 {
			res.MediaDuration = round3(float64(m.audioDurTicks) / float64(maxu(m.audioTimescale, 1)))
		}
		if m.timelineSet {
			res.TimelineStart = m.timelineStart
			res.TimelineEnd = m.timelineEnd
			res.DTSStart = m.dtsStart
			res.DTSEnd = m.dtsEnd
			res.PTSStart = m.ptsStart
			res.PTSEnd = m.ptsEnd
		}
	}
	// Tracks: use init tracks, fill measured FPS where missing.
	if m.init != nil {
		for _, t := range m.init.Tracks {
			cp := t
			if cp.Kind == "video" && cp.FPS == 0 && res.FPS > 0 {
				cp.FPS = res.FPS
			}
			if cp.Kind == "video" && (m.lcevc || m.lcevcTrack) {
				cp.LCEVC = true
			}
			if cp.Timescale == 0 {
				if tr := m.init.ByID[cp.TrackID]; tr != nil {
					cp.Timescale = tr.Timescale
				}
			}
			res.Tracks = append(res.Tracks, cp)
		}
	}
	if m.audioSamples > 0 && m.audioFrameErrs > 0 {
		res.AudioFrameErrors = m.audioFrameErrs
		m.warnOnce(fmt.Sprintf("%d audio frames failed sync validation", m.audioFrameErrs))
	}
	if m.moofs > 0 && m.videoSamples == 0 && m.audioSamples == 0 && m.subtitleSamples == 0 && m.otherSamples == 0 {
		m.warnOnce("moof without samples (empty fragment)")
	}
	if m.moofs == 0 && m.mdatNoMoof {
		// mdat without moof is only valid for init-style payloads (rare).
		m.warnOnce("mdat present without moof")
	}
	// PRFT age.
	if m.prftHas {
		age := time.Since(m.prftWall)
		if age > 0 && age < 24*time.Hour {
			res.PRFTAgeMs = round1(float64(age.Microseconds()) / 1000.0)
		} else if age >= 24*time.Hour {
			// VOD / archive content: report only if less than 30 days old.
			if age < 30*24*time.Hour {
				res.PRFTAgeMs = round1(float64(age.Microseconds()) / 1000.0)
			}
		}
	}
	if m.lcevc {
		res.Notes = append(res.Notes, "LCEVC SEI detected (base layer resolution may differ from enhanced output)")
	}
	if m.lcevcTrack || m.lcevcPictures > 0 || m.lcevcNals > 0 {
		res.Notes = append(res.Notes, fmt.Sprintf("LCEVC enhancement layer: %d picture(s), %d IDR, %d encoded block(s), %d bytes, %d no-enhancement picture(s)",
			m.lcevcPictures, m.lcevcKeyframes, m.lcevcEncodedBlocks, m.lcevcEncodedBytes, m.lcevcNoEnhancement))
	}
	if m.decryptedSamples > 0 {
		res.Notes = append(res.Notes, fmt.Sprintf("%d encrypted sample(s) decrypted (CENC/ClearKey)", m.decryptedSamples))
	} else if m.decryptMissingKey && len(m.keys) == 0 {
		res.Notes = append(res.Notes, "CENC encrypted samples not decrypted (no key available)")
	} else if m.decryptSchemeNote {
		res.Notes = append(res.Notes, "CENC scheme not decrypted (unsupported scheme or IV size)")
	} else if m.decryptFailures > 0 {
		res.Notes = append(res.Notes, fmt.Sprintf("%d encrypted sample(s) failed CENC decryption", m.decryptFailures))
	}
	if m.emsgCount > 0 {
		desc := fmt.Sprintf("%d emsg box(es)", m.emsgCount)
		if len(m.emsgDetails) > 0 {
			desc += ": " + strings.Join(m.emsgDetails, ", ")
		}
		res.Notes = append(res.Notes, desc)
	}
	res.Warnings = append(res.Warnings, m.warnings...)
	res.Notes = append(res.Notes, m.notes...)
	if len(m.frames) > 0 {
		res.Frames = append([]model.SampleInfo(nil), m.frames...)
	}
	res.Valid = m.determineValid()
	if !res.Valid && len(m.warnings) == 0 {
		res.Warnings = append(res.Warnings, "no valid fragment or init boxes found")
	}
	// Mime based on tracks.
	for _, t := range res.Tracks {
		if t.Kind == "video" {
			res.Mime = "video/mp4"
			break
		}
		if t.Kind == "audio" && res.Mime == "video/mp4" {
			// keep video
		} else if t.Kind == "audio" {
			res.Mime = "audio/mp4"
		}
	}
	_ = strconv.Itoa
}

func (m *MP4Incremental) determineValid() bool {
	if m.badBoxes > 0 && m.moofs == 0 && (m.init == nil || !m.init.HasMoov) {
		return false
	}
	if m.init != nil && m.init.HasMoov && len(m.init.Tracks) > 0 && m.moofs > 0 {
		return true
	}
	if m.init != nil && m.init.HasMoov && len(m.init.Tracks) > 0 && m.boxCount > 0 && m.moofs == 0 {
		// init file
		return true
	}
	if m.moofs > 0 && (m.videoSamples+m.audioSamples+m.subtitleSamples+m.otherSamples) > 0 {
		return true
	}
	return false
}

func round1(v float64) float64 { return math.Round(v*10) / 10 }
func round3(v float64) float64 { return math.Round(v*1000) / 1000 }
