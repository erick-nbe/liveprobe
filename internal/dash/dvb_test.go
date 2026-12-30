package dash

import (
	"encoding/base64"
	"strconv"
	"strings"
	"testing"
)

const (
	dvbTestLiveProfiles = "urn:mpeg:dash:profile:isoff-live:2011,urn:dvb:dash:profile:dvb-dash:2014,urn:dvb:dash:profile:dvb-dash:isoff-ext-live:2014"
	dvbTestVodProfiles  = "urn:mpeg:dash:profile:isoff-ondemand:2011,urn:dvb:dash:profile:dvb-dash:2014,urn:dvb:dash:profile:dvb-dash:isoff-ext-on-demand:2014"
	dvbTestTemplate     = `<SegmentTemplate timescale="1" duration="2" media="$RepresentationID$-$Number$.m4s" initialization="$RepresentationID$-init.mp4"/>`
	dvbTestVideoAS      = `<AdaptationSet id="1" contentType="video" mimeType="video/mp4" codecs="avc1.64001f" par="16:9" maxWidth="640" maxHeight="360" maxFrameRate="30" segmentAlignment="true" startWithSAP="1">` + dvbTestTemplate + `<Representation id="v" bandwidth="300000" width="640" height="360" frameRate="30" sar="1:1"/></AdaptationSet>`
	dvbTestAudioAS      = `<AdaptationSet id="2" contentType="audio" mimeType="audio/mp4" lang="en" segmentAlignment="true" startWithSAP="1"><AudioChannelConfiguration schemeIdUri="urn:mpeg:dash:23003:3:audio_channel_configuration:2011" value="2"/><Role schemeIdUri="urn:mpeg:dash:role:2011" value="main"/>` + dvbTestTemplate + `<Representation id="a" bandwidth="64000" codecs="mp4a.40.2" audioSamplingRate="48000"/></AdaptationSet>`
)

func dvbTestMPD(body string) string {
	return dashProfileMPD(dvbTestLiveProfiles, `type="static" maxSegmentDuration="PT2S"`, body)
}

func dvbTestPeriod(asets string) string {
	return `<Period id="p0" start="PT0S" duration="PT4S">` + asets + `</Period>`
}

func TestValidateDVBDashExtendedBaseline(t *testing.T) {
	raw := dvbTestMPD(dvbTestPeriod(dvbTestVideoAS + dvbTestAudioAS))
	if vs := Validate(mustParseDashValidate(t, raw)); len(vs) != 0 {
		t.Fatalf("compliant extended DVB baseline violations: %s", dashViolationSummary(vs))
	}
}

func TestValidateDVBDashExtendedRules(t *testing.T) {
	check := func(name, raw string, want bool) {
		t.Helper()
		vs := Validate(mustParseDashValidate(t, raw))
		if got := dashHasViolation(vs, "dvb-profile"); got != want {
			t.Errorf("%s: dvb-profile=%v want %v: %s", name, got, want, dashViolationSummary(vs))
		}
	}
	base := dvbTestMPD(dvbTestPeriod(dvbTestVideoAS + dvbTestAudioAS))
	ec3Valid := strings.NewReplacer(`codecs="mp4a.40.2"`, `codecs="ec-3"`,
		`schemeIdUri="urn:mpeg:dash:23003:3:audio_channel_configuration:2011" value="2"`, `schemeIdUri="`+dvbDolbyACC2014+`" value="3F00"`).Replace(dvbTestAudioAS)
	audioMissingFields := strings.NewReplacer(` codecs="mp4a.40.2" audioSamplingRate="48000"`, ``,
		`<AudioChannelConfiguration schemeIdUri="urn:mpeg:dash:23003:3:audio_channel_configuration:2011" value="2"/>`, ``).Replace(dvbTestAudioAS)

	t.Run("audio", func(t *testing.T) {
		check("missing-role", dvbTestMPD(dvbTestPeriod(dvbTestVideoAS+strings.Replace(dvbTestAudioAS, `<Role schemeIdUri="urn:mpeg:dash:role:2011" value="main"/>`, ``, 1))), true)
		check("missing-fields", dvbTestMPD(dvbTestPeriod(dvbTestVideoAS+audioMissingFields)), true)
		check("ec3-valid-acc", dvbTestMPD(dvbTestPeriod(dvbTestVideoAS+ec3Valid)), false)
		check("ec3-bad-acc", dvbTestMPD(dvbTestPeriod(dvbTestVideoAS+strings.Replace(dvbTestAudioAS, `codecs="mp4a.40.2"`, `codecs="ec-3"`, 1))), true)
		check("bad-fallback", dvbTestMPD(dvbTestPeriod(dvbTestVideoAS+strings.Replace(dvbTestAudioAS, `<AudioChannelConfiguration`, `<SupplementalProperty schemeIdUri="urn:dvb:dash:fallback_adaptation_set:2014" value="99"/><AudioChannelConfiguration`, 1))), true)
		check("bandwidth-share", dvbTestMPD(dvbTestPeriod(dvbTestVideoAS+strings.Replace(dvbTestAudioAS, `bandwidth="64000"`, `bandwidth="100000"`, 1))), true)
		check("unsupported-codec", dvbTestMPD(dvbTestPeriod(dvbTestVideoAS+strings.Replace(dvbTestAudioAS, `codecs="mp4a.40.2"`, `codecs="vp09.00.10.08"`, 1))), true)
	})
	t.Run("video", func(t *testing.T) {
		check("missing-par", dvbTestMPD(dvbTestPeriod(strings.Replace(dvbTestVideoAS, ` par="16:9"`, ``, 1)+dvbTestAudioAS)), true)
		check("missing-rep-width", dvbTestMPD(dvbTestPeriod(strings.Replace(dvbTestVideoAS, ` width="640"`, ``, 1)+dvbTestAudioAS)), true)
		check("interlaced-missing-scan", dvbTestMPD(dvbTestPeriod(strings.Replace(dvbTestVideoAS, `<Representation id="v"`, `<Representation id="v" scanType="interlaced"`, 1)+`<AdaptationSet id="3" contentType="video" mimeType="video/mp4" codecs="avc1.64001f" par="16:9" maxWidth="640" maxHeight="360" maxFrameRate="30" segmentAlignment="true" startWithSAP="1">`+dvbTestTemplate+`<Representation id="v2" bandwidth="300000" width="640" height="360" frameRate="30" sar="1:1"/></AdaptationSet>`+dvbTestAudioAS)), true)
		check("frame-rates-nonmultiple", dvbTestMPD(dvbTestPeriod(strings.Replace(dvbTestVideoAS, `<Representation id="v" bandwidth="300000" width="640" height="360" frameRate="30" sar="1:1"/>`, `<Representation id="v1" bandwidth="300000" width="640" height="360" frameRate="25" sar="1:1"/><Representation id="v2" bandwidth="400000" width="640" height="360" frameRate="30" sar="1:1"/>`, 1)+dvbTestAudioAS)), true)
		check("bad-resolution", dvbTestMPD(dvbTestPeriod(strings.NewReplacer(`maxWidth="640" maxHeight="360"`, `maxWidth="1000" maxHeight="600"`, `width="640" height="360"`, `width="1000" height="600"`).Replace(dvbTestVideoAS)+dvbTestAudioAS)), true)
		check("content-protection-missing-mp4", dvbTestMPD(dvbTestPeriod(strings.Replace(dvbTestVideoAS, `<SegmentTemplate`, `<ContentProtection schemeIdUri="urn:uuid:edef8ba9-79d6-4ace-a3c8-27dcd51d21ed" value="Widevine"/><SegmentTemplate`, 1)+dvbTestAudioAS)), true)
		check("content-protection-bad-value", dvbTestMPD(dvbTestPeriod(strings.Replace(dvbTestVideoAS, `<SegmentTemplate`, `<ContentProtection schemeIdUri="urn:mpeg:dash:mp4protection:2011" value="cens"/><ContentProtection schemeIdUri="urn:uuid:edef8ba9-79d6-4ace-a3c8-27dcd51d21ed" value="Widevine"/><SegmentTemplate`, 1)+dvbTestAudioAS)), true)
		check("content-protection-valid", dvbTestMPD(dvbTestPeriod(strings.Replace(dvbTestVideoAS, `<SegmentTemplate`, `<ContentProtection schemeIdUri="urn:mpeg:dash:mp4protection:2011" value="cenc"/><ContentProtection schemeIdUri="urn:uuid:edef8ba9-79d6-4ace-a3c8-27dcd51d21ed" value="Widevine"/><SegmentTemplate`, 1)+dvbTestAudioAS)), false)
		check("content-protection-on-representation", dvbTestMPD(dvbTestPeriod(strings.Replace(dvbTestVideoAS, `<Representation id="v" bandwidth="300000" width="640" height="360" frameRate="30" sar="1:1"/>`, `<Representation id="v" bandwidth="300000" width="640" height="360" frameRate="30" sar="1:1"><ContentProtection schemeIdUri="urn:mpeg:dash:mp4protection:2011" value="cenc"/></Representation>`, 1)+dvbTestAudioAS)), true)
		check("font-descriptor", dvbTestMPD(dvbTestPeriod(strings.Replace(dvbTestVideoAS, `<SegmentTemplate`, `<SupplementalProperty schemeIdUri="urn:dvb:dash:fontdownload:2014" value="1"/><SegmentTemplate`, 1)+dvbTestAudioAS)), true)
	})
	t.Run("subtitles", func(t *testing.T) {
		text := func(codecs string) string {
			return dvbTestMPD(dvbTestPeriod(dvbTestVideoAS + dvbTestAudioAS + `<AdaptationSet id="3" contentType="text" mimeType="application/mp4" lang="en">` + dvbTestTemplate + `<Representation id="s" bandwidth="1000" codecs="` + codecs + `"/></AdaptationSet>`))
		}
		check("bad-codecs", text("wvtt"), true)
		check("stpp-valid", text("stpp.ttml.im1t"), false)
	})
	t.Run("events", func(t *testing.T) {
		tvAnytime := func(event string) string {
			return dvbTestMPD(`<Period id="p0" start="PT0S" duration="PT4S"><EventStream schemeIdUri="urn:dvb:iptv:cpm:2014" value="1">` + event + `</EventStream>` + dvbTestVideoAS + dvbTestAudioAS + `</Period>`)
		}
		check("tv-anytime-missing-presentation-time", tvAnytime(`<Event><![CDATA[]]></Event>`), true)
		check("tv-anytime-valid", tvAnytime(`<Event presentationTime="0"><![CDATA[<test/>]]></Event>`), false)
		scte := func(attrs, inner string) string {
			return dvbTestMPD(`<Period id="p0" start="PT0S" duration="PT4S"><EventStream schemeIdUri="urn:scte:scte35:2014:xml+bin" ` + attrs + `>` + inner + `</EventStream>` + dvbTestVideoAS + dvbTestAudioAS + `</Period>`)
		}
		check("scte35-invalid", scte(`timescale="90000" value="bad"`, `<Event presentationTime="0" duration="4294967295" messageData="x"><Signal xmlns="urn:scte:scte35:2014:xml+bin"><Binary>not-base64!</Binary></Signal></Event>`), true)
		check("scte35-valid", scte(`timescale="90000"`, `<Event presentationTime="0" duration="9000"><Signal xmlns="urn:scte:scte35:2014:xml+bin"><Binary>/DARAAAAAAAAAAAAAAAAAMJzlpk=</Binary></Signal></Event>`), false)
		check("scte35-bad-table-id", scte(`timescale="90000"`, `<Event presentationTime="0" duration="9000"><Signal xmlns="urn:scte:scte35:2014:xml+bin"><Binary>/TARAAAAAAAAAAAAAAAAAAAAAAA=</Binary></Signal></Event>`), true)
		check("scte35-section-too-short", scte(`timescale="90000"`, `<Event presentationTime="0" duration="9000"><Signal xmlns="urn:scte:scte35:2014:xml+bin"><Binary>/DAFAAAAAAAAAAAAAAAAAAAAAAA=</Binary></Signal></Event>`), true)
		check("scte35-timescale-not-frame-multiple", scte(`timescale="1000"`, `<Event presentationTime="0" duration="9000"><Signal xmlns="urn:scte:scte35:2014:xml+bin"><Binary>/DARAAAAAAAAAAAAAAAAAAAAAAA=</Binary></Signal></Event>`), true)
	})
	t.Run("reporting-utc-limits", func(t *testing.T) {
		reporting := func(url, prob string) string {
			return `<MPD xmlns="urn:mpeg:dash:schema:mpd:2011" type="static" mediaPresentationDuration="PT4S" minBufferTime="PT2S" profiles="` + dvbTestLiveProfiles + `">` +
				dvbTestPeriod(dvbTestVideoAS+dvbTestAudioAS) +
				`<Metrics metrics="1"><Reporting schemeIdUri="urn:dvb:dash:reporting:2014" value="1" reportingUrl="` + url + `" probability="` + prob + `"/></Metrics></MPD>`
		}
		check("reporting-relative-url", reporting("/metrics", "500"), true)
		check("reporting-valid", reporting("https://metrics.example/report", "500"), false)
		check("reporting-bad-probability", reporting("https://metrics.example/report", "5000"), true)
		dynAttrs := `type="dynamic" availabilityStartTime="2026-01-01T00:00:00Z" publishTime="2026-01-01T00:00:00Z" minimumUpdatePeriod="PT2S"`
		dynBody := dvbTestPeriod(dvbTestVideoAS + dvbTestAudioAS)
		check("dynamic-missing-utctiming", dashProfileMPD(dvbTestLiveProfiles, dynAttrs, dynBody), true)
		check("dynamic-with-utctiming", dashProfileMPD(dvbTestLiveProfiles, dynAttrs, dynBody+`<UTCTiming schemeIdUri="urn:mpeg:dash:utc:http-iso:2014" value="https://time.example/"/>`), false)
		check("minimum-update-period-short", dashProfileMPD(dvbTestLiveProfiles, `type="static" minimumUpdatePeriod="PT0.5S"`, dynBody), true)
		// TLS bitrate advisory (DVB 10.2) only fires for HTTPS manifests.
		bwBase := dvbTestMPD(dvbTestPeriod(dvbTestVideoAS + dvbTestAudioAS))
		withVideoBW := func(v int) string {
			return strings.Replace(bwBase, `bandwidth="300000"`, `bandwidth="`+strconv.Itoa(v)+`"`, 1)
		}
		check("tls-bitrate-below-limit", withVideoBW(10_000_000), false)
		check("tls-bitrate-over-12m", withVideoBW(12_100_000), true)
		check("tls-bitrate-over-39m", withVideoBW(39_100_000), true)
		check("tls-bitrate-over-51m", withVideoBW(51_100_000), true)
		httpDoc, err := Parse([]byte(withVideoBW(60_000_000)), "http://example.test/manifest.mpd")
		if err != nil {
			t.Fatal(err)
		}
		if vs := Validate(httpDoc); dashHasViolation(vs, "dvb-profile") {
			t.Errorf("http manifest triggered TLS bitrate advisory: %s", dashViolationSummary(vs))
		}
		var many strings.Builder
		many.WriteString(`<MPD xmlns="urn:mpeg:dash:schema:mpd:2011" type="static" mediaPresentationDuration="PT65S" minBufferTime="PT2S" profiles="` + dvbTestLiveProfiles + `">`)
		for i := 0; i < 65; i++ {
			many.WriteString(`<Period id="p` + strconv.Itoa(i) + `" start="PT` + strconv.Itoa(i) + `S" duration="PT1S"/>`)
		}
		many.WriteString(`</MPD>`)
		check("too-many-periods", many.String(), true)
		check("mpd-too-large", strings.Replace(base, `<Period`, `<!--`+strings.Repeat("x", 257*1024)+`--><Period`, 1), true)
	})
	t.Run("continuity", func(t *testing.T) {
		contAS := func(lang, asr, supp string) string {
			sp := ""
			if supp != "" {
				sp = `<SupplementalProperty schemeIdUri="urn:dvb:dash:period_continuity:2014" value="` + supp + `"/>`
			}
			return `<AdaptationSet id="2" contentType="audio" mimeType="audio/mp4" lang="` + lang + `" segmentAlignment="true" startWithSAP="1"><AudioChannelConfiguration schemeIdUri="urn:mpeg:dash:23003:3:audio_channel_configuration:2011" value="2"/>` + sp + `<Role schemeIdUri="urn:mpeg:dash:role:2011" value="main"/>` + dvbTestTemplate + `<Representation id="a" bandwidth="64000" codecs="mp4a.40.2" audioSamplingRate="` + asr + `"/></AdaptationSet>`
		}
		asset := `<AssetIdentifier schemeIdUri="urn:example:asset" value="asset-1"/>`
		contMPD := func(body string) string {
			return dashProfileMPD(dvbTestLiveProfiles, `type="static" maxSegmentDuration="PT2S"`, body)
		}
		p0 := func() string {
			return `<Period id="p0" start="PT0S" duration="PT4S">` + asset + contAS("en", "48000", "") + `</Period>`
		}
		p1 := func(lang, asr, supp string) string {
			return `<Period id="p1" start="PT4S" duration="PT4S">` + asset + contAS(lang, asr, supp) + `</Period>`
		}
		check("valid", contMPD(p0()+p1("en", "48000", "p0")), false)
		check("audio-signature-diff", contMPD(p0()+p1("en", "44100", "p0")), true)
		check("lang-diff", contMPD(p0()+p1("fr", "48000", "p0")), true)
		check("bad-target", contMPD(p0()+p1("en", "48000", "missing")), true)
		check("missing-asset-identifier", contMPD(`<Period id="p0" start="PT0S" duration="PT4S">`+contAS("en", "48000", "")+`</Period>`+`<Period id="p1" start="PT4S" duration="PT4S">`+contAS("en", "48000", "p0")+`</Period>`), true)
	})
}

func TestDVBCheckSCTE35Section(t *testing.T) {
	decode := func(b64 string) []byte {
		t.Helper()
		b, err := base64.StdEncoding.DecodeString(b64)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	build := func(cmdType byte, cmd, desc []byte) []byte {
		t.Helper()
		length := 17 + len(cmd) + len(desc)
		b := make([]byte, 14, 14+len(cmd)+2+len(desc)+4)
		b[0] = 0xFC
		b[1] = 0x30 | byte((length>>8)&0x0f)
		b[2] = byte(length & 0xff)
		b[11] = byte((len(cmd) >> 8) & 0x0f)
		b[12] = byte(len(cmd) & 0xff)
		b[13] = cmdType
		b = append(b, cmd...)
		b = append(b, byte(len(desc)>>8), byte(len(desc)))
		b = append(b, desc...)
		crc := dvbMPEGCRC32(b)
		b = append(b, byte(crc>>24), byte(crc>>16), byte(crc>>8), byte(crc))
		return b
	}
	knownValid := map[string]string{
		"splice-null":            "/DARAAAAAAAAAAAAAAAAAMJzlpk=",
		"time-signal-no-pts":     "/DASAAAAAAAAAAAAAQYAAADNrQ+H",
		"time-signal-pts":        "/DAWAAAAAAAAAAAABQb+AAFfkAAA7uNaZw==",
		"bandwidth-reservation":  "/DARAAAAAAAAAAAAAAcAAMd40Qw=",
		"private-command":        "/DAXAAAAAAAAAAAABv8RIjNEqrsAAK+bWRI=",
		"splice-null-with-descr": "/DAVAAAAAAAAAAAAAAAABAECqrsEOGmI",
	}
	for name, b64 := range knownValid {
		if msg := dvbCheckSCTE35Section(decode(b64)); msg != "" {
			t.Errorf("known valid %s flagged: %s", name, msg)
		}
	}
	if msg := dvbCheckSCTE35Section(build(0x05, []byte{0, 0, 0, 1, 0, 0x58, 0, 0, 0, 0}, nil)); msg != "" {
		t.Errorf("valid splice_insert flagged: %s", msg)
	}
	if msg := dvbCheckSCTE35Section(build(0x04, []byte{0}, nil)); msg != "" {
		t.Errorf("valid empty splice_schedule flagged: %s", msg)
	}
	validNull := decode(knownValid["splice-null"])
	badCRC := append([]byte(nil), validNull...)
	badCRC[len(badCRC)-1] ^= 0x01
	cases := []struct {
		name string
		data []byte
	}{
		{"truncated", []byte{0xFC, 0x30}},
		{"bad-table-id", append([]byte{0xFD, 0x30, 0x11}, make([]byte, 17)...)},
		{"bad-crc", badCRC},
		{"section-length-too-large", append([]byte{0xFC, 0x30, 0x20}, make([]byte, 17)...)},
		{"section-length-too-small", append([]byte{0xFC, 0x30, 0x05}, make([]byte, 17)...)},
		{"trailing-bytes", append(append([]byte(nil), validNull...), 0x00)},
		{"reserved-command-type", build(0x01, nil, nil)},
		{"splice-null-nonzero-payload", build(0x00, []byte{0x00}, nil)},
		{"bandwidth-nonzero-payload", build(0x07, []byte{0x00}, nil)},
		{"private-command-short", build(0xff, []byte{0x01, 0x02, 0x03}, nil)},
		{"time-signal-truncated", build(0x06, []byte{0xFE}, nil)},
		{"time-signal-trailing", build(0x06, []byte{0x00, 0x00}, nil)},
		{"splice-schedule-truncated", build(0x04, []byte{0x01}, nil)},
		{"splice-insert-truncated", build(0x05, []byte{0, 0, 0, 1}, nil)},
		{"descriptor-truncated", build(0x00, nil, []byte{0x01, 0x05, 0xAA})},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if msg := dvbCheckSCTE35Section(tc.data); msg == "" {
				t.Errorf("invalid splice_info_section accepted")
			}
		})
	}
}

func TestDVBDashCodecProfileTables(t *testing.T) {
	check := func(name, raw string, want bool) {
		t.Helper()
		vs := Validate(mustParseDashValidate(t, raw))
		if got := dashHasViolation(vs, "dvb-profile"); got != want {
			t.Errorf("%s: dvb-profile=%v want %v: %s", name, got, want, dashViolationSummary(vs))
		}
	}
	base := dvbTestMPD(dvbTestPeriod(dvbTestVideoAS + dvbTestAudioAS))
	check("baseline", base, false)
	videoWith := func(codec string) string {
		as := strings.Replace(dvbTestVideoAS, `codecs="avc1.64001f"`, `codecs="`+codec+`"`, 1)
		return dvbTestMPD(dvbTestPeriod(as + dvbTestAudioAS))
	}
	videoCases := []struct {
		name  string
		codec string
		want  bool
	}{
		{"avc-valid-level42", "avc1.64002A", false},
		{"avc-level-exceeds", "avc1.640032", true},
		{"avc-unsupported-profile", "avc1.6e001e", true},
		{"avc-malformed", "avc1.64", true},
		{"hevc-valid-main", "hvc1.1.6.L123.B0", false},
		{"hevc-valid-main10", "hvc1.2.4.L153.B0", false},
		{"hevc-main-level-exceeds", "hvc1.1.6.L156.B0", true},
		{"hevc-main10-level61", "hvc1.2.4.L183.B0", false},
		{"hevc-main10-level62", "hvc1.2.4.L186.B0", true},
		{"hevc-unsupported-profile", "hvc1.3.1.L90.B0", true},
		{"hevc-missing-constraints", "hvc1.2.4.L153", true},
		{"av1-valid-short", "av01.0.08M.08", false},
		{"av1-valid-full", "av01.0.08M.10.0.110.09.16.09.0", false},
		{"av1-invalid-tier", "av01.0.04H.08", true},
		{"av1-invalid-profile", "av01.3.08M.08", true},
		{"av1-invalid-bitdepth", "av01.0.08M.07", true},
		{"av1-invalid-level", "av01.0.24M.08", true},
		{"av1-invalid-chroma", "av01.0.08M.08.0.101.09.16.09.0", true},
	}
	for _, tc := range videoCases {
		t.Run(tc.name, func(t *testing.T) { check(tc.name, videoWith(tc.codec), tc.want) })
	}

	const (
		acc2011 = "urn:mpeg:dash:23003:3:audio_channel_configuration:2011"
		acc2014 = dvbDolbyACC2014
		acc2015 = dvbDolbyACC2015
		accCICP = dvbCICPACC
	)
	audioWith := func(codec, scheme, value, mime, sap string) string {
		as := strings.Replace(dvbTestAudioAS, `codecs="mp4a.40.2"`, `codecs="`+codec+`"`, 1)
		as = strings.Replace(as, `schemeIdUri="`+acc2011+`" value="2"`, `schemeIdUri="`+scheme+`" value="`+value+`"`, 1)
		as = strings.Replace(as, `mimeType="audio/mp4"`, `mimeType="`+mime+`"`, 1)
		as = strings.Replace(as, `startWithSAP="1"`, `startWithSAP="`+sap+`"`, 1)
		return dvbTestMPD(dvbTestPeriod(dvbTestVideoAS + as))
	}
	check("ac4-valid-v2-cicp", audioWith("ac-4.02.01.03", accCICP, "2", "audio/mp4", "1"), false)
	check("ac4-valid-v0-dolby2014", audioWith("ac-4.00.01.01", acc2014, "F801", "audio/mp4", "1"), false)
	check("ac4-valid-v2-dolby2015", audioWith("ac-4.02.01.00", acc2015, "F801", "audio/mp4", "1"), false)
	check("ac4-malformed", audioWith("ac-4.2.1.3", accCICP, "2", "audio/mp4", "1"), true)
	check("ac4-v2-wrong-scheme", audioWith("ac-4.02.01.00", acc2014, "F801", "audio/mp4", "1"), true)
	check("ac4-v0-wrong-scheme", audioWith("ac-4.00.01.01", accCICP, "2", "audio/mp4", "1"), true)
	check("ac4-v0-bad-value", audioWith("ac-4.00.01.01", acc2014, "ZZZZ", "audio/mp4", "1"), true)
	check("ac4-v2-bad-cicp", audioWith("ac-4.02.01.00", accCICP, "8", "audio/mp4", "1"), true)
	check("ac4-wrong-mime", audioWith("ac-4.02.01.00", accCICP, "2", "application/mp4", "1"), true)
	check("ac4-wrong-sap", audioWith("ac-4.02.01.00", accCICP, "2", "audio/mp4", "2"), true)
	check("mpegh-valid-mhm1", audioWith("mhm1.0x0D", accCICP, "2", "audio/mp4", "1"), false)
	check("mpegh-mhm2-invalid-profile", audioWith("mhm2.0xFE", accCICP, "6", "audio/mp4", "1"), true)
	check("mpegh-invalid-profile", audioWith("mhm1.0x0A", accCICP, "2", "audio/mp4", "1"), true)
	check("mpegh-malformed", audioWith("mhm1.0D", accCICP, "2", "audio/mp4", "1"), true)
	check("mpegh-wrong-scheme", audioWith("mhm1.0x0D", acc2011, "2", "audio/mp4", "1"), true)
	check("mpegh-invalid-cicp", audioWith("mhm1.0x0D", accCICP, "8", "audio/mp4", "1"), true)
	check("mpegh-wrong-mime", audioWith("mhm1.0x0D", accCICP, "2", "application/mp4", "1"), true)
	check("mpegh-wrong-sap", audioWith("mhm1.0x0D", accCICP, "2", "audio/mp4", "2"), true)
	check("mpegh-valid-mhm2", audioWith("mhm2.0x0B", accCICP, "3", "audio/mp4", "1"), false)
}
