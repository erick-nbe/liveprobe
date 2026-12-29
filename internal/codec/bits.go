// Package codec implements native bitstream parsers for the video and audio
// codecs commonly found in HLS/DASH streams (H.264, H.265, AAC, MP3, AC-3).
package codec

import "errors"

var ErrShort = errors.New("short bitstream")

// BitReader reads big-endian bits from a byte slice.
type BitReader struct {
	data []byte
	pos  int // bit position
}

func NewBitReader(b []byte) *BitReader { return &BitReader{data: b} }

func (r *BitReader) BitsLeft() int { return len(r.data)*8 - r.pos }
func (r *BitReader) Pos() int      { return r.pos }

func (r *BitReader) Bit() (uint32, bool) {
	if r.pos >= len(r.data)*8 {
		return 0, false
	}
	v := uint32((r.data[r.pos>>3] >> (7 - uint(r.pos&7))) & 1)
	r.pos++
	return v, true
}

func (r *BitReader) Flag() bool {
	v, _ := r.Bit()
	return v == 1
}

func (r *BitReader) Bits(n int) (uint32, bool) {
	if n == 0 {
		return 0, true
	}
	if n < 0 || n > 32 || r.pos+n > len(r.data)*8 {
		return 0, false
	}
	var v uint32
	for i := 0; i < n; i++ {
		v <<= 1
		v |= uint32((r.data[r.pos>>3] >> (7 - uint(r.pos&7))) & 1)
		r.pos++
	}
	return v, true
}

func (r *BitReader) Skip(n int) bool {
	if n < 0 || r.pos+n > len(r.data)*8 {
		return false
	}
	r.pos += n
	return true
}

// U(n) reads n bits, returning 0 on EOF.
func (r *BitReader) U(n int) uint32 {
	v, _ := r.Bits(n)
	return v
}

// UE reads an unsigned Exp-Golomb value.
func (r *BitReader) UE() (uint32, bool) {
	zeros := 0
	for {
		b, ok := r.Bit()
		if !ok {
			return 0, false
		}
		if b == 1 {
			break
		}
		zeros++
		if zeros > 31 {
			return 0, false
		}
	}
	var v uint32
	for i := 0; i < zeros; i++ {
		b, ok := r.Bit()
		if !ok {
			return 0, false
		}
		v = (v << 1) | b
	}
	return v + (1 << uint(zeros)) - 1, true
}

// SE reads a signed Exp-Golomb value.
func (r *BitReader) SE() (int32, bool) {
	v, ok := r.UE()
	if !ok {
		return 0, false
	}
	if v&1 == 1 {
		return int32((v + 1) / 2), true
	}
	return -int32(v / 2), true
}

// EBSPToRBSP removes emulation prevention bytes (0x00 0x00 0x03) from a NAL unit.
func EBSPToRBSP(b []byte) []byte {
	out := make([]byte, 0, len(b))
	zeros := 0
	for _, c := range b {
		if zeros >= 2 && c == 0x03 {
			zeros = 0
			continue
		}
		out = append(out, c)
		if c == 0 {
			zeros++
		} else {
			zeros = 0
		}
	}
	return out
}

// NALUnit is a NAL unit with a normalized Annex-B start code.
type NALUnit struct {
	Data []byte // NAL bytes including header, without start code
	Ref  []byte // RBSP (for parsers that need it)
}

// SplitAnnexB splits an Annex-B byte stream into NAL units.
func SplitAnnexB(b []byte) [][]byte {
	var out [][]byte
	i := 0
	n := len(b)
	start := -1
	for i < n {
		if b[i] == 0 && i+2 < n && b[i+1] == 0 {
			var scLen int
			if b[i+2] == 1 {
				scLen = 3
			} else if i+3 < n && b[i+2] == 0 && b[i+3] == 1 {
				scLen = 4
			}
			if scLen > 0 {
				if start >= 0 {
					end := i
					for end > start && b[end-1] == 0 {
						end--
					}
					if end > start {
						out = append(out, b[start:end])
					}
				}
				i += scLen
				start = i
				continue
			}
		}
		i++
	}
	if start >= 0 && start < n {
		end := n
		for end > start && b[end-1] == 0 {
			end--
		}
		if end > start {
			out = append(out, b[start:end])
		}
	}
	return out
}

// SplitLengthPrefixed splits length-prefixed NAL units (AVCC/HVCC).
// sizeLen is normally 4 (or 1/2 per the avcC/hvcC lengthSizeMinusOne field).
func SplitLengthPrefixed(b []byte, sizeLen int) [][]byte {
	if sizeLen < 1 || sizeLen > 4 {
		sizeLen = 4
	}
	var out [][]byte
	i := 0
	for i+sizeLen <= len(b) {
		n := 0
		for j := 0; j < sizeLen; j++ {
			n = (n << 8) | int(b[i+j])
		}
		i += sizeLen
		if n <= 0 || i+n > len(b) {
			break
		}
		out = append(out, b[i:i+n])
		i += n
	}
	return out
}

// ParseAVCC builds Annex-B bytes and NAL length size from an avcC config box.
type AVCDecoderConfig struct {
	ConfigurationVersion byte
	ProfileIDC           byte
	ConstraintFlags      byte
	LevelIDC             byte
	LengthSize           int
	SPS                  [][]byte
	PPS                  [][]byte
}

// ParseAVCC parses an AVCDecoderConfigurationRecord payload.
func ParseAVCC(b []byte) (*AVCDecoderConfig, error) {
	if len(b) < 7 {
		return nil, ErrShort
	}
	c := &AVCDecoderConfig{
		ConfigurationVersion: b[0],
		ProfileIDC:           b[1],
		ConstraintFlags:      b[2],
		LevelIDC:             b[3],
		LengthSize:           int(b[4]&3) + 1,
	}
	pos := 5
	numSPS := int(b[pos] & 0x1f)
	pos++
	for i := 0; i < numSPS; i++ {
		if pos+2 > len(b) {
			return c, nil
		}
		l := int(b[pos])<<8 | int(b[pos+1])
		pos += 2
		if pos+l > len(b) {
			return c, nil
		}
		c.SPS = append(c.SPS, append([]byte(nil), b[pos:pos+l]...))
		pos += l
	}
	if pos >= len(b) {
		return c, nil
	}
	numPPS := int(b[pos])
	pos++
	for i := 0; i < numPPS; i++ {
		if pos+2 > len(b) {
			return c, nil
		}
		l := int(b[pos])<<8 | int(b[pos+1])
		pos += 2
		if pos+l > len(b) {
			return c, nil
		}
		c.PPS = append(c.PPS, append([]byte(nil), b[pos:pos+l]...))
		pos += l
	}
	return c, nil
}

// HVCCDecoderConfig is a parsed HEVCDecoderConfigurationRecord.
type HVCCDecoderConfig struct {
	ConfigurationVersion byte
	ProfileSpace         int
	TierFlag             bool
	ProfileIDC           int
	CompatFlags          uint32
	ConstraintFlags      uint64 // 48 bits
	LevelIDC             int
	LengthSize           int
	SPS                  [][]byte
	PPS                  [][]byte
	VPS                  [][]byte
}

// ParseHVCC parses an hvcC payload.
func ParseHVCC(b []byte) (*HVCCDecoderConfig, error) {
	if len(b) < 23 {
		return nil, ErrShort
	}
	c := &HVCCDecoderConfig{}
	c.ConfigurationVersion = b[0]
	c.ProfileSpace = int(b[1] >> 6)
	c.TierFlag = (b[1] & 0x20) != 0
	c.ProfileIDC = int(b[1] & 0x1f)
	c.CompatFlags = uint32(b[2])<<24 | uint32(b[3])<<16 | uint32(b[4])<<8 | uint32(b[5])
	for i := 0; i < 6; i++ {
		c.ConstraintFlags = (c.ConstraintFlags << 8) | uint64(b[6+i])
	}
	c.LevelIDC = int(b[12])
	c.LengthSize = int(b[21]&3) + 1
	numArrays := int(b[22])
	pos := 23
	for a := 0; a < numArrays; a++ {
		if pos+3 > len(b) {
			return c, nil
		}
		nalType := int(b[pos] & 0x3f)
		numNalus := int(b[pos+1])<<8 | int(b[pos+2])
		pos += 3
		for i := 0; i < numNalus; i++ {
			if pos+2 > len(b) {
				return c, nil
			}
			l := int(b[pos])<<8 | int(b[pos+1])
			pos += 2
			if pos+l > len(b) {
				return c, nil
			}
			nal := append([]byte(nil), b[pos:pos+l]...)
			pos += l
			switch nalType {
			case 32:
				c.VPS = append(c.VPS, nal)
			case 33:
				c.SPS = append(c.SPS, nal)
			case 34:
				c.PPS = append(c.PPS, nal)
			}
		}
	}
	return c, nil
}

// ReverseBits32 reverses the bit order of a 32-bit value.
func ReverseBits32(v uint32) uint32 {
	v = (v&0x55555555)<<1 | (v>>1)&0x55555555
	v = (v&0x33333333)<<2 | (v>>2)&0x33333333
	v = (v&0x0F0F0F0F)<<4 | (v>>4)&0x0F0F0F0F
	v = (v&0x00FF00FF)<<8 | (v>>8)&0x00FF00FF
	return v<<16 | v>>16
}
