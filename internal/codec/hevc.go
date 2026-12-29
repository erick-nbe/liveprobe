package codec

import (
	"fmt"
	"strings"
)

// HEVCSPS holds parsed H.265 SPS data.
type HEVCSPS struct {
	ProfileSpace    int
	TierFlag        bool
	ProfileIDC      int
	CompatFlags     uint32
	ConstraintFlags uint64 // 48 bits: 4 source flags + 44 constraint flags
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
	Codec           string
	Profile         string
	Level           string
}

// ParseHEVCSPS parses a NAL unit whose type is 33 (SPS).
func ParseHEVCSPS(nal []byte) (*HEVCSPS, bool) {
	if len(nal) < 4 || (nal[0]>>1)&0x3f != 33 {
		return nil, false
	}
	return parseHEVCSPSRBSP(EBSPToRBSP(nal[2:]))
}

type hevcPTL struct {
	profileSpace int
	tier         bool
	profileIDC   int
	compat       uint32
	constraints  uint64
	levelIDC     int
}

// parseHEVCPTL reads profile_tier_level and advances r past sub-layer data.
func parseHEVCPTL(r *BitReader, maxSubLayersMinus1 int) (*hevcPTL, bool) {
	p := &hevcPTL{}
	space, ok := r.Bits(2)
	if !ok {
		return nil, false
	}
	p.profileSpace = int(space)
	p.tier = r.Flag()
	pidc, ok := r.Bits(5)
	if !ok {
		return nil, false
	}
	p.profileIDC = int(pidc)
	comp, ok := r.Bits(32)
	if !ok {
		return nil, false
	}
	p.compat = comp
	srcFlags, ok := r.Bits(4)
	if !ok {
		return nil, false
	}
	hi, ok1 := r.Bits(32)
	lo, ok2 := r.Bits(12)
	if !ok1 || !ok2 {
		return nil, false
	}
	p.constraints = (uint64(srcFlags) << 44) | (uint64(hi) << 12) | uint64(lo)
	lvl, ok := r.Bits(8)
	if !ok {
		return nil, false
	}
	p.levelIDC = int(lvl)
	subProfile := make([]bool, 8)
	subLevel := make([]bool, 8)
	for i := 0; i < maxSubLayersMinus1; i++ {
		subProfile[i] = r.Flag()
		subLevel[i] = r.Flag()
	}
	if maxSubLayersMinus1 > 0 {
		for i := maxSubLayersMinus1; i < 8; i++ {
			if !r.Skip(2) {
				return p, false
			}
		}
	}
	for i := 0; i < maxSubLayersMinus1; i++ {
		if subProfile[i] {
			if !r.Skip(88) { // 2+1+5+32 compat+4 source+44 constraint +8 level
				return p, false
			}
			// sub_layer_level_present_flag follows profile; skip logic below
			// handles level separately, so compensate: 88 included the level.
			// Actually 88 bits excludes the level (8 bits), handled by subLevel.
		}
		if subLevel[i] {
			if !r.Skip(8) {
				return p, false
			}
		}
	}
	return p, true
}

// ParseHEVCProfileTierLevel parses just the profile_tier_level block at the
// beginning of an SPS RBSP for codec strings.
func ParseHEVCProfileTierLevel(nal []byte) (codec string, profile, level string, ok bool) {
	if len(nal) < 4 || (nal[0]>>1)&0x3f != 33 {
		return "", "", "", false
	}
	s, ok := ParseHEVCSPS(nal)
	if !ok {
		return "", "", "", false
	}
	return s.Codec, s.Profile, s.Level, true
}

func parseHEVCSPSRBSP(b []byte) (*HEVCSPS, bool) {
	r := NewBitReader(b)
	s := &HEVCSPS{ChromaFormatIDC: 1, BitDepthLuma: 8, BitDepthChroma: 8, ColorPrimaries: 2, TransferChar: 2, MatrixCoeffs: 2}
	if !r.Skip(4) { // sps_video_parameter_set_id
		return nil, false
	}
	msl, ok := r.Bits(3)
	if !ok {
		return nil, false
	}
	r.Skip(1) // sps_temporal_id_nesting_flag
	ptl, ok := parseHEVCPTL(r, int(msl))
	if !ok {
		return nil, false
	}
	s.ProfileSpace, s.ProfileIDC, s.CompatFlags, s.ConstraintFlags, s.TierFlag, s.LevelIDC = ptl.profileSpace, ptl.profileIDC, ptl.compat, ptl.constraints, ptl.tier, ptl.levelIDC
	if _, ok := r.UE(); !ok { // sps_seq_parameter_set_id
		return nil, false
	}
	chroma, ok := r.UE()
	if !ok || chroma > 3 {
		return nil, false
	}
	s.ChromaFormatIDC = int(chroma)
	if chroma == 3 {
		s.SeparateColour = r.Flag()
	}
	w, ok1 := r.UE()
	h, ok2 := r.UE()
	if !ok1 || !ok2 {
		return nil, false
	}
	subW, subH := 1, 1
	if !s.SeparateColour {
		switch chroma {
		case 1:
			subW, subH = 2, 2
		case 2:
			subW, subH = 2, 1
		}
	}
	cropL, cropR, cropT, cropB := uint32(0), uint32(0), uint32(0), uint32(0)
	if r.Flag() {
		cropL, _ = r.UE()
		cropR, _ = r.UE()
		cropT, _ = r.UE()
		cropB, _ = r.UE()
	}
	s.Width = int(w) - int(cropL+cropR)*subW
	s.Height = int(h) - int(cropT+cropB)*subH
	bdl, ok1 := r.UE()
	bdc, ok2 := r.UE()
	if !ok1 || !ok2 {
		return nil, false
	}
	s.BitDepthLuma = int(bdl) + 8
	s.BitDepthChroma = int(bdc) + 8
	log2MaxPOC, ok := r.UE() // log2_max_pic_order_cnt_lsb_minus4
	if !ok || log2MaxPOC > 12 {
		return nil, false
	}
	subLayerOrdering := r.Flag()
	start := int(msl)
	if subLayerOrdering {
		start = 0
	}
	for i := start; i <= int(msl); i++ {
		for j := 0; j < 3; j++ {
			if _, ok := r.UE(); !ok {
				return nil, false
			}
		}
	}
	for i := 0; i < 6; i++ {
		if _, ok := r.UE(); !ok {
			return nil, false
		}
	}
	if r.Flag() { // scaling_list_enabled_flag
		if r.Flag() { // sps_scaling_list_data_present_flag
			if !skipHEVCScalingListData(r) {
				return nil, false
			}
		}
	}
	r.Skip(1)     // amp_enabled_flag
	r.Skip(1)     // sample_adaptive_offset_enabled_flag
	if r.Flag() { // pcm_enabled_flag
		if !r.Skip(4 + 4) {
			return nil, false
		}
		if _, ok := r.UE(); !ok {
			return nil, false
		}
		if _, ok := r.UE(); !ok {
			return nil, false
		}
		r.Skip(1)
	}
	numRPS, ok := r.UE()
	if !ok || numRPS > 64 {
		return nil, false
	}
	rpsList := make([]hevcRPS, 0, numRPS+1)
	rpsList = append(rpsList, hevcRPS{})
	for i := 0; i < int(numRPS); i++ {
		rps, ok := parseShortTermRPS(r, i, rpsList)
		if !ok {
			return nil, false
		}
		rpsList = append(rpsList, rps)
	}
	if r.Flag() { // long_term_ref_pics_present_flag
		n, ok := r.UE()
		if !ok || n > 32 {
			return nil, false
		}
		for i := 0; i < int(n); i++ {
			if !r.Skip(int(log2MaxPOC) + 4) {
				return nil, false
			}
			r.Skip(1)
		}
	}
	r.Skip(1)     // sps_temporal_mvp_enabled_flag
	r.Skip(1)     // strong_intra_smoothing_enabled_flag
	if r.Flag() { // vui_parameters_present_flag
		parseHEVCVUI(r, s)
	}
	s.Codec = HEVCCodecString(s.ProfileSpace, s.ProfileIDC, s.CompatFlags, s.TierFlag, s.LevelIDC, s.ConstraintFlags)
	s.Profile = HEVCProfileName(s.ProfileIDC)
	s.Level = HEVCTierLevel(s.TierFlag, s.LevelIDC)
	return s, s.Width > 0 && s.Height > 0
}

type hevcRPS struct {
	neg, pos int
	numDelta int
}

func parseShortTermRPS(r *BitReader, idx int, list []hevcRPS) (hevcRPS, bool) {
	var out hevcRPS
	if idx != 0 && r.Flag() { // inter_ref_pic_set_prediction_flag
		ref := list[idx-1]
		r.Skip(1) // delta_rps_sign
		if _, ok := r.UE(); !ok {
			return out, false
		}
		count := 0
		for j := 0; j <= ref.numDelta; j++ {
			used := r.Flag()
			if used {
				count++
			} else if r.Flag() {
				count++
			}
		}
		out.numDelta = count
		out.neg = (count + 1) / 2
		out.pos = count - out.neg
		return out, true
	}
	nNeg, ok1 := r.UE()
	nPos, ok2 := r.UE()
	if !ok1 || !ok2 || nNeg > 16 || nPos > 16 {
		return out, false
	}
	for i := 0; i < int(nNeg); i++ {
		if _, ok := r.UE(); !ok {
			return out, false
		}
		r.Skip(1)
	}
	for i := 0; i < int(nPos); i++ {
		if _, ok := r.UE(); !ok {
			return out, false
		}
		r.Skip(1)
	}
	return hevcRPS{neg: int(nNeg), pos: int(nPos), numDelta: int(nNeg + nPos)}, true
}

func skipHEVCScalingListData(r *BitReader) bool {
	for sizeID := 0; sizeID < 4; sizeID++ {
		step := 1
		if sizeID == 3 {
			step = 3
		}
		for matrixID := 0; matrixID < 6; matrixID += step {
			if !r.Flag() { // scaling_list_pred_mode_flag
				if _, ok := r.UE(); !ok {
					return false
				}
			} else {
				coefNum := 1 << (4 + (sizeID << 1))
				if coefNum > 64 {
					coefNum = 64
				}
				if sizeID > 1 {
					if _, ok := r.SE(); !ok {
						return false
					}
				}
				for i := 0; i < coefNum; i++ {
					if _, ok := r.SE(); !ok {
						return false
					}
				}
			}
		}
	}
	return true
}

func parseHEVCVUI(r *BitReader, s *HEVCSPS) {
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
		r.Skip(3)
		r.Skip(1)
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
	r.Skip(1)     // neutral_chroma_indication_flag
	r.Skip(1)     // field_seq_flag
	r.Skip(1)     // frame_field_info_present_flag
	if r.Flag() { // default_display_window_flag
		r.UE()
		r.UE()
		r.UE()
		r.UE()
	}
	if r.Flag() { // vui_timing_info_present_flag
		numUnits, _ := r.Bits(32)
		timeScale, _ := r.Bits(32)
		if numUnits > 0 && timeScale > 0 {
			f := float64(timeScale) / float64(numUnits)
			if f > 0 && f <= 240 {
				s.FPS = f
			}
		}
	}
}

// HEVCCodecString builds the ISO/IEC 14496-15 codec string (hvc1.1.6.L93.B0).
func HEVCCodecString(profileSpace, profileIDC int, compat uint32, tier bool, levelIDC int, constraints uint64) string {
	var b strings.Builder
	b.WriteString("hvc1.")
	if profileSpace > 0 && profileSpace <= 3 {
		b.WriteByte(byte('A' + profileSpace - 1))
	}
	fmt.Fprintf(&b, "%d.%X.", profileIDC, ReverseBits32(compat))
	if tier {
		b.WriteByte('H')
	} else {
		b.WriteByte('L')
	}
	fmt.Fprintf(&b, "%d", levelIDC)
	if constraints != 0 {
		var bytes [6]byte
		for i := 0; i < 6; i++ {
			bytes[i] = byte(constraints >> uint(40-8*i))
		}
		end := 6
		for end > 0 && bytes[end-1] == 0 {
			end--
		}
		b.WriteByte('.')
		for i := 0; i < end; i++ {
			fmt.Fprintf(&b, "%02X", bytes[i])
		}
	}
	return b.String()
}

// HEVCProfileName maps profile_idc to a readable name.
func HEVCProfileName(p int) string {
	switch p {
	case 1:
		return "Main"
	case 2:
		return "Main 10"
	case 3:
		return "Main Still Picture"
	case 4:
		return "Range Extensions"
	case 5:
		return "High Throughput"
	case 6:
		return "Multiview Main"
	case 7:
		return "Scalable Main"
	case 8:
		return "3D Main"
	case 9:
		return "Screen Content Coding"
	default:
		return fmt.Sprintf("Profile %d", p)
	}
}

// HEVCTierLevel formats tier + level, e.g. L4.0 or H5.1.
func HEVCTierLevel(tier bool, level int) string {
	t := "L"
	if tier {
		t = "H"
	}
	return fmt.Sprintf("%s%.1f", t, float64(level)/30.0)
}

// HEVCSliceInfo parses first_slice_segment_in_pic_flag and slice_type from a
// VCL NAL unit. slice_type is only valid when firstSlice is true.
func HEVCSliceInfo(nal []byte) (firstSlice bool, sliceType uint32, ok bool) {
	if len(nal) < 3 {
		return false, 0, false
	}
	nalType := (nal[0] >> 1) & 0x3f
	if nalType >= 32 {
		return false, 0, false
	}
	r := NewBitReader(EBSPToRBSP(nal[2:]))
	first, ok := r.Bit()
	if !ok {
		return false, 0, false
	}
	if first == 0 {
		return false, 0, true
	}
	if nalType >= 16 && nalType <= 23 { // IRAP picture
		r.Bit() // no_output_of_prior_pics_flag
	}
	if _, ok := r.UE(); !ok { // slice_pic_parameter_set_id
		return true, 0, false
	}
	st, ok := r.UE()
	return true, st, ok
}

// HEVCIsIRAP reports whether a NAL type is an intra random access point.
func HEVCIsIRAP(nalType byte) bool { return nalType >= 16 && nalType <= 23 }

// HEVCIsIDR reports whether a NAL type is IDR.
func HEVCIsIDR(nalType byte) bool { return nalType == 19 || nalType == 20 }

// HEVCIsCRA reports whether a NAL type is CRA.
func HEVCIsCRA(nalType byte) bool { return nalType == 21 }
