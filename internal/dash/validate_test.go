package dash

import (
	"strings"
	"testing"
)

func mustParseDashValidate(t *testing.T, raw string) *MPD {
	t.Helper()
	m, err := Parse([]byte(raw), "https://example.test/manifest.mpd")
	if err != nil {
		t.Fatalf("Parse MPD: %v\n%s", err, raw)
	}
	return m
}

func dashHasViolation(vs []Violation, code string) bool {
	for _, v := range vs {
		if v.Code == code {
			return true
		}
	}
	return false
}

func dashViolationSummary(vs []Violation) string {
	parts := make([]string, 0, len(vs))
	for _, v := range vs {
		parts = append(parts, v.Code+": "+v.Message)
	}
	return strings.Join(parts, " | ")
}

func checkDashViolationCodes(t *testing.T, vs []Violation, want ...string) {
	t.Helper()
	for _, code := range want {
		if !dashHasViolation(vs, code) {
			t.Errorf("missing violation %q; got: %s", code, dashViolationSummary(vs))
		}
	}
}

const dashNS = `xmlns="urn:mpeg:dash:schema:mpd:2011"`

const validStaticDASH = `<?xml version="1.0" encoding="UTF-8"?>
<MPD xmlns="urn:mpeg:dash:schema:mpd:2011" type="static" mediaPresentationDuration="PT10S" minBufferTime="PT2S" maxSegmentDuration="PT2S" profiles="urn:mpeg:dash:profile:isoff-live:2011,http://dashif.org/guidelines/dash">
  <BaseURL>https://cdn.example/</BaseURL>
  <UTCTiming schemeIdUri="urn:mpeg:dash:utc:http-iso:2014" value="https://time.example/utc"/>
  <ContentSteering defaultServiceLocation="a" queryBeforeStart="false">https://steer.example/manifest.json</ContentSteering>
  <PatchLocation ttl="30">https://cdn.example/patch.xml</PatchLocation>
  <Period id="p0" start="PT0S" duration="PT10S">
    <AdaptationSet id="1" contentType="video" mimeType="video/mp4" codecs="avc1.64001f" segmentAlignment="true" width="1280" height="720" frameRate="30" sar="1:1" par="16:9" minWidth="320" maxWidth="1920" minHeight="180" maxHeight="1080" minBandwidth="100000" maxBandwidth="8000000" minFrameRate="24" maxFrameRate="60">
      <Role schemeIdUri="urn:mpeg:dash:role:2011" value="main"/>
      <SegmentTemplate timescale="30000" duration="60000" media="$RepresentationID$/seg_$Number%05d$.m4s" startNumber="1" initialization="$RepresentationID$/init.mp4"/>
      <Representation id="v1" bandwidth="1000000"/>
      <Representation id="v2" bandwidth="2000000"/>
    </AdaptationSet>
    <AdaptationSet id="2" contentType="audio" mimeType="audio/mp4" codecs="mp4a.40.2" lang="en" audioSamplingRate="48000">
      <AudioChannelConfiguration schemeIdUri="urn:mpeg:dash:23003:3:audio_channel_configuration:2011" value="2"/>
      <SegmentTemplate timescale="48000" duration="96000" media="$RepresentationID$/$Number$.m4a" startNumber="1" initialization="$RepresentationID$/init.mp4" availabilityTimeOffset="1.5" availabilityTimeComplete="false"/>
      <Representation id="a1" bandwidth="128000"/>
    </AdaptationSet>
    <AdaptationSet id="3" contentType="image" mimeType="image/jpeg" width="640" height="360">
      <SegmentTemplate timescale="1000" duration="5000" media="tile_$Number$.jpg" startNumber="1" initialization="tile_init.jpg"/>
      <Representation id="thumbs" bandwidth="12000">
        <EssentialProperty schemeIdUri="http://dashif.org/guidelines/thumbnail_tile" value="4x2"/>
      </Representation>
    </AdaptationSet>
  </Period>
</MPD>`

const validDynamicDASH = `<?xml version="1.0" encoding="UTF-8"?>
<MPD xmlns="urn:mpeg:dash:schema:mpd:2011" type="dynamic" availabilityStartTime="2026-01-01T00:00:00Z" publishTime="2026-01-01T00:05:00Z" minimumUpdatePeriod="PT2S" timeShiftBufferDepth="PT1M" suggestedPresentationDelay="PT4S" minBufferTime="PT2S" maxSegmentDuration="PT2S" profiles="urn:mpeg:dash:profile:isoff-live:2011,http://dashif.org/guidelines/dash">
  <UTCTiming schemeIdUri="urn:mpeg:dash:utc:http-xsdate:2014" value="https://time.example/"/>
  <Period id="P0" start="PT0S">
    <AdaptationSet id="1" contentType="video" mimeType="video/mp4" codecs="avc1.64001f" segmentAlignment="true" width="640" height="360" frameRate="30" sar="1:1">
      <SegmentTemplate timescale="30000" media="$RepresentationID$/$Time$.m4s" startNumber="1" initialization="$RepresentationID$/init.mp4" availabilityTimeOffset="INF" availabilityTimeComplete="false">
        <SegmentTimeline>
          <S t="0" d="60000" r="2"/>
          <S d="30000"/>
          <S t="240000" d="60000" r="-1"/>
        </SegmentTimeline>
      </SegmentTemplate>
      <Representation id="v1" bandwidth="1000000"/>
    </AdaptationSet>
  </Period>
</MPD>`

const validListsAndBaseDASH = `<?xml version="1.0" encoding="UTF-8"?>
<MPD xmlns="urn:mpeg:dash:schema:mpd:2011" type="static" mediaPresentationDuration="PT6S" minBufferTime="PT2S">
  <Period id="p0" start="PT0S">
    <AdaptationSet contentType="video" mimeType="video/mp4" codecs="avc1.64001f">
      <Representation id="list" bandwidth="1000000">
        <BaseURL>list/</BaseURL>
        <SegmentList timescale="1" duration="2">
          <Initialization sourceURL="init.mp4" range="0-99"/>
          <SegmentURL media="seg1.m4s" mediaRange="0-999" indexRange="1000-1099"/>
          <SegmentURL media="seg2.m4s"/>
        </SegmentList>
      </Representation>
      <Representation id="base" bandwidth="900000">
        <BaseURL>base/</BaseURL>
        <SegmentBase timescale="1" indexRange="0-999" indexRangeExact="true">
          <Initialization sourceURL="init.mp4" range="1000-1999"/>
          <RepresentationIndex sourceURL="index.sidx" range="0-999"/>
        </SegmentBase>
      </Representation>
      <Representation id="dep" bandwidth="800000" dependencyId="base">
        <BaseURL>dep.m4s</BaseURL>
      </Representation>
    </AdaptationSet>
  </Period>
</MPD>`

func TestValidateDASHCompliant(t *testing.T) {
	for name, raw := range map[string]string{
		"static":    validStaticDASH,
		"dynamic":   validDynamicDASH,
		"list-base": validListsAndBaseDASH,
	} {
		doc := mustParseDashValidate(t, raw)
		if vs := Validate(doc); len(vs) != 0 {
			t.Errorf("%s valid MPD violations: %s", name, dashViolationSummary(vs))
		}
	}
}

func TestValidateDASHRulesBase(t *testing.T) {
	baseBody := `<Period><AdaptationSet mimeType="video/mp4"><SegmentTemplate media="$RepresentationID$-$Number$.m4s" duration="2" initialization="init.mp4" timescale="1"/><Representation id="v" bandwidth="1000"/></AdaptationSet></Period>`

	// Invalid MPD type.
	raw := `<MPD ` + dashNS + ` type="live" mediaPresentationDuration="PT4S" minBufferTime="PT2S">` + baseBody + `</MPD>`
	checkDashViolationCodes(t, Validate(mustParseDashValidate(t, raw)), "mpd-type")

	// Missing/invalid minBufferTime and durations.
	raw = `<MPD ` + dashNS + ` type="static" mediaPresentationDuration="PT4S">` + baseBody + `</MPD>`
	checkDashViolationCodes(t, Validate(mustParseDashValidate(t, raw)), "mpd-minbuffer")
	raw = `<MPD ` + dashNS + ` type="static" mediaPresentationDuration="PT4S" minBufferTime="bad" timeShiftBufferDepth="PT2S" suggestedPresentationDelay="PTX">` + baseBody + `</MPD>`
	checkDashViolationCodes(t, Validate(mustParseDashValidate(t, raw)), "duration")

	// No way to determine presentation end.
	raw = `<MPD ` + dashNS + ` type="static" minBufferTime="PT2S"><Period><AdaptationSet mimeType="video/mp4"><SegmentTemplate media="s$Number$.m4s" duration="2" initialization="i.mp4"/><Representation id="v" bandwidth="1000"/></AdaptationSet></Period></MPD>`
	checkDashViolationCodes(t, Validate(mustParseDashValidate(t, raw)), "mpd-duration")

	// Static first Period@start must be zero.
	raw = `<MPD ` + dashNS + ` type="static" mediaPresentationDuration="PT4S" minBufferTime="PT2S"><Period start="PT1S"><AdaptationSet mimeType="video/mp4"><SegmentTemplate media="s$Number$.m4s" duration="2" initialization="i.mp4"/><Representation id="v" bandwidth="1000"/></AdaptationSet></Period></MPD>`
	checkDashViolationCodes(t, Validate(mustParseDashValidate(t, raw)), "mpd-static-start")

	// Dynamic requires availabilityStartTime and publishTime with valid dateTimes.
	raw = `<MPD ` + dashNS + ` type="dynamic" minimumUpdatePeriod="PT2S" minBufferTime="PT2S"><Period id="p"><AdaptationSet mimeType="video/mp4"><SegmentTemplate media="s$Number$.m4s" duration="2" initialization="i.mp4"/><Representation id="v" bandwidth="1000"/></AdaptationSet></Period></MPD>`
	checkDashViolationCodes(t, Validate(mustParseDashValidate(t, raw)), "mpd-dynamic")
	raw = `<MPD ` + dashNS + ` type="dynamic" availabilityStartTime="not-a-date" publishTime="also-bad" minimumUpdatePeriod="PT2S" minBufferTime="PT2S"><Period id="p"><AdaptationSet mimeType="video/mp4"><SegmentTemplate media="s$Number$.m4s" duration="2" initialization="i.mp4"/><Representation id="v" bandwidth="1000"/></AdaptationSet></Period></MPD>`
	checkDashViolationCodes(t, Validate(mustParseDashValidate(t, raw)), "mpd-dynamic")
	raw = `<MPD ` + dashNS + ` type="static" publishTime="bad" mediaPresentationDuration="PT4S" minBufferTime="PT2S">` + baseBody + `</MPD>`
	checkDashViolationCodes(t, Validate(mustParseDashValidate(t, raw)), "mpd-time")

	// Profile-specific DASH-IF rules.
	raw = `<MPD ` + dashNS + ` type="static" profiles="http://dashif.org/guidelines/dash" timeShiftBufferDepth="PT5S" minimumUpdatePeriod="PT2S" mediaPresentationDuration="PT4S" minBufferTime="PT2S">` + baseBody + `</MPD>`
	checkDashViolationCodes(t, Validate(mustParseDashValidate(t, raw)), "mpd-profile")
	raw = `<MPD ` + dashNS + ` type="dynamic" profiles="http://dashif.org/guidelines/dash" availabilityStartTime="2026-01-01T00:00:00Z" publishTime="2026-01-01T00:00:00Z" minimumUpdatePeriod="PT2S" minBufferTime="PT2S"><Period id="p">` + `<AdaptationSet mimeType="video/mp4"><SegmentTemplate media="s$Number$.m4s" duration="2" initialization="i.mp4"/><Representation id="v" bandwidth="1000"/></AdaptationSet></Period></MPD>`
	checkDashViolationCodes(t, Validate(mustParseDashValidate(t, raw)), "mpd-profile")
	raw = `<MPD ` + dashNS + ` type="dynamic" profiles="urn:mpeg:dash:profile:isoff-on-demand:2011" availabilityStartTime="2026-01-01T00:00:00Z" publishTime="2026-01-01T00:00:00Z" minimumUpdatePeriod="PT2S" minBufferTime="PT2S"><Period id="p"><AdaptationSet mimeType="video/mp4"><SegmentTemplate media="s$Number$.m4s" duration="2" initialization="i.mp4"/><Representation id="v" bandwidth="1000"/></AdaptationSet></Period></MPD>`
	checkDashViolationCodes(t, Validate(mustParseDashValidate(t, raw)), "mpd-profile")

	// UTCTiming scheme, ContentSteering, PatchLocation.
	raw = `<MPD ` + dashNS + ` type="static" mediaPresentationDuration="PT4S" minBufferTime="PT2S"><UTCTiming schemeIdUri="urn:example:utc" value="x"/><ContentSteering></ContentSteering><PatchLocation ttl="-1"></PatchLocation>` + baseBody + `</MPD>`
	checkDashViolationCodes(t, Validate(mustParseDashValidate(t, raw)), "mpd-utc", "mpd-steering", "mpd-patch")
}

func TestValidateDASHPeriodAdaptationRules(t *testing.T) {
	rep := `<SegmentTemplate media="s$Number$.m4s" duration="2" initialization="i.mp4"/><Representation id="v" bandwidth="1000"/>`
	// Empty period, dynamic missing Period id, duplicate Period ids, invalid durations.
	raw := `<MPD ` + dashNS + ` type="static" mediaPresentationDuration="PT4S" minBufferTime="PT2S"><Period></Period></MPD>`
	checkDashViolationCodes(t, Validate(mustParseDashValidate(t, raw)), "period-empty")
	raw = `<MPD ` + dashNS + ` type="dynamic" availabilityStartTime="2026-01-01T00:00:00Z" publishTime="2026-01-01T00:00:00Z" minimumUpdatePeriod="PT2S" minBufferTime="PT2S"><Period start="bad" duration="bad"><AdaptationSet mimeType="video/mp4">` + rep + `</AdaptationSet></Period></MPD>`
	checkDashViolationCodes(t, Validate(mustParseDashValidate(t, raw)), "period-id", "duration")
	raw = `<MPD ` + dashNS + ` type="static" mediaPresentationDuration="PT8S" minBufferTime="PT2S"><Period id="p" start="PT0S" duration="PT4S"><AdaptationSet mimeType="video/mp4">` + rep + `</AdaptationSet></Period><Period id="p" start="PT6S" duration="PT2S"><AdaptationSet mimeType="video/mp4">` + rep + `</AdaptationSet></Period></MPD>`
	checkDashViolationCodes(t, Validate(mustParseDashValidate(t, raw)), "period-id")

	// Period ordering and overlapping periods.
	raw = `<MPD ` + dashNS + ` type="static" mediaPresentationDuration="PT8S" minBufferTime="PT2S"><Period id="p1" start="PT0S" duration="PT5S"><AdaptationSet mimeType="video/mp4">` + rep + `</AdaptationSet></Period><Period id="p2" start="PT3S" duration="PT2S"><AdaptationSet mimeType="video/mp4">` + rep + `</AdaptationSet></Period></MPD>`
	vs := Validate(mustParseDashValidate(t, raw))
	checkDashViolationCodes(t, vs, "period-overlap")
	raw = `<MPD ` + dashNS + ` type="dynamic" availabilityStartTime="2026-01-01T00:00:00Z" publishTime="2026-01-01T00:00:00Z" minimumUpdatePeriod="PT2S" minBufferTime="PT2S"><Period id="p1" start="PT5S"><AdaptationSet mimeType="video/mp4">` + rep + `</AdaptationSet></Period><Period id="p2" start="PT3S"><AdaptationSet mimeType="video/mp4">` + rep + `</AdaptationSet></Period></MPD>`
	checkDashViolationCodes(t, Validate(mustParseDashValidate(t, raw)), "period-order")

	// Segment addressing exclusivity at Period / AdaptationSet / Representation.
	raw = `<MPD ` + dashNS + ` type="static" mediaPresentationDuration="PT4S" minBufferTime="PT2S"><Period id="p"><SegmentBase/><SegmentList/><AdaptationSet id="1" mimeType="video/mp4">` + rep + `</AdaptationSet></Period></MPD>`
	checkDashViolationCodes(t, Validate(mustParseDashValidate(t, raw)), "segment-exclusive")

	// Empty AdaptationSet, duplicate AdaptationSet id, xlink actuate without href.
	raw = `<MPD ` + dashNS + ` type="static" mediaPresentationDuration="PT4S" minBufferTime="PT2S"><Period id="p"><AdaptationSet id="a" mimeType="video/mp4"/><AdaptationSet id="a" mimeType="video/mp4" xlink:actuate="onLoad" xmlns:xlink="http://www.w3.org/1999/xlink">` + rep + `</AdaptationSet></Period></MPD>`
	checkDashViolationCodes(t, Validate(mustParseDashValidate(t, raw)), "adaptation-empty", "adaptation-id", "xlink")

	// AdaptationSet bounds and Representation ranges.
	raw = `<MPD ` + dashNS + ` type="static" mediaPresentationDuration="PT4S" minBufferTime="PT2S"><Period id="p"><AdaptationSet id="1" mimeType="video/mp4" minWidth="2000" maxWidth="1000" minHeight="1200" maxHeight="800" minBandwidth="5000" maxBandwidth="4000" minFrameRate="60" maxFrameRate="30"><SegmentTemplate media="s$Number$.m4s" duration="2" initialization="i.mp4"/><Representation id="v" bandwidth="6000" width="1500" height="900" frameRate="50"/></AdaptationSet></Period></MPD>`
	checkDashViolationCodes(t, Validate(mustParseDashValidate(t, raw)), "adaptation-bounds")

	// Shared attributes between AdaptationSet and Representation.
	raw = `<MPD ` + dashNS + ` type="static" mediaPresentationDuration="PT4S" minBufferTime="PT2S"><Period id="p"><AdaptationSet id="1" mimeType="video/mp4" codecs="avc1.64001f" width="640" height="360" frameRate="30"><SegmentTemplate media="s$Number$.m4s" duration="2" initialization="i.mp4"/><Representation id="v" bandwidth="1000" mimeType="video/mp4" codecs="avc1.64001f" width="640" height="360" frameRate="30"/></AdaptationSet></Period></MPD>`
	checkDashViolationCodes(t, Validate(mustParseDashValidate(t, raw)), "adaptation-rep-attrs")

	// Mime type missing/mixed and media kind mixing.
	raw = `<MPD ` + dashNS + ` type="static" mediaPresentationDuration="PT4S" minBufferTime="PT2S"><Period id="p"><AdaptationSet id="1"><SegmentTemplate media="s$Number$.m4s" duration="2" initialization="i.mp4"/><Representation id="v" bandwidth="1000"/></AdaptationSet></Period></MPD>`
	checkDashViolationCodes(t, Validate(mustParseDashValidate(t, raw)), "rep-mimetype")
	raw = `<MPD ` + dashNS + ` type="static" mediaPresentationDuration="PT4S" minBufferTime="PT2S"><Period id="p"><AdaptationSet id="1"><SegmentTemplate media="s$Number$.m4s" duration="2" initialization="i.mp4"/><Representation id="v" bandwidth="1000" mimeType="video/mp4"/><Representation id="a" bandwidth="100" mimeType="audio/mp4"/></AdaptationSet></Period></MPD>`
	checkDashViolationCodes(t, Validate(mustParseDashValidate(t, raw)), "rep-mimetype-mixed", "adaptation-kind-mixed")
}

func TestValidateDASHRepresentationAndDescriptors(t *testing.T) {
	mpdHead := `<MPD ` + dashNS + ` type="static" mediaPresentationDuration="PT4S" minBufferTime="PT2S"><Period id="p"><AdaptationSet id="1" mimeType="video/mp4">`
	rep := `<SegmentTemplate media="s$Number$.m4s" duration="2" initialization="i.mp4"/>`
	// Missing/invalid representation attributes and duplicate IDs across AdaptationSets.
	raw := mpdHead + rep + `<Representation bandwidth="0" averageBandwidth="bad" width="0" height="x" audioSamplingRate="-1" frameRate="bad" qualityRanking="0" scanType="diagonal"/></AdaptationSet><AdaptationSet id="2" mimeType="video/mp4">` + rep + `<Representation id="dup" bandwidth="1000"/></AdaptationSet><AdaptationSet id="3" mimeType="video/mp4">` + rep + `<Representation id="dup" bandwidth="1000"/><Representation id="dep" bandwidth="1000" dependencyId="missing"><BaseURL>x.m4s</BaseURL></Representation></AdaptationSet></Period></MPD>`
	checkDashViolationCodes(t, Validate(mustParseDashValidate(t, raw)), "rep-id", "rep-bandwidth", "attr-number", "attr-enum", "rep-duplicate-id", "rep-dependency")

	// Description rules: Role, AudioChannelConfiguration, ContentProtection, thumbnail_tile, fallback level.
	raw = `<MPD ` + dashNS + ` type="static" mediaPresentationDuration="PT4S" minBufferTime="PT2S"><Period id="p"><AdaptationSet id="1" mimeType="video/mp4">
<Role schemeIdUri="urn:mpeg:dash:role:2011" value="bogus"/>
<Role schemeIdUri="urn:mpeg:dash:stereoid:2011" value="x1"/>
<AudioChannelConfiguration schemeIdUri="urn:mpeg:dash:23003:3:audio_channel_configuration:2011"/>
<AudioChannelConfiguration schemeIdUri="urn:mpeg:dash:outputChannelPositionList:2012" value="1"/>
<ContentProtection schemeIdUri="urn:mpeg:dash:mp4protection:2011" value="cen"/>
<ContentProtection schemeIdUri="urn:mpeg:dash:13818:1:CA_descriptor:2011" value="zzzz"/>
<ContentProtection schemeIdUri="urn:uuid:00000000-0000-0000-0000-000000000000" default_KID="not-a-uuid"/>
<SupplementalProperty schemeIdUri="urn:mpeg:dash:fallback:2016" value="https://alt.example/m.mpd"/>
<InbandEventStream timescale="0"/>
` + rep + `<Representation id="v" bandwidth="1000">
<ContentProtection schemeIdUri="urn:mpeg:dash:mp4protection:2011" value="cenc"/>
<EssentialProperty schemeIdUri="http://dashif.org/guidelines/thumbnail_tile" value="4"/>
<EssentialProperty schemeIdUri="http://dashif.org/guidelines/thumbnail_tile" value="4x2"/>
</Representation></AdaptationSet></Period></MPD>`
	checkDashViolationCodes(t, Validate(mustParseDashValidate(t, raw)), "role", "audio-channel", "content-protection", "descriptor", "inband-eventstream", "attr-number", "thumbnail-tile")

	// SegmentTemplate rules.
	raw = mpdHead + `<SegmentTemplate media="x$Number$.m4s" duration="2" indexRangeExact="true" initialization="$Number$.mp4"><SegmentTimeline><S d="2"/></SegmentTimeline></SegmentTemplate><Representation id="v" bandwidth="1000"/></AdaptationSet></Period></MPD>`
	checkDashViolationCodes(t, Validate(mustParseDashValidate(t, raw)), "segment-template-exclusive", "segment-index")

	raw = mpdHead + `<SegmentTemplate media="x$Bogus$.m4s $RepresentationID%05d$" duration="2" initialization="init.mp4"/><Representation id="v" bandwidth="1000"/></AdaptationSet></Period></MPD>`
	checkDashViolationCodes(t, Validate(mustParseDashValidate(t, raw)), "segment-template-var")

	raw = mpdHead + `<SegmentTemplate media="x.m4s" duration="2" initialization="init.mp4"/><Representation id="v" bandwidth="1000"/></AdaptationSet></Period></MPD>`
	checkDashViolationCodes(t, Validate(mustParseDashValidate(t, raw)), "segment-template-var")

	raw = mpdHead + `<SegmentTemplate media="x$Number%02d$.m4s" duration="2" initialization="init$Number$.mp4"/><Representation id="v" bandwidth="1000"/></AdaptationSet></Period></MPD>`
	checkDashViolationCodes(t, Validate(mustParseDashValidate(t, raw)), "segment-template-attr")

	raw = mpdHead + `<SegmentTemplate media="x$Time$.m4s" duration="2" initialization="init.mp4"/><Representation id="v" bandwidth="1000"/></AdaptationSet></Period></MPD>`
	checkDashViolationCodes(t, Validate(mustParseDashValidate(t, raw)), "segment-template-time")

	raw = mpdHead + `<SegmentTemplate initialization="init.mp4"/><Representation id="v" bandwidth="1000"/></AdaptationSet></Period></MPD>`
	checkDashViolationCodes(t, Validate(mustParseDashValidate(t, raw)), "segment-template-media")

	// Timeline raw and effective rules.
	raw = mpdHead + `<SegmentTemplate media="x$Time$.m4s" initialization="init.mp4"><SegmentTimeline></SegmentTimeline></SegmentTemplate><Representation id="v" bandwidth="1000"/></AdaptationSet></Period></MPD>`
	checkDashViolationCodes(t, Validate(mustParseDashValidate(t, raw)), "timeline")

	raw = mpdHead + `<SegmentTemplate media="x$Time$.m4s" initialization="init.mp4"><SegmentTimeline><S t="-1" d="0" r="x" n="0"/></SegmentTimeline></SegmentTemplate><Representation id="v" bandwidth="1000"/></AdaptationSet></Period></MPD>`
	checkDashViolationCodes(t, Validate(mustParseDashValidate(t, raw)), "timeline")

	// Effective timeline overlap, negative r rules and maxSegmentDuration exceedance.
	raw = `<MPD ` + dashNS + ` type="static" mediaPresentationDuration="PT10S" minBufferTime="PT2S" maxSegmentDuration="PT2S"><Period id="p"><AdaptationSet id="1" mimeType="video/mp4"><SegmentTemplate timescale="1" media="x$Time$.m4s" initialization="i.mp4"><SegmentTimeline><S t="0" d="2"/><S t="1" d="2"/></SegmentTimeline></SegmentTemplate><Representation id="v" bandwidth="1000"/></AdaptationSet></Period></MPD>`
	checkDashViolationCodes(t, Validate(mustParseDashValidate(t, raw)), "timeline-overlap")

	raw = `<MPD ` + dashNS + ` type="static" mediaPresentationDuration="PT10S" minBufferTime="PT2S"><Period id="p"><AdaptationSet id="1" mimeType="video/mp4"><SegmentTemplate timescale="1" media="x$Time$.m4s" initialization="i.mp4"><SegmentTimeline><S t="0" d="2" r="-1"/><S d="2"/></SegmentTimeline></SegmentTemplate><Representation id="v" bandwidth="1000"/></AdaptationSet></Period></MPD>`
	checkDashViolationCodes(t, Validate(mustParseDashValidate(t, raw)), "timeline-r")

	raw = `<MPD ` + dashNS + ` type="static" mediaPresentationDuration="PT10S" minBufferTime="PT2S" maxSegmentDuration="PT2S"><Period id="p"><AdaptationSet id="1" mimeType="video/mp4"><SegmentTemplate timescale="1" media="x$Time$.m4s" initialization="i.mp4"><SegmentTimeline><S t="0" d="5"/></SegmentTimeline></SegmentTemplate><Representation id="v" bandwidth="1000"/></AdaptationSet></Period></MPD>`
	checkDashViolationCodes(t, Validate(mustParseDashValidate(t, raw)), "timeline-maxduration")

	// Effective inheritance conflict: Period duration template + Representation timeline.
	raw = `<MPD ` + dashNS + ` type="static" mediaPresentationDuration="PT10S" minBufferTime="PT2S"><Period id="p"><SegmentTemplate media="x$Number$.m4s" duration="2" initialization="i.mp4"/><AdaptationSet id="1" mimeType="video/mp4"><Representation id="v" bandwidth="1000"><SegmentTemplate media="x$Time$.m4s" initialization="i.mp4"><SegmentTimeline><S t="0" d="2"/></SegmentTimeline></SegmentTemplate></Representation></AdaptationSet></Period></MPD>`
	checkDashViolationCodes(t, Validate(mustParseDashValidate(t, raw)), "segment-template-exclusive")

	// SegmentList and SegmentBase rules.
	raw = mpdHead + `<Representation id="l" bandwidth="1000"><SegmentList indexRangeExact="true" duration="2"><SegmentTimeline><S d="2"/></SegmentTimeline><SegmentURL media="a.m4s" mediaRange="bad" indexRange="1-"/><SegmentURL media="b.m4s"/></SegmentList></Representation></AdaptationSet></Period></MPD>`
	checkDashViolationCodes(t, Validate(mustParseDashValidate(t, raw)), "segment-list-exclusive", "segment-index", "byte-range")

	raw = mpdHead + `<Representation id="l" bandwidth="1000"><SegmentList><SegmentURL media="a.m4s"/><SegmentURL media="b.m4s"/></SegmentList></Representation></AdaptationSet></Period></MPD>`
	checkDashViolationCodes(t, Validate(mustParseDashValidate(t, raw)), "segment-list-duration")

	raw = mpdHead + `<Representation id="b" bandwidth="1000"><SegmentBase indexRange="bad"><Initialization sourceURL="i.mp4" range="bad"/><RepresentationIndex sourceURL="idx" range="bad"/></SegmentBase></Representation><Representation id="b2" bandwidth="1000"><SegmentBase indexRangeExact="true"/></Representation></AdaptationSet></Period></MPD>`
	checkDashViolationCodes(t, Validate(mustParseDashValidate(t, raw)), "segment-index", "byte-range")

	// EventStream attribute rules.
	raw = mpdHead + rep + `<Representation id="v" bandwidth="1000"/></AdaptationSet><EventStream xlink:actuate="onLoad" xmlns:xlink="http://www.w3.org/1999/xlink" timescale="0"><Event presentationTime="-1" duration="x"/></EventStream></Period></MPD>`
	checkDashViolationCodes(t, Validate(mustParseDashValidate(t, raw)), "eventstream", "xlink", "attr-number")
}
