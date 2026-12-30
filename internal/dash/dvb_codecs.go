package dash

import (
	"fmt"
	"strconv"
	"strings"
)

// DVB-DASH codec profile/level tables derived from ETSI TS 103 285 V1.4.1
// (clauses 5, 6 and ETSI TS 101 154 Annex L), ISO/IEC 14496-15 (HEVC/AVC/AV1
// codec parameter syntax) and the AV1 ISO BMFF binding.

var dvbAVCProfiles = map[byte]string{
	0x42: "Baseline",
	0x4d: "Main",
	0x64: "High",
}

var dvbAVCLevels = map[byte]string{
	0x0a: "1", 0x0b: "1.1", 0x0c: "1.2", 0x0d: "1.3",
	0x14: "2", 0x15: "2.1", 0x16: "2.2",
	0x1e: "3", 0x1f: "3.1", 0x20: "3.2",
	0x28: "4", 0x29: "4.1", 0x2a: "4.2",
	0x32: "5", 0x33: "5.1", 0x34: "5.2",
	0x3c: "6", 0x3d: "6.1", 0x3e: "6.2",
}

var dvbHEVCProfiles = map[int]string{
	1: "Main",
	2: "Main 10",
}

var dvbHEVCLevels = map[int]string{
	30: "1", 60: "2", 63: "2.1",
	90: "3", 93: "3.1",
	120: "4", 123: "4.1",
	150: "5", 153: "5.1", 156: "5.2",
	180: "6", 183: "6.1", 186: "6.2",
}

var dvbMPEGHProfileLevels = map[int]string{
	0x0b: "MPEG-H LC Profile Level 1",
	0x0c: "MPEG-H LC Profile Level 2",
	0x0d: "MPEG-H LC Profile Level 3",
}

var dvbCICPChannelConfigs = map[int]bool{
	1: true, 2: true, 3: true, 4: true, 5: true, 6: true, 7: true,
	9: true, 10: true, 11: true, 12: true,
	14: true, 15: true, 16: true, 17: true,
	19: true,
}

func dvbAllHex(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

func dvbAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func dvbCheckAVCCodecs(token string) string {
	dot := strings.IndexByte(token, '.')
	if dot < 0 {
		return fmt.Sprintf("AVC codec %q must use avc1..avc4.PPCCLL", token)
	}
	entry := strings.ToLower(token[:dot])
	switch entry {
	case "avc1", "avc2", "avc3", "avc4":
	default:
		return fmt.Sprintf("AVC codec %q must use an avc1..avc4 sample entry", token)
	}
	rest := token[dot+1:]
	if len(rest) != 6 || !dvbAllHex(rest) {
		return fmt.Sprintf("AVC codec %q must have six hex digits PROFILE.CONSTRAINTS.LEVEL", token)
	}
	profile, _ := strconv.ParseUint(rest[:2], 16, 8)
	level, _ := strconv.ParseUint(rest[4:], 16, 8)
	if _, ok := dvbAVCProfiles[byte(profile)]; !ok {
		return fmt.Sprintf("AVC profile 0x%02X is outside DVB-DASH supported profiles (Baseline/Main/High)", profile)
	}
	levelName, ok := dvbAVCLevels[byte(level)]
	if !ok {
		return fmt.Sprintf("AVC level_idc 0x%02X is not a defined H.264 level", level)
	}
	if level > 0x2a {
		return fmt.Sprintf("AVC level %s (level_idc 0x%02X) exceeds DVB-DASH avc_hd conformance points (max level 4.2)", levelName, level)
	}
	return ""
}

func dvbCheckHEVCCodecs(token string) string {
	parts := strings.Split(token, ".")
	if len(parts) < 5 {
		return fmt.Sprintf("HEVC codec %q must be hvc1|hev1.PROFILE.COMPATIBILITY.LEVEL.CONSTRAINTS", token)
	}
	entry := strings.ToLower(parts[0])
	if entry != "hvc1" && entry != "hev1" {
		return fmt.Sprintf("HEVC codec %q must use hvc1 or hev1 sample entry", token)
	}
	profPart := parts[1]
	if len(profPart) > 0 && (profPart[0] == 'A' || profPart[0] == 'B' || profPart[0] == 'C') {
		profPart = profPart[1:]
	}
	if !dvbAllDigits(profPart) || len(profPart) > 3 {
		return fmt.Sprintf("HEVC codec %q has invalid profile field", token)
	}
	idc, _ := strconv.Atoi(profPart)
	if _, ok := dvbHEVCProfiles[idc]; !ok {
		return fmt.Sprintf("HEVC profile_idc %d is outside DVB-DASH supported profiles (Main/Main 10)", idc)
	}
	if compat := parts[2]; !dvbAllHex(compat) || len(compat) > 8 {
		return fmt.Sprintf("HEVC codec %q compatibility flags must be 1-8 hex digits", token)
	}
	lvl := parts[3]
	if len(lvl) < 2 || (lvl[0] != 'L' && lvl[0] != 'H') || !dvbAllDigits(lvl[1:]) {
		return fmt.Sprintf("HEVC codec %q level must be <L|H><level_idc>", token)
	}
	level, _ := strconv.Atoi(lvl[1:])
	levelName, ok := dvbHEVCLevels[level]
	if !ok {
		return fmt.Sprintf("HEVC level_idc %d is not a defined HEVC level", level)
	}
	switch idc {
	case 1:
		if level > 153 {
			return fmt.Sprintf("HEVC Main profile level %s exceeds DVB-DASH hevc_uhd conformance point (max level 5.1)", levelName)
		}
	case 2:
		if level > 183 {
			return fmt.Sprintf("HEVC Main 10 profile level %s exceeds DVB-DASH hevc_uhd2_hdr conformance point (max level 6.1)", levelName)
		}
	}
	for _, c := range parts[4:] {
		if len(c) != 2 || !dvbAllHex(c) {
			return fmt.Sprintf("HEVC codec %q constraint bytes must be two hex digits each", token)
		}
	}
	return ""
}

func dvbCheckAV1Codecs(token string) string {
	parts := strings.Split(token, ".")
	if len(parts) != 4 && len(parts) != 10 {
		return fmt.Sprintf("AV1 codec %q must have 4 or 10 dot-separated fields", token)
	}
	if parts[0] != "av01" {
		return fmt.Sprintf("AV1 codec %q must use av01 sample entry", token)
	}
	prof := parts[1]
	if len(prof) != 1 || prof[0] < '0' || prof[0] > '2' {
		return fmt.Sprintf("AV1 codec %q profile must be 0, 1 or 2", token)
	}
	lvl := parts[2]
	if len(lvl) != 3 || !dvbAllDigits(lvl[:2]) || (lvl[2] != 'M' && lvl[2] != 'H') {
		return fmt.Sprintf("AV1 codec %q level must be two decimal digits followed by M or H", token)
	}
	idx, _ := strconv.Atoi(lvl[:2])
	if idx > 23 {
		return fmt.Sprintf("AV1 level index %d is outside 2.0-7.3", idx)
	}
	if lvl[2] == 'H' && idx < 8 {
		return fmt.Sprintf("AV1 tier H is not defined for level %d.%d", 2+idx/4, idx%4)
	}
	bd := parts[3]
	if len(bd) != 2 || !dvbAllDigits(bd) {
		return fmt.Sprintf("AV1 codec %q bit depth must be two decimal digits", token)
	}
	bdv, _ := strconv.Atoi(bd)
	if bdv != 8 && bdv != 10 && bdv != 12 {
		return fmt.Sprintf("AV1 bit depth %d must be 8, 10 or 12", bdv)
	}
	if len(parts) == 10 {
		mono := parts[4]
		if len(mono) != 1 || (mono[0] != '0' && mono[0] != '1') {
			return fmt.Sprintf("AV1 codec %q monochrome field must be 0 or 1", token)
		}
		chroma := parts[5]
		if len(chroma) != 3 || !dvbAllDigits(chroma) {
			return fmt.Sprintf("AV1 codec %q chroma subsampling must be three decimal digits", token)
		}
		sx, sy, pos := chroma[0], chroma[1], chroma[2]
		if (sx != '0' && sx != '1') || (sy != '0' && sy != '1') {
			return fmt.Sprintf("AV1 codec %q subsampling_x/y must be 0 or 1", token)
		}
		if !(sx == '1' && sy == '1') && pos != '0' {
			return fmt.Sprintf("AV1 codec %q chroma_sample_position must be 0 unless subsampling_x=subsampling_y=1", token)
		}
		for _, name := range []string{"colorPrimaries", "transferCharacteristics", "matrixCoefficients"} {
			var f string
			switch name {
			case "colorPrimaries":
				f = parts[6]
			case "transferCharacteristics":
				f = parts[7]
			default:
				f = parts[8]
			}
			if len(f) != 2 || !dvbAllDigits(f) {
				return fmt.Sprintf("AV1 codec %q %s must be two decimal digits", token, name)
			}
		}
		if fr := parts[9]; len(fr) != 1 || (fr[0] != '0' && fr[0] != '1') {
			return fmt.Sprintf("AV1 codec %q videoFullRangeFlag must be 0 or 1", token)
		}
	}
	return ""
}

func dvbCheckVideoCodecConformance(token string) string {
	low := strings.ToLower(token)
	switch {
	case strings.HasPrefix(low, "avc"):
		return dvbCheckAVCCodecs(token)
	case strings.HasPrefix(low, "hvc"), strings.HasPrefix(low, "hev"):
		return dvbCheckHEVCCodecs(token)
	case strings.HasPrefix(low, "av01"):
		return dvbCheckAV1Codecs(token)
	}
	return ""
}

func dvbHex4(s string) bool {
	s = strings.TrimSpace(s)
	if len(s) != 4 || !dvbAllHex(s) {
		return false
	}
	return true
}

func dvbCICPValueOK(s string) bool {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	return err == nil && dvbCICPChannelConfigs[n]
}

func dvbEffectiveACC(as *valAdaptationSet, rep *valRepresentation) []valDescriptor {
	out := make([]valDescriptor, 0, len(as.AudioChannelConfigs)+len(rep.AudioChannelConfigs))
	out = append(out, as.AudioChannelConfigs...)
	out = append(out, rep.AudioChannelConfigs...)
	return out
}

const (
	dvbDolbyACC2015 = "tag:dolby.com,2015:dash:audio_channel_configuration:2015"
	dvbCICPACC      = "urn:mpeg:mpegB:cicp:ChannelConfiguration"
)

func dvbCheckAudioCodecConformance(c *vcollector, ctx, token string, as *valAdaptationSet, rep *valRepresentation) {
	low := strings.ToLower(token)
	switch {
	case strings.HasPrefix(low, "ac-4"):
		dvbCheckAC4Attrs(c, ctx, token, as, rep)
	case strings.HasPrefix(low, "mhm1"), strings.HasPrefix(low, "mhm2"):
		dvbCheckMPEGHAttrs(c, ctx, token, as, rep)
	}
}

func dvbCheckAudioCommonAttrs(c *vcollector, ctx, label string, as *valAdaptationSet, rep *valRepresentation) {
	mime := strings.TrimSpace(firstNonEmpty(rep.MimeType, as.MimeType))
	if !strings.EqualFold(mime, "audio/mp4") {
		c.add("dvb-profile", fmt.Sprintf("%s: %s requires @mimeType audio/mp4 (got %q)", ctx, label, mime))
	}
	sap := strings.TrimSpace(firstNonEmpty(rep.StartWithSAP, as.StartWithSAP))
	if sap != "1" {
		c.add("dvb-profile", fmt.Sprintf("%s: %s requires @startWithSAP=1 (got %q)", ctx, label, sap))
	}
}

func dvbCheckAC4Attrs(c *vcollector, ctx, token string, as *valAdaptationSet, rep *valRepresentation) {
	dvbCheckAudioCommonAttrs(c, ctx, "AC-4", as, rep)
	parts := strings.Split(token, ".")
	if len(parts) != 4 || strings.ToLower(parts[0]) != "ac-4" || len(parts[1]) != 2 || len(parts[2]) != 2 || len(parts[3]) != 2 ||
		!dvbAllHex(parts[1]) || !dvbAllHex(parts[2]) || !dvbAllHex(parts[3]) {
		c.add("dvb-profile", fmt.Sprintf("%s: AC-4 codec %q must be ac-4.aa.bb.cc with two-digit hexadecimal fields", ctx, token))
		return
	}
	bv, _ := strconv.ParseUint(parts[1], 16, 8)
	if bv > 2 {
		c.add("dvb-profile", fmt.Sprintf("%s: AC-4 bitstream_version 0x%02X is outside 00..02", ctx, bv))
	}
	accs := dvbEffectiveACC(as, rep)
	for _, a := range accs {
		scheme := strings.TrimSpace(a.SchemeIDURI)
		switch bv {
		case 0:
			if scheme != dvbDolbyACC2014 {
				c.add("dvb-profile", fmt.Sprintf("%s: AC-4 bitstream_version 0 requires AudioChannelConfiguration scheme %s (got %q)", ctx, dvbDolbyACC2014, scheme))
			} else if !dvbHex4(a.Value) {
				c.add("dvb-profile", fmt.Sprintf("%s: AC-4 bitstream_version 0 AudioChannelConfiguration value %q must be four hex digits", ctx, a.Value))
			}
		case 2:
			switch scheme {
			case dvbCICPACC:
				if !dvbCICPValueOK(a.Value) {
					c.add("dvb-profile", fmt.Sprintf("%s: AC-4 AudioChannelConfiguration CICP value %q is not a valid channel configuration number", ctx, a.Value))
				}
			case dvbDolbyACC2015:
				if !dvbHex4(a.Value) {
					c.add("dvb-profile", fmt.Sprintf("%s: AC-4 bitstream_version 2 Dolby 2015 AudioChannelConfiguration value %q must be four hex digits", ctx, a.Value))
				}
			default:
				c.add("dvb-profile", fmt.Sprintf("%s: AC-4 bitstream_version 2 requires AudioChannelConfiguration scheme %s or %s (got %q)", ctx, dvbCICPACC, dvbDolbyACC2015, scheme))
			}
		}
	}
}

func dvbCheckMPEGHAttrs(c *vcollector, ctx, token string, as *valAdaptationSet, rep *valRepresentation) {
	dvbCheckAudioCommonAttrs(c, ctx, "MPEG-H", as, rep)
	parts := strings.Split(token, ".")
	if len(parts) != 2 || (strings.ToLower(parts[0]) != "mhm1" && strings.ToLower(parts[0]) != "mhm2") ||
		!strings.HasPrefix(strings.ToLower(parts[1]), "0x") || len(parts[1]) < 3 || len(parts[1]) > 4 || !dvbAllHex(parts[1][2:]) {
		c.add("dvb-profile", fmt.Sprintf("%s: MPEG-H codec %q must be mhm1|mhm2.0xNN", ctx, token))
		return
	}
	plid, _ := strconv.ParseUint(parts[1][2:], 16, 8)
	if _, ok := dvbMPEGHProfileLevels[int(plid)]; !ok {
		c.add("dvb-profile", fmt.Sprintf("%s: MPEG-H profile-level-id 0x%02X is not a known LC profile level (0x0B/0x0C/0x0D)", ctx, plid))
	}
	accs := dvbEffectiveACC(as, rep)
	for _, a := range accs {
		scheme := strings.TrimSpace(a.SchemeIDURI)
		if scheme != dvbCICPACC {
			c.add("dvb-profile", fmt.Sprintf("%s: MPEG-H requires AudioChannelConfiguration scheme %s (got %q)", ctx, dvbCICPACC, scheme))
			continue
		}
		if !dvbCICPValueOK(a.Value) {
			c.add("dvb-profile", fmt.Sprintf("%s: MPEG-H AudioChannelConfiguration value %q is not one of 1-7, 9-12, 14-17 or 19", ctx, a.Value))
		}
	}
}
