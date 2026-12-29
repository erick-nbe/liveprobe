package media

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/binary"

	"liveprobe/internal/codec"
)

// sampleAES implements HLS SAMPLE-AES (Apple FairPlay style) sample-level
// AES-128-CBC decryption for MPEG-TS elementary streams.
type sampleAES struct {
	block cipher.Block
	iv    [16]byte
}

func newSampleAES(key, iv []byte) *sampleAES {
	if len(key) != 16 || len(iv) < 16 {
		return nil
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil
	}
	s := &sampleAES{block: block}
	copy(s.iv[:], iv[:16])
	return s
}

func (s *sampleAES) decryptFullCBC(buf []byte) {
	if len(buf) < 16 {
		return
	}
	chain := &cbcChain{block: s.block}
	chain.reset(s.iv[:])
	n := len(buf) / 16 * 16
	for off := 0; off < n; off += 16 {
		chain.decryptBlock(buf[off:off+16], buf[off:off+16])
	}
}

func (s *sampleAES) decryptCBC19(buf []byte) {
	if len(buf) < 16 {
		return
	}
	chain := &cbcChain{block: s.block}
	chain.reset(s.iv[:])
	for pos := 0; pos+16 < len(buf); pos += 160 {
		chain.decryptBlock(buf[pos:pos+16], buf[pos:pos+16])
	}
}

func findAnnexBStartCode(data []byte, from int) (scStart, payloadStart int, ok bool) {
	start := from
	if start < 2 {
		start = 2
	}
	for i := start; i < len(data); i++ {
		if data[i] != 0x01 || data[i-1] != 0 || data[i-2] != 0 {
			continue
		}
		sc := i - 2
		if i >= 3 && data[i-3] == 0 {
			sc = i - 3
		}
		return sc, i + 1, true
	}
	return 0, 0, false
}

func isSampleAESEncryptedNAL(hevc bool, nal []byte) bool {
	if len(nal) <= 48 {
		return false
	}
	if !hevc {
		nt := nal[0] & 0x1f
		return nt == 1 || nt == 5
	}
	nt := (nal[0] >> 1) & 0x3f
	return nt <= 9 || (nt >= 16 && nt <= 21)
}

// decryptVideoAnnexB decrypts H.264/HEVC Annex-B NAL units in one PES payload.
func (s *sampleAES) decryptVideoAnnexB(data []byte, hevc bool) ([]byte, int) {
	_, firstPayload, ok := findAnnexBStartCode(data, 0)
	if !ok {
		return data, 0
	}
	out := make([]byte, 0, len(data)+64)
	out = append(out, data[:firstPayload]...)
	nalStart := firstPayload
	decrypted := 0
	for {
		scStart, nextPayload, hasNext := findAnnexBStartCode(data, nalStart)
		nalEnd := len(data)
		if hasNext {
			nalEnd = scStart
		}
		nal := data[nalStart:nalEnd]
		if len(nal) > 0 && isSampleAESEncryptedNAL(hevc, nal) {
			scratch := codec.EBSPToRBSP(nal)
			if len(scratch) > 48 {
				s.decryptCBC19(scratch[32:])
				out = append(out, scratch...)
				decrypted++
			} else {
				out = append(out, nal...)
			}
		} else {
			out = append(out, nal...)
		}
		if !hasNext {
			break
		}
		out = append(out, data[scStart:nextPayload]...)
		nalStart = nextPayload
	}
	return out, decrypted
}

// decryptAudio decrypts AC-3/E-AC-3 or ADTS AAC frames in a PES payload.
func (s *sampleAES) decryptAudio(data []byte, family string) ([]byte, int) {
	out := make([]byte, 0, len(data)+64)
	pos := 0
	frames := 0
	for pos < len(data) {
		if pos+10 <= len(data) && string(data[pos:pos+3]) == "ID3" {
			sz := int(data[pos+6]&0x7f)<<21 | int(data[pos+7]&0x7f)<<14 | int(data[pos+8]&0x7f)<<7 | int(data[pos+9]&0x7f)
			end := pos + 10 + sz
			if end > len(data) {
				end = len(data)
			}
			out = append(out, data[pos:end]...)
			pos = end
			continue
		}
		switch family {
		case "ac3", "eac3":
			if h, ok := codec.ParseAC3(data[pos:]); ok && h.FrameSize > 0 && pos+h.FrameSize <= len(data) {
				start := len(out)
				out = append(out, data[pos:pos+h.FrameSize]...)
				if h.FrameSize > 16 {
					s.decryptFullCBC(out[start+16 : start+h.FrameSize])
				}
				pos += h.FrameSize
				frames++
				continue
			}
		case "aac":
			if h, ok := codec.ParseADTS(data[pos:]); ok && h.FrameLength > 0 && pos+h.FrameLength <= len(data) {
				start := len(out)
				out = append(out, data[pos:pos+h.FrameLength]...)
				leader := h.HeaderLength + 16
				if h.FrameLength > leader {
					s.decryptFullCBC(out[start+leader : start+h.FrameLength])
				}
				pos += h.FrameLength
				frames++
				continue
			}
		}
		out = append(out, data[pos])
		pos++
	}
	return out, frames
}

// sampleAESInitData is a small helper for tests/engine wiring.
func sampleAESInitData(key, iv []byte) *InitData {
	return &InitData{SampleAESKey: append([]byte(nil), key...), SampleAESIV: append([]byte(nil), iv...)}
}

var _ = binary.BigEndian
