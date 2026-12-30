package dash

import (
	"strings"
	"testing"
)

const descriptorsParserMPD = `<?xml version="1.0"?>
<MPD xmlns="urn:mpeg:dash:schema:mpd:2011" type="static" mediaPresentationDuration="PT4S" minBufferTime="PT2S" profiles="urn:mpeg:dash:profile:isoff-main:2011">
  <ProgramInformation lang="en" moreInformationURL="https://example.test/about">
    <Title>Demo</Title><Source>Unit</Source><Copyright>(c)</Copyright>
  </ProgramInformation>
  <Period id="p0" start="PT0S" duration="PT4S">
    <Subset id="s1" contains="1"/>
    <AdaptationSet id="1" contentType="video" mimeType="video/mp4" codecs="avc1.64001f" lang="en" par="16:9">
      <Accessibility schemeIdUri="urn:mpeg:dash:role:2011" value="sign"/>
      <Role schemeIdUri="urn:mpeg:dash:role:2011" value="main"/>
      <Viewpoint schemeIdUri="urn:mpeg:dash:viewpoint:2011" value="front"/>
      <Rating schemeIdUri="urn:mpeg:dash:rating:2011" value="PG"/>
      <Label id="1" lang="en">Main camera</Label>
      <GroupLabel id="1" lang="en">Cameras</GroupLabel>
      <FramePacking schemeIdUri="urn:mpeg:dash:14496:10:frame_packing_arrangement_type:2011" value="1"/>
      <AudioChannelConfiguration schemeIdUri="urn:mpeg:dash:23003:3:audio_channel_configuration:2011" value="2"/>
      <ContentComponent id="101" lang="fr" contentType="text" par="4:3" tag="cc">
        <Accessibility schemeIdUri="urn:example:acc" value="1"/>
        <Role schemeIdUri="urn:mpeg:dash:role:2011" value="caption"/>
        <Rating schemeIdUri="urn:example:rating" value="7"/>
        <Viewpoint schemeIdUri="urn:example:viewpoint" value="side"/>
      </ContentComponent>
      <EssentialProperty schemeIdUri="urn:example:essential" value="e"/>
      <SupplementalProperty schemeIdUri="urn:example:supplemental" value="s"/>
      <SegmentTemplate timescale="1" duration="2" media="$RepresentationID$-$Number$.m4s" initialization="$RepresentationID$-init.mp4"/>
      <Representation id="v1" bandwidth="1000000" width="640" height="360" frameRate="30" sar="1:1">
        <Accessibility schemeIdUri="urn:example:rep-acc" value="x"/>
        <Viewpoint schemeIdUri="urn:example:rep-view" value="back"/>
        <Rating schemeIdUri="urn:example:rep-rating" value="12"/>
        <Label id="2" lang="en">Low</Label>
        <FramePacking schemeIdUri="urn:example:rep-fp" value="1"/>
        <EssentialProperty schemeIdUri="urn:example:rep-essential"/>
        <SubRepresentation level="0" bandwidth="500000" dependencyLevel="0" contentComponent="101" profiles="urn:example:sub" width="640" height="360" frameRate="30" codecs="avc1.64001f" mimeType="video/mp4" sar="1:1" scanType="progressive">
          <FramePacking schemeIdUri="urn:example:sub-fp" value="0"/>
          <EssentialProperty schemeIdUri="urn:example:sub-essential"/>
          <ContentProtection schemeIdUri="urn:mpeg:dash:mp4protection:2011" value="cenc"/>
        </SubRepresentation>
      </Representation>
    </AdaptationSet>
  </Period>
</MPD>`

func TestParseDASHDescriptorsAndMetadata(t *testing.T) {
	doc := mustParseDashValidate(t, descriptorsParserMPD)
	if len(doc.ProgramInfo) != 1 {
		t.Fatalf("program info=%+v", doc.ProgramInfo)
	}
	pi := doc.ProgramInfo[0]
	if pi.Lang != "en" || pi.MoreInformationURL != "https://example.test/about" || pi.Title != "Demo" || pi.Source != "Unit" || pi.Copyright != "(c)" {
		t.Errorf("ProgramInformation=%+v", pi)
	}
	if len(doc.Periods) != 1 || len(doc.Periods[0].Subsets) != 1 ||
		doc.Periods[0].Subsets[0].ID != "s1" || len(doc.Periods[0].Subsets[0].Contains) != 1 || doc.Periods[0].Subsets[0].Contains[0] != 1 {
		t.Fatalf("Subsets=%+v", doc.Periods[0].Subsets)
	}
	if len(doc.Reps) != 1 {
		t.Fatalf("reps=%d", len(doc.Reps))
	}
	rep := doc.Reps[0]
	if len(rep.Roles) != 1 || rep.Roles[0].Value != "main" || rep.Role != "main" {
		t.Errorf("Roles=%+v scalar=%q", rep.Roles, rep.Role)
	}
	if len(rep.Accessibility) != 2 || len(rep.Viewpoints) != 2 || len(rep.Ratings) != 2 {
		t.Errorf("descriptor merges: acc=%d view=%d rating=%d", len(rep.Accessibility), len(rep.Viewpoints), len(rep.Ratings))
	}
	if len(rep.Labels) != 3 {
		t.Errorf("Labels=%+v want 3 (AS Label + AS GroupLabel + Rep Label)", rep.Labels)
	} else {
		groups := 0
		for _, l := range rep.Labels {
			if l.Group {
				groups++
			}
		}
		if groups != 1 {
			t.Errorf("Label group flags=%+v", rep.Labels)
		}
	}
	if len(rep.FramePacking) != 2 || len(rep.EssentialProperties) != 2 || len(rep.SupplementalProperties) != 1 || len(rep.AudioChannelConfigs) != 1 {
		t.Errorf("merged props: fp=%d essential=%d supplemental=%d acc=%d", len(rep.FramePacking), len(rep.EssentialProperties), len(rep.SupplementalProperties), len(rep.AudioChannelConfigs))
	}
	if len(rep.ContentComponents) != 1 {
		t.Fatalf("ContentComponents=%+v", rep.ContentComponents)
	}
	cc := rep.ContentComponents[0]
	if cc.ID != "101" || cc.Lang != "fr" || cc.ContentType != "text" || cc.Par != "4:3" || cc.Tag != "cc" ||
		len(cc.Accessibility) != 1 || len(cc.Roles) != 1 || len(cc.Ratings) != 1 || len(cc.Viewpoints) != 1 {
		t.Errorf("ContentComponent=%+v", cc)
	}
	if len(rep.SubRepresentations) != 1 {
		t.Fatalf("SubRepresentations=%+v", rep.SubRepresentations)
	}
	sr := rep.SubRepresentations[0]
	if sr.Level != 0 || sr.Bandwidth != 500000 || len(sr.DependencyLevel) != 1 || sr.DependencyLevel[0] != 0 ||
		len(sr.ContentComponent) != 1 || sr.ContentComponent[0] != "101" || sr.Profiles != "urn:example:sub" ||
		sr.Width != 640 || sr.Height != 360 || sr.FrameRate != 30 || sr.SAR != "1:1" ||
		sr.ScanType != "progressive" || len(sr.FramePacking) != 1 || len(sr.EssentialProperties) != 1 ||
		len(sr.ContentProtections) != 1 || sr.ContentProtections[0].SchemeIDURI != "urn:mpeg:dash:mp4protection:2011" {
		t.Errorf("SubRepresentation=%+v", sr)
	}
}

const validDescriptorsMPD = `<?xml version="1.0"?>
<MPD xmlns="urn:mpeg:dash:schema:mpd:2011" type="static" mediaPresentationDuration="PT4S" minBufferTime="PT2S" profiles="urn:mpeg:dash:profile:isoff-main:2011">
  <ProgramInformation lang="en"><Title>Demo EN</Title></ProgramInformation>
  <ProgramInformation lang="es"><Title>Demo ES</Title></ProgramInformation>
  <Period id="p0" start="PT0S" duration="PT4S">
    <AdaptationSet id="1" contentType="video" mimeType="video/mp4" codecs="avc1.64001f" lang="en" par="16:9">
      <FramePacking schemeIdUri="urn:mpeg:dash:14496:10:frame_packing_arrangement_type:2011" value="1"/>
      <GroupLabel id="1" lang="en">Cameras</GroupLabel>
      <Label id="1" lang="en">Main camera</Label>
      <Accessibility schemeIdUri="urn:mpeg:dash:role:2011" value="sign"/>
      <Role schemeIdUri="urn:mpeg:dash:role:2011" value="main"/>
      <Rating schemeIdUri="urn:mpeg:dash:rating:2011" value="PG"/>
      <Viewpoint schemeIdUri="urn:mpeg:dash:viewpoint:2011" value="front"/>
      <ContentComponent id="101" lang="fr" contentType="text" par="4:3" tag="cc">
        <Accessibility schemeIdUri="urn:example:acc" value="1"/>
        <Role schemeIdUri="urn:mpeg:dash:role:2011" value="caption"/>
        <Rating schemeIdUri="urn:example:rating" value="7"/>
        <Viewpoint schemeIdUri="urn:example:viewpoint" value="side"/>
      </ContentComponent>
      <SegmentTemplate timescale="1" duration="2" media="$RepresentationID$-$Number$.m4s" initialization="$RepresentationID$-init.mp4"/>
      <Representation id="v1" bandwidth="1000000" width="640" height="360" frameRate="30" sar="1:1">
        <Label id="2" lang="en">Low</Label>
        <SubRepresentation level="0" bandwidth="500000" dependencyLevel="0" contentComponent="101" profiles="urn:mpeg:dash:profile:isoff-main:2011" width="640" height="360" frameRate="30" codecs="avc1.64001f" mimeType="video/mp4" sar="1:1" scanType="progressive">
          <FramePacking schemeIdUri="urn:mpeg:dash:14496:10:frame_packing_arrangement_type:2011" value="1"/>
          <ContentProtection schemeIdUri="urn:mpeg:dash:mp4protection:2011" value="cenc"/>
          <EssentialProperty schemeIdUri="urn:example:sub-essential"/>
        </SubRepresentation>
      </Representation>
    </AdaptationSet>
    <AdaptationSet id="2" contentType="audio" mimeType="audio/mp4" codecs="mp4a.40.2" lang="en" audioSamplingRate="48000">
      <AudioChannelConfiguration schemeIdUri="urn:mpeg:dash:23003:3:audio_channel_configuration:2011" value="2"/>
      <Label id="1" lang="fr">Piste principale</Label>
      <Accessibility schemeIdUri="urn:example:audio-acc" value="description"/>
      <Role schemeIdUri="urn:mpeg:dash:role:2011" value="emergency"/>
      <SegmentTemplate timescale="1" duration="2" media="$RepresentationID$-$Number$.m4a" initialization="$RepresentationID$-init.mp4"/>
      <Representation id="a1" bandwidth="64000"/>
    </AdaptationSet>
    <Subset id="s1" contains="1 2"/>
  </Period>
</MPD>`

func TestValidateDASHDescriptorsCompliant(t *testing.T) {
	if vs := Validate(mustParseDashValidate(t, validDescriptorsMPD)); len(vs) != 0 {
		t.Fatalf("valid descriptor MPD violations: %s", dashViolationSummary(vs))
	}
}

func TestValidateDASHDescriptorRules(t *testing.T) {
	head := `<MPD ` + dashNS + ` type="static" mediaPresentationDuration="PT4S" minBufferTime="PT2S" profiles="urn:mpeg:dash:profile:isoff-main:2011"><Period id="p0" start="PT0S" duration="PT4S">`
	tail := `</Period></MPD>`
	seg := `<SegmentTemplate timescale="1" duration="2" media="$RepresentationID$-$Number$.m4s" initialization="$RepresentationID$-init.mp4"/>`

	// ProgramInformation multiple without lang + Subset rules.
	raw := `<MPD ` + dashNS + ` type="static" mediaPresentationDuration="PT4S" minBufferTime="PT2S"><ProgramInformation><Title>A</Title></ProgramInformation><ProgramInformation><Title>B</Title></ProgramInformation><Period id="p0" duration="PT4S"><Subset id="s1" contains="1 x 99"/><Subset id="s1" contains=""/><AdaptationSet id="1" mimeType="video/mp4">` + seg + `<Representation id="v" bandwidth="1000"/></AdaptationSet></Period></MPD>`
	checkDashViolationCodes(t, Validate(mustParseDashValidate(t, raw)), "program-info", "subset")

	// ContentComponent rules.
	raw = head + `<AdaptationSet id="1" mimeType="video/mp4" contentType="video" lang="en" par="16:9">` +
		`<ContentComponent id="5" lang="en" contentType="video" par="16:9"><Accessibility value="x"/><Role schemeIdUri="urn:mpeg:dash:role:2011" value="main"/><Rating/><Viewpoint value="side"/></ContentComponent>` +
		`<ContentComponent id="5"/><ContentComponent id="bad"/>` + seg + `<Representation id="v" bandwidth="1000"/></AdaptationSet>` + tail
	checkDashViolationCodes(t, Validate(mustParseDashValidate(t, raw)), "content-component", "descriptor")

	// Label / GroupLabel rules.
	raw = head + `<AdaptationSet id="1" mimeType="video/mp4">` +
		`<Label id="x">Bad id</Label><Label id="9">AS label</Label><GroupLabel id="3">Group</GroupLabel>` + seg +
		`<Representation id="v" bandwidth="1000"><Label id="9">Rep label same id different level</Label></Representation></AdaptationSet>` +
		`<AdaptationSet id="2" mimeType="audio/mp4"><GroupLabel id="3">Duplicate group</GroupLabel>` + seg + `<Representation id="a" bandwidth="1000"/></AdaptationSet>` + tail
	checkDashViolationCodes(t, Validate(mustParseDashValidate(t, raw)), "label")

	// SubRepresentation and FramePacking rules.
	raw = head + `<AdaptationSet id="1" mimeType="video/mp4" codecs="mp4a.40.2">` +
		`<FramePacking schemeIdUri="urn:mpeg:dash:14496:10:frame_packing_arrangement_type:2011" value="9"/>` +
		`<FramePacking schemeIdUri="urn:mpeg:dash:13818:1:stereo_video_format_type:2011" value="1"/>` +
		`<FramePacking schemeIdUri="urn:example:unknown" value="1"/>` + seg +
		`<Representation id="v" bandwidth="1000">` +
		`<FramePacking value="1"/>` +
		`<SubRepresentation level="1"/>` +
		`<SubRepresentation level="1" bandwidth="0" dependencyLevel="x" width="0" frameRate="bad" scanType="diagonal" profiles="urn:other:profile">` +
		`<FramePacking schemeIdUri="urn:mpeg:dash:13818:1:stereo_video_format_type:2011" value="8"/>` +
		`<EssentialProperty value="no-scheme"/><AudioChannelConfiguration value="2"/>` +
		`<ContentProtection schemeIdUri="urn:mpeg:dash:mp4protection:2011" value="bad"/></SubRepresentation>` +
		`</Representation></AdaptationSet>` + tail
	checkDashViolationCodes(t, Validate(mustParseDashValidate(t, raw)), "frame-packing", "descriptor", "sub-representation", "profile-subset", "content-protection")

	// Profile subset on AdaptationSet and Representation.
	raw = `<MPD ` + dashNS + ` type="static" mediaPresentationDuration="PT4S" minBufferTime="PT2S" profiles="urn:mpeg:dash:profile:isoff-main:2011"><Period id="p0" duration="PT4S">` +
		`<AdaptationSet id="1" mimeType="video/mp4" profiles="urn:other:as"><` + seg[1:] +
		`<Representation id="v" bandwidth="1000" profiles="urn:other:rep"/></AdaptationSet></Period></MPD>`
	checkDashViolationCodes(t, Validate(mustParseDashValidate(t, raw)), "profile-subset")

	// FramePacking valid combinations must not emit frame-packing.
	raw = head + `<AdaptationSet id="1" mimeType="video/mp2t" codecs="avc1.64001f"><FramePacking schemeIdUri="urn:mpeg:dash:14496:10:frame_packing_arrangement_type:2011" value="0"/><FramePacking schemeIdUri="urn:mpeg:dash:13818:1:stereo_video_format_type:2011" value="6"/>` + seg + `<Representation id="v" bandwidth="1000"/></AdaptationSet>` + tail
	if vs := Validate(mustParseDashValidate(t, raw)); dashHasViolation(vs, "frame-packing") {
		t.Errorf("valid FramePacking flagged: %s", dashViolationSummary(vs))
	}

	// Valid Role values from DASH-IF v4.3 (sign/emergency) are accepted.
	if vs := Validate(mustParseDashValidate(t, validDescriptorsMPD)); dashHasViolation(vs, "role") {
		t.Errorf("valid role values flagged: %s", dashViolationSummary(vs))
	}
}

func TestValidateDASHIFProfileRules(t *testing.T) {
	head := func(profiles string) string {
		return `<MPD ` + dashNS + ` type="static" mediaPresentationDuration="PT4S" minBufferTime="PT2S" profiles="` + profiles + `"><Period id="p0" start="PT0S" duration="PT4S">`
	}
	tail := `</Period></MPD>`
	seg := `<SegmentTemplate timescale="1" duration="2" media="$RepresentationID$-$Number$.m4s" initialization="$RepresentationID$-init.mp4"/>`
	dashIF := "http://dashif.org/guidelines/dash,urn:mpeg:dash:profile:isoff-live:2011"
	goodVideo := `<AdaptationSet id="1" contentType="video" mimeType="video/mp4" codecs="avc1.64001f" par="16:9" width="640" height="360" frameRate="30" sar="1:1" segmentAlignment="true">` + seg + `<Representation id="v" bandwidth="1000" width="640" height="360" frameRate="30" sar="1:1"/></AdaptationSet>`

	// Baseline compliant DASH-IF MPD.
	raw := head(dashIF) + goodVideo + `</Period></MPD>`
	if vs := Validate(mustParseDashValidate(t, raw)); dashHasViolation(vs, "dashif-profile") {
		t.Fatalf("baseline DASH-IF MPD flagged: %s", dashViolationSummary(vs))
	}
	// Non-guideline profile should ignore DASH-IF conditional rules.
	raw = `<MPD ` + dashNS + ` type="static" mediaPresentationDuration="PT4S" minBufferTime="PT2S" profiles="urn:mpeg:dash:profile:isoff-live:2011"><Period id="p0" start="PT0S" duration="PT4S">` +
		`<AdaptationSet id="1" contentType="video" mimeType="video/mp2t" codecs="avc1.64001f,mp4a.40.2">` + seg + `<Representation id="v" bandwidth="1000"/></AdaptationSet></Period></MPD>`
	if vs := Validate(mustParseDashValidate(t, raw)); dashHasViolation(vs, "dashif-profile") {
		t.Errorf("non-guideline profile triggered DASH-IF rules: %s", dashViolationSummary(vs))
	}

	cases := []struct {
		name string
		raw  string
		want bool
	}{
		{"period-segment-list", head(dashIF) + `<SegmentList duration="2"><Initialization sourceURL="i.mp4"/></SegmentList>` + goodVideo + tail, true},
		{"multiple-video-no-main", head(dashIF) + `<AdaptationSet id="1" contentType="video" mimeType="video/mp4" codecs="avc1.64001f" par="16:9" maxWidth="640" maxHeight="360" maxFrameRate="30" sar="1:1" segmentAlignment="true">` + seg + `<Representation id="v" bandwidth="1000" width="640" height="360" frameRate="30" sar="1:1"/></AdaptationSet><AdaptationSet id="2" contentType="video" mimeType="video/mp4" codecs="avc1.64001f" par="16:9" maxWidth="1280" maxHeight="720" maxFrameRate="30" sar="1:1" segmentAlignment="true">` + seg + `<Representation id="v2" bandwidth="2000" width="1280" height="720" frameRate="30" sar="1:1"/></AdaptationSet>` + tail, true},
		{"missing-par", head(dashIF) + `<AdaptationSet id="1" contentType="video" mimeType="video/mp4" codecs="avc1.64001f" width="640" height="360" frameRate="30" sar="1:1" segmentAlignment="true">` + seg + `<Representation id="v" bandwidth="1000" width="640" height="360" frameRate="30" sar="1:1"/></AdaptationSet>` + tail, true},
		{"non-progressive-scan", head(dashIF) + `<AdaptationSet id="1" contentType="video" mimeType="video/mp4" codecs="avc1.64001f" par="16:9" scanType="interlaced" width="640" height="360" frameRate="30" sar="1:1" segmentAlignment="true">` + seg + `<Representation id="v" bandwidth="1000" width="640" height="360" frameRate="30" sar="1:1"/></AdaptationSet>` + tail, true},
		{"missing-video-width", head(dashIF) + `<AdaptationSet id="1" contentType="video" mimeType="video/mp4" codecs="avc1.64001f" par="16:9" height="360" frameRate="30" sar="1:1" segmentAlignment="true">` + seg + `<Representation id="v" bandwidth="1000" height="360" frameRate="30" sar="1:1"/></AdaptationSet>` + tail, true},
		{"live-missing-segment-alignment", head(dashIF) + `<AdaptationSet id="1" contentType="video" mimeType="video/mp4" codecs="avc1.64001f" par="16:9" width="640" height="360" frameRate="30" sar="1:1">` + seg + `<Representation id="v" bandwidth="1000" width="640" height="360" frameRate="30" sar="1:1"/></AdaptationSet>` + tail, true},
		{"missing-rep-sar", head(dashIF) + `<AdaptationSet id="1" contentType="video" mimeType="video/mp4" codecs="avc1.64001f" par="16:9" width="640" height="360" frameRate="30" segmentAlignment="true">` + seg + `<Representation id="v" bandwidth="1000" width="640" height="360" frameRate="30"/></AdaptationSet>` + tail, true},
		{"varying-width-no-maxwidth", head(dashIF) + `<AdaptationSet id="1" contentType="video" mimeType="video/mp4" codecs="avc1.64001f" par="16:9" width="640" height="360" frameRate="30" sar="1:1" segmentAlignment="true">` + seg + `<Representation id="v1" bandwidth="1000" width="640" height="360" frameRate="30" sar="1:1"/><Representation id="v2" bandwidth="2000" width="1280" height="360" frameRate="30" sar="1:1"/></AdaptationSet>` + tail, true},
		{"audio-missing-lang", head(dashIF) + `<AdaptationSet id="2" contentType="audio" mimeType="audio/mp4" codecs="mp4a.40.2" audioSamplingRate="48000" segmentAlignment="true"><AudioChannelConfiguration schemeIdUri="urn:mpeg:dash:23003:3:audio_channel_configuration:2011" value="2"/>` + seg + `<Representation id="a" bandwidth="64000"/></AdaptationSet>` + tail, true},
		{"audio-missing-samplerate-acc", head(dashIF) + `<AdaptationSet id="2" contentType="audio" mimeType="audio/mp4" codecs="mp4a.40.2" lang="en" segmentAlignment="true">` + seg + `<Representation id="a" bandwidth="64000"/></AdaptationSet>` + tail, true},
		{"multi-codec", head(dashIF) + `<AdaptationSet id="1" contentType="video" mimeType="video/mp4" codecs="avc1.64001f,mp4a.40.2" par="16:9" width="640" height="360" frameRate="30" sar="1:1" segmentAlignment="true">` + seg + `<Representation id="v" bandwidth="1000" width="640" height="360" frameRate="30" sar="1:1"/></AdaptationSet>` + tail, true},
		{"disallowed-mime", head(dashIF) + `<AdaptationSet id="1" contentType="video" mimeType="video/mp2t" codecs="avc1.64001f" par="16:9" width="640" height="360" frameRate="30" sar="1:1" segmentAlignment="true">` + seg + `<Representation id="v" bandwidth="1000" width="640" height="360" frameRate="30" sar="1:1"/></AdaptationSet>` + tail, true},
		{"ac4-acc-scheme", head("urn:mpeg:dash:profile:isoff-main:2011,http://dashif.org/guidelines/dashif#ac-4") + `<AdaptationSet id="2" contentType="audio" mimeType="audio/mp4" codecs="ac-4.02.01.00" lang="en" audioSamplingRate="48000" segmentAlignment="true"><AudioChannelConfiguration schemeIdUri="urn:mpeg:dash:23003:3:audio_channel_configuration:2011" value="2"/>` + seg + `<Representation id="a" bandwidth="64000"/></AdaptationSet>` + tail, true},
		{"mha1-acc-scheme", head("urn:mpeg:dash:profile:isoff-main:2011,http://dashif.org/guidelines/dashif#mha1") + `<AdaptationSet id="2" contentType="audio" mimeType="audio/mp4" codecs="mhm1.0x0C" lang="en" audioSamplingRate="48000" segmentAlignment="true"><AudioChannelConfiguration schemeIdUri="urn:mpeg:dash:23003:3:audio_channel_configuration:2011" value="2"/>` + seg + `<Representation id="a" bandwidth="64000"/></AdaptationSet>` + tail, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			vs := Validate(mustParseDashValidate(t, tc.raw))
			if got := dashHasViolation(vs, "dashif-profile"); got != tc.want {
				t.Errorf("dashif-profile=%v want %v: %s", got, tc.want, dashViolationSummary(vs))
			}
		})
	}
	// Correct AC-4 / MHA1 ACC schemes pass.
	for _, tc := range []struct{ profiles, scheme string }{
		{"urn:mpeg:dash:profile:isoff-main:2011,http://dashif.org/guidelines/dashif#ac-4", "tag:dolby.com,2014:dash:audio_channel_configuration:2011"},
		{"urn:mpeg:dash:profile:isoff-main:2011,http://dashif.org/guidelines/dashif#mha1", "urn:mpeg:mpegB:cicp:ChannelConfiguration"},
	} {
		raw := head(tc.profiles) + `<AdaptationSet id="2" contentType="audio" mimeType="audio/mp4" codecs="mp4a.40.2" lang="en" audioSamplingRate="48000" segmentAlignment="true"><AudioChannelConfiguration schemeIdUri="` + tc.scheme + `" value="2"/>` + seg + `<Representation id="a" bandwidth="64000"/></AdaptationSet>` + tail
		if vs := Validate(mustParseDashValidate(t, raw)); dashHasViolation(vs, "dashif-profile") {
			t.Errorf("correct ACC scheme %s flagged: %s", tc.scheme, dashViolationSummary(vs))
		}
	}
	// DASH-IF IOP On-Demand profile requires subsegmentAlignment/subsegmentStartsWithSAP and SegmentBase@indexRange.
	ondemand := "http://dashif.org/guidelines/dash,urn:mpeg:dash:profile:isoff-ondemand:2011"
	odSeg := `<SegmentBase indexRange="100-500"><Initialization range="0-99"/></SegmentBase>`
	odVideo := func(attrs string) string {
		return `<AdaptationSet id="1" contentType="video" mimeType="video/mp4" codecs="avc1.64001f" par="16:9" width="640" height="360" frameRate="30" sar="1:1" segmentAlignment="true" ` + attrs + `>` + odSeg + `<Representation id="v" bandwidth="1000" width="640" height="360" frameRate="30" sar="1:1"/></AdaptationSet>`
	}
	goodVideoOD := odVideo(`subsegmentAlignment="true" subsegmentStartsWithSAP="1"`)
	if vs := Validate(mustParseDashValidate(t, head(ondemand)+goodVideoOD+tail)); dashHasViolation(vs, "dashif-profile") {
		t.Errorf("on-demand profile with full alignment/SAP/SegmentBase flagged: %s", dashViolationSummary(vs))
	}
	if vs := Validate(mustParseDashValidate(t, head(ondemand)+odVideo(`subsegmentAlignment="true"`)+tail)); !dashHasViolation(vs, "dashif-profile") {
		t.Errorf("on-demand profile without subsegmentStartsWithSAP was not flagged")
	}
	if vs := Validate(mustParseDashValidate(t, head(ondemand)+odVideo(`subsegmentAlignment="true" subsegmentStartsWithSAP="1"`)+tail)); dashHasViolation(vs, "dashif-profile") {
		t.Errorf("valid on-demand fixture flagged: %s", dashViolationSummary(vs))
	}
	noIndexOD := strings.Replace(head(ondemand)+goodVideoOD+tail, odSeg, `<SegmentBase/>`, 1)
	if vs := Validate(mustParseDashValidate(t, noIndexOD)); !dashHasViolation(vs, "dashif-profile") {
		t.Errorf("on-demand SegmentBase without indexRange was not flagged")
	}
	// Switching alignment (adaptation-set-switching descriptor).
	switching := head(dashIF) +
		`<AdaptationSet id="1" contentType="video" mimeType="video/mp4" codecs="avc1.64001f" par="16:9" width="640" height="360" frameRate="30" sar="1:1" segmentAlignment="true"><SupplementalProperty schemeIdUri="urn:mpeg:dash:adaptation-set-switching:2016" value="2"/><Role schemeIdUri="urn:mpeg:dash:role:2011" value="main"/>` + seg + `<Representation id="v1" bandwidth="1000" width="640" height="360" frameRate="30" sar="1:1"/></AdaptationSet>` +
		`<AdaptationSet id="2" contentType="video" mimeType="video/mp4" codecs="avc1.64001f" par="16:9" width="640" height="360" frameRate="30" sar="1:1">` + seg + `<Representation id="v2" bandwidth="2000" width="640" height="360" frameRate="30" sar="1:1"/></AdaptationSet>` + tail
	if vs := Validate(mustParseDashValidate(t, switching)); !dashHasViolation(vs, "dashif-profile") {
		t.Errorf("switchable AdaptationSet without segmentAlignment was not flagged")
	}
	switchingOK := strings.Replace(switching, `<AdaptationSet id="2" contentType="video"`, `<AdaptationSet id="2" segmentAlignment="true" contentType="video"`, 1)
	if vs := Validate(mustParseDashValidate(t, switchingOK)); dashHasViolation(vs, "dashif-profile") {
		t.Errorf("valid switchable AdaptationSets flagged: %s", dashViolationSummary(vs))
	}
	// ContentProtection and duration facets under DASH-IF guideline profile.
	cpMissingKID := head(dashIF) + `<AdaptationSet id="1" contentType="video" mimeType="video/mp4" codecs="avc1.64001f" par="16:9" width="640" height="360" frameRate="30" sar="1:1" segmentAlignment="true"><ContentProtection schemeIdUri="urn:mpeg:dash:mp4protection:2011" value="cenc"/>` + seg + `<Representation id="v" bandwidth="1000" width="640" height="360" frameRate="30" sar="1:1"/></AdaptationSet>` + tail
	if vs := Validate(mustParseDashValidate(t, cpMissingKID)); !strings.Contains(dashViolationSummary(vs), "dashif-profile") {
		t.Errorf("DASH-IF mp4protection without default_KID not flagged")
	}
	drmNoValue := head(dashIF) + `<AdaptationSet id="1" contentType="video" mimeType="video/mp4" codecs="avc1.64001f" par="16:9" width="640" height="360" frameRate="30" sar="1:1" segmentAlignment="true"><ContentProtection schemeIdUri="urn:uuid:edef8ba9-79d6-4ace-a3c8-27dcd51d21ed"/>` + seg + `<Representation id="v" bandwidth="1000" width="640" height="360" frameRate="30" sar="1:1"/></AdaptationSet>` + tail
	if vs := Validate(mustParseDashValidate(t, drmNoValue)); !strings.Contains(dashViolationSummary(vs), "dashif-profile") {
		t.Errorf("DASH-IF urn:uuid ContentProtection without @value not flagged")
	}
	ymDuration := strings.Replace(head(dashIF), `mediaPresentationDuration="PT4S"`, `mediaPresentationDuration="P1M"`, 1) + goodVideo + tail
	if vs := Validate(mustParseDashValidate(t, ymDuration)); !strings.Contains(dashViolationSummary(vs), "dashif-profile") {
		t.Errorf("DASH-IF duration with months not flagged")
	}
	_ = goodVideo
	_ = strings.TrimSpace("")
}

func dashProfileMPD(profiles, mpdAttrs, body string) string {
	return `<MPD xmlns="urn:mpeg:dash:schema:mpd:2011" xmlns:xlink="http://www.w3.org/1999/xlink" mediaPresentationDuration="PT4S" minBufferTime="PT2S" profiles="` + profiles + `" ` + mpdAttrs + `>` + body + `</MPD>`
}

func TestValidateHbbTVProfileRules(t *testing.T) {
	const hbbtvProfiles = "urn:hbbtv:dash:profile:isoff-live:2012,urn:mpeg:dash:profile:isoff-live:2011"
	seg := `<SegmentTemplate timescale="1" duration="2" media="$RepresentationID$-$Number$.m4s" initialization="$RepresentationID$-init.mp4"/>`
	rep := func(id, extra string) string {
		return `<Representation id="` + id + `" bandwidth="1000" width="640" height="360" frameRate="30" sar="1:1" ` + extra + `/>`
	}
	period := func(asAttrs, content string) string {
		return `<Period id="p0" start="PT0S" duration="PT4S"><AdaptationSet id="1" contentType="video" mimeType="video/mp4" ` + asAttrs + `>` + content + `</AdaptationSet></Period>`
	}
	baseline := dashProfileMPD(hbbtvProfiles, `type="static"`, period(`segmentAlignment="true"`, seg+rep("v1", ``)))
	if vs := Validate(mustParseDashValidate(t, baseline)); dashHasViolation(vs, "hbbtv-profile") {
		t.Fatalf("compliant HbbTV baseline flagged: %s", dashViolationSummary(vs))
	}

	cases := []struct {
		name string
		raw  string
		want bool
	}{
		{"subsegment-alignment-true", dashProfileMPD(hbbtvProfiles, `type="static"`, period(`segmentAlignment="true" subsegmentAlignment="true"`, seg+rep("v1", ``))), true},
		{"subsegment-sap-1", dashProfileMPD(hbbtvProfiles, `type="static"`, period(`segmentAlignment="true" subsegmentStartsWithSAP="1"`, seg+rep("v1", ``))), true},
		{"subsegment-sap-3-single-rep", dashProfileMPD(hbbtvProfiles, `type="static"`, period(`segmentAlignment="true" subsegmentStartsWithSAP="3"`, seg+rep("v1", ``))), true},
		{"subsegment-sap-3-shared-stream-id", dashProfileMPD(hbbtvProfiles, `type="static"`, period(`segmentAlignment="true" subsegmentStartsWithSAP="3"`, seg+rep("v1", `mediaStreamStructureId="s1"`)+rep("v2", `mediaStreamStructureId="s1"`))), true},
		{"subsegment-sap-3-distinct-stream-id", dashProfileMPD(hbbtvProfiles, `type="static"`, period(`segmentAlignment="true" subsegmentStartsWithSAP="3"`, seg+rep("v1", `mediaStreamStructureId="s1"`)+rep("v2", `mediaStreamStructureId="s2"`))), false},
		{"rep-baseurl", dashProfileMPD(hbbtvProfiles, `type="static"`, period(`segmentAlignment="true"`, seg+`<Representation id="v1" bandwidth="1000"><BaseURL>v1.mp4</BaseURL></Representation>`)), true},
		{"missing-segment-template", dashProfileMPD(hbbtvProfiles, `type="static"`, period(`segmentAlignment="true"`, `<Representation id="v1" bandwidth="1000"/>`)), true},
		{"explicit-profiles-non-hbbtv-as", dashProfileMPD(hbbtvProfiles, `type="static"`, period(`segmentAlignment="true" profiles="urn:mpeg:dash:profile:isoff-live:2011"`, seg+rep("v1", ``))), false},
		{"hbbtv-only-at-as", dashProfileMPD("urn:mpeg:dash:profile:isoff-live:2011", `type="static"`, period(`segmentAlignment="true" subsegmentAlignment="true" profiles="`+hbbtvProfileURN+`"`, seg+rep("v1", ``))), true},
		{"dashif-guideline-missing-segment-alignment", dashProfileMPD("http://dashif.org/guidelines/dash,"+hbbtvProfiles, `type="static"`, period(``, seg+rep("v1", ``))), true},
		{"dashif-guideline-with-segment-alignment", dashProfileMPD("http://dashif.org/guidelines/dash,"+hbbtvProfiles, `type="static"`, period(`segmentAlignment="true"`, seg+rep("v1", ``))), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			vs := Validate(mustParseDashValidate(t, tc.raw))
			if got := dashHasViolation(vs, "hbbtv-profile"); got != tc.want {
				t.Errorf("hbbtv-profile=%v want %v: %s", got, tc.want, dashViolationSummary(vs))
			}
		})
	}
}

func TestValidateDVBDashProfileRules(t *testing.T) {
	const dvbLiveProfiles = "urn:mpeg:dash:profile:isoff-live:2011,urn:dvb:dash:profile:dvb-dash:2014,urn:dvb:dash:profile:dvb-dash:isoff-ext-live:2014"
	const dvbVodProfiles = "urn:mpeg:dash:profile:isoff-ondemand:2011,urn:dvb:dash:profile:dvb-dash:2014,urn:dvb:dash:profile:dvb-dash:isoff-ext-on-demand:2014"
	const template = `<SegmentTemplate timescale="1" duration="2" media="$RepresentationID$-$Number$.m4s" initialization="$RepresentationID$-init.mp4"/>`
	asEl := func(id, ct, mime, attrs, content string) string {
		return `<AdaptationSet id="` + id + `" contentType="` + ct + `" mimeType="` + mime + `" ` + attrs + `>` + content + `</AdaptationSet>`
	}
	liveAS := func(id, ct, mime, attrs, content string) string {
		base := `segmentAlignment="true" startWithSAP="1" `
		if ct == "video" {
			base += `par="16:9" maxWidth="640" maxHeight="360" maxFrameRate="30" `
		}
		return asEl(id, ct, mime, base+attrs, template+content)
	}
	liveRep := func(id string) string {
		return `<Representation id="` + id + `" bandwidth="1000" width="640" height="360" frameRate="30"/>`
	}
	periodBody := func(content string) string {
		return `<Period id="p0" start="PT0S" duration="PT4S">` + content + `</Period>`
	}
	liveMPD := func(profiles, mpdAttrs, body string) string {
		return dashProfileMPD(profiles, mpdAttrs, periodBody(body))
	}
	vodAS := func(id, attrs, reps string) string {
		return asEl(id, "video", "video/mp4", `par="16:9" maxWidth="640" maxHeight="360" maxFrameRate="30" `+attrs, reps)
	}
	vodRep := func(id string) string {
		return `<Representation id="` + id + `" bandwidth="1000" width="640" height="360" frameRate="30"><BaseURL>` + id + `.mp4</BaseURL></Representation>`
	}

	baseline := liveMPD(dvbLiveProfiles, `type="static" maxSegmentDuration="PT2S"`, liveAS("1", "video", "video/mp4", "", liveRep("v")))
	if vs := Validate(mustParseDashValidate(t, baseline)); dashHasViolation(vs, "dvb-profile") {
		t.Fatalf("compliant DVB live baseline flagged: %s", dashViolationSummary(vs))
	}
	vodBaseline := liveMPD(dvbVodProfiles, `type="static"`, vodAS("1", `subsegmentAlignment="true" subsegmentStartsWithSAP="1"`, vodRep("v")))
	if vs := Validate(mustParseDashValidate(t, vodBaseline)); dashHasViolation(vs, "dvb-profile") {
		t.Fatalf("compliant DVB on-demand baseline flagged: %s", dashViolationSummary(vs))
	}

	cases := []struct {
		name string
		raw  string
		want bool
	}{
		{"period-segment-list", liveMPD(dvbLiveProfiles, `type="static" maxSegmentDuration="PT2S"`, `<SegmentList duration="2"><Initialization sourceURL="i.mp4"/></SegmentList>`+liveAS("1", "video", "video/mp4", "", liveRep("v"))), true},
		{"remote-period-actuate", dashProfileMPD(dvbLiveProfiles, `type="static" maxSegmentDuration="PT2S"`, `<Period id="p0" start="PT0S" duration="PT4S" xlink:href="remote.xml" xlink:actuate="onLoad">`+liveAS("1", "video", "video/mp4", "", liveRep("v"))+`</Period>`), true},
		{"remote-adaptation-set-onrequest", liveMPD(dvbLiveProfiles, `type="static" maxSegmentDuration="PT2S"`, asEl("1", "video", "video/mp4", `segmentAlignment="true" startWithSAP="1" xlink:href="as.xml" xlink:actuate="onRequest"`, template+liveRep("v"))), true},
		{"multiple-video-no-main", liveMPD(dvbLiveProfiles, `type="static" maxSegmentDuration="PT2S"`, liveAS("1", "video", "video/mp4", "", liveRep("v1"))+liveAS("2", "video", "video/mp4", "", liveRep("v2"))), true},
		{"multiple-video-main-role", liveMPD(dvbLiveProfiles, `type="static" maxSegmentDuration="PT2S"`, liveAS("1", "video", "video/mp4", "", `<Role schemeIdUri="urn:mpeg:dash:role:2011" value="main"/>`+liveRep("v1"))+liveAS("2", "video", "video/mp4", "", liveRep("v2"))), false},
		{"multiple-audio-no-main", liveMPD(dvbLiveProfiles, `type="static" maxSegmentDuration="PT2S"`, liveAS("1", "audio", "audio/mp4", "", liveRep("a1"))+liveAS("2", "audio", "audio/mp4", "", liveRep("a2"))), true},
		{"missing-extended-profile", liveMPD("urn:mpeg:dash:profile:isoff-live:2011,urn:dvb:dash:profile:dvb-dash:2014", `type="static" maxSegmentDuration="PT2S"`, liveAS("1", "video", "video/mp4", "", liveRep("v"))), true},
		{"both-extended-profiles", liveMPD(dvbLiveProfiles+",urn:dvb:dash:profile:dvb-dash:isoff-ext-on-demand:2014", `type="static" maxSegmentDuration="PT2S"`, liveAS("1", "video", "video/mp4", "", liveRep("v"))), true},
		{"live-no-segment-template", liveMPD(dvbLiveProfiles, `type="static" maxSegmentDuration="PT2S"`, asEl("1", "video", "video/mp4", `segmentAlignment="true" startWithSAP="1"`, liveRep("v"))), true},
		{"live-multirep-missing-alignment", liveMPD(dvbLiveProfiles, `type="static" maxSegmentDuration="PT2S"`, asEl("1", "video", "video/mp4", "", template+liveRep("v1")+liveRep("v2"))), true},
		{"live-multirep-aligned", liveMPD(dvbLiveProfiles, `type="static" maxSegmentDuration="PT2S"`, liveAS("1", "video", "video/mp4", "", liveRep("v1")+liveRep("v2"))), false},
		{"live-multirep-dynamic-no-maxsegment", liveMPD(dvbLiveProfiles, `type="dynamic" availabilityStartTime="2026-01-01T00:00:00Z" publishTime="2026-01-01T00:00:00Z"`, liveAS("1", "video", "video/mp4", "", liveRep("v1")+liveRep("v2"))), true},
		{"live-multirep-static-no-maxsegment", liveMPD(dvbLiveProfiles, `type="static"`, liveAS("1", "video", "video/mp4", "", liveRep("v1")+liveRep("v2"))), false},
		{"live-disallowed-mime", liveMPD(dvbLiveProfiles, `type="static" maxSegmentDuration="PT2S"`, liveAS("1", "video", "video/mp2t", "", liveRep("v"))), true},
		{"live-ato-exceeds-duration", liveMPD(dvbLiveProfiles, `type="static" maxSegmentDuration="PT2S"`, asEl("1", "video", "video/mp4", `segmentAlignment="true" startWithSAP="1" par="16:9" maxWidth="640" maxHeight="360" maxFrameRate="30"`, `<SegmentTemplate timescale="1" duration="2" availabilityTimeOffset="3" media="$RepresentationID$-$Number$.m4s" initialization="$RepresentationID$-init.mp4"/>`+liveRep("v"))), true},
		{"live-ato-within-duration", liveMPD(dvbLiveProfiles, `type="static" maxSegmentDuration="PT2S"`, asEl("1", "video", "video/mp4", `segmentAlignment="true" startWithSAP="1" par="16:9" maxWidth="640" maxHeight="360" maxFrameRate="30"`, `<SegmentTemplate timescale="1" duration="2" availabilityTimeOffset="1.5" media="$RepresentationID$-$Number$.m4s" initialization="$RepresentationID$-init.mp4"/>`+liveRep("v"))), false},
		{"vod-period-template", liveMPD(dvbVodProfiles, `type="static"`, template+vodAS("1", `subsegmentAlignment="true" subsegmentStartsWithSAP="1"`, vodRep("v"))), true},
		{"vod-adaptation-set-template", liveMPD(dvbVodProfiles, `type="static"`, asEl("1", "video", "video/mp4", `subsegmentAlignment="true" subsegmentStartsWithSAP="1"`, `<SegmentTemplate timescale="1" duration="2" media="$RepresentationID$-$Number$.m4s" initialization="$RepresentationID$-init.mp4"/>`+vodRep("v"))), true},
		{"vod-missing-baseurl", liveMPD(dvbVodProfiles, `type="static"`, vodAS("1", `subsegmentAlignment="true" subsegmentStartsWithSAP="1"`, `<Representation id="v" bandwidth="1000"/>`)), true},
		{"vod-rep-template", liveMPD(dvbVodProfiles, `type="static"`, vodAS("1", `subsegmentAlignment="true" subsegmentStartsWithSAP="1"`, `<Representation id="v" bandwidth="1000"><BaseURL>v.mp4</BaseURL><SegmentTemplate timescale="1" duration="2" media="x$Number$.m4s" initialization="i.mp4"/></Representation>`)), true},
		{"vod-multirep-misaligned", liveMPD(dvbVodProfiles, `type="static"`, vodAS("1", ``, vodRep("v1")+vodRep("v2"))), true},
		{"vod-multirep-aligned", liveMPD(dvbVodProfiles, `type="static"`, vodAS("1", `subsegmentAlignment="true" subsegmentStartsWithSAP="1"`, vodRep("v1")+vodRep("v2"))), false},
		{"mixed-live-on-demand", dashProfileMPD(dvbLiveProfiles, `type="static" maxSegmentDuration="PT2S"`, periodBody(asEl("1", "video", "video/mp4", `segmentAlignment="true" startWithSAP="1"`, template+liveRep("v1")+`<Representation id="v2" bandwidth="1000" profiles="urn:dvb:dash:profile:dvb-dash:isoff-ext-on-demand:2014"><BaseURL>v2.mp4</BaseURL></Representation>`))), true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			vs := Validate(mustParseDashValidate(t, tc.raw))
			if got := dashHasViolation(vs, "dvb-profile"); got != tc.want {
				t.Errorf("dvb-profile=%v want %v: %s", got, tc.want, dashViolationSummary(vs))
			}
		})
	}

}

func TestValidateCTAWaveProfileRules(t *testing.T) {
	const waveProfiles = "urn:mpeg:dash:profile:isoff-live:2011,urn:mpeg:dash:profile:cmaf:2019,urn:cta:wave:test-content-media-profile:2022"
	const pi = `<ProgramInformation><Title>Demo</Title><Source>Unit</Source><Copyright>(c)</Copyright></ProgramInformation>`
	const waveTemplate = `<SegmentTemplate timescale="1" media="$RepresentationID$/$Time$.m4s" initialization="$RepresentationID$/init.cmfv"><SegmentTimeline><S t="0" d="2" r="1"/></SegmentTimeline></SegmentTemplate>`
	waveAS := func(id, template string) string {
		return `<AdaptationSet id="` + id + `" contentType="video" mimeType="video/mp4" segmentAlignment="true" startWithSAP="1">` + template + `<Representation id="v" bandwidth="1000" codecs="avc1.64001f" mimeType="video/mp4"/></AdaptationSet>`
	}
	period := func(asets string) string {
		return `<Period id="p0" start="PT0S" duration="PT4S">` + asets + `</Period>`
	}
	base := dashProfileMPD(waveProfiles, `type="static"`, pi+period(waveAS("1", waveTemplate)))
	if vs := Validate(mustParseDashValidate(t, base)); dashHasViolation(vs, "cta-wave-profile") {
		t.Fatalf("compliant CTA WAVE baseline flagged: %s", dashViolationSummary(vs))
	}
	noMPDDur := strings.Replace(base, `mediaPresentationDuration="PT4S" `, ``, 1)
	waveTemplateStartNum := strings.Replace(waveTemplate, `<SegmentTemplate `, `<SegmentTemplate startNumber="1" `, 1)
	waveTemplateNoTimeline := `<SegmentTemplate timescale="1" duration="2" media="$RepresentationID$/$Time$.m4s" initialization="$RepresentationID$/init.cmfv"/>`
	waveTemplateNoInit := `<SegmentTemplate timescale="1" media="$RepresentationID$/$Time$.m4s"><SegmentTimeline><S t="0" d="2" r="1"/></SegmentTimeline></SegmentTemplate>`
	waveTemplateNoMedia := `<SegmentTemplate timescale="1" initialization="$RepresentationID$/init.cmfv"><SegmentTimeline><S t="0" d="2" r="1"/></SegmentTimeline></SegmentTemplate>`
	waveNoCodecs := strings.Replace(base, ` codecs="avc1.64001f"`, ``, 1)
	waveNoMime := strings.Replace(strings.Replace(base, ` mimeType="video/mp4"`, ``, 2), ` mimeType="video/mp4"`, ``, 1)

	cases := []struct {
		name string
		raw  string
		want bool
	}{
		{"missing-cmaf-profile", dashProfileMPD("urn:mpeg:dash:profile:isoff-live:2011,urn:cta:wave:test-content-media-profile:2022", `type="static"`, pi+period(waveAS("1", waveTemplate))), true},
		{"dynamic-mpd", dashProfileMPD(waveProfiles, `type="dynamic" availabilityStartTime="2026-01-01T00:00:00Z" publishTime="2026-01-01T00:00:00Z"`, pi+period(waveAS("1", waveTemplate))), true},
		{"missing-media-presentation-duration", noMPDDur, true},
		{"missing-program-information", dashProfileMPD(waveProfiles, `type="static"`, period(waveAS("1", waveTemplate))), true},
		{"program-information-no-source", strings.Replace(base, `<Source>Unit</Source>`, ``, 1), true},
		{"program-information-no-copyright", strings.Replace(base, `<Copyright>(c)</Copyright>`, ``, 1), true},
		{"two-periods", dashProfileMPD(waveProfiles, `type="static"`, pi+period(waveAS("1", waveTemplate))+period(waveAS("1", waveTemplate))), true},
		{"two-adaptation-sets", dashProfileMPD(waveProfiles, `type="static"`, pi+period(waveAS("1", waveTemplate)+waveAS("2", waveTemplate))), true},
		{"missing-segment-template", dashProfileMPD(waveProfiles, `type="static"`, pi+period(waveAS("1", ``))), true},
		{"segment-template-start-number", dashProfileMPD(waveProfiles, `type="static"`, pi+period(waveAS("1", waveTemplateStartNum))), true},
		{"segment-template-no-timeline", dashProfileMPD(waveProfiles, `type="static"`, pi+period(waveAS("1", waveTemplateNoTimeline))), true},
		{"segment-template-no-initialization", dashProfileMPD(waveProfiles, `type="static"`, pi+period(waveAS("1", waveTemplateNoInit))), true},
		{"segment-template-no-media", dashProfileMPD(waveProfiles, `type="static"`, pi+period(waveAS("1", waveTemplateNoMedia))), true},
		{"missing-codecs", waveNoCodecs, true},
		{"missing-mimetype", waveNoMime, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			vs := Validate(mustParseDashValidate(t, tc.raw))
			if got := dashHasViolation(vs, "cta-wave-profile"); got != tc.want {
				t.Errorf("cta-wave-profile=%v want %v: %s", got, tc.want, dashViolationSummary(vs))
			}
		})
	}
}

func TestValidateDASHXSDDerivedAttributeRules(t *testing.T) {
	const seg = `<SegmentTemplate timescale="1" duration="2" media="$RepresentationID$-$Number$.m4s" initialization="i.mp4"/>`
	build := func(asAttrs, repID, extraAS, extraPeriod string) string {
		if asAttrs != "" {
			asAttrs = " " + asAttrs
		}
		return `<MPD xmlns="urn:mpeg:dash:schema:mpd:2011" type="static" mediaPresentationDuration="PT4S" minBufferTime="PT2S" profiles="urn:mpeg:dash:profile:isoff-live:2011"><Period id="p0" start="PT0S" duration="PT4S">` + extraPeriod + `<AdaptationSet id="1" contentType="video" mimeType="video/mp4"` + asAttrs + `>` + extraAS + seg + `<Representation id="` + repID + `" bandwidth="1000"/></AdaptationSet></Period></MPD>`
	}
	base := build("", "v", "", "")
	valid := build(`group="2" par="16:9" segmentAlignment="true" subsegmentAlignment="2" startWithSAP="6" subsegmentStartsWithSAP="0"`, "clip-1",
		`<ContentComponent id="101" par="4:3"/>`,
		`<EventStream schemeIdUri="urn:test:events" timescale="1000"><Event id="1" presentationTime="0" duration="2"/></EventStream>`)
	allNewCodes := []string{"adaptation-id", "attr-number", "attr-format", "attr-bool", "rep-id", "eventstream"}
	if vs := Validate(mustParseDashValidate(t, valid)); len(vs) != 0 {
		for _, code := range allNewCodes {
			if dashHasViolation(vs, code) {
				t.Errorf("valid attribute fixture flagged %s: %s", code, dashViolationSummary(vs))
			}
		}
	}

	cases := []struct {
		name string
		raw  string
		code string
	}{
		{"adaptation-id-noninteger", strings.Replace(base, `AdaptationSet id="1"`, `AdaptationSet id="as1"`, 1), "adaptation-id"},
		{"adaptation-group-noninteger", strings.Replace(base, `AdaptationSet id="1"`, `AdaptationSet id="1" group="x"`, 1), "attr-number"},
		{"adaptation-par-bad", strings.Replace(base, `contentType="video"`, `contentType="video" par="16x9"`, 1), "attr-format"},
		{"adaptation-segment-alignment-bad", strings.Replace(base, `contentType="video"`, `contentType="video" segmentAlignment="yes"`, 1), "attr-bool"},
		{"adaptation-subsegment-alignment-bad", strings.Replace(base, `contentType="video"`, `contentType="video" subsegmentAlignment="maybe"`, 1), "attr-bool"},
		{"adaptation-startwithsap-out-of-range", strings.Replace(base, `contentType="video"`, `contentType="video" startWithSAP="7"`, 1), "attr-number"},
		{"adaptation-subsegment-sap-bad", strings.Replace(base, `contentType="video"`, `contentType="video" subsegmentStartsWithSAP="x"`, 1), "attr-number"},
		{"rep-id-whitespace", strings.Replace(base, `id="v"`, `id="bad id"`, 1), "rep-id"},
		{"content-component-par-bad", build("", "v", `<ContentComponent id="101" par="4x3"/>`, ""), "attr-format"},
		{"event-id-noninteger", build("", "v", "", `<EventStream schemeIdUri="urn:test:events" timescale="1000"><Event id="e1" presentationTime="0" duration="2"/></EventStream>`), "eventstream"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			vs := Validate(mustParseDashValidate(t, tc.raw))
			if !dashHasViolation(vs, tc.code) {
				t.Errorf("missing %s: %s", tc.code, dashViolationSummary(vs))
			}
		})
	}
}
