package media

import (
	"encoding/binary"
	"fmt"
	"strings"

	"liveprobe/internal/model"
)

// ImageInfo holds parsed image header metadata.
type ImageInfo struct {
	Format    string // JPEG, PNG, GIF, WebP
	Mime      string
	Codec     string
	Profile   string
	Width     int
	Height    int
	BitDepth  int
	Chroma    string
	Segments  int
	HasEOI    bool
	Truncated bool
	Details   string
}

func parseJPEG(data []byte) (ImageInfo, error) {
	info := ImageInfo{Format: "JPEG", Mime: "image/jpeg", Codec: "jpeg", BitDepth: 8}
	if len(data) < 4 || data[0] != 0xff || data[1] != 0xd8 {
		return info, fmt.Errorf("missing JPEG SOI")
	}
	pos := 2
	foundSOF := false
	eoi := false
	for pos < len(data) {
		// skip fill bytes
		for pos < len(data) && data[pos] == 0xff {
			pos++
		}
		if pos >= len(data) {
			break
		}
		marker := data[pos]
		pos++
		if marker == 0xd9 { // EOI
			eoi = true
			break
		}
		if marker == 0x00 || marker == 0x01 || (marker >= 0xd0 && marker <= 0xd7) {
			continue
		}
		if pos+2 > len(data) {
			info.Truncated = true
			break
		}
		segLen := int(binary.BigEndian.Uint16(data[pos : pos+2]))
		if segLen < 2 {
			return info, fmt.Errorf("invalid JPEG segment length")
		}
		if pos+segLen > len(data) {
			info.Truncated = true
			break
		}
		seg := data[pos+2 : pos+segLen]
		switch marker {
		case 0xc0, 0xc1, 0xc2, 0xc3, 0xc5, 0xc6, 0xc7, 0xc9, 0xca, 0xcb, 0xcd, 0xce, 0xcf:
			if len(seg) >= 6 && !foundSOF {
				info.BitDepth = int(seg[0])
				info.Height = int(binary.BigEndian.Uint16(seg[1:3]))
				info.Width = int(binary.BigEndian.Uint16(seg[3:5]))
				comps := int(seg[5])
				switch marker {
				case 0xc0:
					info.Profile = "Baseline"
				case 0xc1:
					info.Profile = "Extended sequential"
				case 0xc2:
					info.Profile = "Progressive"
				case 0xc3:
					info.Profile = "Lossless"
				default:
					info.Profile = "SOF"
				}
				switch comps {
				case 1:
					info.Chroma = "4:0:0"
				case 3:
					info.Chroma = "4:2:0"
				case 4:
					info.Chroma = "4:4:4"
				}
				if len(seg) >= 6+3*comps {
					// Component sampling factors determine chroma more precisely.
					hi, vi := int(seg[7+3]>>4), int(seg[7+3]&0xf) // second component (index 1): seg[6+3*1+1]
					if comps >= 3 && len(seg) >= 9+3*comps {
						h0, v0 := int(seg[6+1]>>4), int(seg[6+1]&0xf)
						lb := seg[6 : 6+3*comps]
						h1, v1 := int(lb[3+1]>>4), int(lb[3+1]&0xf)
						if h0 > 0 && v0 > 0 && h1 > 0 && v1 > 0 {
							switch {
							case h0 == 2*h1 && v0 == 2*v1:
								info.Chroma = "4:2:0"
							case h0 == 2*h1 && v0 == v1:
								info.Chroma = "4:2:2"
							case h0 == h1 && v0 == v1:
								info.Chroma = "4:4:4"
							}
						}
					}
					_ = hi
					_ = vi
				}
				info.Segments = comps
				foundSOF = true
			}
		case 0xda: // SOS: entropy-coded scan follows until EOI
			// Prefer a real EOI at the end or anywhere after SOS.
			if idx := lastSubslice(data[pos+segLen:], []byte{0xff, 0xd9}); idx >= 0 {
				eoi = true
				pos = len(data)
			} else {
				pos = len(data)
			}
			continue
		}
		pos += segLen
	}
	if !foundSOF || info.Width <= 0 || info.Height <= 0 {
		return info, fmt.Errorf("JPEG has no valid SOF dimensions")
	}
	info.HasEOI = eoi || lastSubslice(data, []byte{0xff, 0xd9}) >= 0
	if info.HasEOI {
		// find EOI at end
		if lastSubslice(data, []byte{0xff, 0xd9}) >= 0 {
			info.HasEOI = true
		}
	}
	info.Details = fmt.Sprintf("%s %dx%d %d-bit %s %d components", info.Format, info.Width, info.Height, info.BitDepth, info.Profile, info.Segments)
	return info, nil
}

func lastSubslice(b, sub []byte) int {
	if len(sub) == 0 || len(b) < len(sub) {
		return -1
	}
	for i := len(b) - len(sub); i >= 0; i-- {
		match := true
		for j := range sub {
			if b[i+j] != sub[j] {
				match = false
				break
			}
		}
		if match {
			return i
		}
	}
	return -1
}

func parsePNG(data []byte) (ImageInfo, error) {
	info := ImageInfo{Format: "PNG", Mime: "image/png", Codec: "png"}
	sig := []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}
	if len(data) < 8 || !bytesEqual(data[:8], sig) {
		return info, fmt.Errorf("missing PNG signature")
	}
	pos := 8
	hasIHDR, hasIEND := false, false
	for pos+8 <= len(data) {
		length := int(binary.BigEndian.Uint32(data[pos : pos+4]))
		typ := string(data[pos+4 : pos+8])
		pos += 8
		if length < 0 || pos+length+4 > len(data) {
			info.Truncated = true
			break
		}
		chunk := data[pos : pos+length]
		pos += length + 4 // skip CRC
		if typ == "IHDR" && len(chunk) >= 13 {
			info.Width = int(binary.BigEndian.Uint32(chunk[0:4]))
			info.Height = int(binary.BigEndian.Uint32(chunk[4:8]))
			info.BitDepth = int(chunk[8])
			switch chunk[9] {
			case 0:
				info.Chroma = "Gray"
			case 2:
				info.Chroma = "RGB"
			case 3:
				info.Chroma = "Indexed"
			case 4:
				info.Chroma = "GrayAlpha"
			case 6:
				info.Chroma = "RGBA"
			default:
				info.Chroma = fmt.Sprintf("color%d", chunk[9])
			}
			hasIHDR = true
		} else if typ == "IEND" {
			hasIEND = true
			break
		}
	}
	if !hasIHDR || info.Width <= 0 || info.Height <= 0 {
		return info, fmt.Errorf("PNG has no valid IHDR dimensions")
	}
	info.HasEOI = hasIEND
	info.Details = fmt.Sprintf("PNG %dx%d %d-bit %s", info.Width, info.Height, info.BitDepth, info.Chroma)
	return info, nil
}

func parseGIF(data []byte) (ImageInfo, error) {
	info := ImageInfo{Format: "GIF", Mime: "image/gif", Codec: "gif", BitDepth: 8}
	if len(data) < 10 || (!strings.HasPrefix(string(data[:6]), "GIF87a") && !strings.HasPrefix(string(data[:6]), "GIF89a")) {
		return info, fmt.Errorf("missing GIF header")
	}
	info.Width = int(binary.LittleEndian.Uint16(data[6:8]))
	info.Height = int(binary.LittleEndian.Uint16(data[8:10]))
	if info.Width <= 0 || info.Height <= 0 {
		return info, fmt.Errorf("invalid GIF dimensions")
	}
	info.HasEOI = false
	for i := len(data) - 1; i >= 0; i-- {
		if data[i] == 0x3b {
			info.HasEOI = true
			break
		}
	}
	info.Details = fmt.Sprintf("GIF %dx%d", info.Width, info.Height)
	return info, nil
}

func parseWebP(data []byte) (ImageInfo, error) {
	info := ImageInfo{Format: "WebP", Mime: "image/webp", Codec: "webp", BitDepth: 8}
	if len(data) < 16 || string(data[:4]) != "RIFF" || string(data[8:12]) != "WEBP" {
		return info, fmt.Errorf("missing WebP header")
	}
	if len(data) < 30 {
		return info, fmt.Errorf("truncated WebP")
	}
	chunk := string(data[12:16])
	switch chunk {
	case "VP8X":
		w := int(data[24]) | int(data[25])<<8 | int(data[26])<<16
		h := int(data[27]) | int(data[28])<<8 | int(data[29])<<16
		info.Width, info.Height = w+1, h+1
	case "VP8 ":
		if len(data) < 30 || data[23] != 0x9d || data[24] != 0x01 || data[25] != 0x2a {
			return info, fmt.Errorf("missing VP8 keyframe start code")
		}
		info.Width = int(binary.LittleEndian.Uint16(data[26:28]) & 0x3fff)
		info.Height = int(binary.LittleEndian.Uint16(data[28:30]) & 0x3fff)
	case "VP8L":
		if len(data) < 25 || data[20] != 0x2f {
			return info, fmt.Errorf("missing VP8L signature")
		}
		bits := binary.LittleEndian.Uint32(data[21:25])
		info.Width = int(bits&0x3fff) + 1
		info.Height = int((bits>>14)&0x3fff) + 1
	default:
		return info, fmt.Errorf("unsupported WebP chunk %q", chunk)
	}
	if info.Width <= 0 || info.Height <= 0 {
		return info, fmt.Errorf("invalid WebP dimensions")
	}
	info.HasEOI = true
	info.Details = fmt.Sprintf("WebP %dx%d (%s)", info.Width, info.Height, chunk)
	return info, nil
}

func bytesEqual(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// finishImage fills SegmentResult for a decoded image.
func finishImage(f *fallbackAnalyzer, res *model.SegmentResult, kind string) {
	var info ImageInfo
	var err error
	switch kind {
	case "jpeg":
		info, err = parseJPEG(f.buf)
	case "png":
		info, err = parsePNG(f.buf)
	case "gif":
		info, err = parseGIF(f.buf)
	case "webp":
		info, err = parseWebP(f.buf)
	default:
		err = fmt.Errorf("unknown image kind %q", kind)
	}
	if err != nil {
		res.Container = "Unknown"
		res.Mime = "application/octet-stream"
		res.Warnings = append(res.Warnings, "image parse failed: "+err.Error())
		res.Valid = false
		return
	}
	res.Container = info.Format
	res.Mime = info.Mime
	res.Brand = info.Format
	res.Valid = info.Width > 0 && info.Height > 0 && info.HasEOI && !f.truncated
	res.SampleCount = 1
	profile := info.Profile
	if profile == "" {
		profile = info.Format
	}
	tr := model.Track{
		Kind: "image", Family: strings.ToLower(info.Codec), Codec: info.Codec, Profile: profile,
		Width: info.Width, Height: info.Height, BitDepth: info.BitDepth, Chroma: info.Chroma,
		Mime: info.Mime, RawConfig: info.Details,
	}
	res.Tracks = append(res.Tracks, tr)
	res.Notes = append(res.Notes, info.Details)
	if !info.HasEOI {
		f.warnings = append(f.warnings, info.Format+" missing EOI/IEND trailer")
	}
	if f.truncated {
		f.warnings = append(f.warnings, info.Format+" truncated to analyser buffer limit")
	}
	res.Warnings = append(res.Warnings, f.warnings...)
}
