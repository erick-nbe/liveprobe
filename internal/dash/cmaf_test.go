package dash

import (
	"strings"
	"testing"
)

const cmafTestProfiles = "urn:mpeg:dash:profile:isoff-live:2011,urn:mpeg:dash:profile:cmaf:2019,urn:cta:wave:test-content-media-profile:2022"

func cmafTestAS(attrs, content string) string {
	return `<AdaptationSet id="1" contentType="video" mimeType="video/mp4" segmentAlignment="true" startWithSAP="1" ` + attrs + `>` + content + `</AdaptationSet>`
}

const cmafTestTemplate = `<SegmentTemplate timescale="1" media="$RepresentationID$/$Time$.m4s" initialization="$RepresentationID$/init.cmfv"><SegmentTimeline><S t="0" d="2" r="1"/></SegmentTimeline></SegmentTemplate>`
const cmafTestRep = `<Representation id="v" bandwidth="1000" codecs="avc1.64001f" mimeType="video/mp4"/>`

func cmafTestMPD(as string) string {
	pi := `<ProgramInformation><Title>Demo</Title><Source>Unit</Source><Copyright>(c)</Copyright></ProgramInformation>`
	return dashProfileMPD(cmafTestProfiles, `type="static"`, pi+`<Period id="p0" start="PT0S" duration="PT4S">`+as+`</Period>`)
}

func TestValidateCMAFProfileRules(t *testing.T) {
	base := cmafTestMPD(cmafTestAS(`containerProfiles="cmf2 cfhd"`, cmafTestTemplate+cmafTestRep))
	if vs := Validate(mustParseDashValidate(t, base)); dashHasViolation(vs, "cmaf-profile") {
		t.Fatalf("compliant CMAF baseline flagged: %s", dashViolationSummary(vs))
	}
	cases := []struct {
		name string
		raw  string
		want bool
	}{
		{"missing-content-type", cmafTestMPD(strings.Replace(cmafTestAS(``, cmafTestTemplate+cmafTestRep), ` contentType="video"`, ``, 1)), true},
		{"mime-mismatch", cmafTestMPD(strings.Replace(cmafTestAS(``, cmafTestTemplate+cmafTestRep), `mimeType="video/mp4"`, `mimeType="audio/mp4"`, 2)), true},
		{"no-alignment", cmafTestMPD(strings.Replace(cmafTestAS(``, cmafTestTemplate+cmafTestRep), ` segmentAlignment="true"`, ``, 1)), true},
		{"start-with-sap-3", cmafTestMPD(strings.Replace(cmafTestAS(``, cmafTestTemplate+cmafTestRep), `startWithSAP="1"`, `startWithSAP="3"`, 1)), true},
		{"bad-container-profiles", cmafTestMPD(cmafTestAS(`containerProfiles="cfhd caac"`, cmafTestTemplate+cmafTestRep)), true},
		{"text-application-mp4", cmafTestMPD(`<AdaptationSet id="3" contentType="text" mimeType="application/mp4" segmentAlignment="true" startWithSAP="1">` + cmafTestTemplate + `<Representation id="t" bandwidth="1000" codecs="stpp.ttml.im1t" mimeType="application/mp4"/></AdaptationSet>`), false},
		{"rep-start-with-sap-3", cmafTestMPD(cmafTestAS(``, cmafTestTemplate+`<Representation id="v" bandwidth="1000" codecs="avc1.64001f" mimeType="video/mp4" startWithSAP="3"/>`)), true},
		{"self-initializing-missing-subsegment-sap", cmafTestMPD(cmafTestAS(``, `<SegmentBase indexRange="100-500"><Initialization range="0-99"/></SegmentBase><Representation id="v" bandwidth="1000" codecs="avc1.64001f" mimeType="video/mp4"/>`)), true},
		{"self-initializing-with-subsegment-sap", cmafTestMPD(cmafTestAS(`subsegmentStartsWithSAP="1"`, `<SegmentBase indexRange="100-500"><Initialization range="0-99"/></SegmentBase><Representation id="v" bandwidth="1000" codecs="avc1.64001f" mimeType="video/mp4"/>`)), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			vs := Validate(mustParseDashValidate(t, tc.raw))
			if got := dashHasViolation(vs, "cmaf-profile"); got != tc.want {
				t.Errorf("cmaf-profile=%v want %v: %s", got, tc.want, dashViolationSummary(vs))
			}
		})
	}
}

func TestParseCMAFRepresentationProfiles(t *testing.T) {
	doc := mustParseDashValidate(t, cmafTestMPD(cmafTestAS(`containerProfiles="cmf2 cfhd"`, cmafTestTemplate+cmafTestRep)))
	if len(doc.Reps) != 1 {
		t.Fatalf("reps=%d", len(doc.Reps))
	}
	rep := doc.Reps[0]
	if !strings.Contains(rep.Profiles, cmafProfileURN) {
		t.Errorf("Representation.Profiles=%q missing CMAF profile", rep.Profiles)
	}
	if rep.ContainerProfiles != "cmf2 cfhd" {
		t.Errorf("Representation.ContainerProfiles=%q want cmf2 cfhd", rep.ContainerProfiles)
	}
}
