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
    <Subset id="s1" contains="1 2"/>
    <AdaptationSet id="1" contentType="video" mimeType="video/mp4" codecs="avc1.64001f" lang="en" par="16:9">
      <Accessibility schemeIdUri="urn:mpeg:dash:role:2011" value="sign"/>
      <Role schemeIdUri="urn:mpeg:dash:role:2011" value="main"/>
      <Viewpoint schemeIdUri="urn:mpeg:dash:viewpoint:2011" value="front"/>
      <Rating schemeIdUri="urn:mpeg:dash:rating:2011" value="PG"/>
      <Label id="1" lang="en">Main camera</Label>
      <GroupLabel id="1" lang="en">Cameras</GroupLabel>
      <FramePacking schemeIdUri="urn:mpeg:dash:14496:10:frame_packing_arrangement_type:2011" value="1"/>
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
          <EssentialProperty schemeIdUri="urn:example:sub-essential"/>
          <ContentProtection schemeIdUri="urn:mpeg:dash:mp4protection:2011" value="cenc"/>
        </SubRepresentation>
      </Representation>
    </AdaptationSet>
    <AdaptationSet id="2" contentType="audio" mimeType="audio/mp4" codecs="mp4a.40.2" lang="en" audioSamplingRate="48000">
      <Role schemeIdUri="urn:mpeg:dash:role:2011" value="emergency"/>
      <Accessibility schemeIdUri="urn:example:audio-acc" value="description"/>
      <Label id="1" lang="fr">Piste principale</Label>
      <AudioChannelConfiguration schemeIdUri="urn:mpeg:dash:23003:3:audio_channel_configuration:2011" value="2"/>
      <SegmentTemplate timescale="1" duration="2" media="$RepresentationID$-$Number$.m4a" initialization="$RepresentationID$-init.mp4"/>
      <Representation id="a1" bandwidth="64000"/>
    </AdaptationSet>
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
	_ = goodVideo
	_ = strings.TrimSpace("")
}
