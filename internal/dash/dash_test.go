package dash

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

func TestParseSamples(t *testing.T) {
	dir := os.Getenv("DASH_SAMPLES")
	if dir == "" {
		t.Skip("DASH_SAMPLES not set")
	}
	for _, name := range []string{"skv.mpd", "akamai.mpd"} {
		data, err := os.ReadFile(dir + "/" + name)
		if err != nil {
			t.Logf("skip %s: %v", name, err)
			continue
		}
		mpd, err := Parse(data, "https://example.com/live/dash/manifest.mpd")
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		fmt.Printf("\n=== %s ===\ntype=%s dynamic=%v periods=%d reps=%d ast=%v mup=%.1f tsbd=%.1f spd=%.2f drm=%v pssh=%d timing=%v\n", name, mpd.Type, mpd.Dynamic, len(mpd.Periods), len(mpd.Reps), mpd.AST, mpd.MUP, mpd.TSBD, mpd.SPD, mpd.DRM, mpd.PsshCount, mpd.UTCTiming)
		for _, p := range mpd.Periods {
			fmt.Printf("  period %s idx=%d start=%.3f dur=%.3f hasDur=%v\n", p.ID, p.Index, p.Start, p.Duration, p.HasDuration)
		}
		for i, r := range mpd.Reps {
			if i > 8 && name == "akamai.mpd" {
				break
			}
			fmt.Printf("  rep %-8s p=%d kind=%-8s mime=%-12s codec=%-16s bw=%d %dx%d fps=%.3f (%.4s) ch=%d sr=%d lang=%s mode=%s init=%s\n", r.ID, r.PeriodIndex, r.Kind, r.MimeType, r.Codecs, r.Bandwidth, r.Width, r.Height, r.FrameRate, r.FrameRateStr, r.Channels, r.SampleRate, r.Lang, r.SegmentKind, trimURL(r.InitURL, 85))
			if r.Template != nil {
				fmt.Printf("      tmpl timescale=%d dur=%d start=%d pto=%d ato=%.3f atc=%v media=%s init=%s timeline=%d\n", r.Template.Timescale, r.Template.Duration, r.Template.StartNumber, r.Template.PTO, r.Template.ATO, r.Template.ATC, r.Template.Media, r.Template.Init, len(r.Template.Timeline))
				if i < 2 {
					fmt.Printf("      sample media=%s\n", r.ResolveSegmentURL(ExpandTemplate(r.Template.Media, &r, 2316, 208440000)))
				}
			}
			if r.Base != nil {
				fmt.Printf("      base indexRange=%s initRange=%s\n", r.Base.IndexRange, r.Base.InitRange)
			}
		}
	}
}

func trimURL(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

func TestInlineMPDInheritanceAndProtection(t *testing.T) {
	mpdXML := `<?xml version="1.0"?>
<MPD xmlns="urn:mpeg:dash:schema:mpd:2011" type="dynamic" availabilityStartTime="2026-01-01T00:00:00Z" publishTime="2026-01-01T00:00:05Z" minimumUpdatePeriod="PT2S" timeShiftBufferDepth="PT30S" suggestedPresentationDelay="PT4.5S">
  <BaseURL>https://cdn.example/live/</BaseURL>
  <Location>manifest2.mpd</Location>
  <UTCTiming schemeIdUri="urn:mpeg:dash:utc:http-iso:2014" value="time"/>
  <ServiceDescription><Latency target="2500" referenceId="1"/></ServiceDescription>
  <Period id="p0" start="PT10S">
    <BaseURL>p0/</BaseURL>
    <AdaptationSet id="v" contentType="video" mimeType="video/mp4" codecs="avc1.640028" frameRate="30000/1001">
      <ContentProtection schemeIdUri="urn:mpeg:dash:mp4protection:2011" value="cenc" cenc:default_KID="abcd"/>
      <ContentProtection schemeIdUri="urn:uuid:edef8ba9-79d6-4ace-a3c8-27dcd51d21ed"><cenc:pssh>AAAA</cenc:pssh></ContentProtection>
      <SegmentTemplate timescale="90000" duration="180000" startNumber="10" presentationTimeOffset="90000" availabilityTimeOffset="1.5" availabilityTimeComplete="false" initialization="$RepresentationID$/init.mp4" media="$RepresentationID$/seg-$Number%05d$-$Time$.m4s"/>
      <Representation id="v1080" bandwidth="5000000" width="1920" height="1080"/>
      <Representation id="v720" bandwidth="2500000" width="1280" height="720">
        <BaseURL>alt/</BaseURL>
      </Representation>
    </AdaptationSet>
    <AdaptationSet id="a" contentType="audio" mimeType="audio/mp4" codecs="mp4a.40.2" lang="pt-BR" audioSamplingRate="48000">
      <AudioChannelConfiguration schemeIdUri="urn:mpeg:dash:23003:3:audio_channel_configuration:2011" value="2"/>
      <SegmentTemplate timescale="48000" initialization="a/init.mp4" media="a/$Time$.m4s">
        <SegmentTimeline><S t="1000" d="96000" r="1"/><S d="48000"/></SegmentTimeline>
      </SegmentTemplate>
      <Representation id="audio" bandwidth="128000"/>
    </AdaptationSet>
  </Period>
</MPD>`
	m, err := Parse([]byte(mpdXML), "https://origin.example/dash/manifest.mpd")
	if err != nil {
		t.Fatal(err)
	}
	if !m.Dynamic || !m.HasAST || m.MUP != 2 || m.TSBD != 30 || m.SPD != 4.5 || m.LatencyTargetMs != 2500 {
		t.Fatalf("mpd meta wrong: %+v", m)
	}
	if m.Location != "https://origin.example/dash/manifest2.mpd" {
		t.Fatalf("location=%s", m.Location)
	}
	if len(m.Periods) != 1 || m.Periods[0].Start != 10 {
		t.Fatalf("periods=%+v", m.Periods)
	}
	reps := map[string]Representation{}
	for _, r := range m.Reps {
		reps[r.ID] = r
	}
	v := reps["v1080"]
	if v.InitURL != "https://cdn.example/live/p0/v1080/init.mp4" {
		t.Errorf("v1080 init=%s", v.InitURL)
	}
	if got := v.ResolveSegmentURL(ExpandTemplate(v.Template.Media, &v, 12, v.Template.PTO+2*180000)); got != "https://cdn.example/live/p0/v1080/seg-00012-450000.m4s" {
		t.Errorf("v1080 seg URL=%s", got)
	}
	if v.Kind != "video" || v.Width != 1920 || v.Height != 1080 || v.FrameRate < 29.96 || v.FrameRate > 29.98 {
		t.Errorf("v1080 fields=%+v", v)
	}
	if v.Template.ATO != 1.5 || v.Template.ATC || v.Template.StartNumber != 10 || v.Template.PTO != 90000 {
		t.Errorf("v1080 template=%+v", v.Template)
	}
	if !v.Encrypted || len(v.DRM) != 2 || v.DRM[0] != "Widevine" || v.DRM[1] != "CENC" {
		t.Errorf("v1080 DRM=%v encrypted=%v", v.DRM, v.Encrypted)
	}
	if len(m.DRM) != 2 || m.PsshCount != 1 {
		t.Errorf("global DRM=%v pssh=%d", m.DRM, m.PsshCount)
	}
	v7 := reps["v720"]
	if v7.InitURL != "https://cdn.example/live/p0/alt/v720/init.mp4" {
		t.Errorf("v720 base override init=%s", v7.InitURL)
	}
	a := reps["audio"]
	if a.Lang != "pt-BR" || a.Channels != 2 || a.SampleRate != 48000 || a.Kind != "audio" {
		t.Errorf("audio fields=%+v", a)
	}
	if a.Template == nil || !a.Template.HasTimeline || len(a.Template.Timeline) != 2 || a.Template.Timeline[0].R != 1 || !a.Template.Timeline[0].HasT {
		t.Errorf("audio timeline=%+v", a.Template)
	}
	if a.InitURL != "https://cdn.example/live/p0/a/init.mp4" {
		t.Errorf("audio init=%s", a.InitURL)
	}
}

func TestExpandTemplate(t *testing.T) {
	rep := &Representation{ID: "v1", Bandwidth: 1234567}
	cases := []struct {
		tmpl string
		num  int64
		time int64
		want string
	}{
		{"$RepresentationID$/seg-$Number%05d$.m4s", 42, 0, "v1/seg-00042.m4s"},
		{"$RepresentationID$-$Bandwidth$-$Number%06d$-$Time$.m4s", 7, 900, "v1-1234567-000007-900.m4s"},
		{"a$$b-$Number$-$Unknown$", 3, 5, "a$b-3-$Unknown$"},
		{"x-$Time%08x$", 0, 255, "x-000000ff"},
	}
	for _, c := range cases {
		if got := ExpandTemplate(c.tmpl, rep, c.num, c.time); got != c.want {
			t.Errorf("ExpandTemplate(%q)=%q want %q", c.tmpl, got, c.want)
		}
	}
	if v, err := ParseISODuration("PT1H2M3.5S"); err != nil || v != 3723.5 {
		t.Errorf("duration=%v err=%v", v, err)
	}
	if got := ParseFrameRate("30000/1001"); got < 29.97 || got > 29.98 {
		t.Errorf("fps=%v", got)
	}
}

func TestEventStreamResyncAndXLink(t *testing.T) {
	mpdXML := `<MPD xmlns="urn:mpeg:dash:schema:mpd:2011" xmlns:xlink="http://www.w3.org/1999/xlink" type="static" mediaPresentationDuration="PT30S">
  <EventStream schemeIdUri="urn:example:mpd-events" value="1" timescale="1000">
    <Event presentationTime="1500" duration="500" id="e1" messageData="hello">body</Event>
  </EventStream>
  <Period id="p0" start="PT0S" duration="PT10S">
    <EventStream schemeIdUri="urn:example:period-events" timescale="90000">
      <Event presentationTime="90000" id="e2"/>
      <Event presentationTime="180000" id="e3" duration="45000"/>
    </EventStream>
    <AdaptationSet id="v" contentType="video" mimeType="video/mp4" codecs="avc1.64001f">
      <Resync type="1" dT="1001000"/>
      <SegmentTemplate timescale="1000" duration="2000" startNumber="1" media="v/$Number$.m4s" initialization="v/init.mp4"/>
      <Representation id="v720" bandwidth="1000000" width="1280" height="720">
        <Resync type="0" dT="33367"/>
      </Representation>
    </AdaptationSet>
  </Period>
  <Period id="ad-slot" start="PT10S" xlink:href="https://ads.example/period.xml" xlink:actuate="onLoad" xlink:type="simple"/>
</MPD>`
	remote := `<Period xmlns="urn:mpeg:dash:schema:mpd:2011"><AdaptationSet contentType="video" mimeType="video/mp4" codecs="avc1.64001f"><SegmentTemplate timescale="1000" duration="2000" startNumber="1" media="ad/$Number$.m4s" initialization="ad/init.mp4"/><Representation id="ad720" bandwidth="800000" width="1280" height="720"/></AdaptationSet></Period>`
	var gotHref, gotActuate string
	m, err := ParseWithOptions([]byte(mpdXML), "https://cdn.example/live/manifest.mpd", ParseOptions{
		ResolveXLink: func(href, actuate string) ([]byte, error) {
			gotHref, gotActuate = href, actuate
			if href != "https://ads.example/period.xml" {
				return nil, fmt.Errorf("bad href %s", href)
			}
			return []byte(remote), nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if gotHref != "https://ads.example/period.xml" || gotActuate != "onLoad" {
		t.Errorf("xlink callback got href=%q actuate=%q", gotHref, gotActuate)
	}
	if len(m.XLinks) != 1 || !m.XLinks[0].Resolved || m.XLinks[0].Href != "https://ads.example/period.xml" {
		t.Fatalf("XLinks=%+v", m.XLinks)
	}
	if len(m.Periods) != 2 || !m.Periods[1].XLinkResolved || m.Periods[1].Start != 10 || m.Periods[1].ID != "ad-slot" {
		t.Errorf("resolved period meta wrong: %+v", m.Periods)
	}
	// The local Period@id wins if remote doesn't have one; local start merged.
	if len(m.Reps) != 2 {
		t.Fatalf("reps=%d want 2: %+v", len(m.Reps), m.Reps)
	}
	ad := m.Reps[1]
	if ad.ID != "ad720" || ad.PeriodIndex != 1 || ad.InitURL != "https://cdn.example/live/ad/init.mp4" {
		t.Errorf("resolved xlink rep wrong: %+v", ad)
	}
	if len(m.EventStreams) != 2 {
		t.Fatalf("event streams=%d want 2", len(m.EventStreams))
	}
	es0, es1 := m.EventStreams[0], m.EventStreams[1]
	if es0.SchemeIDURI != "urn:example:mpd-events" || es0.Timescale != 1000 || len(es0.Events) != 1 || es0.Events[0].PresentationTime != 1500 || es0.Events[0].Duration != 500 || es0.Events[0].MessageData != "hello" {
		t.Errorf("mpd event stream=%+v", es0)
	}
	if es1.PeriodID != "p0" || es1.PeriodIndex != 0 || len(es1.Events) != 2 || es1.Events[1].Duration != 45000 {
		t.Errorf("period event stream=%+v", es1)
	}
	if m.ResyncCount != 2 || len(m.Reps[0].Resync) != 2 || m.Reps[0].Resync[0].Type != 1 || m.Reps[0].Resync[0].DT != 1001000 || m.Reps[0].Resync[1].Type != 0 || m.Reps[0].Resync[1].DT != 33367 {
		t.Errorf("resync count=%d rep=%+v", m.ResyncCount, m.Reps[0].Resync)
	}
	// Failing xlink resolution keeps the period but records the error.
	bad, err := ParseWithOptions([]byte(mpdXML), "https://cdn.example/live/manifest.mpd", ParseOptions{
		ResolveXLink: func(href, actuate string) ([]byte, error) { return nil, fmt.Errorf("HTTP 404") },
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(bad.XLinks) != 1 || bad.XLinks[0].Resolved || bad.XLinks[0].Error == "" || len(bad.Reps) != 1 {
		t.Errorf("bad xlink parse: links=%+v reps=%d", bad.XLinks, len(bad.Reps))
	}
}

func TestXLinkAdaptationRepresentationEventStream(t *testing.T) {
	mpdXML := `<MPD xmlns="urn:mpeg:dash:schema:mpd:2011" xmlns:xlink="http://www.w3.org/1999/xlink" type="static" mediaPresentationDuration="PT20S">
  <EventStream xlink:href="mpd_events.xml" xlink:actuate="onLoad" schemeIdUri="urn:local:events" timescale="1000"/>
  <Period id="p0" start="PT0S" duration="PT10S">
    <AdaptationSet id="v" contentType="video" xlink:href="remote_as.xml" xlink:actuate="onLoad" mimeType="video/mp4" codecs="avc1.64001f"/>
    <AdaptationSet id="a" contentType="audio" mimeType="audio/mp4" codecs="mp4a.40.2">
      <SegmentTemplate timescale="1000" duration="2000" startNumber="1" media="$RepresentationID$/$Number$.m4s" initialization="$RepresentationID$/init.mp4"/>
      <Representation id="a128" bandwidth="128000" xlink:href="remote_rep.xml" xlink:actuate="onRequest"/>
    </AdaptationSet>
  </Period>
  <Period id="p1" start="PT10S" duration="PT10S">
    <EventStream xlink:href="period_events.xml" schemeIdUri="urn:period:events" timescale="90000"/>
    <AdaptationSet contentType="video" mimeType="video/mp2t">
      <Representation id="ts1" bandwidth="500000"><SegmentList duration="2"><SegmentURL media="seg1.ts"/><SegmentURL media="seg2.ts"/></SegmentList></Representation>
    </AdaptationSet>
  </Period>
</MPD>`
	remoteAS := `<AdaptationSet xmlns="urn:mpeg:dash:schema:mpd:2011" id="remote-v" width="1280" height="720">
  <SegmentTemplate timescale="1000" duration="2000" startNumber="1" media="v/$Number$.m4s" initialization="v/init.mp4"/>
  <Representation id="v720" bandwidth="900000"/>
</AdaptationSet>`
	remoteRep := `<Representation xmlns="urn:mpeg:dash:schema:mpd:2011" id="a192" bandwidth="192000" audioSamplingRate="48000"/>`
	mpdEvents := `<EventStream xmlns="urn:mpeg:dash:schema:mpd:2011"><Event presentationTime="1000" id="me1" messageData="mpd-ext"/></EventStream>`
	periodEvents := `<MPD xmlns="urn:mpeg:dash:schema:mpd:2011"><Period><EventStream><Event presentationTime="90000" id="pe1" messageData="period-ext"/><Event presentationTime="180000" id="pe2"/></EventStream></Period></MPD>`
	calls := map[string]string{}
	m, err := ParseWithOptions([]byte(mpdXML), "https://cdn.example/live/manifest.mpd", ParseOptions{
		ResolveXLink: func(href, actuate string) ([]byte, error) {
			calls[href] = actuate
			switch {
			case strings.HasSuffix(href, "/remote_as.xml"):
				return []byte(remoteAS), nil
			case strings.HasSuffix(href, "/remote_rep.xml"):
				return []byte(remoteRep), nil
			case strings.HasSuffix(href, "/mpd_events.xml"):
				return []byte(mpdEvents), nil
			case strings.HasSuffix(href, "/period_events.xml"):
				return []byte(periodEvents), nil
			}
			return nil, fmt.Errorf("unexpected href %s", href)
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(m.XLinks) != 4 {
		t.Fatalf("xlinks=%d want 4: %+v", len(m.XLinks), m.XLinks)
	}
	for _, xl := range m.XLinks {
		if !xl.Resolved || xl.Error != "" {
			t.Errorf("xlink unresolved: %+v", xl)
		}
	}
	if calls["https://cdn.example/live/remote_rep.xml"] != "onRequest" {
		t.Errorf("onRequest actuate not passed through: %v", calls)
	}
	if len(m.Reps) != 3 {
		t.Fatalf("reps=%d want 3: %+v", len(m.Reps), m.Reps)
	}
	// Remote AdaptationSet inherited local contentType/mimeType/codecs/id? Remote id wins.
	vr := m.Reps[0]
	if vr.ID != "v720" || vr.Width != 1280 || vr.Height != 720 || vr.Codecs != "avc1.64001f" || vr.ContentType != "video" {
		t.Errorf("adaptation xlink rep wrong: %+v", vr)
	}
	// Remote Representation inherited bandwidth override? Remote 192000 wins; local codecs/mime inherited;
	// SegmentTemplate inherited from parent AdaptationSet.
	ar := m.Reps[1]
	if ar.ID != "a192" || ar.Bandwidth != 192000 || ar.Codecs != "mp4a.40.2" || ar.SampleRate != 48000 {
		t.Errorf("representation xlink rep wrong: %+v", ar)
	}
	if ar.InitURL != "https://cdn.example/live/a192/init.mp4" || ar.Template == nil || ar.List != nil {
		t.Errorf("representation xlink template inheritance wrong: init=%s template=%v list=%v", ar.InitURL, ar.Template, ar.List)
	}
	// MPD-level EventStream xlink inherited schemeIdUri/timescale.
	var mpdES, periodES *EventStream
	for i := range m.EventStreams {
		es := &m.EventStreams[i]
		if es.SchemeIDURI == "urn:local:events" {
			mpdES = es
		}
		if es.SchemeIDURI == "urn:period:events" {
			periodES = es
		}
	}
	if mpdES == nil || mpdES.Timescale != 1000 || len(mpdES.Events) != 1 || mpdES.Events[0].MessageData != "mpd-ext" {
		t.Errorf("MPD EventStream xlink wrong: %+v", mpdES)
	}
	if periodES == nil || periodES.PeriodID != "p1" || periodES.Timescale != 90000 || len(periodES.Events) != 2 || periodES.Events[1].PresentationTime != 180000 {
		t.Errorf("Period EventStream xlink wrong: %+v", periodES)
	}

	// Failure handling for non-Period xlink elements keeps local content and
	// records element/context details.
	badXML := `<MPD xmlns="urn:mpeg:dash:schema:mpd:2011" xmlns:xlink="http://www.w3.org/1999/xlink" type="static" mediaPresentationDuration="PT4S">
  <EventStream xlink:href="missing_events.xml" schemeIdUri="urn:missing:events"/>
  <Period id="p0" start="PT0S" duration="PT4S">
    <AdaptationSet id="as1" contentType="video" mimeType="video/mp2t" xlink:href="missing_as.xml">
      <Representation id="r1" bandwidth="100000"><BaseURL>seg.ts</BaseURL></Representation>
    </AdaptationSet>
  </Period>
</MPD>`
	bad, err := ParseWithOptions([]byte(badXML), "https://cdn.example/live/manifest.mpd", ParseOptions{
		ResolveXLink: func(href, actuate string) ([]byte, error) { return nil, fmt.Errorf("HTTP 404") },
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(bad.XLinks) != 2 {
		t.Fatalf("bad xlinks=%d want 2: %+v", len(bad.XLinks), bad.XLinks)
	}
	seen := map[string]XLinkInfo{}
	for _, xl := range bad.XLinks {
		if xl.Resolved || xl.Error == "" {
			t.Errorf("bad xlink should fail: %+v", xl)
		}
		seen[xl.Element] = xl
	}
	if seen["AdaptationSet"].PeriodIndex != 0 || seen["AdaptationSet"].Context != "as1" {
		t.Errorf("bad adaptation xlink metadata: %+v", seen["AdaptationSet"])
	}
	if seen["EventStream"].PeriodIndex != -1 || seen["EventStream"].Context != "urn:missing:events" {
		t.Errorf("bad event stream xlink metadata: %+v", seen["EventStream"])
	}
	if len(bad.Reps) != 1 {
		t.Errorf("failed AdaptationSet xlink dropped local reps: %+v", bad.Reps)
	}
}

func TestInbandEventStreamParse(t *testing.T) {
	mpdXML := `<MPD xmlns="urn:mpeg:dash:schema:mpd:2011" type="static" mediaPresentationDuration="PT4S">
  <Period id="p0" start="PT0S" duration="PT4S">
    <AdaptationSet id="v" contentType="video" mimeType="video/mp4" codecs="avc1.64001e">
      <InbandEventStream schemeIdUri="urn:scte:scte35:2013:bin" value="1"/>
      <SegmentTemplate timescale="1000" duration="2000" startNumber="1" media="v/$Number$.m4s" initialization="v/init.mp4"/>
      <Representation id="v1" bandwidth="300000" width="640" height="360">
        <InbandEventStream schemeIdUri="urn:example:inband" timescale="90000"/>
      </Representation>
    </AdaptationSet>
  </Period>
</MPD>`
	m, err := Parse([]byte(mpdXML), "https://cdn.example/manifest.mpd")
	if err != nil {
		t.Fatal(err)
	}
	if len(m.InbandEventStreams) != 2 {
		t.Fatalf("inband global=%d want 2: %+v", len(m.InbandEventStreams), m.InbandEventStreams)
	}
	if len(m.Reps) != 1 || len(m.Reps[0].InbandEvents) != 2 {
		t.Fatalf("rep inband=%+v", m.Reps)
	}
	got := map[string]InbandEventStream{}
	for _, ib := range m.Reps[0].InbandEvents {
		got[ib.SchemeIDURI] = ib
	}
	if ib := got["urn:scte:scte35:2013:bin"]; ib.Value != "1" {
		t.Errorf("scte inband=%+v", ib)
	}
	if ib := got["urn:example:inband"]; ib.Timescale != 90000 {
		t.Errorf("timescale inband=%+v", ib)
	}
}

func TestSingleSegmentRepresentation(t *testing.T) {
	mpdXML := `<MPD xmlns="urn:mpeg:dash:schema:mpd:2011" type="static" mediaPresentationDuration="PT10S">
  <BaseURL>https://cdn.example/sub/</BaseURL>
  <Period id="p0" start="PT0S" duration="PT10S">
    <AdaptationSet mimeType="text/vtt" lang="en">
      <Representation id="caption_en" bandwidth="256"><BaseURL>en.vtt</BaseURL></Representation>
    </AdaptationSet>
  </Period>
</MPD>`
	m, err := Parse([]byte(mpdXML), "https://cdn.example/manifest.mpd")
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Reps) != 1 {
		t.Fatalf("reps=%d", len(m.Reps))
	}
	rep := m.Reps[0]
	if rep.SegmentKind != "single" || rep.BaseURL != "https://cdn.example/sub/en.vtt" || rep.Kind != "subtitle" {
		t.Errorf("single-segment rep=%+v", rep)
	}
}

func TestContentSteeringParse(t *testing.T) {
	mpdXML := `<MPD xmlns="urn:mpeg:dash:schema:mpd:2011" type="dynamic" availabilityStartTime="2026-01-01T00:00:00Z" minimumUpdatePeriod="PT2S">
  <BaseURL serviceLocation="alpha">https://cdn-a.example/live/</BaseURL>
  <ContentSteering defaultServiceLocation="beta" queryBeforeStart="true">https://steer.example/steer?sessionId=x</ContentSteering>
  <Period id="p0" start="PT0S">
    <AdaptationSet contentType="video" mimeType="video/mp4"><Representation id="v" bandwidth="100000"/></AdaptationSet>
  </Period>
</MPD>`
	m, err := Parse([]byte(mpdXML), "https://cdn.example/live/manifest.mpd")
	if err != nil {
		t.Fatal(err)
	}
	cs := m.ContentSteering
	if cs == nil || cs.URL != "https://steer.example/steer?sessionId=x" || cs.DefaultServiceLocation != "beta" || !cs.QueryBeforeStart {
		t.Fatalf("content steering=%+v", cs)
	}
}

func TestContentSteeringResponseAndSelection(t *testing.T) {
	resp, err := ParseContentSteeringResponse([]byte(`{"VERSION":1,"TTL":10,"RELOAD-URI":"/steer?x=1","PATHWAY-PRIORITY":["beta","alpha","gamma"],"PATHWAY-CLONES":[{"BASE-ID":"beta","ID":"beta2","URI-REPLACEMENT":{"HOST":"cdn2.example","PARAMS":{"token":"abc"}}}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if resp.TTL != 10 || resp.ReloadURI != "/steer?x=1" || len(resp.PathwayPriority) != 3 || len(resp.PathwayClones) != 1 {
		t.Errorf("steering response=%+v", resp)
	}
	if c := resp.PathwayClones[0]; c.BaseID != "beta" || c.ID != "beta2" || c.URIReplacement.Host != "cdn2.example" || c.URIReplacement.Params["token"] != "abc" {
		t.Errorf("pathway clone=%+v", c)
	}
	if avail := ServiceLocationsWithClones([]string{"alpha", "beta"}, resp.PathwayClones); strings.Join(avail, ",") != "alpha,beta,beta2" {
		t.Errorf("available with clones=%v", avail)
	}
	if got := SelectServiceLocation(&ContentSteeringResponse{Version: 1, PathwayPriority: []string{"beta2"}}, ServiceLocationsWithClones([]string{"alpha", "beta"}, resp.PathwayClones), "alpha"); got != "beta2" {
		t.Errorf("clone selected=%q want beta2", got)
	}
	if got := SelectServiceLocation(resp, []string{"alpha", "beta", "gamma"}, "gamma"); got != "beta" {
		t.Errorf("selected=%q want beta", got)
	}
	if got := SelectServiceLocation(resp, []string{"gamma", "delta"}, "gamma delta"); got != "gamma" {
		t.Errorf("fallback selected=%q want gamma", got)
	}
	if got := SelectServiceLocation(resp, []string{"delta"}, "gamma delta"); got != "delta" {
		t.Errorf("default selected=%q want delta", got)
	}
	// HLS extensions: PER-VARIANT-URIS and PER-RENDITION-URIS inside a clone.
	respHLS, err := ParseContentSteeringResponse([]byte(`{"VERSION":1,"TTL":30,"RELOAD-URI":"steer2.json","PATHWAY-PRIORITY":["C","A"],"PATHWAY-CLONES":[{"BASE-ID":"A","ID":"C","URI-REPLACEMENT":{"HOST":"cdn-c.example","PARAMS":{"token":"new"},"PER-VARIANT-URIS":{"var-720":"https://special.example/v720.m3u8"},"PER-RENDITION-URIS":{"aud-en":"https://special.example/en.m3u8"}}}]}`))
	if err != nil {
		t.Fatalf("HLS steering JSON parse: %v", err)
	}
	cl := respHLS.PathwayClones[0]
	if cl.URIReplacement.Host != "cdn-c.example" || cl.URIReplacement.Params["token"] != "new" ||
		cl.URIReplacement.PerVariantURIs["var-720"] != "https://special.example/v720.m3u8" ||
		cl.URIReplacement.PerRenditionURIs["aud-en"] != "https://special.example/en.m3u8" {
		t.Errorf("HLS URI replacement=%+v", cl.URIReplacement)
	}
	if _, err := ParseContentSteeringResponse([]byte(`{"VERSION":2}`)); err == nil {
		t.Errorf("version 2 should fail")
	}
}

func TestServiceLocationBaseURLSelection(t *testing.T) {
	mpdXML := `<MPD xmlns="urn:mpeg:dash:schema:mpd:2011" type="static" mediaPresentationDuration="PT4S">
  <ContentSteering defaultServiceLocation="beta alpha">https://steer.example/s</ContentSteering>
  <Period id="p0" start="PT0S" duration="PT4S">
    <BaseURL serviceLocation="alpha">https://alpha.example/content/</BaseURL>
    <BaseURL serviceLocation="beta">https://beta.example/content/</BaseURL>
    <AdaptationSet contentType="video" mimeType="video/mp4">
      <SegmentTemplate timescale="1000" duration="2000" startNumber="1" media="$RepresentationID$/$Number$.m4s" initialization="$RepresentationID$/init.mp4"/>
      <Representation id="v" bandwidth="100000"/>
    </AdaptationSet>
  </Period>
</MPD>`
	// Default serviceLocation chooses beta when no steering selection is given.
	m, err := Parse([]byte(mpdXML), "https://origin.example/manifest.mpd")
	if err != nil {
		t.Fatal(err)
	}
	if m.SelectedServiceLocation != "beta" || len(m.Reps) != 1 || !strings.HasPrefix(m.Reps[0].BaseURL, "https://beta.example/content/") {
		t.Errorf("default selection wrong: sel=%q rep=%+v", m.SelectedServiceLocation, m.Reps)
	}
	// Explicit steering selection overrides the default.
	m2, err := ParseWithOptions([]byte(mpdXML), "https://origin.example/manifest.mpd", ParseOptions{ServiceLocation: "alpha"})
	if err != nil {
		t.Fatal(err)
	}
	if m2.SelectedServiceLocation != "alpha" || !strings.HasPrefix(m2.Reps[0].BaseURL, "https://alpha.example/content/") {
		t.Errorf("explicit selection wrong: sel=%q rep=%+v", m2.SelectedServiceLocation, m2.Reps)
	}
	if strings.Join(m.ServiceLocations, ",") != "alpha,beta" {
		t.Errorf("service locations=%v", m.ServiceLocations)
	}
}

func TestPatchLocationParse(t *testing.T) {
	mpdXML := `<MPD xmlns="urn:mpeg:dash:schema:mpd:2011" id="mpd-1" type="dynamic" publishTime="2026-01-01T00:00:00Z" availabilityStartTime="2026-01-01T00:00:00Z">
  <PatchLocation ttl="60" serviceLocation="edge">/patch/live.mpp?publishTime=2026-01-01T00%3A00%3A00Z</PatchLocation>
  <Period id="p0" start="PT0S"><AdaptationSet contentType="video" mimeType="video/mp4"><Representation id="v" bandwidth="1"/></AdaptationSet></Period>
</MPD>`
	m, err := Parse([]byte(mpdXML), "https://cdn.example/live/manifest.mpd")
	if err != nil {
		t.Fatal(err)
	}
	if m.ID != "mpd-1" || len(m.PatchLocations) != 1 {
		t.Fatalf("id=%q patch locations=%+v", m.ID, m.PatchLocations)
	}
	pl := m.PatchLocations[0]
	if pl.URL != "https://cdn.example/patch/live.mpp?publishTime=2026-01-01T00%3A00%3A00Z" || pl.TTL != 60 || !pl.HasTTL || pl.ServiceLocation != "edge" {
		t.Errorf("patch location=%+v", pl)
	}
}

func TestApplyMPDPatch(t *testing.T) {
	mpdXML := `<?xml version="1.0" encoding="UTF-8"?>
<MPD xmlns="urn:mpeg:dash:schema:mpd:2011" id="mpd-1" type="dynamic" publishTime="2026-01-01T00:00:00Z" availabilityStartTime="2026-01-01T00:00:00Z" minimumUpdatePeriod="PT2S">
  <PatchLocation ttl="60">/patch/live.mpp?publishTime=2026-01-01T00%3A00%3A00Z</PatchLocation>
  <Period id="P0" start="PT0S">
    <AdaptationSet id="1" contentType="video" mimeType="video/mp4">
      <SegmentTemplate timescale="1000" duration="2000" startNumber="1" media="v/$Number$.m4s" initialization="v/init.mp4">
        <SegmentTimeline><S t="0" d="2000"/><S t="2000" d="2000"/></SegmentTimeline>
      </SegmentTemplate>
      <Representation id="v" bandwidth="100000"/>
    </AdaptationSet>
  </Period>
</MPD>`
	cur, err := Parse([]byte(mpdXML), "https://cdn.example/live/manifest.mpd")
	if err != nil {
		t.Fatal(err)
	}
	patchXML := `<?xml version="1.0" encoding="UTF-8"?>
<Patch xmlns="urn:mpeg:dash:schema:mpd-patch:2020" mpdId="mpd-1" originalPublishTime="2026-01-01T00:00:00Z" publishTime="2026-01-01T00:00:02Z">
  <replace sel="/MPD/@publishTime">2026-01-01T00:00:02Z</replace>
  <replace sel="/MPD/PatchLocation[1]"><PatchLocation ttl="60">/patch/live.mpp?publishTime=2026-01-01T00%3A00%3A02Z</PatchLocation></replace>
  <remove sel="/MPD/Period[@id='P0']/AdaptationSet[@id='1']/SegmentTemplate/SegmentTimeline/S[1]"/>
  <add sel="/MPD/Period[@id='P0']/AdaptationSet[@id='1']/SegmentTemplate/SegmentTimeline" pos="prepend"><S t="4000" d="2000"/></add>
  <replace sel="/MPD/Period[@id='P0']/AdaptationSet[@id='1']/SegmentTemplate/@startNumber">2</replace>
</Patch>`
	out, ops, err := ApplyMPDPatch(cur, []byte(patchXML))
	if err != nil {
		t.Fatal(err)
	}
	if ops != 5 {
		t.Errorf("applied ops=%d want 5", ops)
	}
	next, err := Parse(out, "https://cdn.example/live/manifest.mpd")
	if err != nil {
		t.Fatalf("patched MPD parse: %v\n%s", err, out)
	}
	if next.ID != "mpd-1" || !next.HasPublish || next.PublishTime.Format(time.RFC3339) != "2026-01-01T00:00:02Z" {
		t.Errorf("patched metadata: id=%q publish=%v", next.ID, next.PublishTime)
	}
	if len(next.PatchLocations) != 1 || !strings.Contains(next.PatchLocations[0].URL, "00%3A00%3A02Z") {
		t.Errorf("patched PatchLocation=%+v", next.PatchLocations)
	}
	if len(next.Reps) != 1 || next.Reps[0].Template == nil || len(next.Reps[0].Template.Timeline) != 2 {
		t.Fatalf("patched timeline missing: %+v", next.Reps)
	}
	tl := next.Reps[0].Template.Timeline
	if tl[0].T != 4000 || tl[1].T != 2000 {
		t.Errorf("patched timeline=%+v", tl)
	}
	if next.Reps[0].Template.StartNumber != 2 {
		t.Errorf("patched startNumber=%d want 2", next.Reps[0].Template.StartNumber)
	}

	// Compatibility failures.
	badCases := []string{
		strings.Replace(patchXML, `mpdId="mpd-1"`, `mpdId="other"`, 1),
		strings.Replace(patchXML, `originalPublishTime="2026-01-01T00:00:00Z"`, `originalPublishTime="2025-12-31T23:59:59Z"`, 1),
		strings.Replace(patchXML, `publishTime="2026-01-01T00:00:02Z"`, `publishTime="2025-12-31T23:59:59Z"`, 1),
	}
	for i, bc := range badCases {
		if _, _, err := ApplyMPDPatch(cur, []byte(bc)); err == nil {
			t.Errorf("bad patch case %d should fail", i)
		}
	}
	// Second patch applied to the already patched manifest validates chaining.
	second := strings.Replace(patchXML, `originalPublishTime="2026-01-01T00:00:00Z"`, `originalPublishTime="2026-01-01T00:00:02Z"`, 1)
	second = strings.Replace(second, `publishTime="2026-01-01T00:00:02Z"`, `publishTime="2026-01-01T00:00:04Z"`, 1)
	if _, _, err := ApplyMPDPatch(next, []byte(second)); err != nil {
		t.Errorf("chained patch failed: %v", err)
	}
}

func TestPathwayCloneSynthesis(t *testing.T) {
	mpdXML := `<MPD xmlns="urn:mpeg:dash:schema:mpd:2011" type="static" mediaPresentationDuration="PT4S">
  <ContentSteering defaultServiceLocation="alpha">https://steer.example/s</ContentSteering>
  <Period id="p0" start="PT0S" duration="PT4S">
    <BaseURL serviceLocation="alpha">https://alpha.example/live/</BaseURL>
    <BaseURL serviceLocation="beta">https://beta.example/base/</BaseURL>
    <AdaptationSet contentType="video" mimeType="video/mp4">
      <SegmentTemplate timescale="1000" duration="2000" startNumber="1" media="$RepresentationID$/$Number$.m4s" initialization="$RepresentationID$/init.mp4"/>
      <Representation id="v" bandwidth="100000"/>
    </AdaptationSet>
  </Period>
</MPD>`
	clones := []PathwayClone{{
		BaseID: "beta", ID: "beta-edge",
		URIReplacement: URIReplacement{Host: "edge.example:8443", Params: map[string]string{"token": "abc"}},
	}}
	m, err := ParseWithOptions([]byte(mpdXML), "https://origin.example/manifest.mpd", ParseOptions{
		ServiceLocation: "beta-edge", PathwayClones: clones,
	})
	if err != nil {
		t.Fatal(err)
	}
	if m.SelectedServiceLocation != "beta-edge" || strings.Join(m.ServiceLocations, ",") != "alpha,beta,beta-edge" {
		t.Fatalf("selection=%q locations=%v", m.SelectedServiceLocation, m.ServiceLocations)
	}
	if len(m.Reps) != 1 {
		t.Fatalf("reps=%d", len(m.Reps))
	}
	rep := m.Reps[0]
	wantBase := "https://edge.example:8443/base/?token=abc"
	if rep.BaseURL != wantBase {
		t.Errorf("rep base=%q want %q", rep.BaseURL, wantBase)
	}
	if rep.InitURL != "https://edge.example:8443/base/v/init.mp4?token=abc" {
		t.Errorf("rep init=%q", rep.InitURL)
	}
	if got := rep.ResolveSegmentURL("v/1.m4s"); got != "https://edge.example:8443/base/v/1.m4s?token=abc" {
		t.Errorf("segment url=%q", got)
	}
}

func TestApplyMPDPatchExtendedXPath(t *testing.T) {
	mpdXML := `<?xml version="1.0"?>
<MPD xmlns="urn:mpeg:dash:schema:mpd:2011" id="mpd-x" type="dynamic" publishTime="2026-01-01T00:00:00Z" availabilityStartTime="2026-01-01T00:00:00Z">
  <BaseURL>https://old.example/</BaseURL>
  <Period id="P0" start="PT0S">
    <AdaptationSet id="v1" contentType="video" mimeType="video/mp4" obsolete="1">
      <SegmentTemplate timescale="1000" duration="2000" startNumber="1" media="old/$Number$.m4s" initialization="init.mp4" foo="x">
        <SegmentTimeline><S t="0" d="2000"/><S t="2000" d="2000" x="keep"/><S t="4000" d="1000"/></SegmentTimeline>
      </SegmentTemplate>
      <Representation id="v" bandwidth="100"/>
    </AdaptationSet>
  </Period>
</MPD>`
	cur, err := Parse([]byte(mpdXML), "https://cdn.example/manifest.mpd")
	if err != nil {
		t.Fatal(err)
	}
	patchXML := `<Patch xmlns="urn:mpeg:dash:schema:mpd-patch:2020" mpdId="mpd-x" originalPublishTime="2026-01-01T00:00:00Z" publishTime="2026-01-01T00:00:03Z">
  <replace sel="/MPD/@publishTime">2026-01-01T00:00:03Z</replace>
  <replace sel="/MPD/Period[contains(@id,'P0')]/AdaptationSet[starts-with(@id,'v')]/SegmentTemplate/@media">new/$Number$.m4s</replace>
  <replace sel="/MPD/Period[@id='P0'][1]/*[@id='v1']/SegmentTemplate/@startNumber">5</replace>
  <remove sel="/MPD//S[@d='2000']"/>
  <replace sel="/MPD/Period[@id='P0']/AdaptationSet[@id='v1']/SegmentTemplate/SegmentTimeline/S[last()]/@t">9999</replace>
  <replace sel="/MPD/BaseURL[contains(text(),'old')]/text()">https://new.example/</replace>
  <remove sel="/MPD/Period[@id='P0']/AdaptationSet[@obsolete]/@obsolete"/>
  <remove sel="/MPD/Period[@id='P0']/AdaptationSet[@id='v1']/SegmentTemplate/@foo"/>
  <add sel="/MPD/Period[@id='P0']/AdaptationSet[@id='v1']" type="@extra">yes</add>
</Patch>`
	out, ops, err := ApplyMPDPatch(cur, []byte(patchXML))
	if err != nil {
		t.Fatalf("extended patch failed: %v\n%s", err, out)
	}
	if ops != 9 {
		t.Errorf("applied ops=%d want 9\n%s", ops, out)
	}
	next, err := Parse(out, "https://cdn.example/manifest.mpd")
	if err != nil {
		t.Fatalf("patched parse: %v\n%s", err, out)
	}
	if len(next.Reps) != 1 || next.Reps[0].Template == nil {
		t.Fatalf("patched reps=%+v", next.Reps)
	}
	tmpl := next.Reps[0].Template
	if tmpl.Media != "new/$Number$.m4s" || tmpl.StartNumber != 5 {
		t.Errorf("template media=%q start=%d", tmpl.Media, tmpl.StartNumber)
	}
	if len(tmpl.Timeline) != 1 || tmpl.Timeline[0].T != 9999 || tmpl.Timeline[0].D != 1000 {
		t.Errorf("timeline after extended patch=%+v", tmpl.Timeline)
	}
	if next.BaseURL != "https://new.example/" {
		t.Errorf("text() replacement BaseURL=%q", next.BaseURL)
	}
	raw := string(out)
	for _, gone := range []string{`obsolete=`, `foo=`, `d="2000"`} {
		if strings.Contains(raw, gone) {
			t.Errorf("selector did not remove %s in output: %s", gone, raw)
		}
	}
	if !strings.Contains(raw, `extra="yes"`) {
		t.Errorf("type=@attr add missing: %s", raw)
	}
}

func TestDeferOnRequestXLink(t *testing.T) {
	mpdXML := `<MPD xmlns="urn:mpeg:dash:schema:mpd:2011" xmlns:xlink="http://www.w3.org/1999/xlink" type="static" mediaPresentationDuration="PT20S">
  <EventStream xlink:href="events.xml" xlink:actuate="onLoad" schemeIdUri="urn:test:events"/>
  <Period id="p0" start="PT0S" duration="PT10S">
    <AdaptationSet id="v" contentType="video" mimeType="video/mp4" xlink:href="as.xml" xlink:actuate="onRequest"/>
  </Period>
  <Period id="p1" start="PT10S" duration="PT10S" xlink:href="p1.xml" xlink:actuate="onRequest"/>
</MPD>`
	remoteEvents := `<EventStream xmlns="urn:mpeg:dash:schema:mpd:2011"><Event presentationTime="10" id="e1"/></EventStream>`
	remoteAS := `<AdaptationSet xmlns="urn:mpeg:dash:schema:mpd:2011" contentType="video" mimeType="video/mp4"><SegmentTemplate timescale="1000" duration="2000" startNumber="1" media="v/$Number$.m4s"/><Representation id="v" bandwidth="100000"/></AdaptationSet>`
	remoteP1 := `<Period xmlns="urn:mpeg:dash:schema:mpd:2011"><AdaptationSet contentType="video" mimeType="video/mp4"><SegmentTemplate timescale="1000" duration="2000" startNumber="1" media="p1/$Number$.m4s"/><Representation id="p1v" bandwidth="100000"/></AdaptationSet></Period>`
	calls := map[string]int{}
	resolver := func(href, actuate string) ([]byte, error) {
		calls[href]++
		switch {
		case strings.HasSuffix(href, "/events.xml"):
			return []byte(remoteEvents), nil
		case strings.HasSuffix(href, "/as.xml"):
			return []byte(remoteAS), nil
		case strings.HasSuffix(href, "/p1.xml"):
			return []byte(remoteP1), nil
		}
		return nil, fmt.Errorf("unexpected %s", href)
	}
	// Lazy parse: onLoad event stream fetched; onRequest AdaptationSet and
	// Period remain deferred.
	doc, err := ParseWithOptions([]byte(mpdXML), "https://cdn.example/manifest.mpd", ParseOptions{
		DeferOnRequest: true, ResolveXLink: resolver,
	})
	if err != nil {
		t.Fatal(err)
	}
	if calls["https://cdn.example/events.xml"] != 1 || calls["https://cdn.example/as.xml"] != 0 || calls["https://cdn.example/p1.xml"] != 0 {
		t.Errorf("initial deferred calls=%v", calls)
	}
	deferred := 0
	for _, xl := range doc.XLinks {
		if xl.Deferred {
			deferred++
		}
	}
	if deferred != 2 || len(doc.Reps) != 0 {
		t.Errorf("deferred=%d xlinks=%+v reps=%d", deferred, doc.XLinks, len(doc.Reps))
	}
	// Resolve only the Period xlink on demand; the AdaptationSet stays deferred.
	calls = map[string]int{}
	doc2, err := ParseWithOptions([]byte(mpdXML), "https://cdn.example/manifest.mpd", ParseOptions{
		DeferOnRequest: true, ResolveXLink: resolver,
		ResolveOnRequestHrefs: map[string]bool{"https://cdn.example/p1.xml": true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if calls["https://cdn.example/p1.xml"] != 1 || calls["https://cdn.example/as.xml"] != 0 {
		t.Errorf("selective calls=%v", calls)
	}
	if len(doc2.Reps) != 1 || doc2.Reps[0].ID != "p1v" {
		t.Errorf("resolved period reps=%+v", doc2.Reps)
	}
	deferred = 0
	for _, xl := range doc2.XLinks {
		if xl.Deferred {
			deferred++
		}
	}
	if deferred != 1 {
		t.Errorf("remaining deferred=%d xlinks=%+v", deferred, doc2.XLinks)
	}
}

func TestClearKeyContentProtectionParse(t *testing.T) {
	mpdXML := `<MPD xmlns="urn:mpeg:dash:schema:mpd:2011" xmlns:cenc="urn:mpeg:cenc:2013" xmlns:clearkey="http://dashif.org/guidelines/clearKey" type="static" mediaPresentationDuration="PT2S">
  <Period id="p0" start="PT0S" duration="PT2S">
    <AdaptationSet contentType="video" mimeType="video/mp4">
      <ContentProtection schemeIdUri="urn:mpeg:dash:mp4protection:2011" value="cenc" cenc:default_KID="9eb4050d-e44b-4802-932e-27d75083e266"/>
      <ContentProtection schemeIdUri="urn:uuid:e2719d58-a985-b3c9-781a-b030af78d30e" value="ClearKey1.0">
        <clearkey:Laurl Lic_type="EME-1.0">https://license.example/acquire?id=1&amp;x=2</clearkey:Laurl>
      </ContentProtection>
      <SegmentTemplate timescale="1000" duration="2000" startNumber="1" media="v/$Number$.m4s" initialization="v/init.mp4"/>
      <Representation id="v" bandwidth="100000"/>
    </AdaptationSet>
  </Period>
</MPD>`
	m, err := Parse([]byte(mpdXML), "https://cdn.example/manifest.mpd")
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Reps) != 1 || len(m.Reps[0].ContentProt) != 2 {
		t.Fatalf("reps/content protection=%+v", m.Reps)
	}
	cps := m.Reps[0].ContentProt
	if cps[0].DefaultKID != "9eb4050d-e44b-4802-932e-27d75083e266" {
		t.Errorf("default KID=%q", cps[0].DefaultKID)
	}
	if cps[1].System != "ClearKey" || cps[1].LicenseURL != "https://license.example/acquire?id=1&x=2" {
		t.Errorf("clearkey cp=%+v", cps[1])
	}
}

func TestMPDPatchProfileSelectors(t *testing.T) {
	doc := `<MPD xmlns="urn:mpeg:dash:schema:mpd:2011" xmlns:xlink="http://www.w3.org/1999/xlink" id="m">
  <Period id="P0"><AdaptationSet id="v1" contentType="video"><SegmentTemplate media="a" foo="x"/><SegmentTemplate media="b"/></AdaptationSet></Period>
</MPD>`
	root, err := parseXMLDOM([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	selectors := []struct {
		sel  string
		want int
	}{
		{"/MPD/Period[@id='P0']/AdaptationSet[@id='v1']/SegmentTemplate", 2},
		{"/MPD/Period[@id='P0'][1]/AdaptationSet[starts-with(@id,'v')]/SegmentTemplate[1]", 1},
		{"/MPD//SegmentTemplate[last()]", 1},
		{"/MPD//SegmentTemplate[position()=2]", 1},
		{"/MPD//SegmentTemplate[@foo]", 1},
		{"/MPD//SegmentTemplate[@media!='a']", 1},
		{"/MPD//SegmentTemplate[contains(@media,'b')]", 1},
		{"/MPD/*[@id='P0']/*[@id='v1']/*", 2},
		{"/MPD/Period/*", 1},
		{"/MPD/Period[@id='P0']/AdaptationSet[@xlink:*]", 0},
	}
	for _, tc := range selectors {
		steps, tail, _, err := parsePatchSelector(tc.sel)
		if err != nil {
			t.Errorf("selector %q parse: %v", tc.sel, err)
			continue
		}
		if tail != "element" {
			t.Errorf("selector %q tail=%q", tc.sel, tail)
		}
		if got := len(resolvePatchNodes(root, steps)); got != tc.want {
			t.Errorf("selector %q matched %d nodes, want %d", tc.sel, got, tc.want)
		}
	}
	// Prefix wildcard attribute matching.
	prefDoc, err := parseXMLDOM([]byte(`<MPD xmlns:xlink="http://www.w3.org/1999/xlink"><Period xlink:href="p.xml" id="P0"/></MPD>`))
	if err != nil {
		t.Fatal(err)
	}
	steps, _, _, err := parsePatchSelector("/MPD/Period[@xlink:*]")
	if err != nil {
		t.Fatal(err)
	}
	if got := len(resolvePatchNodes(prefDoc, steps)); got != 1 {
		t.Errorf("prefix wildcard selector matched %d want 1", got)
	}
	// Unsupported selector syntax must fail closed.
	for _, bad := range []string{"MPD/Period", "/MPD/Period[foo()]", "/MPD/Period[@id='x'"} {
		if _, _, _, err := parsePatchSelector(bad); err == nil {
			t.Errorf("invalid selector %q unexpectedly accepted", bad)
		}
	}
}

func TestMPDPatchExpandedXPathAndUnion(t *testing.T) {
	doc := `<MPD id="m" xmlns="urn:mpeg:dash:schema:mpd:2011">
  <Period id="p1" start="PT0S">
    <AdaptationSet id="v" mimeType="video/mp4">
      <Representation id="v1" bandwidth="1" width="1280" codecs="hvc1.1" audio="x"><BaseURL>old</BaseURL></Representation>
      <Representation id="v2" bandwidth="1" width="640" codecs="avc1"><BaseURL>hello   world</BaseURL></Representation>
      <Representation id="v3" bandwidth="1" width="500" codecs="avc1"><BaseURL>remove</BaseURL></Representation>
    </AdaptationSet>
    <AdaptationSet id="a" mimeType="audio/mp4">
      <Representation id="audio1" bandwidth="1"><BaseURL>audio</BaseURL></Representation>
    </AdaptationSet>
  </Period>
  <Period id="p2"/>
  <Period id="p3"/>
</MPD>`
	root, err := parseXMLDOM([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		sel  string
		want int
		tail string
	}{
		{`/MPD/Period[@id='p1'] | /MPD/Period[@id='p2']`, 2, "element"},
		{`//Representation[@audio] | //Representation[@width=500]`, 2, "element"},
		{`//BaseURL[normalize-space(text())='hello world']`, 1, "element"},
		{`//Representation[string-length(@id)>=3]`, 1, "element"},
		{`//Representation[not(@audio) and @width<600]`, 1, "element"},
		{`//Representation[@width >= 1280 and (contains(@codecs,'hvc') or @id='v1')]`, 1, "element"},
		{`//AdaptationSet[not(contains(@mimeType,'video'))]`, 1, "element"},
		{`//AdaptationSet[@id!='skip' and @mimeType and string-length(@id)=1]`, 2, "element"},
		{`/MPD/Period[@id='p1']/AdaptationSet[@id='v']/child::Representation[1]`, 1, "element"},
		{`/MPD/Period[@id='p1']/AdaptationSet/child::Representation[1]`, 2, "element"},
		{`//Representation[@id='v1']/ancestor::AdaptationSet`, 1, "element"},
		{`//Representation[@id='v1']/parent::AdaptationSet`, 1, "element"},
		{`//Representation[@id='v1']/..`, 1, "element"},
		{`//Representation[@id='v1']/../@id`, 1, "attr"},
		{`//AdaptationSet/descendant-or-self::Representation[@id='audio1']`, 1, "element"},
		{`//AdaptationSet[@id='v']/self::AdaptationSet`, 1, "element"},
		{`/MPD/descendant::AdaptationSet[@mimeType='audio/mp4']/descendant::BaseURL`, 1, "element"},
	}
	for _, tc := range cases {
		locs, tail, _, err := resolvePatchSelector(root, tc.sel)
		if err != nil {
			t.Errorf("selector %q error: %v", tc.sel, err)
			continue
		}
		if len(locs) != tc.want || tail != tc.tail {
			t.Errorf("selector %q matched %d (tail=%s), want %d (tail=%s)", tc.sel, len(locs), tail, tc.want, tc.tail)
		}
	}
	// Unsupported syntax must fail closed (skipped by ApplyMPDPatch).
	for _, bad := range []string{
		`//Representation/@id | //Representation`,
		`//Representation/following-sibling::Representation`,
		`//Representation[foo()]`,
		`//Representation[@width<]`,
		`//Representation[position()=1 and @id]`,
		`//Representation/@id |`,
		`/MPD/Period[@id='p1']/../..`,
	} {
		if locs, _, _, err := resolvePatchSelector(root, bad); err == nil && len(locs) > 0 {
			t.Errorf("unsupported selector %q unexpectedly matched %d nodes", bad, len(locs))
		}
	}
	// End-to-end patch operations over the expanded profile.
	current := &MPD{ID: "m", Raw: doc, PublishTime: time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC), HasPublish: true}
	patch := `<Patch xmlns="urn:mpeg:dash:schema:mpd-patch:2020" mpdId="m" originalPublishTime="2025-01-01T00:00:00Z" publishTime="2025-01-01T00:01:00Z">
  <add sel="//Representation[@width>=1280 and contains(@codecs,'hvc')]" type="@hdr">yes</add>
  <replace sel="//BaseURL[normalize-space(text())='hello world']"><BaseURL>hello patched</BaseURL></replace>
  <replace sel="//Representation[not(@audio) and @width&lt;600]/@bandwidth">999</replace>
  <remove sel="//AdaptationSet[not(contains(@mimeType,'video'))]/Representation[@id='audio1']"/>
  <add sel="/MPD/Period[@id='p1'] | /MPD/Period[@id='p2']" type="@union">yes</add>
  <add sel="//Representation[@id='v2']/parent::AdaptationSet" type="@selected">1</add>
  <replace sel="//Representation[@id='v2']/../@id">video</replace>
  <add sel="//AdaptationSet[@id='video']/descendant::Representation[@id='v2']/self::Representation/@flag" type="@flag">ok</add>
  <remove sel="//Period[@id='p1']/@union | //Period[@id='p2']/@union"/>
  <replace sel="//Representation[@id='no-such']/@x">nope</replace>
</Patch>`
	out, applied, err := ApplyMPDPatch(current, []byte(patch))
	if err != nil {
		t.Fatalf("ApplyMPDPatch: %v", err)
	}
	got := string(out)
	for _, want := range []string{`hdr="yes"`, `selected="1"`, `flag="ok"`, `id="video"`, `<BaseURL>hello patched</BaseURL>`, `bandwidth="999"`} {
		if !strings.Contains(got, want) {
			t.Errorf("patched XML missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "audio1") {
		t.Errorf("removed audio1 representation still present:\n%s", got)
	}
	if strings.Contains(got, `union="yes"`) {
		t.Errorf("union attribute should be removed from both Periods:\n%s", got)
	}
	if applied != 9 {
		t.Errorf("applied=%d want 9 (unmatched selector must be skipped)\n%s", applied, got)
	}
}
