package dash

import (
	"strings"
	"testing"
)

func TestValidateISOProfileRules(t *testing.T) {
	const seg = `<SegmentTemplate timescale="1" duration="2" media="$RepresentationID$-$Number$.m4s" initialization="$RepresentationID$-init.mp4"/>`
	wrap := func(profiles, mpdAttrs, body string) string {
		return dashProfileMPD(profiles, mpdAttrs, body)
	}
	period := func(asets string) string {
		return `<Period id="p0" start="PT0S" duration="PT4S">` + asets + `</Period>`
	}
	videoAS := func(id, extra, content string) string {
		return `<AdaptationSet id="` + id + `" contentType="video" mimeType="video/mp4" codecs="avc1.64001f" par="16:9" width="640" height="360" frameRate="30" sar="1:1" segmentAlignment="true" ` + extra + `>` + content + `</AdaptationSet>`
	}
	rep := `<Representation id="v" bandwidth="1000"/>`

	// Live profile Representation requires SegmentTemplate at some level.
	live := "urn:mpeg:dash:profile:isoff-live:2011"
	okLive := wrap(live, `type="static"`, period(videoAS("1", "", seg+rep)))
	if vs := Validate(mustParseDashValidate(t, okLive)); dashHasViolation(vs, "dash-profile") {
		t.Errorf("live profile with SegmentTemplate flagged: %s", dashViolationSummary(vs))
	}
	badLive := wrap(live, `type="static"`, period(videoAS("1", "", `<Representation id="v" bandwidth="1000"><BaseURL>v.m4s</BaseURL></Representation>`)))
	if vs := Validate(mustParseDashValidate(t, badLive)); !dashHasViolation(vs, "dash-profile") {
		t.Errorf("live profile without SegmentTemplate not flagged")
	}
	// On-demand profiles require static MPD and no Period SegmentTemplate/SegmentList.
	vod := "urn:mpeg:dash:profile:isoff-on-demand:2011"
	dynVod := wrap(vod, `type="dynamic" availabilityStartTime="2026-01-01T00:00:00Z" publishTime="2026-01-01T00:00:00Z"`, period(videoAS("1", "", `<SegmentBase indexRange="0-99"/><Representation id="v" bandwidth="1000"><BaseURL>v.mp4</BaseURL></Representation>`)))
	if vs := Validate(mustParseDashValidate(t, dynVod)); !dashHasViolation(vs, "dash-profile") {
		t.Errorf("dynamic on-demand profile not flagged")
	}
	vodPeriodTemplate := wrap(vod, `type="static"`, `<Period id="p0" start="PT0S" duration="PT4S">`+seg+`<AdaptationSet id="1" contentType="video" mimeType="video/mp4" par="16:9" maxWidth="640" maxHeight="360" maxFrameRate="30" subsegmentAlignment="true" subsegmentStartsWithSAP="1"><Representation id="v" bandwidth="1000" width="640" height="360" frameRate="30"><BaseURL>v.mp4</BaseURL></Representation></AdaptationSet></Period>`)
	if vs := Validate(mustParseDashValidate(t, vodPeriodTemplate)); !dashHasViolation(vs, "dash-profile") {
		t.Errorf("on-demand Period.SegmentTemplate not flagged")
	}
	extLive := "urn:mpeg:dash:profile:isoff-ext-live:2014"
	extPeriodList := wrap(extLive, `type="static"`, `<Period id="p0" start="PT0S" duration="PT4S"><SegmentList duration="2"><Initialization sourceURL="i.mp4"/></SegmentList>`+videoAS("1", "", seg+rep)+`</Period>`)
	if vs := Validate(mustParseDashValidate(t, extPeriodList)); !dashHasViolation(vs, "dash-profile") {
		t.Errorf("extended live Period.SegmentList not flagged")
	}
	extMultiVideo := wrap(extLive, `type="static"`, period(videoAS("1", "", seg+rep)+videoAS("2", "", seg+rep)))
	if vs := Validate(mustParseDashValidate(t, extMultiVideo)); !dashHasViolation(vs, "dash-profile") {
		t.Errorf("extended profile multiple video without main not flagged")
	}
	// DASH-IF IOP durations must not use years/months.
	for _, tc := range []struct {
		v    string
		want bool
	}{
		{"P1Y", true}, {"P2M", true}, {"P1DT2H", false}, {"PT1M", false}, {"PT0H0M30S", false}, {"P0Y0M1D", true}, {"", false},
	} {
		if got := isoDurationHasYearMonth(tc.v); got != tc.want {
			t.Errorf("isoDurationHasYearMonth(%q)=%v want %v", tc.v, got, tc.want)
		}
	}
	if !strings.Contains(mustParseDashValidate(t, okLive).Profiles, live) {
		t.Fatal("fixture parsed profiles mismatch")
	}
}
