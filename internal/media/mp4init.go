package media

import (
	"encoding/binary"
	"fmt"
	"strconv"
	"strings"

	"liveprobe/internal/codec"
	"liveprobe/internal/model"
)

// Box is a parsed ISO BMFF box. Data excludes the box header.
type Box struct {
	Type  string
	Start int64 // absolute position of box header
	Size  int64 // total size including header
	Hdr   int   // header length (8 or 16)
	Data  []byte
}

// ReadBoxes parses the direct child boxes in data. base is the absolute file
// offset of data[0]'s preceding header start (used for Start offsets).
func ReadBoxes(data []byte, base int64) []Box {
	var boxes []Box
	pos := 0
	for pos+8 <= len(data) {
		size32 := binary.BigEndian.Uint32(data[pos : pos+4])
		typ := string(data[pos+4 : pos+8])
		hdr := 8
		var size uint64 = uint64(size32)
		if size32 == 1 {
			if pos+16 > len(data) {
				break
			}
			size = binary.BigEndian.Uint64(data[pos+8 : pos+16])
			hdr = 16
		} else if size32 == 0 {
			size = uint64(len(data) - pos)
		}
		if size < uint64(hdr) || pos+int(size) > len(data) {
			break
		}
		boxes = append(boxes, Box{
			Type:  typ,
			Start: base + int64(pos),
			Size:  int64(size),
			Hdr:   hdr,
			Data:  data[pos+hdr : pos+int(size)],
		})
		pos += int(size)
	}
	return boxes
}

func boxChildren(b Box, skip int) []Box {
	if skip >= len(b.Data) {
		return nil
	}
	return ReadBoxes(b.Data[skip:], b.Start+int64(b.Hdr+skip))
}

// MP4Init is the parsed initialisation information from moov (and mvex).
type MP4Init struct {
	Tracks         []model.Track
	mp4Tracks      []*MP4Track
	ByID           map[uint32]*MP4Track
	MajorBrand     string
	Brands         []string
	PSSH           []string
	DRM            []string
	MovieTimescale uint32
	MovieDuration  uint64
	HasMoov        bool
}

// TrackEncryption describes one track's CENC metadata.
type TrackEncryption struct {
	TrackID     uint32 `json:"track_id"`
	Scheme      string `json:"scheme,omitempty"`
	KID         string `json:"kid,omitempty"`
	IVSize      int    `json:"iv_size,omitempty"`
	Protected   bool   `json:"protected,omitempty"`
	CryptBlocks int    `json:"crypt_blocks,omitempty"`
	SkipBlocks  int    `json:"skip_blocks,omitempty"`
}

// Encryption returns the CENC metadata of all encrypted tracks.
func (m *MP4Init) Encryption() []TrackEncryption {
	if m == nil {
		return nil
	}
	var out []TrackEncryption
	for _, t := range m.mp4Tracks {
		if t == nil {
			continue
		}
		if t.Encrypted || t.EncKID != "" || t.EncTenc {
			out = append(out, TrackEncryption{
				TrackID: t.ID, Scheme: t.EncScheme, KID: t.EncKID, IVSize: t.EncIVSize,
				Protected: t.EncTenc, CryptBlocks: t.EncCryptBlock, SkipBlocks: t.EncSkipBlock,
			})
		}
	}
	return out
}

// KeyIDs returns unique lowercase hex KIDs referenced by encrypted tracks.
func (m *MP4Init) KeyIDs() []string {
	if m == nil {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, t := range m.mp4Tracks {
		if t != nil && t.EncKID != "" && !seen[t.EncKID] {
			seen[t.EncKID] = true
			out = append(out, t.EncKID)
		}
	}
	return out
}

// MP4Track is the internal representation of one moov track.
type MP4Track struct {
	Info       model.Track
	ID         uint32
	Timescale  uint32
	Kind       string
	LengthSize int
	Family     string
	Encrypted  bool
	// CENC metadata from sinf/schm/tenc
	EncScheme     string
	EncIVSize     int
	EncKID        string
	EncConstIV    []byte
	EncCryptBlock int
	EncSkipBlock  int
	EncTenc       bool
	// trex defaults
	DefSampleDesc uint32
	DefDuration   uint32
	DefSize       uint32
	DefFlags      uint32
	// LCEVC configuration and track references
	BaseTrackIDs    []uint32
	LCEVCProfileIDC int
	LCEVCLevelIDC   int
	LCEVCChromaIDC  int
	LCEVCBitDepth   int
	LCEVCWidth      int
	LCEVCHeight     int
	LCEVCHasConfig  bool
}

// InitData returns the public InitData view of an MP4Init.
func (m *MP4Init) InitData() *InitData {
	if m == nil {
		return nil
	}
	mime := "application/mp4"
	for _, t := range m.Tracks {
		if t.Kind == "video" {
			mime = "video/mp4"
			break
		}
		if t.Kind == "audio" {
			mime = "audio/mp4"
		}
	}
	return &InitData{Container: "fMP4", Mime: mime, Brand: m.MajorBrand, Tracks: append([]model.Track(nil), m.Tracks...), MP4: m}
}

func (m *MP4Init) Track(id uint32) *MP4Track {
	if m == nil {
		return nil
	}
	return m.ByID[id]
}

func parseInitMoov(moov Box, init *MP4Init) {
	init.HasMoov = true
	if init.ByID == nil {
		init.ByID = map[uint32]*MP4Track{}
	}
	var tracks []*MP4Track
	type trexDef struct {
		desc, dur, size, flags uint32
	}
	trexMap := map[uint32]trexDef{}
	for _, b := range boxChildren(moov, 0) {
		switch b.Type {
		case "mvhd":
			parseMvhd(b, init)
		case "trak":
			tr := parseTrak(b)
			if tr != nil {
				tracks = append(tracks, tr)
			}
		case "mvex":
			for _, mb := range boxChildren(b, 0) {
				if mb.Type == "trex" && len(mb.Data) >= 24 {
					id := binary.BigEndian.Uint32(mb.Data[4:8])
					trexMap[id] = trexDef{
						desc: binary.BigEndian.Uint32(mb.Data[8:12]), dur: binary.BigEndian.Uint32(mb.Data[12:16]),
						size: binary.BigEndian.Uint32(mb.Data[16:20]), flags: binary.BigEndian.Uint32(mb.Data[20:24]),
					}
				}
			}
		case "pssh":
			parsePssh(b, init)
		}
	}
	// mvex may precede trak boxes in the moov; apply trex defaults afterwards.
	for _, t := range tracks {
		if d, ok := trexMap[t.ID]; ok {
			t.DefSampleDesc = d.desc
			t.DefDuration = d.dur
			t.DefSize = d.size
			t.DefFlags = d.flags
		}
	}
	for _, t := range tracks {
		if _, exists := init.ByID[t.ID]; !exists {
			init.ByID[t.ID] = t
			init.Tracks = append(init.Tracks, t.Info)
			init.mp4Tracks = append(init.mp4Tracks, t)
		}
	}
}

func parseMvhd(b Box, init *MP4Init) {
	if len(b.Data) < 20 {
		return
	}
	ver := b.Data[0]
	if ver == 1 {
		if len(b.Data) < 32 {
			return
		}
		init.MovieTimescale = binary.BigEndian.Uint32(b.Data[20:24])
		init.MovieDuration = binary.BigEndian.Uint64(b.Data[24:32])
	} else {
		init.MovieTimescale = binary.BigEndian.Uint32(b.Data[12:16])
		init.MovieDuration = uint64(binary.BigEndian.Uint32(b.Data[16:20]))
	}
}

var psshSystems = map[string]string{
	"edef8ba979d64acea3c827dcd51d21ed": "Widevine",
	"9a04f07998404286ab92e65be0885f95": "PlayReady",
	"94ce86fb4dbb4baa8b96c7f8d5b0e0e9": "FairPlay",
	"1077efecc0b24d02ace33c1e52e2fb4b": "W3C ClearKey",
	"e2719d58a985b3c9781ab030af78d30e": "ClearKey",
}

func parsePssh(b Box, init *MP4Init) {
	if len(b.Data) < 20 {
		return
	}
	sys := fmt.Sprintf("%x", b.Data[4:20])
	name := psshSystems[sys]
	if name == "" {
		name = "PSSH:" + sys[:8]
	}
	init.PSSH = append(init.PSSH, name)
	init.DRM = appendUnique(init.DRM, name)
}

func appendUnique(s []string, v string) []string {
	for _, x := range s {
		if x == v {
			return s
		}
	}
	return append(s, v)
}

func parseTrak(trak Box) *MP4Track {
	tr := &MP4Track{Kind: "unknown", LengthSize: 4}
	var tkhdW, tkhdH int
	var stsd Box
	var hasStsd bool
	var mdia Box
	for _, b := range boxChildren(trak, 0) {
		switch b.Type {
		case "tkhd":
			parseTkhd(b, tr, &tkhdW, &tkhdH)
		case "tref":
			for _, ref := range boxChildren(b, 0) {
				if ref.Type != "sbas" {
					continue
				}
				for i := 0; i+4 <= len(ref.Data); i += 4 {
					tr.BaseTrackIDs = append(tr.BaseTrackIDs, binary.BigEndian.Uint32(ref.Data[i:i+4]))
				}
			}
		case "mdia":
			mdia = b
		}
	}
	if len(mdia.Data) == 0 {
		return tr
	}
	var hdlrType string
	var langs string
	for _, b := range boxChildren(mdia, 0) {
		switch b.Type {
		case "mdhd":
			parseMdhd(b, tr, &langs)
		case "hdlr":
			if len(b.Data) >= 12 {
				hdlrType = string(b.Data[8:12])
			}
		case "minf":
			for _, mb := range boxChildren(b, 0) {
				if mb.Type == "stbl" {
					for _, sb := range boxChildren(mb, 0) {
						if sb.Type == "stsd" {
							stsd = sb
							hasStsd = true
						}
					}
				}
			}
		}
	}
	switch hdlrType {
	case "vide":
		tr.Kind = "video"
	case "soun":
		tr.Kind = "audio"
	case "subt", "text", "sbtl", "clcp":
		tr.Kind = "subtitle"
	case "meta":
		tr.Kind = "metadata"
	}
	tr.Info.Kind = tr.Kind
	tr.Info.Lang = langs
	tr.Info.TrackID = tr.ID
	tr.Info.Timescale = tr.Timescale
	tr.Info.BaseTrackIDs = append([]uint32(nil), tr.BaseTrackIDs...)
	if hasStsd {
		parseStsd(stsd, tr, tkhdW, tkhdH)
	}
	if tr.Info.Width == 0 && tkhdW > 0 && tr.Kind == "video" {
		tr.Info.Width, tr.Info.Height = tkhdW, tkhdH
	}
	if tr.Info.Kind == "" {
		tr.Info.Kind = tr.Kind
	}
	tr.Info.Mime = mimeForKind(tr.Kind)
	return tr
}

func mimeForKind(kind string) string {
	switch kind {
	case "video":
		return "video/mp4"
	case "audio":
		return "audio/mp4"
	case "subtitle":
		return "application/mp4"
	}
	return "application/mp4"
}

func parseTkhd(b Box, tr *MP4Track, w, h *int) {
	d := b.Data
	if len(d) < 84 {
		return
	}
	ver := d[0]
	var off int
	if ver == 1 {
		if len(d) < 96 {
			return
		}
		tr.ID = binary.BigEndian.Uint32(d[20:24])
		off = 24 + 8 + 8 + 2 + 2 + 2 + 2 + 36
	} else {
		tr.ID = binary.BigEndian.Uint32(d[12:16])
		off = 16 + 4 + 8 + 2 + 2 + 2 + 2 + 36
	}
	if off+8 <= len(d) {
		*w = int(binary.BigEndian.Uint32(d[off:off+4]) >> 16)
		*h = int(binary.BigEndian.Uint32(d[off+4:off+8]) >> 16)
	}
}

func parseMdhd(b Box, tr *MP4Track, lang *string) {
	d := b.Data
	if len(d) < 20 {
		return
	}
	if d[0] == 1 {
		if len(d) < 34 {
			return
		}
		tr.Timescale = binary.BigEndian.Uint32(d[20:24])
		lc := binary.BigEndian.Uint16(d[32:34])
		*lang = unpackLang(lc)
	} else {
		tr.Timescale = binary.BigEndian.Uint32(d[12:16])
		lc := binary.BigEndian.Uint16(d[20:22])
		*lang = unpackLang(lc)
	}
}

func unpackLang(v uint16) string {
	if v == 0 || v == 0x7fff {
		return "und"
	}
	c1 := byte((v>>10)&0x1f) + 0x60
	c2 := byte((v>>5)&0x1f) + 0x60
	c3 := byte(v&0x1f) + 0x60
	if c1 < 'a' || c1 > 'z' || c2 < 'a' || c2 > 'z' || c3 < 'a' || c3 > 'z' {
		return "und"
	}
	return string([]byte{c1, c2, c3})
}

func parseStsd(stsd Box, tr *MP4Track, tkhdW, tkhdH int) {
	if len(stsd.Data) < 8 {
		return
	}
	entries := ReadBoxes(stsd.Data[8:], stsd.Start+int64(stsd.Hdr+8))
	if len(entries) == 0 {
		return
	}
	parseSampleEntry(entries[0], tr, tkhdW, tkhdH)
}

func parseSampleEntry(eb Box, tr *MP4Track, tkhdW, tkhdH int) {
	typ := eb.Type
	d := eb.Data
	// Find original format and encryption via sinf if encrypted.
	origType := typ
	encrypted := false
	scheme := ""
	childrenAt := -1
	isVisual := false
	isAudio := false
	switch typ {
	case "encv":
		encrypted = true
		childrenAt = 78
		isVisual = true
	case "enca":
		encrypted = true
		childrenAt = 28
		isAudio = true
	case "avc1", "avc3", "hvc1", "hev1", "av01", "vp08", "vp09", "mp4v", "dvh1", "dvhe", "lvc1", "lvc2":
		childrenAt = 78
		isVisual = true
	case "mp4a", "ac-3", "ec-3", "Opus", "fLaC", "alac", "mha1", "mhm1":
		childrenAt = 28
		isAudio = true
	case "wvtt", "stpp", "tx3g", "text", "vttc":
		childrenAt = 8
	default:
		// Guess by track kind.
		if tr.Kind == "video" {
			childrenAt, isVisual = 78, true
		} else if tr.Kind == "audio" {
			childrenAt, isAudio = 28, true
		} else {
			childrenAt = 8
		}
	}
	if isVisual && len(d) >= 28 {
		w := int(binary.BigEndian.Uint16(d[24:26]))
		h := int(binary.BigEndian.Uint16(d[26:28]))
		if w > 0 && h > 0 {
			tr.Info.Width, tr.Info.Height = w, h
		}
	}
	if isAudio && len(d) >= 28 {
		ch := int(binary.BigEndian.Uint16(d[16:18]))
		sr := int(binary.BigEndian.Uint32(d[24:28]) >> 16)
		if ch > 0 && ch < 256 {
			tr.Info.Channels = ch
		}
		if sr > 0 {
			tr.Info.SampleRate = sr
		}
	}
	var children []Box
	if childrenAt >= 0 && childrenAt <= len(d) {
		children = ReadBoxes(d[childrenAt:], eb.Start+int64(eb.Hdr+childrenAt))
	}
	// First pass: find sinf/tenc.
	var tenc *tencInfo
	for _, c := range children {
		if c.Type == "sinf" {
			orig, sch, ti := parseSinf(c)
			if orig != "" {
				origType = orig
			}
			if sch != "" {
				scheme = sch
			}
			if ti != nil {
				tenc = ti
			}
		}
	}
	tr.Encrypted = encrypted
	tr.Info.Encrypted = encrypted
	tr.EncScheme = strings.ToLower(scheme)
	if tenc != nil {
		tr.EncTenc = tenc.isProtected
		tr.EncIVSize = tenc.ivSize
		tr.EncKID = tenc.kid
		tr.EncConstIV = tenc.constIV
		tr.EncCryptBlock = tenc.cryptBlocks
		tr.EncSkipBlock = tenc.skipBlocks
	}
	if encrypted {
		tr.Info.EncScheme = scheme
		tr.Info.EncOriginal = origType
	}
	// Second pass: config boxes.
	var colorBox *Box
	for i := range children {
		c := &children[i]
		switch c.Type {
		case "avcC":
			parseAVCCBox(*c, tr, origType)
		case "hvcC":
			parseHVCCBox(*c, tr, origType)
		case "av1C":
			parseAV1CBox(*c, tr)
		case "vpcC":
			parseVPCCBox(*c, tr)
		case "esds":
			parseEsdsBox(*c, tr, encrypted)
		case "dOps":
			parseDOps(*c, tr)
		case "dfLa":
			setAudioCodec(tr, "flac", "flac", "FLAC")
		case "dac3":
			parseDac3(*c, tr)
		case "dec3":
			parseDec3(*c, tr)
		case "colr":
			colorBox = c
		case "pasp":
			if len(c.Data) >= 8 {
				hw := binary.BigEndian.Uint32(c.Data[0:4])
				hh := binary.BigEndian.Uint32(c.Data[4:8])
				if hw > 0 && hh > 0 && hw != hh {
					tr.Info.RawConfig = fmt.Sprintf("SAR %d:%d", hw, hh)
				}
			}
		case "dvcC", "dvvC":
			tr.Info.HDR = "Dolby Vision"
		case "lvcC":
			parseLvcCBox(*c, tr, origType)
		}
	}
	if colorBox != nil && len(colorBox.Data) >= 10 && string(colorBox.Data[:4]) == "nclx" {
		prim := int(binary.BigEndian.Uint16(colorBox.Data[4:6]))
		trans := int(binary.BigEndian.Uint16(colorBox.Data[6:8]))
		mat := int(binary.BigEndian.Uint16(colorBox.Data[8:10]))
		applyColorInfo(tr, prim, trans, mat, true)
	}
	if tr.Info.Kind == "" {
		tr.Info.Kind = tr.Kind
	}
	// Fallbacks by sample entry type if no config box was found.
	if tr.Info.Codec == "" {
		switch origType {
		case "avc1", "avc3":
			tr.Info.Codec, tr.Info.Family = "avc1", "h264"
		case "hvc1", "hev1":
			tr.Info.Codec, tr.Info.Family = origType, "hevc"
		case "av01":
			tr.Info.Codec, tr.Info.Family = "av01", "av1"
		case "vp09", "vp08":
			tr.Info.Codec, tr.Info.Family = "vp09", "vp9"
		case "mp4a":
			tr.Info.Codec, tr.Info.Family = "mp4a.40.2", "aac"
		case "ac-3":
			tr.Info.Codec, tr.Info.Family = "ac-3", "ac3"
		case "ec-3":
			tr.Info.Codec, tr.Info.Family = "ec-3", "eac3"
		case "Opus":
			tr.Info.Codec, tr.Info.Family = "opus", "opus"
		case "wvtt":
			tr.Info.Codec, tr.Info.Family = "wvtt", "wvtt"
		case "stpp":
			tr.Info.Codec, tr.Info.Family = "stpp", "ttml"
		case "tx3g":
			tr.Info.Codec, tr.Info.Family = "tx3g", "tx3g"
		default:
			tr.Info.Codec, tr.Info.Family = origType, strings.ToLower(origType)
		}
	}
	if tr.Info.Kind == "subtitle" && tr.Info.Width == 0 {
		tr.Info.Width, tr.Info.Height = 0, 0
	}
	_ = tkhdW
	_ = tkhdH
}

// parseLvcCBox parses an LCEVCConfigurationBox ('lvcC') carrying an
// LCEVCDecoderConfigurationRecord as specified by ISO/IEC 14496-15 clause
// 13.3.3.2 (configurationVersion 1): profile/level indications, chroma and bit
// depth, NAL length size, maximum output picture dimensions (luma samples),
// stream-present flags and the parameter-set NAL arrays.
func parseLvcCBox(c Box, tr *MP4Track, sampleType string) {
	d := c.Data
	codecName := sampleType
	if !strings.HasPrefix(codecName, "lvc") {
		codecName = "lvc1"
	}
	tr.Family = "lcevc"
	tr.Info.Family = "lcevc"
	tr.Info.Kind = "video"
	tr.Info.Family = "lcevc"
	tr.Info.Codec = codecName
	tr.Info.LCEVC = true
	tr.Info.HDR = "SDR"
	if len(d) < 13 {
		tr.Info.Profile = "LCEVC"
		tr.Info.RawConfig = fmt.Sprintf("lvcC %s truncated (%d bytes, need >=13)", codecName, len(d))
		return
	}
	if d[0] != 1 {
		tr.Info.Profile = fmt.Sprintf("LCEVC v%d", d[0])
		tr.Info.RawConfig = fmt.Sprintf("lvcC %s unsupported configurationVersion=%d (%d bytes)", codecName, d[0], len(d))
		return
	}
	profileIDC := int(d[1])
	levelIDC := int(d[2])
	tr.LCEVCProfileIDC = profileIDC
	tr.LCEVCLevelIDC = levelIDC
	tr.LCEVCHasConfig = true
	profileName := "Profile" + strconv.Itoa(profileIDC)
	switch profileIDC {
	case 0:
		profileName = "Main"
	case 1:
		profileName = "Main 4:4:4"
	}
	tr.Info.Profile = fmt.Sprintf("LCEVC %s L%d", profileName, levelIDC)
	chromaIDC := int(d[3] >> 6)
	bitDepthLuma := 8 + int((d[3]>>3)&7)
	bitDepthChroma := 8 + int(d[3]&7)
	tr.LCEVCChromaIDC = chromaIDC
	tr.LCEVCBitDepth = bitDepthLuma
	tr.Info.BitDepth = bitDepthLuma
	chromaName := codec.ChromaName(chromaIDC, false)
	tr.Info.Chroma = chromaName
	lengthSize := int(d[4]>>6) + 1
	if lengthSize == 3 {
		// lengthSizeMinusOne is restricted to 0, 1 or 3 (1/2/4 byte lengths).
		// Keep the parsed value for diagnostics but do not use it for framing.
		lengthSize = 0
	} else {
		tr.LengthSize = lengthSize
	}
	w := int(binary.BigEndian.Uint32(d[5:9]))
	h := int(binary.BigEndian.Uint32(d[9:13]))
	if w > 0 && h > 0 && w <= 32768 && h <= 32768 {
		tr.Info.Width, tr.Info.Height = w, h
		tr.LCEVCWidth, tr.LCEVCHeight = w, h
	}
	scIn, gcIn, aiIn := 0, 0, 0
	raw := fmt.Sprintf("lvcC v1 %s L%d %dx%d chroma=%s bit=%d/%d lengthSize=%d",
		profileName, levelIDC, w, h, chromaName, bitDepthLuma, bitDepthChroma, int(d[4]>>6)+1)
	if len(d) >= 15 {
		if d[13]&0x80 != 0 {
			scIn = 1
		}
		if d[13]&0x40 != 0 {
			gcIn = 1
		}
		if d[13]&0x20 != 0 {
			aiIn = 1
		}
		nArrays := int(d[14])
		raw += fmt.Sprintf(" sc=%d gc=%d ai=%d arrays=%d", scIn, gcIn, aiIn, nArrays)
		pos := 15
		truncated := false
		var arrays []string
		for j := 0; j < nArrays; j++ {
			if pos+3 > len(d) {
				truncated = true
				break
			}
			nalType := int(d[pos] & 0x3f)
			count := int(binary.BigEndian.Uint16(d[pos+1 : pos+3]))
			pos += 3
			totalBytes := 0
			parsed := 0
			for i := 0; i < count; i++ {
				if pos+2 > len(d) {
					truncated = true
					break
				}
				nlen := int(binary.BigEndian.Uint16(d[pos : pos+2]))
				pos += 2
				if pos+nlen > len(d) {
					truncated = true
					break
				}
				pos += nlen
				totalBytes += nlen
				parsed++
			}
			arrays = append(arrays, fmt.Sprintf("type=%d n=%d/%d bytes=%d", nalType, parsed, count, totalBytes))
			if truncated {
				break
			}
		}
		if len(arrays) > 0 {
			raw += " [" + strings.Join(arrays, ", ") + "]"
		}
		if truncated {
			raw += " truncated"
		} else if pos < len(d) {
			raw += fmt.Sprintf(" trailing=%d", len(d)-pos)
		}
	}
	tr.Info.RawConfig = raw
}

type tencInfo struct {
	isProtected bool
	ivSize      int
	kid         string
	cryptBlocks int
	skipBlocks  int
	constIV     []byte
}

func parseTenc(b Box) *tencInfo {
	d := b.Data
	if len(d) < 24 {
		return nil
	}
	t := &tencInfo{}
	if d[0] >= 1 {
		t.cryptBlocks = int(d[5] >> 4)
		t.skipBlocks = int(d[5] & 0x0f)
	}
	t.isProtected = d[6] != 0
	t.ivSize = int(d[7])
	t.kid = fmt.Sprintf("%x", d[8:24])
	if t.ivSize == 0 && len(d) >= 25 {
		n := int(d[24])
		if n > 0 && 25+n <= len(d) {
			t.constIV = append([]byte(nil), d[25:25+n]...)
		}
	}
	return t
}

func parseSinf(sinf Box) (original, scheme string, tenc *tencInfo) {
	for _, b := range boxChildren(sinf, 0) {
		switch b.Type {
		case "frma":
			if len(b.Data) >= 4 {
				original = string(b.Data[:4])
			}
		case "schm":
			if len(b.Data) >= 8 {
				scheme = string(b.Data[4:8])
			}
		case "tenc":
			tenc = parseTenc(b)
		case "schi":
			for _, sc := range boxChildren(b, 0) {
				if sc.Type == "tenc" {
					tenc = parseTenc(sc)
				}
			}
		}
	}
	return
}

func parseAVCCBox(c Box, tr *MP4Track, sampleType string) {
	cfg, err := codec.ParseAVCC(c.Data)
	if err != nil {
		return
	}
	tr.LengthSize = cfg.LengthSize
	tr.Family = "h264"
	tr.Info.Family = "h264"
	tr.Info.Codec = codec.H264CodecString(int(cfg.ProfileIDC), int(cfg.ConstraintFlags), int(cfg.LevelIDC))
	tr.Info.Profile = codec.H264ProfileName(int(cfg.ProfileIDC))
	tr.Info.Level = codec.H264LevelName(int(cfg.LevelIDC))
	for _, spsNAL := range cfg.SPS {
		if sps, ok := codec.ParseH264SPS(spsNAL); ok {
			applyH264SPS(tr, sps)
			break
		}
	}
	_ = sampleType
}

func applyH264SPS(tr *MP4Track, s *codec.H264SPS) {
	tr.Info.Codec = s.Codec
	tr.Info.Profile = s.Profile
	tr.Info.Level = s.Level
	tr.Info.Width, tr.Info.Height = s.Width, s.Height
	if s.FPS > 0 {
		tr.Info.FPS = s.FPS
	}
	tr.Info.BitDepth = s.BitDepthLuma
	tr.Info.Chroma = codec.ChromaName(s.ChromaFormatIDC, s.SeparateColour)
	applyColorInfo(tr, s.ColorPrimaries, s.TransferChar, s.MatrixCoeffs, false)
	if s.SAR != "" {
		tr.Info.RawConfig = "SAR " + s.SAR
	}
}

func applyColorInfo(tr *MP4Track, prim, trans, mat int, force bool) {
	if (prim == 0 || prim == 2) && !force {
		// still record even unspecified primaries if transfer says HDR
	}
	if prim > 0 {
		tr.Info.ColorPrim = codec.ColorPrimariesName(prim)
	}
	if trans > 0 {
		tr.Info.Transfer = codec.TransferName(trans)
	}
	if mat > 0 {
		tr.Info.Matrix = codec.MatrixName(mat)
	}
	if force || trans == 16 || trans == 18 || prim == 9 {
		tr.Info.HDR = codec.HDRName(prim, trans)
	} else if tr.Info.HDR == "" {
		tr.Info.HDR = "SDR"
	}
}

func parseHVCCBox(c Box, tr *MP4Track, sampleType string) {
	cfg, err := codec.ParseHVCC(c.Data)
	if err != nil {
		return
	}
	tr.LengthSize = cfg.LengthSize
	tr.Family = "hevc"
	tr.Info.Family = "hevc"
	tr.Info.Codec = codec.HEVCCodecString(cfg.ProfileSpace, cfg.ProfileIDC, cfg.CompatFlags, cfg.TierFlag, cfg.LevelIDC, cfg.ConstraintFlags)
	tr.Info.Profile = codec.HEVCProfileName(cfg.ProfileIDC)
	tr.Info.Level = codec.HEVCTierLevel(cfg.TierFlag, cfg.LevelIDC)
	parsed := false
	for _, spsNAL := range cfg.SPS {
		if sps, ok := codec.ParseHEVCSPS(spsNAL); ok {
			applyHEVCSPS(tr, sps)
			parsed = true
			break
		}
	}
	if !parsed {
		// Basic fallback without SPS details.
	}
	if sampleType == "hev1" {
		// hvc1 is strongly recommended in HLS; keep reported codec tag explicit.
		tr.Info.Codec = "hev1" + strings.TrimPrefix(tr.Info.Codec, "hvc1")
	}
}

func applyHEVCSPS(tr *MP4Track, s *codec.HEVCSPS) {
	tr.Info.Codec = s.Codec
	tr.Info.Profile = s.Profile
	tr.Info.Level = s.Level
	tr.Info.Width, tr.Info.Height = s.Width, s.Height
	if s.FPS > 0 {
		tr.Info.FPS = s.FPS
	}
	tr.Info.BitDepth = s.BitDepthLuma
	tr.Info.Chroma = codec.ChromaName(s.ChromaFormatIDC, s.SeparateColour)
	applyColorInfo(tr, s.ColorPrimaries, s.TransferChar, s.MatrixCoeffs, false)
	if s.SAR != "" {
		tr.Info.RawConfig = "SAR " + s.SAR
	}
}

func parseAV1CBox(c Box, tr *MP4Track) {
	if len(c.Data) < 4 {
		return
	}
	b := c.Data
	profile := int(b[1] >> 5)
	level := int(b[1] & 0x1f)
	tier := "M"
	if b[2]&0x80 != 0 {
		tier = "H"
	}
	bitDepth := 8
	if b[2]&0x40 != 0 {
		bitDepth = 10
		if b[2]&0x20 != 0 {
			bitDepth = 12
		}
	}
	mono := b[2]&0x10 != 0
	tr.Family = "av1"
	tr.Info.Family = "av1"
	tr.Info.BitDepth = bitDepth
	tr.Info.Profile = fmt.Sprintf("Profile %d", profile)
	if mono {
		tr.Info.Chroma = "4:0:0"
	} else {
		cx := (b[2] >> 3) & 1
		cy := (b[2] >> 2) & 1
		if cx == 1 && cy == 1 {
			tr.Info.Chroma = "4:2:0"
		} else if cx == 1 && cy == 0 {
			tr.Info.Chroma = "4:2:2"
		} else {
			tr.Info.Chroma = "4:4:4"
		}
	}
	tr.Info.Codec = fmt.Sprintf("av01.%d.%02d%s.%02d", profile, level, tier, bitDepth)
	if tr.Info.Width > 0 {
		tr.Info.FPS = 0
	}
	tr.Info.HDR = "SDR"
}

func parseVPCCBox(c Box, tr *MP4Track) {
	if len(c.Data) < 12 {
		return
	}
	// vpcC is a FullBox: 4 bytes version/flags, profile, level,
	// bitDepth|chromaSubsampling|videoFullRangeFlag, colourPrimaries,
	// transferCharacteristics, matrixCoefficients, codecInitializationDataSize.
	b := c.Data
	if len(b) < 12 {
		return
	}
	profile := int(b[4])
	level := int(b[5])
	bitDepth := int(b[6] >> 4)
	chroma := int((b[6] >> 1) & 7)
	tr.Family = "vp9"
	tr.Info.Family = "vp9"
	tr.Info.Profile = fmt.Sprintf("Profile %d", profile)
	tr.Info.BitDepth = bitDepth
	switch chroma {
	case 0:
		tr.Info.Chroma = "4:2:0"
	case 1:
		tr.Info.Chroma = "4:2:0 v"
	case 2:
		tr.Info.Chroma = "4:2:2"
	case 3:
		tr.Info.Chroma = "4:4:4"
	}
	applyColorInfo(tr, int(b[7]), int(b[8]), int(b[9]), true)
	tr.Info.Codec = fmt.Sprintf("vp09.%02d.%02d.%02d", profile, level, bitDepth)
}

func setAudioCodec(tr *MP4Track, codecStr, family, profile string) {
	tr.Info.Codec = codecStr
	tr.Info.Family = family
	tr.Info.Profile = profile
}

func parseEsdsBox(c Box, tr *MP4Track, encrypted bool) {
	if len(c.Data) < 4 {
		return
	}
	body := c.Data[4:] // skip version+flags
	info := walkDescriptors(body)
	if info == nil {
		if tr.Info.Codec == "" {
			setAudioCodec(tr, "mp4a.40.2", "aac", "LC")
		}
		return
	}
	oti := info.oti
	tr.Info.RawConfig = info.otiName()
	switch oti {
	case 0x40, 0x66, 0x67, 0x68:
		tr.Family = "aac"
		tr.Info.Family = "aac"
		aot := 2
		if len(info.dsi) > 0 {
			if asc, ok := codec.ParseAudioSpecificConfig(info.dsi); ok {
				aot = asc.ObjectType
				if asc.SampleRate > 0 {
					tr.Info.SampleRate = asc.SampleRate
				}
				if asc.Channels > 0 {
					tr.Info.Channels = asc.Channels
				}
			}
		}
		if tr.Info.SampleRate == 0 {
			tr.Info.SampleRate = 48000
		}
		tr.Info.Codec = codec.AACCodecString(aot)
		tr.Info.Profile = codec.AACProfileName(aot)
		tr.Info.RawConfig = fmt.Sprintf("ASC AOT=%d", aot)
	case 0x69, 0x6B:
		tr.Family = "mp3"
		tr.Info.Family = "mp3"
		tr.Info.Codec = "mp4a.6B"
		tr.Info.Profile = "MPEG-1 Audio Layer III"
	case 0xA5:
		tr.Family = "ac3"
		tr.Info.Family = "ac3"
		tr.Info.Codec = "ac-3"
		tr.Info.Profile = "Dolby Digital"
	case 0xA6:
		tr.Family = "eac3"
		tr.Info.Family = "eac3"
		tr.Info.Codec = "ec-3"
		tr.Info.Profile = "Dolby Digital Plus"
	case 0xAD:
		tr.Family = "opus"
		tr.Info.Family = "opus"
		tr.Info.Codec = "opus"
		tr.Info.Profile = "Opus"
	default:
		tr.Info.Codec = fmt.Sprintf("mp4a.%02x", oti)
		tr.Info.Family = "mpeg4audio"
	}
	if encrypted {
		tr.Info.Encrypted = true
	}
}

type esdsInfo struct {
	oti byte
	dsi []byte
}

func (e *esdsInfo) otiName() string {
	switch e.oti {
	case 0x40:
		return "MPEG-4 Audio"
	case 0x66, 0x67, 0x68:
		return "MPEG-2 AAC"
	case 0x69, 0x6B:
		return "MPEG-1 Audio"
	case 0xA5:
		return "AC-3"
	case 0xA6:
		return "E-AC-3"
	case 0xAD:
		return "Opus"
	}
	return fmt.Sprintf("OTI 0x%02x", e.oti)
}

func walkDescriptors(b []byte) *esdsInfo {
	info := &esdsInfo{}
	var parse func(b []byte, depth int)
	parse = func(b []byte, depth int) {
		if depth > 8 {
			return
		}
		pos := 0
		for pos < len(b) {
			tag := b[pos]
			pos++
			size := 0
			for i := 0; i < 4 && pos < len(b); i++ {
				c := b[pos]
				pos++
				size = (size << 7) | int(c&0x7f)
				if c&0x80 == 0 {
					break
				}
			}
			if size < 0 || pos+size > len(b) {
				return
			}
			payload := b[pos : pos+size]
			pos += size
			switch tag {
			case 0x03: // ES_Descriptor
				if len(payload) < 3 {
					continue
				}
				flags := payload[2]
				p := 3
				if flags&0x80 != 0 {
					p += 2
				}
				if flags&0x40 != 0 && p < len(payload) {
					l := int(payload[p])
					p += 1 + l
				}
				if flags&0x20 != 0 {
					p += 2
				}
				if p < len(payload) {
					parse(payload[p:], depth+1)
				}
			case 0x04: // DecoderConfigDescriptor
				if len(payload) < 13 {
					continue
				}
				info.oti = payload[0]
				parse(payload[13:], depth+1)
			case 0x05:
				info.dsi = append([]byte(nil), payload...)
			}
		}
	}
	parse(b, 0)
	return info
}

func parseDOps(c Box, tr *MP4Track) {
	if len(c.Data) < 11 {
		return
	}
	tr.Family = "opus"
	tr.Info.Family = "opus"
	tr.Info.Codec = "opus"
	tr.Info.Profile = "Opus"
	tr.Info.Channels = int(c.Data[1])
	tr.Info.SampleRate = 48000
}

func parseDac3(c Box, tr *MP4Track) {
	tr.Family = "ac3"
	tr.Info.Family = "ac3"
	tr.Info.Codec = "ac-3"
	tr.Info.Profile = "Dolby Digital"
	if len(c.Data) >= 3 {
		r := codec.NewBitReader(c.Data)
		fscod := int(r.U(2))
		bsid := int(r.U(5))
		bsmod := int(r.U(3))
		acmod := int(r.U(3))
		lfeon := int(r.U(1))
		brcode := int(r.U(5))
		_ = bsid
		_ = bsmod
		_ = brcode
		if fscod < 3 {
			tr.Info.SampleRate, _, _ = ac3Rates(fscod)
		}
		ch := codec.AC3ChannelsFromACMOD[acmod]
		if lfeon == 1 {
			ch++
		}
		tr.Info.Channels = ch
	}
}

func parseDec3(c Box, tr *MP4Track) {
	tr.Family = "eac3"
	tr.Info.Family = "eac3"
	tr.Info.Codec = "ec-3"
	tr.Info.Profile = "Dolby Digital Plus"
	if len(c.Data) >= 5 {
		r := codec.NewBitReader(c.Data)
		r.Skip(13) // data_rate
		r.Skip(3)  // num_ind_sub
		fscod := int(r.U(2))
		r.Skip(5) // bsid
		r.Skip(3) // bsmod
		acmod := int(r.U(3))
		lfeon := int(r.U(1))
		if fscod < 3 {
			tr.Info.SampleRate, _, _ = ac3Rates(fscod)
		}
		ch := codec.AC3ChannelsFromACMOD[acmod]
		if lfeon == 1 {
			ch++
		}
		tr.Info.Channels = ch
		if tr.Info.SampleRate == 0 {
			tr.Info.SampleRate = 48000
		}
	}
}

func ac3Rates(fscod int) (int, int, int) {
	rates := [3]int{48000, 44100, 32000}
	if fscod >= 0 && fscod < 3 {
		return rates[fscod], fscod, 0
	}
	return 0, fscod, 0
}

// parseInitTopLevel extracts moov/ftyp from a complete initialisation file.
func parseInitTopLevel(data []byte) *InitData {
	init := &MP4Init{}
	boxes := ReadBoxes(data, 0)
	for _, b := range boxes {
		switch b.Type {
		case "ftyp", "styp":
			parseFtyp(b, init)
		case "moov":
			parseInitMoov(b, init)
		}
	}
	if !init.HasMoov {
		return nil
	}
	id := init.InitData()
	id.Container = "fMP4 init"
	return id
}

func parseFtyp(b Box, init *MP4Init) {
	if len(b.Data) < 8 {
		return
	}
	init.MajorBrand = strings.TrimRight(string(b.Data[:4]), " \x00")
	for i := 8; i+4 <= len(b.Data); i += 4 {
		brand := strings.TrimRight(string(b.Data[i:i+4]), " \x00")
		if brand != "" {
			init.Brands = append(init.Brands, brand)
		}
	}
}
