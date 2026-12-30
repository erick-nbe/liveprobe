package dash

import (
	"strings"
	"testing"
)

func xsdIssueSummary(vs []Violation) string {
	var parts []string
	for _, v := range vs {
		if strings.HasPrefix(v.Code, "mpd-xsd-") || v.Code == "mpd-xml" {
			parts = append(parts, v.Code+": "+v.Message)
		}
	}
	return strings.Join(parts, " | ")
}

func xsdHasCode(vs []Violation, code string) bool {
	for _, v := range vs {
		if v.Code == code {
			return true
		}
	}
	return false
}

func xsdBaseMPD(body string) string {
	return `<MPD xmlns="urn:mpeg:dash:schema:mpd:2011" type="static" mediaPresentationDuration="PT4S" minBufferTime="PT2S" profiles="urn:mpeg:dash:profile:isoff-main:2011">` + body + `</MPD>`
}

func xsdBasePeriod(asAttrs, asContent string) string {
	return `<Period id="p0" start="PT0S" duration="PT4S"><AdaptationSet id="1" contentType="video" mimeType="video/mp4" ` + asAttrs + `>` + asContent + `</AdaptationSet></Period>`
}

const xsdSegTemplate = `<SegmentTemplate timescale="1" duration="2" media="$RepresentationID$-$Number$.m4s" initialization="i.mp4"/>`
const xsdRep = `<Representation id="v" bandwidth="1000"/>`

func TestValidateMPDXSDCompliant(t *testing.T) {
	raw := xsdBaseMPD(xsdBasePeriod(`segmentAlignment="true" par="16:9" codecs="avc1.64001f" audioSamplingRate="48000"`, xsdSegTemplate+xsdRep))
	if vs := Validate(mustParseDashValidate(t, raw)); len(vs) != 0 {
		t.Fatalf("compliant MPD XSD/validation violations: %s", dashViolationSummary(vs))
	}
	// Mixed EventType text and foreign extension elements are allowed.
	mixed := xsdBaseMPD(`<Period id="p0" start="PT0S" duration="PT4S">` +
		`<EventStream schemeIdUri="urn:example:events" timescale="1000"><Event presentationTime="0">event body text</Event></EventStream>` +
		`<AdaptationSet id="1" contentType="video" mimeType="video/mp4">` + xsdSegTemplate + xsdRep + `</AdaptationSet></Period>`)
	if vs := Validate(mustParseDashValidate(t, mixed)); xsdHasCode(vs, "mpd-xsd-text") || xsdHasCode(vs, "mpd-xsd-element") || xsdHasCode(vs, "mpd-xsd-type") {
		t.Errorf("Event mixed content flagged: %s", xsdIssueSummary(vs))
	}
	// Foreign attributes (xsi/cenc/xlink) and foreign child elements under xs:any are allowed.
	foreign := `<MPD xmlns="urn:mpeg:dash:schema:mpd:2011" xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" xmlns:xlink="http://www.w3.org/1999/xlink" xmlns:cenc="urn:mpeg:cenc:2013" xmlns:ext="urn:example:ext" xsi:schemaLocation="urn:mpeg:dash:schema:mpd:2011 DASH-MPD.xsd" type="static" mediaPresentationDuration="PT4S" minBufferTime="PT2S" profiles="urn:mpeg:dash:profile:isoff-main:2011">` +
		`<Period id="p0" start="PT0S" duration="PT4S"><AdaptationSet id="1" contentType="video" mimeType="video/mp4">` +
		`<ContentProtection schemeIdUri="urn:mpeg:dash:mp4protection:2011" value="cenc" cenc:default_KID="11223344-5566-7788-99aa-bbccddeeff00"/>` +
		xsdSegTemplate + xsdRep + `</AdaptationSet></Period>` +
		`<ext:Metadata foo="bar"><ext:Child/></ext:Metadata></MPD>`
	if vs := Validate(mustParseDashValidate(t, foreign)); xsdHasCode(vs, "mpd-xsd-attribute") || xsdHasCode(vs, "mpd-xsd-element") {
		t.Errorf("allowed foreign attributes/elements flagged: %s", xsdIssueSummary(vs))
	}
}

func TestValidateMPDXSDStructureRules(t *testing.T) {
	base := xsdBaseMPD(xsdBasePeriod("", xsdSegTemplate+xsdRep))
	// Individual checks with explicit XML to keep expectations clear.
	unknownAttr := strings.Replace(base, `type="static"`, `type="static" bogus="1"`, 1)
	if vs := Validate(mustParseDashValidate(t, unknownAttr)); !xsdHasCode(vs, "mpd-xsd-attribute") || !strings.Contains(xsdIssueSummary(vs), "@bogus") {
		t.Errorf("unknown attribute not reported: %s", xsdIssueSummary(vs))
	}
	missingProfiles := strings.Replace(base, ` profiles="urn:mpeg:dash:profile:isoff-main:2011"`, ``, 1)
	if vs := Validate(mustParseDashValidate(t, missingProfiles)); !xsdHasCode(vs, "mpd-xsd-attribute") || !strings.Contains(xsdIssueSummary(vs), "@profiles") {
		t.Errorf("missing @profiles not reported: %s", xsdIssueSummary(vs))
	}
	missingBandwidth := strings.Replace(base, `<Representation id="v" bandwidth="1000"/>`, `<Representation id="v"/>`, 1)
	if vs := Validate(mustParseDashValidate(t, missingBandwidth)); !xsdHasCode(vs, "mpd-xsd-attribute") || !strings.Contains(xsdIssueSummary(vs), "@bandwidth") {
		t.Errorf("missing @bandwidth not reported: %s", xsdIssueSummary(vs))
	}
	prohibited := xsdBaseMPD(`<Period id="p0" start="PT0S" duration="PT4S"><EventStream schemeIdUri="urn:x" timescale="1000"><Event presentationTime="0" messageData="legacy"/></EventStream><AdaptationSet id="1" contentType="video" mimeType="video/mp4">` + xsdSegTemplate + xsdRep + `</AdaptationSet></Period>`)
	if vs := Validate(mustParseDashValidate(t, prohibited)); !xsdHasCode(vs, "mpd-xsd-attribute") || !strings.Contains(xsdIssueSummary(vs), "prohibited") {
		t.Errorf("prohibited messageData not reported: %s", xsdIssueSummary(vs))
	}
	unknownElem := xsdBaseMPD(`<Period id="p0" start="PT0S" duration="PT4S"><Bogus/><AdaptationSet id="1" contentType="video" mimeType="video/mp4">` + xsdSegTemplate + xsdRep + `</AdaptationSet></Period>`)
	if vs := Validate(mustParseDashValidate(t, unknownElem)); !xsdHasCode(vs, "mpd-xsd-element") || !strings.Contains(xsdIssueSummary(vs), "unknown element Bogus") {
		t.Errorf("unknown element not reported: %s", xsdIssueSummary(vs))
	}
	outOfOrder := xsdBaseMPD(xsdBasePeriod("", xsdRep+xsdSegTemplate))
	if vs := Validate(mustParseDashValidate(t, outOfOrder)); !xsdHasCode(vs, "mpd-xsd-element") || !strings.Contains(xsdIssueSummary(vs), "out of order") {
		t.Errorf("out-of-order element not reported: %s", xsdIssueSummary(vs))
	}
	missingPeriod := xsdBaseMPD(``)
	if vs := Validate(&MPD{Raw: missingPeriod}); !xsdHasCode(vs, "mpd-xsd-element") || !strings.Contains(xsdIssueSummary(vs), "missing required element Period") {
		t.Errorf("missing Period not reported: %s", xsdIssueSummary(vs))
	}
	periodText := xsdBaseMPD(`<Period id="p0" start="PT0S" duration="PT4S">stray text<AdaptationSet id="1" contentType="video" mimeType="video/mp4">` + xsdSegTemplate + xsdRep + `</AdaptationSet></Period>`)
	if vs := Validate(mustParseDashValidate(t, periodText)); !xsdHasCode(vs, "mpd-xsd-text") {
		t.Errorf("character data in element-only Period not reported: %s", xsdIssueSummary(vs))
	}
	foreignChild := xsdBaseMPD(`<Period id="p0" start="PT0S" duration="PT4S"><AdaptationSet id="1" contentType="video" mimeType="video/mp4">` +
		`<SegmentTemplate timescale="1" media="$RepresentationID$-$Number$.m4s" initialization="i.mp4"><SegmentTimeline><S t="0" d="2"><ext:Foo xmlns:ext="urn:example:ext"/></S></SegmentTimeline></SegmentTemplate>` + xsdRep + `</AdaptationSet></Period>`)
	if vs := Validate(mustParseDashValidate(t, foreignChild)); !xsdHasCode(vs, "mpd-xsd-element") {
		t.Errorf("foreign child under S not reported: %s", xsdIssueSummary(vs))
	}
	doctype := `<?xml version="1.0"?><!DOCTYPE MPD>` + `<MPD xmlns="urn:mpeg:dash:schema:mpd:2011" type="static" mediaPresentationDuration="PT4S" minBufferTime="PT2S" profiles="urn:mpeg:dash:profile:isoff-main:2011"><Period id="p0" start="PT0S" duration="PT4S"><AdaptationSet id="1" contentType="video" mimeType="video/mp4">` + xsdSegTemplate + xsdRep + `</AdaptationSet></Period></MPD>`
	if vs := Validate(&MPD{Raw: doctype}); !xsdHasCode(vs, "mpd-xsd-doctype") {
		t.Errorf("DOCTYPE not reported: %s", xsdIssueSummary(vs))
	}
	wrongRoot := `<?xml version="1.0"?><NotMPD xmlns="urn:example"/>`
	if vs := Validate(&MPD{Raw: wrongRoot}); !xsdHasCode(vs, "mpd-xsd-root") {
		t.Errorf("wrong root not reported: %s", xsdIssueSummary(vs))
	}
}

func TestValidateMPXSDTypeRules(t *testing.T) {
	base := xsdBaseMPD(xsdBasePeriod("", xsdSegTemplate+xsdRep))
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{"mpd-type-enum", strings.Replace(base, `type="static"`, `type="live"`, 1), "PresentationType"},
		{"par-pattern", strings.Replace(base, `contentType="video"`, `contentType="video" par="16x9"`, 1), "RatioType"},
		{"profile-pattern", strings.Replace(base, `profiles="urn:mpeg:dash:profile:isoff-main:2011"`, `profiles="invalid profile"`, 1), "ListOfProfilesType"},
		{"codecs-pattern", strings.Replace(base, `contentType="video"`, `contentType="video" codecs="invalid codec"`, 1), "CodecsType"},
		{"sampling-rate-list", strings.Replace(base, `contentType="video"`, `contentType="video" audioSamplingRate="48000,44100"`, 1), "AudioSamplingRateType"},
		{"boolean-value", strings.Replace(base, `contentType="video"`, `contentType="video" segmentAlignment="maybe"`, 1), "xs:boolean"},
		{"sap-range", strings.Replace(base, `contentType="video"`, `contentType="video" startWithSAP="7"`, 1), "SAPType"},
		{"duration-lexical", strings.Replace(base, `minBufferTime="PT2S"`, `minBufferTime="PT"`, 1), "xs:duration"},
		{"datetime-lexical", strings.Replace(base, `type="static"`, `type="static" publishTime="not-a-date"`, 1), "xs:dateTime"},
		{"event-id-unsigned", xsdBaseMPD(`<Period id="p0" start="PT0S" duration="PT4S"><EventStream schemeIdUri="urn:x" timescale="1000"><Event presentationTime="0" id="e1"/></EventStream><AdaptationSet id="1" contentType="video" mimeType="video/mp4">` + xsdSegTemplate + xsdRep + `</AdaptationSet></Period>`), "xs:unsignedLong"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			vs := Validate(mustParseDashValidate(t, tc.raw))
			if !xsdHasCode(vs, "mpd-xsd-type") {
				t.Errorf("missing mpd-xsd-type: %s", dashViolationSummary(vs))
			}
			if tc.want != "" && !strings.Contains(xsdIssueSummary(vs), tc.want) {
				t.Errorf("mpd-xsd-type message missing %q: %s", tc.want, xsdIssueSummary(vs))
			}
		})
	}
	// Valid lexical values must pass the XSD type checks.
	valid := xsdBaseMPD(xsdBasePeriod(`segmentAlignment="true" par="16:9" codecs="avc1.64001f" audioSamplingRate="48000 44100" startWithSAP="6"`,
		`<SegmentTemplate timescale="1" duration="2" media="$RepresentationID$-$Number$.m4s" initialization="i.mp4" availabilityTimeOffset="INF"/>`+xsdRep))
	valid = strings.Replace(valid, `type="static"`, `type="static" publishTime="2026-01-01T00:00:00.123456789Z"`, 1)
	if vs := Validate(mustParseDashValidate(t, valid)); xsdHasCode(vs, "mpd-xsd-type") {
		t.Errorf("valid XSD lexical values flagged: %s", xsdIssueSummary(vs))
	}
}
