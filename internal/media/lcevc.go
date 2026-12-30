package media

import (
	"encoding/binary"
	"fmt"
	"strings"

	"liveprobe/internal/codec"
)

// LCEVC payload block types (ISO/IEC 23094-2).
const (
	lcevcPayloadSequenceConfig = 0
	lcevcPayloadGlobalConfig   = 1
	lcevcPayloadPictureConfig  = 2
	lcevcPayloadEncodedData    = 3
	lcevcPayloadEncodedTiled   = 4
	lcevcPayloadAdditionalInfo = 5
	lcevcPayloadFiller         = 6
)

type lcevcBlock struct {
	typ     int
	payload []byte
}

type lcevcParsed struct {
	nals           int
	keyframe       bool
	pictures       int
	noEnhancement  int
	encodedBlocks  int
	encodedBytes   int
	paramSetBlocks int
	totalBlocks    int
	totalBytes     int

	hasSC     bool
	scProfile int
	scLevel   int

	hasGC      bool
	gcWidth    int
	gcHeight   int
	gcChroma   int
	gcBitDepth int
	gcResType  int
}

// lcevcResolutionTypes mirrors ISO/IEC 23094-2 Table 4 resolution_type values
// (as used by FFmpeg ff_lcevc_resolution_type).
var lcevcResolutionTypes = [63][2]int{
	{0, 0}, {360, 200}, {400, 240}, {480, 320}, {640, 360}, {640, 480},
	{768, 480}, {800, 600}, {852, 480}, {854, 480}, {856, 480}, {960, 540},
	{960, 640}, {1024, 576}, {1024, 600}, {1024, 768}, {1152, 864}, {1280, 720},
	{1280, 800}, {1280, 1024}, {1360, 768}, {1366, 768}, {1400, 1050}, {1440, 900},
	{1600, 1200}, {1680, 1050}, {1920, 1080}, {1920, 1200}, {2048, 1080}, {2048, 1152},
	{2048, 1536}, {2160, 1440}, {2560, 1440}, {2560, 1600}, {2560, 2048}, {3200, 1800},
	{3200, 2048}, {3200, 2400}, {3440, 1440}, {3840, 1600}, {3840, 2160}, {3840, 2400},
	{4096, 2160}, {4096, 3072}, {5120, 2880}, {5120, 3200}, {5120, 4096}, {6400, 4096},
	{6400, 4800}, {7680, 4320}, {7680, 4800},
}

func splitLCEVCNALsStrict(data []byte, sizeLen int) ([][]byte, error) {
	if sizeLen < 1 || sizeLen > 4 {
		sizeLen = 4
	}
	var nals [][]byte
	pos := 0
	for pos < len(data) {
		if pos+sizeLen > len(data) {
			return nals, fmt.Errorf("truncated NAL length at sample offset %d", pos)
		}
		n := 0
		for j := 0; j < sizeLen; j++ {
			n = (n << 8) | int(data[pos+j])
		}
		pos += sizeLen
		if n <= 0 || pos+n > len(data) {
			return nals, fmt.Errorf("invalid NAL length %d at sample offset %d", n, pos-sizeLen)
		}
		nals = append(nals, data[pos:pos+n])
		pos += n
	}
	return nals, nil
}

// parseLCEVCBlocks extracts the process-data blocks carried inside an LCEVC
// NAL unit after emulation-prevention removal. The trailing RBSP stop byte is
// tolerated (consumed when it is 0x80 or 0x00).
func parseLCEVCBlocks(rbsp []byte) ([]lcevcBlock, error) {
	var blocks []lcevcBlock
	pos := 0
	for pos < len(rbsp) {
		if len(rbsp)-pos == 1 {
			b := rbsp[pos]
			if b == 0x80 || b == 0x00 {
				pos++
				break
			}
			return nil, fmt.Errorf("unexpected trailing byte 0x%02x", b)
		}
		b0 := rbsp[pos]
		pos++
		sizeType := int(b0 >> 5)
		payloadType := int(b0 & 0x1f)
		if sizeType == 6 {
			return nil, fmt.Errorf("reserved payload size type 6")
		}
		size := sizeType
		if sizeType == 7 {
			var val uint64
			done := false
			for i := 0; i < 10; i++ {
				if pos >= len(rbsp) {
					return nil, fmt.Errorf("truncated multi-byte payload size")
				}
				b := rbsp[pos]
				pos++
				val = (val << 7) | uint64(b&0x7f)
				if b&0x80 == 0 {
					done = true
					break
				}
			}
			if !done {
				return nil, fmt.Errorf("unterminated multi-byte payload size")
			}
			if val > uint64(len(rbsp)) {
				return nil, fmt.Errorf("payload size %d too large", val)
			}
			size = int(val)
		}
		if size < 0 || pos+size > len(rbsp) {
			return nil, fmt.Errorf("payload type %d size %d exceeds NAL (%d bytes left)", payloadType, size, len(rbsp)-pos)
		}
		if payloadType > lcevcPayloadFiller {
			return nil, fmt.Errorf("unsupported payload type %d", payloadType)
		}
		payload := rbsp[pos : pos+size]
		pos += size
		blocks = append(blocks, lcevcBlock{typ: payloadType, payload: payload})
	}
	return blocks, nil
}

func parseLCEVCGCBlock(payload []byte, st *lcevcParsed) error {
	r := codec.NewBitReader(payload)
	processed, ok := r.Bit()
	if !ok {
		return fmt.Errorf("short global_config block")
	}
	resType, ok := r.Bits(6)
	if !ok {
		return fmt.Errorf("short global_config resolution_type")
	}
	if !r.Skip(1) {
		return fmt.Errorf("short global_config")
	}
	chroma, ok := r.Bits(2)
	if !ok || !r.Skip(2) {
		return fmt.Errorf("short global_config chroma")
	}
	depth, ok := r.Bits(2)
	if !ok {
		return fmt.Errorf("short global_config depth")
	}
	st.hasGC = true
	st.gcResType = int(resType)
	st.gcChroma = int(chroma)
	st.gcBitDepth = 8 + 2*int(depth)
	if resType < 63 {
		st.gcWidth = lcevcResolutionTypes[resType][0]
		st.gcHeight = lcevcResolutionTypes[resType][1]
	} else {
		// Custom resolution: skip optional fields up to custom width/height.
		temporalFlag, ok := r.Bit()
		if !ok || !r.Skip(3) {
			return fmt.Errorf("short global_config custom header")
		}
		upsample, ok := r.Bits(3)
		if !ok {
			return fmt.Errorf("short global_config upsample_type")
		}
		level1Flag, ok := r.Bit()
		if !ok || !r.Skip(4) {
			return fmt.Errorf("short global_config level1 header")
		}
		tileDims, ok := r.Bits(2)
		if !ok || !r.Skip(4) {
			return fmt.Errorf("short global_config tile header")
		}
		if processed == 1 {
			if !r.Skip(8) {
				return fmt.Errorf("short global_config planes_type")
			}
		}
		if temporalFlag == 1 {
			if !r.Skip(8) {
				return fmt.Errorf("short global_config temporal modifier")
			}
		}
		if upsample == 4 {
			if !r.Skip(64) {
				return fmt.Errorf("short global_config upsampler coefficients")
			}
		}
		if level1Flag == 1 {
			if !r.Skip(8) {
				return fmt.Errorf("short global_config level1 filtering")
			}
		}
		if tileDims > 0 {
			if tileDims == 3 {
				if !r.Skip(32) {
					return fmt.Errorf("short global_config tile dimensions")
				}
			}
			if !r.Skip(8) {
				return fmt.Errorf("short global_config tile entropy")
			}
		}
		w, ok1 := r.Bits(16)
		h, ok2 := r.Bits(16)
		if !ok1 || !ok2 {
			return fmt.Errorf("short global_config custom dimensions")
		}
		st.gcWidth, st.gcHeight = int(w), int(h)
	}
	return nil
}

func parseLCEVCSampleData(data []byte, sizeLen int) (lcevcParsed, error) {
	var out lcevcParsed
	nals, err := splitLCEVCNALsStrict(data, sizeLen)
	if err != nil {
		return out, err
	}
	if len(nals) == 0 {
		return out, fmt.Errorf("sample has no LCEVC NAL units")
	}
	for _, nal := range nals {
		if len(nal) < 2 {
			return out, fmt.Errorf("LCEVC NAL shorter than 2-byte header")
		}
		h := binary.BigEndian.Uint16(nal[:2])
		if h&0x8000 != 0 || h&0x4000 == 0 {
			return out, fmt.Errorf("invalid LCEVC NAL header 0x%04x", h)
		}
		nt := int((h >> 9) & 0x1f)
		if nt != 28 && nt != 29 { // NON_IDR / IDR
			return out, fmt.Errorf("unsupported LCEVC VCL NAL type %d", nt)
		}
		out.nals++
		if nt == 29 {
			out.keyframe = true
		}
		body := codec.EBSPToRBSP(nal[2:])
		blocks, berr := parseLCEVCBlocks(body)
		if berr != nil {
			return out, fmt.Errorf("NAL type %d: %w", nt, berr)
		}
		for _, b := range blocks {
			out.totalBlocks++
			out.totalBytes += len(b.payload)
			switch b.typ {
			case lcevcPayloadSequenceConfig:
				out.paramSetBlocks++
				if len(b.payload) < 1 {
					return out, fmt.Errorf("empty sequence_config block")
				}
				profile := int(b.payload[0] >> 4)
				level := int(b.payload[0] & 0x0f)
				if profile != 15 && level != 15 {
					out.hasSC = true
					out.scProfile, out.scLevel = profile, level
				}
			case lcevcPayloadGlobalConfig:
				out.paramSetBlocks++
				if err := parseLCEVCGCBlock(b.payload, &out); err != nil {
					return out, err
				}
			case lcevcPayloadPictureConfig:
				if len(b.payload) < 1 {
					return out, fmt.Errorf("empty picture_config block")
				}
				out.pictures++
				if b.payload[0]&0x80 != 0 {
					out.noEnhancement++
				}
			case lcevcPayloadEncodedData, lcevcPayloadEncodedTiled:
				out.encodedBlocks++
				out.encodedBytes += len(b.payload)
			case lcevcPayloadAdditionalInfo, lcevcPayloadFiller:
				// counted in totalBlocks/totalBytes only
			}
		}
	}
	return out, nil
}

// parseLCEVCSample parses one LCEVC enhancement sample, updates aggregate
// counters and validates parameter sets in the sample against lvcC.
func (m *MP4Incremental) parseLCEVCSample(tr *MP4Track, data []byte) (key, parsedVCL, isB bool, sliceName, summary string) {
	m.lcevcTrack = true
	p, err := parseLCEVCSampleData(data, tr.LengthSize)
	if err != nil {
		m.lcevcSampleErrors++
		m.warnOnce("LCEVC sample parse error: " + err.Error())
		return false, false, false, "", "LCEVC malformed"
	}
	m.lcevcNals += p.nals
	m.lcevcPictures += p.pictures
	if p.keyframe {
		m.lcevcKeyframes++
		m.idrFrames++
		m.hasIDR = true
		key = true
	}
	m.lcevcNoEnhancement += p.noEnhancement
	m.lcevcEncodedBlocks += p.encodedBlocks
	m.lcevcEncodedBytes += p.encodedBytes
	m.lcevcParamSets += p.paramSetBlocks
	if p.keyframe || p.pictures > 0 {
		parsedVCL = true
	}
	kind := "NON-IDR"
	if p.keyframe {
		kind = "IDR"
	}
	if p.keyframe {
		sliceName = "I"
	} else if p.pictures > 0 {
		sliceName = "P"
	}
	// An enhancement picture (no_enhancement_bit_flag == 0) must carry encoded
	// enhancement data in the same access unit.
	if p.pictures > 0 && p.pictures > p.noEnhancement && p.encodedBlocks == 0 {
		m.lcevcSampleErrors++
		m.warnOnce("LCEVC enhancement picture without encoded_data block")
	}
	if tr != nil && tr.LCEVCHasConfig {
		m.checkLCEVCConfig(tr, p)
	}
	summary = fmt.Sprintf("LCEVC %s %d block(s) %dB", kind, p.totalBlocks, p.totalBytes)
	if p.noEnhancement > 0 {
		summary += fmt.Sprintf(" (%d no-enhancement)", p.noEnhancement)
	}
	return key, parsedVCL, false, sliceName, summary
}

func (m *MP4Incremental) checkLCEVCConfig(tr *MP4Track, p lcevcParsed) {
	if p.hasSC && tr.LCEVCProfileIDC >= 0 && tr.LCEVCLevelIDC >= 0 {
		if p.scProfile != tr.LCEVCProfileIDC || p.scLevel != tr.LCEVCLevelIDC {
			m.lcevcConfigErrors++
			m.warnOnce(fmt.Sprintf("LCEVC sequence_config mismatch: sample %d/%d vs lvcC %d/%d",
				p.scProfile, p.scLevel, tr.LCEVCProfileIDC, tr.LCEVCLevelIDC))
		}
	}
	if p.hasGC {
		if tr.LCEVCWidth > 0 && tr.LCEVCHeight > 0 && p.gcWidth > 0 && p.gcHeight > 0 &&
			(p.gcWidth != tr.LCEVCWidth || p.gcHeight != tr.LCEVCHeight) {
			m.lcevcConfigErrors++
			m.warnOnce(fmt.Sprintf("LCEVC global_config resolution mismatch: sample %dx%d vs lvcC %dx%d",
				p.gcWidth, p.gcHeight, tr.LCEVCWidth, tr.LCEVCHeight))
		}
		if tr.LCEVCChromaIDC > 0 && p.gcChroma != tr.LCEVCChromaIDC {
			m.lcevcConfigErrors++
			m.warnOnce(fmt.Sprintf("LCEVC global_config chroma mismatch: sample %d vs lvcC %d", p.gcChroma, tr.LCEVCChromaIDC))
		}
		if tr.LCEVCBitDepth > 0 && p.gcBitDepth > 0 && p.gcBitDepth != tr.LCEVCBitDepth {
			m.lcevcConfigErrors++
			m.warnOnce(fmt.Sprintf("LCEVC global_config bit depth mismatch: sample %d-bit vs lvcC %d-bit", p.gcBitDepth, tr.LCEVCBitDepth))
		}
	}
}

var _ = strings.Builder{}
