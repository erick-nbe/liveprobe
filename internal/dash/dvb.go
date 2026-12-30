package dash

import (
	"encoding/base64"
	"encoding/xml"
	"fmt"
	"io"
	"math"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

// Extended DVB-DASH rules ported from ETSI TS 103 285 clauses 4.4 to 10
// (audio/video constraints, ContentProtection, subtitles, events, reporting,
// continuity, limits, UTC timing, bandwidth share and codec/resolution tables).
// They only apply when the MPD declares a DVB-DASH profile.

const (
	dvbDolbyACC2014  = "tag:dolby.com,2014:dash:audio_channel_configuration:2011"
	dvbMP4Protection = "urn:mpeg:dash:mp4protection:2011"
	dvbPeriodCont1   = "urn:dvb:dash:period_continuity:2014"
	dvbPeriodCont2   = "urn:mpeg:dash:period-continuity:2015"
	dvbReporting     = "urn:dvb:dash:reporting:2014"
	dvbFontDownload  = "urn:dvb:dash:fontdownload:2014"
	dvbFallback      = "urn:dvb:dash:fallback_adaptation_set:2014"
)

var dvbCodecPrefixes = []string{"avc", "hev1", "hvc1", "vvc1", "vvi1", "avs3", "mp4a", "ec-3", "ac-4",
	"dtsc", "dtsh", "dtse", "dtsl", "dtsx", "dtsy", "mhm1", "mhm2", "stpp"}

var dvbProgressiveResolutions = map[string]bool{
	"3840x2160": true, "3200x1800": true, "2560x1440": true, "1920x1080": true, "1600x900": true,
	"1280x720": true, "1024x576": true, "960x540": true, "852x480": true, "768x432": true,
	"720x404": true, "704x396": true, "640x360": true, "512x288": true, "480x270": true,
	"384x216": true, "320x180": true, "192x108": true,
}

var dvbInterlacedResolutions = map[string]bool{
	"1920x1080": true, "704x576": true, "533x576": true, "352x288": true,
}

func dvbDescriptorListString(list []valDescriptor) string {
	if len(list) == 0 {
		return ""
	}
	parts := make([]string, 0, len(list))
	for _, d := range list {
		parts = append(parts, strings.TrimSpace(d.SchemeIDURI)+"="+strings.TrimSpace(d.Value))
	}
	sort.Strings(parts)
	return strings.Join(parts, ";")
}

func dvbWellFormedFragment(s string) bool {
	if strings.TrimSpace(s) == "" {
		return true
	}
	dec := xml.NewDecoder(strings.NewReader("<doc>" + s + "</doc>"))
	for {
		_, err := dec.Token()
		if err == io.EOF {
			return true
		}
		if err != nil {
			return false
		}
	}
}

type dvbBitReader struct {
	data   []byte
	bitPos int
}

func (r *dvbBitReader) read(n int) (uint64, bool) {
	if n < 0 || r.bitPos+n > len(r.data)*8 {
		return 0, false
	}
	var v uint64
	for i := 0; i < n; i++ {
		idx := r.bitPos >> 3
		bit := uint(7 - (r.bitPos & 7))
		v = (v << 1) | uint64((r.data[idx]>>bit)&1)
		r.bitPos++
	}
	return v, true
}

func (r *dvbBitReader) skip(n int) bool {
	if n < 0 || r.bitPos+n > len(r.data)*8 {
		return false
	}
	r.bitPos += n
	return true
}

// dvbCheckSCTE35Section validates the binary SCTE-35 splice_info_section
// structure (ANSI/SCTE 35 9.6): table_id 0xFC, section_length bounds and a
// splice_command_length (0xFFF when unknown) that leaves room for the fixed
// header fields, descriptor_loop_length and CRC_32.
func dvbCheckSCTE35Section(section []byte) string {
	r := &dvbBitReader{data: section}
	id, ok := r.read(8)
	if !ok {
		return "truncated table_id"
	}
	if id != 0xfc {
		return fmt.Sprintf("table_id 0x%02x, not 0xfc", id)
	}
	if _, ok := r.read(4); !ok {
		return "truncated section flags"
	}
	length, ok := r.read(12)
	if !ok {
		return "truncated section_length"
	}
	if !r.skip(8 + 1 + 6 + 33 + 8 + 12) {
		return "truncated header"
	}
	cmdLen, ok := r.read(12)
	if !ok {
		return "truncated header"
	}
	if int(length)+3 > len(section) {
		return fmt.Sprintf("section_length %d, but only %d bytes", length, len(section)-3)
	}
	if length < 17 {
		return fmt.Sprintf("section_length %d is too small for the fixed fields and CRC_32", length)
	}
	if cmdLen != 0xfff && cmdLen > length-17 {
		return fmt.Sprintf("splice_command_length %d exceeds the section", cmdLen)
	}
	return ""
}

func dvbSCTEBinaryError(inner string) string {
	dec := xml.NewDecoder(strings.NewReader("<root>" + inner + "</root>"))
	inSignal := false
	inBinary := false
	var buf strings.Builder
	var payload string
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if t.Name.Local == "Signal" {
				inSignal = true
			}
			if inSignal && t.Name.Local == "Binary" {
				inBinary = true
				buf.Reset()
			}
		case xml.CharData:
			if inBinary {
				buf.Write(t)
			}
		case xml.EndElement:
			if t.Name.Local == "Binary" && inBinary {
				inBinary = false
				payload = strings.Map(func(r rune) rune {
					if unicode.IsSpace(r) {
						return -1
					}
					return r
				}, buf.String())
			}
			if t.Name.Local == "Signal" {
				inSignal = false
			}
		}
	}
	if payload == "" {
		return "missing SCTE-35 Signal/Binary element"
	}
	section, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		return "SCTE-35 Binary is not valid base64: " + err.Error()
	}
	if msg := dvbCheckSCTE35Section(section); msg != "" {
		return "SCTE-35 splice_info_section: " + msg
	}
	return ""
}

func dvbAudioSignature(as *valAdaptationSet) []string {
	out := make([]string, 0, len(as.Representations))
	for _, rep := range as.Representations {
		acc := make([]valDescriptor, 0, len(as.AudioChannelConfigs)+len(rep.AudioChannelConfigs))
		acc = append(acc, as.AudioChannelConfigs...)
		acc = append(acc, rep.AudioChannelConfigs...)
		out = append(out, strings.Join([]string{
			firstNonEmpty(rep.MimeType, as.MimeType),
			firstNonEmpty(rep.Codecs, as.Codecs),
			firstNonEmpty(rep.AudioSamplingRate, as.AudioSamplingRate),
			dvbDescriptorListString(acc),
		}, "|"))
	}
	sort.Strings(out)
	uniq := out[:0]
	for _, s := range out {
		if len(uniq) == 0 || uniq[len(uniq)-1] != s {
			uniq = append(uniq, s)
		}
	}
	return uniq
}

func dvbIsAudio(as *valAdaptationSet) bool {
	return strings.EqualFold(strings.TrimSpace(as.ContentType), "audio")
}

func dvbIsVideo(as *valAdaptationSet) bool {
	return strings.EqualFold(strings.TrimSpace(as.ContentType), "video")
}

func dvbHasRoleScheme(as *valAdaptationSet) bool {
	for _, r := range as.Roles {
		if r.SchemeIDURI == "urn:mpeg:dash:role:2011" {
			return true
		}
	}
	return false
}

func dvbParseWidthHeight(w, h string) (int64, int64, bool) {
	wi, okW := parseValUint(strings.TrimSpace(w))
	hi, okH := parseValUint(strings.TrimSpace(h))
	return wi, hi, okW && okH && wi > 0 && hi > 0
}

func validateDVBDashExtended(c *vcollector, mpd *valMPD, rawLen int, docURL string) {
	if mpd == nil || !strings.Contains(mpd.Profiles, dvbProfileURN) {
		return
	}
	// Limits (ETSI TS 103 285 4.5).
	if rawLen > 256*1024 {
		c.add("dvb-profile", fmt.Sprintf("MPD is %d bytes, DVB-DASH limits an MPD to 256 kB", rawLen))
	}
	if len(mpd.Periods) > 64 {
		c.add("dvb-profile", fmt.Sprintf("DVB-DASH allows at most 64 Periods (got %d)", len(mpd.Periods)))
	}
	if strings.TrimSpace(mpd.MinimumUpdatePeriod) != "" {
		if d, err := ParseISODuration(mpd.MinimumUpdatePeriod); err == nil && d < 1.0 {
			c.add("dvb-profile", fmt.Sprintf("MPD@minimumUpdatePeriod %q should be at least 1 second in DVB-DASH", mpd.MinimumUpdatePeriod))
		}
	}
	// UTCTiming requirement for dynamic/availabilityStartTime MPDs (4.7.2).
	if strings.EqualFold(strings.TrimSpace(mpd.Type), "dynamic") || strings.TrimSpace(mpd.AvailabilityStartTime) != "" {
		allowed := map[string]bool{
			"urn:mpeg:dash:utc:ntp:2014": true, "urn:mpeg:dash:utc:http-head:2014": true,
			"urn:mpeg:dash:utc:http-xsdate:2014": true, "urn:mpeg:dash:utc:http-iso:2014": true,
			"urn:mpeg:dash:utc:http-ntp:2014": true,
		}
		okUTC := false
		for _, u := range mpd.UTCTimings {
			if allowed[strings.TrimSpace(u.SchemeIDURI)] {
				okUTC = true
				break
			}
		}
		if !okUTC {
			c.add("dvb-profile", "DVB MPD with @availabilityStartTime/dynamic type requires a UTCTiming with an NTP or HTTP scheme")
		}
	}
	// Metrics reporting (10.12.3).
	for mi, m := range mpd.Metrics {
		for ri, rp := range m.Reporting {
			if strings.TrimSpace(rp.SchemeIDURI) != dvbReporting || strings.TrimSpace(rp.Value) != "1" {
				continue
			}
			ctx := fmt.Sprintf("MPD Metrics[%d] Reporting[%d]", mi, ri)
			u := strings.TrimSpace(rp.ReportingURL)
			pu, err := url.Parse(u)
			if u == "" || err != nil || !pu.IsAbs() || (pu.Scheme != "http" && pu.Scheme != "https") {
				c.add("dvb-profile", fmt.Sprintf("%s: @reportingUrl %q must be an absolute HTTP(S) URL", ctx, rp.ReportingURL))
			}
			if p := strings.TrimSpace(rp.Probability); p != "" {
				n, err := strconv.Atoi(p)
				if err != nil || n < 1 || n > 1000 {
					c.add("dvb-profile", fmt.Sprintf("%s: @probability %q must be an integer from 1 to 1000", ctx, rp.Probability))
				}
			}
		}
	}

	periodIndex := map[string]int{}
	for pi := range mpd.Periods {
		if id := strings.TrimSpace(mpd.Periods[pi].ID); id != "" {
			periodIndex[id] = pi
		}
	}
	dynamic := strings.EqualFold(strings.TrimSpace(mpd.Type), "dynamic")
	httpsDoc := strings.HasPrefix(strings.ToLower(strings.TrimSpace(docURL)), "https://")

	for pi := range mpd.Periods {
		p := &mpd.Periods[pi]
		pc := fmt.Sprintf("Period[%d]", pi)
		if len(p.AdaptationSets) > 16 {
			c.add("dvb-profile", fmt.Sprintf("%s: DVB-DASH allows at most 16 AdaptationSets (got %d)", pc, len(p.AdaptationSets)))
		}
		// Audio bandwidth share advisory (11.3.0) and TLS bitrate advisory (10.2).
		var minVideo, maxAudio, minText, maxVideo, maxText int64
		haveVideo, haveAudio, haveText := false, false, false
		var periodFrameRate float64
		for ai := range p.AdaptationSets {
			as := &p.AdaptationSets[ai]
			for _, rep := range as.Representations {
				bw, ok := parseValUint(strings.TrimSpace(rep.Bandwidth))
				if !ok || bw <= 0 {
					continue
				}
				switch strings.ToLower(strings.TrimSpace(as.ContentType)) {
				case "video":
					if !haveVideo || bw < minVideo {
						minVideo = bw
					}
					if !haveVideo || bw > maxVideo {
						maxVideo = bw
					}
					haveVideo = true
				case "audio":
					if !haveAudio || bw > maxAudio {
						maxAudio = bw
					}
					haveAudio = true
				case "text":
					if !haveText || bw < minText {
						minText = bw
					}
					if !haveText || bw > maxText {
						maxText = bw
					}
					haveText = true
				}
			}
			if fr := ParseFrameRate(strings.TrimSpace(as.FrameRate)); fr > 0 && periodFrameRate == 0 {
				periodFrameRate = fr
			}
			for _, rep := range as.Representations {
				if periodFrameRate == 0 {
					if fr := ParseFrameRate(strings.TrimSpace(rep.FrameRate)); fr > 0 {
						periodFrameRate = fr
					}
				}
			}
		}
		if haveVideo && haveAudio {
			total := float64(minVideo) + float64(maxAudio)
			if haveText {
				total += float64(minText)
			}
			if total > 0 && float64(maxAudio)/total > 0.2 {
				c.add("dvb-profile", fmt.Sprintf("%s: audio %d bit/s is %.0f%% of total %d bit/s with the lowest video bandwidth (DVB-DASH recommends <=20%%)", pc, maxAudio, 100*float64(maxAudio)/total, int64(total)))
			}
		}
		if httpsDoc {
			total := uint64(maxVideo) + uint64(maxAudio) + uint64(maxText)
			for _, limit := range []struct {
				bps  uint64
				desc string
			}{{51_000_000, "UHD HFR terminals"}, {39_000_000, "UHD terminals"}, {12_000_000, "terminals without UHD"}} {
				if total > limit.bps {
					c.add("dvb-profile", fmt.Sprintf("%s: highest total bandwidth %d bit/s (%d video + %d audio + %d text) exceeds what %s handle over TLS (%d bit/s)", pc, total, maxVideo, maxAudio, maxText, limit.desc, limit.bps))
					break
				}
			}
		}
		// Events (9.1.2.1 TV-Anytime, 9.1.9 SCTE-35).
		for _, es := range p.EventStreams {
			switch strings.TrimSpace(es.SchemeIDURI) {
			case "urn:dvb:iptv:cpm:2014":
				if strings.TrimSpace(es.Value) != "1" {
					continue
				}
				for ei, ev := range es.Events {
					if strings.TrimSpace(ev.PresentationTime) == "" {
						c.add("dvb-profile", fmt.Sprintf("%s EventStream Event[%d]: TV-Anytime event requires @presentationTime", pc, ei))
					}
					if !dvbWellFormedFragment(ev.InnerXML) {
						c.add("dvb-profile", fmt.Sprintf("%s EventStream Event: TV-Anytime event data is not well-formed XML", pc))
					}
				}
			case "urn:scte:scte35:2014:xml+bin":
				if strings.TrimSpace(es.Value) != "" {
					c.add("dvb-profile", pc+" EventStream: SCTE-35 xml+bin EventStream must not have @value")
				}
				tsRaw := strings.TrimSpace(es.Timescale)
				if tsRaw == "" {
					c.add("dvb-profile", pc+" EventStream: SCTE-35 EventStream requires @timescale")
				} else if ts, ok := parseValUint(tsRaw); !ok || ts == 0 {
					c.add("dvb-profile", fmt.Sprintf("%s EventStream: SCTE-35 @timescale %q must be a positive integer", pc, es.Timescale))
				} else if periodFrameRate > 0 {
					q := float64(ts) / periodFrameRate
					if math.Abs(q-math.Round(q)) > 1e-6 {
						c.add("dvb-profile", fmt.Sprintf("%s EventStream: SCTE-35 @timescale %d is not a multiple of the frame rate %.3f", pc, ts, periodFrameRate))
					}
				}
				for _, ev := range es.Events {
					if strings.TrimSpace(ev.PresentationTime) == "" {
						c.add("dvb-profile", pc+" EventStream: SCTE-35 Event requires @presentationTime")
					}
					d := strings.TrimSpace(ev.Duration)
					if d == "" || d == "4294967295" || strings.EqualFold(d, "0xFFFFFFFF") {
						c.add("dvb-profile", pc+" EventStream: SCTE-35 Event requires a finite @duration")
					}
					if strings.TrimSpace(ev.MessageData) != "" {
						c.add("dvb-profile", pc+" EventStream: SCTE-35 Event must not use @messageData")
					}
					if strings.TrimSpace(ev.ContentEncoding) != "" {
						c.add("dvb-profile", pc+" EventStream: SCTE-35 Event must not use @contentEncoding")
					}
					if msg := dvbSCTEBinaryError(ev.InnerXML); msg != "" {
						c.add("dvb-profile", pc+" EventStream: "+msg)
					}
				}
			}
		}
		audioIDs := map[string]bool{}
		for _, as := range p.AdaptationSets {
			if dvbIsAudio(&as) {
				if id := strings.TrimSpace(as.ID); id != "" {
					audioIDs[id] = true
				}
			}
		}
		for ai := range p.AdaptationSets {
			as := &p.AdaptationSets[ai]
			ac := fmt.Sprintf("%s AdaptationSet[%d]", pc, ai)
			ct := strings.ToLower(strings.TrimSpace(as.ContentType))
			// Downloadable font descriptor only on subtitle AdaptationSets (7.2.1.1).
			if ct == "video" || ct == "audio" {
				for _, d := range append(append([]valDescriptor{}, as.SupplementalProperties...), as.EssentialProperties...) {
					if strings.TrimSpace(d.SchemeIDURI) == dvbFontDownload && strings.TrimSpace(d.Value) == "1" {
						c.add("dvb-profile", fmt.Sprintf("%s: downloadable font descriptor is not allowed on %s AdaptationSet", ac, ct))
					}
				}
			}
			// ContentProtection rules (8.3, 8.4).
			if len(as.ContentProtections) > 0 {
				mp4Count := 0
				hasUUID := false
				for _, cp := range as.ContentProtections {
					scheme := strings.TrimSpace(cp.SchemeIDURI)
					if scheme == dvbMP4Protection {
						mp4Count++
						if v := strings.TrimSpace(cp.Value); v != "cenc" && v != "cbcs" {
							c.add("dvb-profile", fmt.Sprintf("%s: DVB ContentProtection mp4protection @value %q must be cenc or cbcs", ac, cp.Value))
						}
					} else if strings.HasPrefix(strings.ToLower(scheme), "urn:uuid:") {
						hasUUID = true
					}
				}
				if mp4Count == 0 {
					c.add("dvb-profile", ac+": ContentProtection requires a generic urn:mpeg:dash:mp4protection:2011 descriptor")
				}
				if mp4Count > 1 {
					c.add("dvb-profile", fmt.Sprintf("%s: DVB-DASH allows only one mp4protection descriptor (got %d)", ac, mp4Count))
				}
				if !hasUUID {
					c.add("dvb-profile", ac+": DVB-DASH protected content requires a urn:uuid ContentProtection descriptor for the DRM system")
				}
			}
			// Subtitles (7.1.1).
			if ct == "text" {
				codecs := strings.TrimSpace(as.Codecs)
				if codecs == "" && len(as.Representations) > 0 {
					codecs = strings.TrimSpace(as.Representations[0].Codecs)
				}
				if !strings.HasPrefix(codecs, "stpp") {
					c.add("dvb-profile", fmt.Sprintf("%s: DVB-DASH text AdaptationSet @codecs %q must start with stpp", ac, codecs))
				}
			}
			// Audio constraints (6.1).
			if ct == "audio" {
				if !dvbHasRoleScheme(as) {
					c.add("dvb-profile", ac+": DVB-DASH audio AdaptationSet requires a urn:mpeg:dash:role:2011 Role")
				}
				for ri := range as.Representations {
					rep := &as.Representations[ri]
					rc := fmt.Sprintf("%s Representation %q", ac, rep.ID)
					var missing []string
					effMime := firstNonEmpty(rep.MimeType, as.MimeType)
					effCodecs := firstNonEmpty(rep.Codecs, as.Codecs)
					effASR := firstNonEmpty(rep.AudioSamplingRate, as.AudioSamplingRate)
					if strings.TrimSpace(effMime) == "" {
						missing = append(missing, "@mimeType")
					}
					if strings.TrimSpace(effCodecs) == "" {
						missing = append(missing, "@codecs")
					}
					if strings.TrimSpace(effASR) == "" {
						missing = append(missing, "@audioSamplingRate")
					}
					if len(rep.AudioChannelConfigs) == 0 && len(as.AudioChannelConfigs) == 0 {
						missing = append(missing, "AudioChannelConfiguration")
					}
					if len(missing) > 0 {
						c.add("dvb-profile", fmt.Sprintf("%s: DVB-DASH audio Representation without %s", rc, strings.Join(missing, ", ")))
					}
					if strings.HasPrefix(effCodecs, "ec-3") {
						accs := rep.AudioChannelConfigs
						if len(accs) == 0 {
							accs = as.AudioChannelConfigs
						}
						for _, a := range accs {
							if a.SchemeIDURI != dvbDolbyACC2014 || !valHex4Re.MatchString(strings.TrimSpace(a.Value)) {
								c.add("dvb-profile", fmt.Sprintf("%s: E-AC-3 AudioChannelConfiguration scheme %q value %q must use %s with 4 hex digits", rc, a.SchemeIDURI, a.Value, dvbDolbyACC2014))
							}
						}
					}
				}
				for _, sp := range as.SupplementalProperties {
					if strings.TrimSpace(sp.SchemeIDURI) == dvbFallback {
						if id := strings.TrimSpace(sp.Value); !audioIDs[id] {
							c.add("dvb-profile", fmt.Sprintf("%s: fallback audio AdaptationSet %q is not an audio AdaptationSet in this Period", ac, sp.Value))
						}
					}
				}
			}
			// Video constraints (4.4, 10.3, 11.2.2).
			if ct == "video" {
				allReps := func(has func(rep *valRepresentation) bool) bool {
					for i := range as.Representations {
						if !has(&as.Representations[i]) {
							return false
						}
					}
					return true
				}
				var missing []string
				if strings.TrimSpace(as.MaxWidth) == "" && strings.TrimSpace(as.Width) == "" {
					missing = append(missing, "@maxWidth or @width")
				}
				if strings.TrimSpace(as.Width) == "" && !allReps(func(r *valRepresentation) bool { return strings.TrimSpace(r.Width) != "" }) {
					missing = append(missing, "@width on every Representation")
				}
				if strings.TrimSpace(as.MaxHeight) == "" && strings.TrimSpace(as.Height) == "" {
					missing = append(missing, "@maxHeight or @height")
				}
				if strings.TrimSpace(as.Height) == "" && !allReps(func(r *valRepresentation) bool { return strings.TrimSpace(r.Height) != "" }) {
					missing = append(missing, "@height on every Representation")
				}
				if strings.TrimSpace(as.MaxFrameRate) == "" && strings.TrimSpace(as.FrameRate) == "" {
					missing = append(missing, "@maxFrameRate or @frameRate")
				}
				if strings.TrimSpace(as.FrameRate) == "" && !allReps(func(r *valRepresentation) bool { return strings.TrimSpace(r.FrameRate) != "" }) {
					missing = append(missing, "@frameRate on every Representation")
				}
				if strings.TrimSpace(as.Par) == "" {
					missing = append(missing, "@par")
				}
				if len(missing) > 0 {
					c.add("dvb-profile", fmt.Sprintf("%s: DVB-DASH video AdaptationSet without %s", ac, strings.Join(missing, ", ")))
				}
				interlaced := strings.EqualFold(strings.TrimSpace(as.ScanType), "interlaced")
				for i := range as.Representations {
					if strings.EqualFold(strings.TrimSpace(as.Representations[i].ScanType), "interlaced") {
						interlaced = true
					}
				}
				if interlaced && strings.TrimSpace(as.ScanType) == "" && !allReps(func(r *valRepresentation) bool { return strings.TrimSpace(r.ScanType) != "" }) {
					c.add("dvb-profile", ac+": interlaced DVB-DASH video requires @scanType on the AdaptationSet or every Representation")
				}
				rates := make([]float64, 0, len(as.Representations))
				for i := range as.Representations {
					rep := &as.Representations[i]
					if fr := ParseFrameRate(firstNonEmpty(rep.FrameRate, as.FrameRate)); fr > 0 {
						rates = append(rates, fr)
					}
					w, h := firstNonEmpty(rep.Width, as.Width), firstNonEmpty(rep.Height, as.Height)
					if wi, hi, ok := dvbParseWidthHeight(w, h); ok {
						res := fmt.Sprintf("%dx%d", wi, hi)
						table := dvbProgressiveResolutions
						if strings.EqualFold(firstNonEmpty(rep.ScanType, as.ScanType), "interlaced") {
							table = dvbInterlacedResolutions
						}
						if !table[res] {
							c.add("dvb-profile", fmt.Sprintf("%s Representation %q: DVB-DASH video resolution %s is not in the allowed table", ac, rep.ID, res))
						}
					}
				}
				if len(rates) > 1 {
					sort.Float64s(rates)
					for _, r := range rates[1:] {
						q := r / rates[0]
						if math.Abs(q-math.Round(q)) > 1e-6 {
							c.add("dvb-profile", fmt.Sprintf("%s: DVB-DASH frame rates %.3f and %.3f are not integer multiples", ac, rates[0], r))
							break
						}
					}
				}
			}
			// Representations: limits, codecs, ContentProtection placement.
			if len(as.Representations) > 16 {
				c.add("dvb-profile", fmt.Sprintf("%s: DVB-DASH allows at most 16 Representations (got %d)", ac, len(as.Representations)))
			}
			for ri := range as.Representations {
				rep := &as.Representations[ri]
				rc := fmt.Sprintf("%s Representation %q", ac, rep.ID)
				if len(rep.ContentProtections) > 0 {
					c.add("dvb-profile", rc+": DVB-DASH ContentProtection shall be present on the AdaptationSet, not on the Representation")
				}
				codecs := firstNonEmpty(rep.Codecs, as.Codecs)
				for _, codec := range strings.Split(codecs, ",") {
					codec = strings.TrimSpace(codec)
					if codec == "" {
						continue
					}
					allowed := false
					for _, pfx := range dvbCodecPrefixes {
						if strings.HasPrefix(codec, pfx) {
							allowed = true
							break
						}
					}
					if !allowed {
						c.add("dvb-profile", fmt.Sprintf("%s: codec %q is not one of the DVB-DASH codec families", rc, codec))
					}
				}
			}
			// Period continuity (10.5.2.2, 10.5.2.3).
			for _, sp := range as.SupplementalProperties {
				scheme := strings.TrimSpace(sp.SchemeIDURI)
				if scheme != dvbPeriodCont1 && scheme != dvbPeriodCont2 {
					continue
				}
				target := strings.TrimSpace(sp.Value)
				fi, ok := periodIndex[target]
				if !ok && pi == 0 && dynamic {
					continue // Period may have left the time-shift window
				}
				if !ok || fi >= pi {
					c.add("dvb-profile", fmt.Sprintf("%s: %s names Period %q, which is not an earlier Period", ac, scheme, sp.Value))
					continue
				}
				if strings.TrimSpace(as.ID) == "" {
					c.add("dvb-profile", fmt.Sprintf("%s: %s requires AdaptationSet@id", ac, scheme))
					continue
				}
				fp := &mpd.Periods[fi]
				fai := -1
				for i := range fp.AdaptationSets {
					if strings.TrimSpace(fp.AdaptationSets[i].ID) == strings.TrimSpace(as.ID) {
						fai = i
						break
					}
				}
				if fai < 0 {
					c.add("dvb-profile", fmt.Sprintf("%s: Period %q has no AdaptationSet with @id %q", ac, sp.Value, as.ID))
					continue
				}
				fas := &fp.AdaptationSets[fai]
				var diffs []string
				if len(p.AssetIdentifier) == 0 || len(fp.AssetIdentifier) == 0 {
					diffs = append(diffs, "AssetIdentifier missing")
				} else if dvbDescriptorListString(p.AssetIdentifier) != dvbDescriptorListString(fp.AssetIdentifier) {
					diffs = append(diffs, "AssetIdentifier")
				}
				pairs := []struct{ name, a, b string }{
					{"@lang", fas.Lang, as.Lang},
					{"@contentType", fas.ContentType, as.ContentType},
					{"@par", fas.Par, as.Par},
					{"Role", dvbDescriptorListString(fas.Roles), dvbDescriptorListString(as.Roles)},
					{"Accessibility", dvbDescriptorListString(fas.Accessibility), dvbDescriptorListString(as.Accessibility)},
					{"Viewpoint", dvbDescriptorListString(fas.Viewpoints), dvbDescriptorListString(as.Viewpoints)},
				}
				for _, pr := range pairs {
					if pr.a != pr.b {
						diffs = append(diffs, pr.name)
					}
				}
				if dvbIsAudio(as) && !slices.Equal(dvbAudioSignature(fas), dvbAudioSignature(as)) {
					diffs = append(diffs, "@mimeType, @codecs, @audioSamplingRate or AudioChannelConfiguration")
				}
				if len(diffs) > 0 {
					c.add("dvb-profile", fmt.Sprintf("%s: period-continuity target Period[%d] AdaptationSet[%d] is not associated: %s differ", ac, fi, fai, strings.Join(diffs, ", ")))
				}
			}
		}
	}
}
