package media

import (
	"encoding/binary"
	"fmt"

	"liveprobe/internal/codec"
	"liveprobe/internal/model"
)

type av1Config struct {
	profile   int
	level     int
	tier      string
	bitDepth  int
	mono      bool
	chromaX   int
	chromaY   int
	chromaPos int
	ok        bool
}

// parseAV1CodecPrivate decodes the AV1CodecConfigurationRecord (av1C payload)
// stored in WebM CodecPrivate or an MP4 av1C box.
func parseAV1CodecPrivate(cp []byte) av1Config {
	var c av1Config
	if len(cp) < 4 {
		return c
	}
	if cp[0]&0x80 == 0 {
		return c
	}
	c.profile = int(cp[1] >> 5)
	c.level = int(cp[1] & 0x1f)
	c.tier = "M"
	if cp[2]&0x80 != 0 {
		c.tier = "H"
	}
	c.bitDepth = 8
	if cp[2]&0x40 != 0 {
		c.bitDepth = 10
		if cp[2]&0x20 != 0 {
			c.bitDepth = 12
		}
	}
	c.mono = cp[2]&0x10 != 0
	c.chromaX = int((cp[2] >> 3) & 1)
	c.chromaY = int((cp[2] >> 2) & 1)
	c.chromaPos = int(cp[2] & 3)
	c.ok = true
	return c
}

func av1ChromaName(c av1Config) string {
	if c.mono {
		return "4:0:0"
	}
	switch {
	case c.chromaX == 1 && c.chromaY == 1:
		return "4:2:0"
	case c.chromaX == 1 && c.chromaY == 0:
		return "4:2:2"
	default:
		return "4:4:4"
	}
}

func av1CodecString(c av1Config, cp, tc, mc, fullRange int) string {
	mono := 0
	cx, cy, pos := c.chromaX, c.chromaY, c.chromaPos
	if c.mono {
		mono = 1
		cx, cy, pos = 0, 0, 0
	}
	return fmt.Sprintf("av01.%d.%02d%s.%02d.%d.%d%d%d.%02d.%02d.%02d.%d",
		c.profile, c.level, c.tier, c.bitDepth, mono, cx, cy, pos, cp, tc, mc, fullRange)
}

type opusHead struct {
	version       int
	channels      int
	preSkip       int
	inputRate     int
	outputGain    int16
	mappingFamily int
	streams       int
	coupled       int
	ok            bool
}

func parseOpusHead(cp []byte) opusHead {
	var o opusHead
	if len(cp) < 19 || string(cp[:8]) != "OpusHead" {
		return o
	}
	o.version = int(cp[8])
	o.channels = int(cp[9])
	o.preSkip = int(binary.LittleEndian.Uint16(cp[10:12]))
	o.inputRate = int(binary.LittleEndian.Uint32(cp[12:16]))
	o.outputGain = int16(binary.LittleEndian.Uint16(cp[16:18]))
	o.mappingFamily = int(cp[18])
	if o.mappingFamily != 0 && len(cp) >= 21+o.channels {
		o.streams = int(cp[19])
		o.coupled = int(cp[20])
	}
	o.ok = true
	return o
}

type vorbisInfo struct {
	channels       int
	sampleRate     int
	bitrateNominal int
	version        int
	vendor         string
	ok             bool
}

func parseVorbisPrivate(cp []byte) vorbisInfo {
	var v vorbisInfo
	if len(cp) == 0 {
		return v
	}
	headers := [][]byte{}
	if cp[0] == 0x01 {
		headers = append(headers, cp)
	} else if cp[0] == 2 {
		// Matroska Xiph lacing: packet count-1 (2) then sizes for headers 1,2.
		pos := 1
		sizes := make([]int, 0, 2)
		for i := 0; i < 2; i++ {
			sz := 0
			for pos < len(cp) {
				b := int(cp[pos])
				pos++
				sz += b
				if b != 255 {
					break
				}
			}
			sizes = append(sizes, sz)
		}
		for _, sz := range sizes {
			if pos+sz > len(cp) {
				return v
			}
			headers = append(headers, cp[pos:pos+sz])
			pos += sz
		}
		if pos <= len(cp) {
			headers = append(headers, cp[pos:])
		}
	}
	for _, h := range headers {
		if len(h) >= 7 && h[0] == 0x01 && string(h[1:7]) == "vorbis" {
			if len(h) < 30 {
				continue
			}
			v.version = int(binary.LittleEndian.Uint32(h[7:11]))
			v.channels = int(h[11])
			v.sampleRate = int(binary.LittleEndian.Uint32(h[12:16]))
			v.bitrateNominal = int(int32(binary.LittleEndian.Uint32(h[20:24])))
			v.ok = v.channels > 0 && v.sampleRate > 0
		}
		if len(h) >= 11 && h[0] == 0x03 && string(h[1:7]) == "vorbis" {
			vlen := int(binary.LittleEndian.Uint32(h[7:11]))
			if vlen >= 0 && 11+vlen <= len(h) {
				v.vendor = string(h[11 : 11+vlen])
			}
		}
	}
	return v
}

// parseVP8KeyframeHeader extracts dimensions and version from a VP8 key frame.
func parseVP8KeyframeHeader(frame []byte) (width, height, version, horizScale, vertScale int, ok bool) {
	if len(frame) < 10 {
		return 0, 0, 0, 0, 0, false
	}
	tag := uint32(frame[0]) | uint32(frame[1])<<8 | uint32(frame[2])<<16
	if tag&1 != 0 { // not a key frame
		return 0, 0, 0, 0, 0, false
	}
	version = int((tag >> 1) & 7)
	if frame[3] != 0x9d || frame[4] != 0x01 || frame[5] != 0x2a {
		return 0, 0, 0, 0, 0, false
	}
	w := int(binary.LittleEndian.Uint16(frame[6:8]))
	h := int(binary.LittleEndian.Uint16(frame[8:10]))
	width, horizScale = w&0x3fff, (w>>14)&3
	height, vertScale = h&0x3fff, (h>>14)&3
	ok = width > 0 && height > 0
	return
}

// fillWebMH264Codec parses an AVC DecoderConfigurationRecord stored in WebM
// CodecPrivate (V_MPEG4/ISO/AVC) and fills profile/level/SPS details.
func fillWebMH264Codec(tr *model.Track, cp []byte) {
	if len(cp) == 0 {
		return
	}
	cfg, err := codec.ParseAVCC(cp)
	if err != nil {
		return
	}
	tr.Family = "h264"
	tr.Codec = codec.H264CodecString(int(cfg.ProfileIDC), int(cfg.ConstraintFlags), int(cfg.LevelIDC))
	tr.Profile = codec.H264ProfileName(int(cfg.ProfileIDC))
	tr.Level = codec.H264LevelName(int(cfg.LevelIDC))
	detail := fmt.Sprintf("AVCC profile=%d constraints=0x%02x level=%d lengthSize=%d SPS=%d PPS=%d",
		cfg.ProfileIDC, cfg.ConstraintFlags, cfg.LevelIDC, cfg.LengthSize, len(cfg.SPS), len(cfg.PPS))
	for _, spsNAL := range cfg.SPS {
		if sps, ok := codec.ParseH264SPS(spsNAL); ok {
			if tr.Width == 0 {
				tr.Width, tr.Height = sps.Width, sps.Height
			}
			if sps.FPS > 0 && tr.FPS == 0 {
				tr.FPS = sps.FPS
			}
			tr.BitDepth = sps.BitDepthLuma
			tr.Chroma = codec.ChromaName(sps.ChromaFormatIDC, sps.SeparateColour)
			if sps.ColorPrimaries > 0 {
				tr.ColorPrim = codec.ColorPrimariesName(sps.ColorPrimaries)
			}
			if sps.TransferChar > 0 {
				tr.Transfer = codec.TransferName(sps.TransferChar)
			}
			if sps.MatrixCoeffs > 0 {
				tr.Matrix = codec.MatrixName(sps.MatrixCoeffs)
			}
			tr.HDR = codec.HDRName(sps.ColorPrimaries, sps.TransferChar)
			if sps.SAR != "" {
				detail += " SAR " + sps.SAR
			}
			break
		}
	}
	tr.RawConfig = detail
}

// fillWebMHEVCCodec parses an HEVC DecoderConfigurationRecord stored in WebM
// CodecPrivate (V_MPEGH/ISO/HEVC).
func fillWebMHEVCCodec(tr *model.Track, cp []byte) {
	if len(cp) == 0 {
		return
	}
	cfg, err := codec.ParseHVCC(cp)
	if err != nil {
		return
	}
	tr.Family = "hevc"
	tr.Codec = codec.HEVCCodecString(cfg.ProfileSpace, cfg.ProfileIDC, cfg.CompatFlags, cfg.TierFlag, cfg.LevelIDC, cfg.ConstraintFlags)
	tr.Profile = codec.HEVCProfileName(cfg.ProfileIDC)
	tr.Level = codec.HEVCTierLevel(cfg.TierFlag, cfg.LevelIDC)
	detail := fmt.Sprintf("HVCC profile=%d level=%d tier=%v lengthSize=%d VPS=%d SPS=%d PPS=%d",
		cfg.ProfileIDC, cfg.LevelIDC, cfg.TierFlag, cfg.LengthSize, len(cfg.VPS), len(cfg.SPS), len(cfg.PPS))
	for _, spsNAL := range cfg.SPS {
		if sps, ok := codec.ParseHEVCSPS(spsNAL); ok {
			if tr.Width == 0 {
				tr.Width, tr.Height = sps.Width, sps.Height
			}
			if sps.FPS > 0 && tr.FPS == 0 {
				tr.FPS = sps.FPS
			}
			tr.BitDepth = sps.BitDepthLuma
			tr.Chroma = codec.ChromaName(sps.ChromaFormatIDC, sps.SeparateColour)
			if sps.ColorPrimaries > 0 {
				tr.ColorPrim = codec.ColorPrimariesName(sps.ColorPrimaries)
			}
			if sps.TransferChar > 0 {
				tr.Transfer = codec.TransferName(sps.TransferChar)
			}
			if sps.MatrixCoeffs > 0 {
				tr.Matrix = codec.MatrixName(sps.MatrixCoeffs)
			}
			tr.HDR = codec.HDRName(sps.ColorPrimaries, sps.TransferChar)
			if sps.SAR != "" {
				detail += " SAR " + sps.SAR
			}
			break
		}
	}
	tr.RawConfig = detail
}
