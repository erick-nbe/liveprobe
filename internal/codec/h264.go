package codec

import (
	"bytes"
	"fmt"
	"math"
	"strings"
)

// H264SPS holds the fields we extract from a Sequence Parameter Set.
type H264SPS struct {
	ProfileIDC      int
	ConstraintFlags int
	LevelIDC        int
	ChromaFormatIDC int
	SeparateColour  bool
	BitDepthLuma    int
	BitDepthChroma  int
	Width           int
	Height          int
	FPS             float64
	SAR             string
	ColorPrimaries  int
	TransferChar    int
	MatrixCoeffs    int
	FrameMBSOnly    bool
	TimingPresent   bool
	FixedFrameRate  bool
	Codec           string
	Profile         string
	Level           string
	ChromaLocTop    int
}

var h264HighProfiles = map[int]bool{
	100: true, 110: true, 122: true, 244: true, 44: true, 83: true, 86: true,
	118: true, 128: true, 138: true, 139: true, 134: true, 135: true, 144: true,
}

// ParseH264SPS parses a NAL unit whose type is 7 (SPS).
func ParseH264SPS(nal []byte) (*H264SPS, bool) {
	if len(nal) < 4 {
		return nil, false
	}
	rbsp := EBSPToRBSP(nal[1:])
	r := NewBitReader(rbsp)
	s := &H264SPS{ChromaFormatIDC: 1, BitDepthLuma: 8, BitDepthChroma: 8, FrameMBSOnly: true, Width: 0, Height: 0}
	prof, ok := r.Bits(8)
	if !ok {
		return nil, false
	}
	s.ProfileIDC = int(prof)
	cons, _ := r.Bits(8)
	s.ConstraintFlags = int(cons)
	lvl, ok := r.Bits(8)
	if !ok {
		return nil, false
	}
	s.LevelIDC = int(lvl)
	if _, ok := r.UE(); !ok { // seq_parameter_set_id
		return nil, false
	}
	if h264HighProfiles[s.ProfileIDC] {
		cf, ok := r.UE()
		if !ok {
			return nil, false
		}
		s.ChromaFormatIDC = int(cf)
		if cf == 3 {
			s.SeparateColour = r.Flag()
		}
		bdL, ok1 := r.UE()
		bdC, ok2 := r.UE()
		if !ok1 || !ok2 {
			return nil, false
		}
		s.BitDepthLuma = int(bdL) + 8
		s.BitDepthChroma = int(bdC) + 8
		if !r.Skip(1) { // qpprime_y_zero_transform_bypass_flag
			return nil, false
		}
		if r.Flag() { // seq_scaling_matrix_present_flag
			n := 8
			if cf == 3 {
				n = 12
			}
			for i := 0; i < n; i++ {
				if r.Flag() {
					size := 16
					if i >= 6 {
						size = 64
					}
					if !skipH264ScalingList(r, size) {
						return nil, false
					}
				}
			}
		}
	}
	if _, ok := r.UE(); !ok { // log2_max_frame_num_minus4
		return nil, false
	}
	pocType, ok := r.UE()
	if !ok {
		return nil, false
	}
	if pocType == 0 {
		if _, ok := r.UE(); !ok {
			return nil, false
		}
	} else if pocType == 1 {
		r.Skip(1) // delta_pic_order_always_zero_flag
		if _, ok := r.SE(); !ok {
			return nil, false
		}
		if _, ok := r.SE(); !ok {
			return nil, false
		}
		n, ok := r.UE()
		if !ok || n > 256 {
			return nil, false
		}
		for i := 0; i < int(n); i++ {
			if _, ok := r.SE(); !ok {
				return nil, false
			}
		}
	} else if pocType != 2 {
		return nil, false
	}
	if _, ok := r.UE(); !ok { // max_num_ref_frames
		return nil, false
	}
	r.Skip(1) // gaps_in_frame_num_value_allowed_flag
	wMBs, ok1 := r.UE()
	hMap, ok2 := r.UE()
	if !ok1 || !ok2 {
		return nil, false
	}
	s.FrameMBSOnly = r.Flag()
	frameMBSOnlyInt := 2
	if s.FrameMBSOnly {
		frameMBSOnlyInt = 1
	}
	if !s.FrameMBSOnly {
		r.Skip(1) // mb_adaptive_frame_field_flag
	}
	r.Skip(1) // direct_8x8_inference_flag
	var cropL, cropR, cropT, cropB uint32
	if r.Flag() {
		cropL, _ = r.UE()
		cropR, _ = r.UE()
		cropT, _ = r.UE()
		cropB, _ = r.UE()
	}
	chromaArrayType := 0
	if !s.SeparateColour {
		chromaArrayType = s.ChromaFormatIDC
	}
	subW, subH := 1, 1
	switch chromaArrayType {
	case 1:
		subW, subH = 2, 2
	case 2:
		subW, subH = 2, 1
	}
	cropUnitX := subW
	cropUnitY := subH
	if chromaArrayType == 0 {
		cropUnitX = 1
	}
	if !s.FrameMBSOnly {
		cropUnitY *= 2
	}
	width := int(wMBs+1)*16 - int(cropL+cropR)*cropUnitX
	height := int(hMap+1)*16*frameMBSOnlyInt - int(cropT+cropB)*cropUnitY
	s.Width, s.Height = width, height
	s.ColorPrimaries = 2
	s.TransferChar = 2
	s.MatrixCoeffs = 2
	if r.Flag() { // vui_parameters_present_flag
		parseH264VUI(r, s)
	}
	s.Codec = H264CodecString(s.ProfileIDC, s.ConstraintFlags, s.LevelIDC)
	s.Profile = H264ProfileName(s.ProfileIDC)
	s.Level = H264LevelName(s.LevelIDC)
	return s, s.Width > 0 && s.Height > 0
}

func skipH264ScalingList(r *BitReader, size int) bool {
	lastScale := 8
	nextScale := 8
	for j := 0; j < size; j++ {
		if nextScale != 0 {
			delta, ok := r.SE()
			if !ok {
				return false
			}
			nextScale = (lastScale + int(delta) + 256) % 256
		}
		if nextScale != 0 {
			lastScale = nextScale
		}
	}
	return true
}

func parseH264VUI(r *BitReader, s *H264SPS) {
	if r.BitsLeft() < 1 {
		return
	}
	if r.Flag() { // aspect_ratio_info_present_flag
		idc := r.U(8)
		if idc == 255 {
			w := r.U(16)
			h := r.U(16)
			if w > 0 && h > 0 {
				s.SAR = fmt.Sprintf("%d:%d", w, h)
			}
		} else if name, ok := h264SAR[idc]; ok {
			s.SAR = name
		}
	}
	if r.Flag() { // overscan_info_present_flag
		r.Skip(1)
	}
	if r.Flag() { // video_signal_type_present_flag
		r.Skip(3) // video_format
		r.Skip(1) // video_full_range_flag
		if r.Flag() {
			s.ColorPrimaries = int(r.U(8))
			s.TransferChar = int(r.U(8))
			s.MatrixCoeffs = int(r.U(8))
		}
	}
	if r.Flag() { // chroma_loc_info_present_flag
		r.UE()
		r.UE()
	}
	if r.Flag() { // timing_info_present_flag
		numUnits := r.U(32)
		timeScale := r.U(32)
		s.TimingPresent = true
		s.FixedFrameRate = r.Flag()
		if numUnits > 0 && timeScale > 0 {
			f := float64(timeScale) / (2 * float64(numUnits))
			if f > 0 && f <= 240 {
				s.FPS = f
			}
		}
	}
}

var h264SAR = map[uint32]string{
	1: "1:1", 2: "12:11", 3: "10:11", 4: "16:11", 5: "40:33", 6: "24:11", 7: "20:11",
	8: "32:11", 9: "80:33", 10: "18:11", 11: "15:11", 12: "64:33", 13: "160:99",
	14: "4:3", 15: "3:2", 16: "2:1",
}

// H264CodecString builds the RFC 6381 codec string, e.g. avc1.64002a.
func H264CodecString(profile, constraints, level int) string {
	return fmt.Sprintf("avc1.%02x%02x%02x", profile&0xff, constraints&0xfc, level&0xff)
}

// H264ProfileName maps profile_idc to a human name.
func H264ProfileName(p int) string {
	switch p {
	case 66:
		return "Baseline"
	case 77:
		return "Main"
	case 88:
		return "Extended"
	case 100:
		return "High"
	case 110:
		return "High 10"
	case 122:
		return "High 4:2:2"
	case 244:
		return "High 4:4:4 Predictive"
	case 44:
		return "CAVLC 4:4:4"
	case 83:
		return "Scalable Baseline"
	case 86:
		return "Scalable High"
	case 118:
		return "Multiview High"
	case 128:
		return "Stereo High"
	case 138:
		return "Multiview Depth High"
	case 139:
		return "Enhanced Multiview Depth High"
	case 134:
		return "MFC High"
	case 135:
		return "MFC Depth High"
	default:
		return fmt.Sprintf("Profile %d", p)
	}
}

// H264LevelName converts level_idc (e.g. 40) to "4.0" and 9 to "1b".
func H264LevelName(level int) string {
	if level == 9 {
		return "1b"
	}
	return fmt.Sprintf("%.1f", float64(level)/10.0)
}

// H264SliceInfo parses first_mb_in_slice and slice_type from a VCL NAL.
func H264SliceInfo(nal []byte) (firstMB uint32, sliceType uint32, ok bool) {
	if len(nal) < 3 {
		return 0, 0, false
	}
	r := NewBitReader(EBSPToRBSP(nal[1:]))
	var ok1, ok2 bool
	firstMB, ok1 = r.UE()
	sliceType, ok2 = r.UE()
	return firstMB, sliceType, ok1 && ok2
}

// H264SliceTypeName maps slice_type mod 5 to P/B/I/SP/SI.
func H264SliceTypeName(sliceType uint32) string {
	switch sliceType % 5 {
	case 0:
		return "P"
	case 1:
		return "B"
	case 2:
		return "I"
	case 3:
		return "SP"
	case 4:
		return "SI"
	}
	return "?"
}

// H264SEIHasLCEVC reports whether an SEI NAL carries an LCEVC T.35 SEI
// message (country code 0xB4, provider code 0x0050).
func H264SEIHasLCEVC(nal []byte) bool {
	if len(nal) < 2 || nal[0]&0x1f != 6 {
		return false
	}
	return seiHasLCEVC(nal[1:])
}

// HEVCSEIHasLCEVC reports whether an HEVC prefix/suffix SEI NAL carries an
// LCEVC T.35 SEI message.
func HEVCSEIHasLCEVC(nal []byte) bool {
	if len(nal) < 3 {
		return false
	}
	nt := (nal[0] >> 1) & 0x3f
	if nt != 39 && nt != 40 {
		return false
	}
	return seiHasLCEVC(nal[2:])
}

func seiHasLCEVC(body []byte) bool {
	rbsp := EBSPToRBSP(body)
	i := 0
	for i < len(rbsp) {
		pt := 0
		for i < len(rbsp) && rbsp[i] == 0xff {
			pt += 255
			i++
		}
		if i >= len(rbsp) {
			break
		}
		pt += int(rbsp[i])
		i++
		ps := 0
		for i < len(rbsp) && rbsp[i] == 0xff {
			ps += 255
			i++
		}
		if i >= len(rbsp) {
			break
		}
		ps += int(rbsp[i])
		i++
		if ps < 0 || i+ps > len(rbsp) {
			break
		}
		payload := rbsp[i : i+ps]
		i += ps
		if pt == 4 && len(payload) >= 3 && payload[0] == 0xb4 && payload[1] == 0x00 && payload[2] == 0x50 {
			return true
		}
		// Interoperability with UUID-based LCEVC SEI carriage.
		if pt == 5 && len(payload) >= 16 && bytes.Contains(bytes.ToUpper(payload[16:]), []byte("LCEVC")) {
			return true
		}
		if i < len(rbsp) && rbsp[i] == 0x80 {
			break
		}
	}
	return false
}

// H264SEIHasClosedCaptions reports whether an SEI NAL (type 6) carries ATSC
// A/53 closed captions (GA94/DTG1 user data).
func H264SEIHasClosedCaptions(nal []byte) bool {
	if len(nal) < 8 || nal[0]&0x1f != 6 {
		return false
	}
	body := EBSPToRBSP(nal[1:])
	for i := 0; i+4 <= len(body); i++ {
		if (body[i] == 'G' && body[i+1] == 'A' && body[i+2] == '9' && body[i+3] == '4') ||
			(body[i] == 'D' && body[i+1] == 'T' && body[i+2] == 'G' && body[i+3] == '1') {
			return true
		}
	}
	return false
}

// ColorPrimariesName names ISO/IEC 23091-2 / H.273 colour primaries.
func ColorPrimariesName(v int) string {
	switch v {
	case 1:
		return "BT.709"
	case 4:
		return "BT.470M"
	case 5:
		return "BT.601-625"
	case 6:
		return "BT.601-525"
	case 7:
		return "SMPTE 240M"
	case 8:
		return "Film"
	case 9:
		return "BT.2020"
	case 10:
		return "SMPTE 428"
	case 11:
		return "DCI-P3"
	case 12:
		return "Display P3"
	case 22:
		return "EBU 3213"
	default:
		if v == 2 {
			return "Unspecified"
		}
		return fmt.Sprintf("CP%d", v)
	}
}

// TransferName names transfer characteristics.
func TransferName(v int) string {
	switch v {
	case 1:
		return "BT.709"
	case 4:
		return "Gamma 2.2"
	case 5:
		return "Gamma 2.8"
	case 8:
		return "Linear"
	case 13:
		return "sRGB"
	case 14:
		return "BT.2020 10bit"
	case 15:
		return "BT.2020 12bit"
	case 16:
		return "PQ (HDR10)"
	case 18:
		return "HLG"
	default:
		if v == 2 {
			return "Unspecified"
		}
		return fmt.Sprintf("TC%d", v)
	}
}

// MatrixName names matrix coefficients.
func MatrixName(v int) string {
	switch v {
	case 0:
		return "Identity"
	case 1:
		return "BT.709"
	case 5:
		return "BT.601"
	case 6:
		return "SMPTE 170M"
	case 7:
		return "SMPTE 240M"
	case 9:
		return "BT.2020 non-const"
	case 10:
		return "BT.2020 const"
	case 14:
		return "ICtCp"
	default:
		if v == 2 {
			return "Unspecified"
		}
		return fmt.Sprintf("MC%d", v)
	}
}

// HDRName derives a compact HDR label from primaries/transfer.
func HDRName(primaries, transfer int) string {
	switch transfer {
	case 16:
		if primaries == 9 || primaries == 0 {
			return "HDR10"
		}
		return "PQ"
	case 18:
		return "HLG"
	case 14, 15:
		if primaries == 9 {
			return "BT.2020"
		}
	}
	if primaries == 9 {
		return "BT.2020 SDR"
	}
	return "SDR"
}

// ChromaName returns 4:2:0 / 4:2:2 / 4:4:4 / 4:0:0.
func ChromaName(chroma int, separate bool) string {
	if separate {
		return "4:4:4"
	}
	switch chroma {
	case 0:
		return "4:0:0"
	case 1:
		return "4:2:0"
	case 2:
		return "4:2:2"
	case 3:
		return "4:4:4"
	}
	return fmt.Sprintf("chroma%d", chroma)
}

// AACSampleRates is the AAC sampling frequency table.
var AACSampleRates = []int{96000, 88200, 64000, 48000, 44100, 32000, 24000, 22050, 16000, 12000, 11025, 8000, 7350}

// AACChannelConfigs maps channel_configuration to channel counts.
var AACChannelConfigs = map[int]int{0: 0, 1: 1, 2: 2, 3: 3, 4: 4, 5: 5, 6: 6, 7: 8, 11: 7, 12: 8, 13: 24, 14: 8}

// AACChannels returns a canonical channel count.
func AACChannels(cfg int) int {
	if n, ok := AACChannelConfigs[cfg]; ok {
		return n
	}
	return cfg
}

// AACCodecString builds the RFC 6381 AAC codec string.
func AACCodecString(aot int) string {
	if aot <= 0 {
		aot = 2
	}
	return fmt.Sprintf("mp4a.40.%d", aot)
}

// AACProfileName names MPEG-4 Audio Object Types.
func AACProfileName(aot int) string {
	switch aot {
	case 1:
		return "Main"
	case 2:
		return "LC"
	case 3:
		return "SSR"
	case 4:
		return "LTP"
	case 5:
		return "HE-AAC (SBR)"
	case 6:
		return "AAC Scalable"
	case 7:
		return "TwinVQ"
	case 17:
		return "ER AAC LC"
	case 23:
		return "ER AAC LD"
	case 29:
		return "HE-AACv2 (PS)"
	case 39:
		return "xHE-AAC"
	default:
		return fmt.Sprintf("AOT%d", aot)
	}
}

// AudioSpecificConfig holds decoded MPEG-4 AudioSpecificConfig fields.
type AudioSpecificConfig struct {
	AOT         int
	SampleRate  int
	ChannelCfg  int
	Channels    int
	ObjectType  int
	ExtendedAOT int
	Raw         []byte
}

// ParseAudioSpecificConfig parses an MPEG-4 AudioSpecificConfig (esds).
func ParseAudioSpecificConfig(b []byte) (*AudioSpecificConfig, bool) {
	if len(b) < 2 {
		return nil, false
	}
	r := NewBitReader(b)
	aot, ok := readAOT(r)
	if !ok {
		return nil, false
	}
	sfIdx := int(r.U(4))
	sr := 0
	if sfIdx == 15 {
		sr = int(r.U(24))
	} else if sfIdx < len(AACSampleRates) {
		sr = AACSampleRates[sfIdx]
	} else {
		return nil, false
	}
	chCfg := int(r.U(4))
	cfg := &AudioSpecificConfig{AOT: aot, SampleRate: sr, ChannelCfg: chCfg, Channels: AACChannels(chCfg), ObjectType: aot, ExtendedAOT: aot, Raw: append([]byte(nil), b...)}
	if aot == 5 || aot == 29 {
		// Explicit SBR/PS signaling: extensionSamplingFrequencyIndex comes
		// BEFORE extensionAudioObjectType in AudioSpecificConfig.
		extSfIdx := int(r.U(4))
		extSR := 0
		if extSfIdx == 15 {
			extSR = int(r.U(24))
		} else if extSfIdx < len(AACSampleRates) {
			extSR = AACSampleRates[extSfIdx]
		}
		ext, ok := readAOT(r)
		if ok {
			cfg.ExtendedAOT = ext
		}
		if ext == 22 {
			if v, ok := r.Bits(4); ok {
				cfg.ChannelCfg = int(v)
			}
		}
		if extSR > 0 {
			cfg.SampleRate = extSR
		}
		if cfg.ChannelCfg == 0 {
			if v, ok := r.Bits(4); ok {
				cfg.ChannelCfg = int(v)
			}
		}
		if aot == 29 {
			cfg.Channels = 2
		} else {
			cfg.Channels = AACChannels(cfg.ChannelCfg)
		}
		// AOT stays the signalled object type (5/29) so the codec string
		// matches mp4a.40.5 / mp4a.40.29 as required by RFC 6381 / HLS.
	}
	return cfg, true
}

func readAOT(r *BitReader) (int, bool) {
	v, ok := r.Bits(5)
	if !ok {
		return 0, false
	}
	aot := int(v)
	if aot == 31 {
		ext, ok := r.Bits(6)
		if !ok {
			return 0, false
		}
		aot = 32 + int(ext)
	}
	return aot, true
}

// ADTSHeader is a parsed ADTS frame header.
type ADTSHeader struct {
	ObjectType   int
	SampleRate   int
	ChannelCfg   int
	Channels     int
	FrameLength  int
	HeaderLength int
	Protection   bool
	NumRawBlocks int
	Samples      int
}

// ParseADTS parses an ADTS header at the start of b.
func ParseADTS(b []byte) (*ADTSHeader, bool) {
	if len(b) < 7 || b[0] != 0xFF || (b[1]&0xF6) != 0xF0 {
		return nil, false
	}
	protectionAbsent := b[1]&1 == 1
	profile := int((b[2] >> 6) & 3)
	sfIdx := int((b[2] >> 2) & 0x0f)
	if sfIdx >= len(AACSampleRates) {
		return nil, false
	}
	chCfg := int(((b[2] & 1) << 2) | ((b[3] >> 6) & 3))
	frameLen := int(b[3]&3)<<11 | int(b[4])<<3 | int(b[5]>>5)
	if frameLen < 7 {
		return nil, false
	}
	rawBlocks := int(b[6]&3) + 1
	h := &ADTSHeader{
		ObjectType:   profile + 1,
		SampleRate:   AACSampleRates[sfIdx],
		ChannelCfg:   chCfg,
		Channels:     AACChannels(chCfg),
		FrameLength:  int(b[3]&3)<<11 | int(b[4])<<3 | int(b[5]>>5),
		HeaderLength: 7,
		Protection:   !protectionAbsent,
		NumRawBlocks: rawBlocks,
		Samples:      1024 * rawBlocks,
	}
	if !protectionAbsent {
		h.HeaderLength = 9
	}
	if h.FrameLength < h.HeaderLength {
		return nil, false
	}
	return h, true
}

// MP3Header is a parsed MPEG audio frame header.
type MP3Header struct {
	Version     int // 1, 2, 25
	Layer       int // 1, 2, 3
	BitrateKbps int
	SampleRate  int
	Channels    int
	FrameLength int
	Samples     int
	CRC         bool
	Mode        string
}

var mp3Bitrates = [2][3][15]int{
	{ // MPEG 1: Layer I, II, III
		{0, 32, 64, 96, 128, 160, 192, 224, 256, 288, 320, 352, 384, 416, 448},
		{0, 32, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 384},
		{0, 32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320},
	},
	{ // MPEG 2/2.5: Layer I, II/III (III uses same table)
		{0, 32, 48, 56, 64, 80, 96, 112, 128, 144, 160, 176, 192, 224, 256},
		{0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160},
		{0, 8, 16, 24, 32, 40, 48, 56, 64, 80, 96, 112, 128, 144, 160},
	},
}

var mp3SampleRates = map[int][3]int{
	3: {44100, 48000, 32000}, // MPEG 1
	2: {22050, 24000, 16000}, // MPEG 2
	0: {11025, 12000, 8000},  // MPEG 2.5
}

// ParseMP3Header parses a 4-byte MPEG audio header.
func ParseMP3Header(b []byte) (*MP3Header, bool) {
	if len(b) < 4 || b[0] != 0xFF || b[1]&0xE0 != 0xE0 {
		return nil, false
	}
	verBits := int((b[1] >> 3) & 3)
	if verBits == 1 {
		return nil, false
	}
	layerBits := int((b[1] >> 1) & 3)
	if layerBits == 0 {
		return nil, false
	}
	layer := 4 - layerBits
	protAbsent := b[1]&1 == 1
	brIdx := int((b[2] >> 4) & 0x0f)
	srIdx := int((b[2] >> 2) & 3)
	if brIdx == 0 || brIdx == 15 || srIdx == 3 {
		return nil, false
	}
	version := 1
	verGroup := 0
	switch verBits {
	case 3:
		version, verGroup = 1, 0
	case 2:
		version, verGroup = 2, 1
	case 0:
		version, verGroup = 25, 1
	}
	sr := mp3SampleRates[int(verBits)][srIdx]
	br := mp3Bitrates[verGroup][layer-1][brIdx]
	if br == 0 || sr == 0 {
		return nil, false
	}
	pad := int((b[2] >> 1) & 1)
	mode := int((b[3] >> 6) & 3)
	h := &MP3Header{Version: version, Layer: layer, BitrateKbps: br, SampleRate: sr, Channels: 2, CRC: !protAbsent}
	if mode == 3 {
		h.Channels = 1
	}
	h.Mode = [...]string{"Stereo", "Joint Stereo", "Dual Channel", "Mono"}[mode]
	switch layer {
	case 1:
		h.FrameLength = (12*br*1000/sr + pad) * 4
		h.Samples = 384
	case 2:
		h.FrameLength = 144*br*1000/sr + pad
		h.Samples = 1152
	case 3:
		if version == 1 {
			h.FrameLength = 144*br*1000/sr + pad
			h.Samples = 1152
		} else {
			h.FrameLength = 72*br*1000/sr + pad
			h.Samples = 576
		}
	}
	if h.FrameLength < 4 {
		return nil, false
	}
	return h, true
}

// AC3Header holds AC-3 or E-AC-3 frame information.
type AC3Header struct {
	Enhanced    bool
	SampleRate  int
	BitrateKbps int
	Channels    int
	FrameSize   int
	Samples     int
	ACMODE      int
}

var ac3SampleRates = [3]int{48000, 44100, 32000}
var ac3Bitrates = []int{32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192, 224, 256, 320, 384, 448, 512, 576, 640}
var ac3FrameSizes = [3][38]int{
	{64, 64, 80, 80, 96, 96, 112, 112, 128, 128, 160, 160, 192, 192, 224, 224, 256, 256, 320, 320, 384, 384, 448, 448, 512, 512, 640, 640, 768, 768, 896, 896, 1024, 1024, 1152, 1152, 1280, 1280},
	{69, 70, 87, 88, 104, 105, 121, 122, 139, 140, 174, 175, 208, 209, 243, 244, 278, 279, 348, 349, 417, 418, 487, 488, 557, 558, 696, 697, 835, 836, 975, 976, 1114, 1115, 1253, 1254, 1393, 1394},
	{96, 96, 120, 120, 144, 144, 168, 168, 192, 192, 240, 240, 288, 288, 336, 336, 384, 384, 480, 480, 576, 576, 672, 672, 768, 768, 960, 960, 1152, 1152, 1344, 1344, 1536, 1536, 1728, 1728, 1920, 1920},
}

// AC3ChannelsFromACMOD maps acmod to channel count (without LFE).
var AC3ChannelsFromACMOD = [8]int{2, 1, 2, 3, 3, 4, 4, 5}

// ParseAC3 parses an AC-3 or E-AC-3 sync frame header.
func ParseAC3(b []byte) (*AC3Header, bool) {
	if len(b) < 7 || b[0] != 0x0B || b[1] != 0x77 {
		return nil, false
	}
	fscod := int(b[4] >> 6)
	frmsizecod := int(b[4] & 0x3f)
	// Disambiguate AC-3 vs E-AC-3: E-AC-3 uses fscod==2'b11, and its bsid
	// follows acmod/lfeon in byte 5; E-AC-3 bsid is typically 16 while AC-3
	// bsid is 8 (or lower). Also AC-3 frmsizecod must be < 38.
	if fscod == 3 || frmsizecod >= 38 || (b[5]>>3) == 16 {
		return parseEAC3(b)
	}
	h := &AC3Header{SampleRate: ac3SampleRates[fscod], BitrateKbps: ac3Bitrates[frmsizecod/2], FrameSize: ac3FrameSizes[fscod][frmsizecod], Samples: 1536}
	acmod := int(b[6] >> 5)
	h.ACMODE = acmod
	h.Channels = AC3ChannelsFromACMOD[acmod]
	if hasLFEByte(b[6], acmod) {
		h.Channels++
	}
	if h.FrameSize < 16 {
		return nil, false
	}
	return h, true
}

// hasLFEByte determines lfeon in syncframe byte 6 (after bsid/bsmod and
// acmod plus the conditional downmix fields).
func hasLFEByte(byte6 byte, acmod int) bool {
	switch acmod {
	case 0, 1: // cmixlev(2) + surmixlev(2) then lfeon
		return byte6&0x01 != 0
	case 2: // dsurmod(2) then lfeon
		return byte6&0x04 != 0
	default: // lfeon directly after acmod
		return byte6&0x10 != 0
	}
}

func parseEAC3(b []byte) (*AC3Header, bool) {
	if len(b) < 7 {
		return nil, false
	}
	r := NewBitReader(b[2:])
	// strmtyp 2, substreamid 3, frmsiz 11
	r.Skip(2 + 3)
	frmsiz := int(r.U(11)) + 1
	fscod := int(r.U(2))
	numblkscod := 3
	sr := 0
	if fscod == 3 {
		fscod2 := int(r.U(2))
		if fscod2 >= 3 {
			return nil, false
		}
		sr = ac3SampleRates[fscod2] / 2
		if sr == 0 {
			return nil, false
		}
	} else {
		sr = ac3SampleRates[fscod]
		numblkscod = int(r.U(2))
	}
	acmod := int(r.U(3))
	lfeon := r.U(1)
	r.Skip(5) // bsid (16 for E-AC-3)
	ch := AC3ChannelsFromACMOD[acmod]
	if lfeon == 1 {
		ch++
	}
	blocks := [...]int{1, 2, 3, 6}[numblkscod]
	h := &AC3Header{Enhanced: true, SampleRate: sr, Channels: ch, FrameSize: frmsiz * 2, Samples: 256 * blocks, ACMODE: acmod}
	if h.FrameSize < 16 || sr <= 0 {
		return nil, false
	}
	// Estimate bitrate from frame size, sample rate and samples per frame.
	h.BitrateKbps = int(math.Round(float64(h.FrameSize*8*sr) / float64(h.Samples) / 1000.0))
	return h, true
}

// LooksLikeADTS reports whether b starts with an ADTS sync word.
func LooksLikeADTS(b []byte) bool {
	if len(b) < 7 || b[0] != 0xFF || b[1]&0xF6 != 0xF0 {
		return false
	}
	// layer must be 00 and sampling frequency index < 13
	return (b[2]>>2)&0x0f < 13
}

// EOFPad avoids unused math import warnings on some build paths.

// UpperTrim is a small helper to normalise codec strings.
func UpperTrim(s string) string { return strings.ToUpper(strings.TrimSpace(s)) }
