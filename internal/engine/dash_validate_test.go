package engine

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"liveprobe/internal/dash"
	"liveprobe/internal/model"
)

type dashValidateServer struct {
	mpd     string
	vttHits int
}

func newDashValidateServer(t *testing.T, mpd string) (*httptest.Server, *dashValidateServer) {
	t.Helper()
	state := &dashValidateServer{mpd: mpd}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/manifest.mpd":
			w.Header().Set("Content-Type", "application/dash+xml")
			fmt.Fprint(w, state.mpd)
		case "/sub.vtt":
			state.vttHits++
			w.Header().Set("Content-Type", "text/vtt")
			fmt.Fprint(w, "WEBVTT\n\n00:00.000 --> 00:02.000\nhello\n")
		default:
			http.NotFound(w, r)
		}
	}))
	return srv, state
}

const engineValidDASHMPD = `<?xml version="1.0"?>
<MPD xmlns="urn:mpeg:dash:schema:mpd:2011" type="static" mediaPresentationDuration="PT4S" minBufferTime="PT2S" profiles="urn:mpeg:dash:profile:isoff-main:2011">
  <Period id="p0" start="PT0S" duration="PT4S">
    <AdaptationSet contentType="text" mimeType="text/vtt" lang="en">
      <Representation id="sub" bandwidth="256"><BaseURL>sub.vtt</BaseURL></Representation>
    </AdaptationSet>
  </Period>
</MPD>`

func TestDASHEngineMPDValidationFeature(t *testing.T) {
	srv, st := newDashValidateServer(t, engineValidDASHMPD)
	defer srv.Close()
	cfg := DefaultConfig()
	cfg.URL = srv.URL + "/manifest.mpd"
	cfg.Segments = 1
	cfg.Concurrency = 2
	eng := New(cfg)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	eng.Start(ctx)
	eng.Wait()
	snap := eng.Snapshot()
	if snap.Status != "complete" || snap.Error != "" {
		t.Fatalf("status=%s err=%s issues=%+v", snap.Status, snap.Error, snap.Issues)
	}
	if st.vttHits < 1 {
		t.Errorf("sidecar not fetched")
	}
	foundFeat := false
	for _, f := range snap.Features {
		if f.Name == "MPD validation" && f.Status == "yes" && strings.Contains(f.Detail, "ISO 23009-1") {
			foundFeat = true
		}
	}
	if !foundFeat {
		t.Errorf("MPD validation feature missing/wrong: %+v", snap.Features)
	}
	for _, is := range snap.Issues {
		if strings.HasPrefix(is.Code, "dash-spec-") {
			t.Errorf("unexpected dash structural issue: %+v", is)
		}
	}
	foundConf := false
	for _, c := range snap.Conformance.Checks {
		if c.ID == "dash.mpd-structure" {
			foundConf = true
			if c.Status != "pass" {
				t.Errorf("dash.mpd-structure=%+v want pass", c)
			}
		}
	}
	if !foundConf {
		t.Errorf("missing dash.mpd-structure conformance check")
	}
}

func TestDASHEngineMPDValidationIssues(t *testing.T) {
	badMPD := `<?xml version="1.0"?>
<MPD xmlns="urn:mpeg:dash:schema:mpd:2011" type="static" mediaPresentationDuration="PT4S">
  <UTCTiming schemeIdUri="urn:example:utc" value="x"/>
  <Period id="p0" start="PT0S" duration="PT4S">
    <AdaptationSet id="1" contentType="text" mimeType="text/vtt" lang="en">
      <Role schemeIdUri="urn:mpeg:dash:role:2011" value="bogus"/>
      <Representation id="sub" bandwidth="256"><BaseURL>sub.vtt</BaseURL></Representation>
    </AdaptationSet>
    <AdaptationSet id="1" contentType="text" mimeType="text/vtt" lang="fr">
      <Representation id="sub2" bandwidth="256"><BaseURL>sub.vtt</BaseURL></Representation>
    </AdaptationSet>
  </Period>
</MPD>`
	srv, _ := newDashValidateServer(t, badMPD)
	defer srv.Close()
	cfg := DefaultConfig()
	cfg.URL = srv.URL + "/manifest.mpd"
	cfg.Segments = 1
	cfg.Concurrency = 2
	eng := New(cfg)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	eng.Start(ctx)
	eng.Wait()
	snap := eng.Snapshot()
	if snap.Status != "complete" || snap.Error != "" {
		t.Fatalf("status=%s err=%s issues=%+v", snap.Status, snap.Error, snap.Issues)
	}
	wantCodes := map[string]bool{
		"dash-spec-mpd-minbuffer":     false,
		"dash-spec-mpd-utc":           false,
		"dash-spec-role":              false,
		"dash-spec-adaptation-id":     false,
		"dash-spec-mpd-xsd-attribute": false,
		"dash-spec-mpd-xsd-element":   false,
	}
	for _, is := range snap.Issues {
		if _, ok := wantCodes[is.Code]; ok {
			if is.Severity != model.SevWarn {
				t.Errorf("issue %s severity=%s want warn", is.Code, is.Severity)
			}
			wantCodes[is.Code] = true
		}
	}
	for code, ok := range wantCodes {
		if !ok {
			t.Errorf("missing issue %s; issues=%+v", code, snap.Issues)
		}
	}
	foundFeat := false
	for _, f := range snap.Features {
		if f.Name == "MPD validation" && f.Status == "warn" && strings.Contains(f.Detail, "structural violation") {
			foundFeat = true
		}
	}
	if !foundFeat {
		t.Errorf("MPD validation feature not warn: %+v", snap.Features)
	}
	foundConf := false
	for _, c := range snap.Conformance.Checks {
		if c.ID == "dash.mpd-structure" {
			foundConf = true
			if c.Status != "warn" || !strings.Contains(c.Detail, "dash-spec-") {
				t.Errorf("dash.mpd-structure=%+v want warn with issue detail", c)
			}
		}
	}
	if !foundConf {
		t.Errorf("missing dash.mpd-structure conformance check")
	}
}

func TestSetDashViolationsLockedReplaces(t *testing.T) {
	e := &Engine{issueIdx: map[string]int{}}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.addIssueLocked(model.SevWarn, "dash-spec-old", "", "old", "old")
	e.addIssueLocked(model.SevWarn, "keep-code", "", "keep", "keep")
	e.addIssueLocked(model.SevWarn, "hls-spec-master", "", "master", "master")
	doc, err := dash.Parse([]byte(`<?xml version="1.0"?><MPD xmlns="urn:mpeg:dash:schema:mpd:2011" type="static"><Period id="p"></Period></MPD>`), "https://example.test/m.mpd")
	if err != nil {
		t.Fatal(err)
	}
	e.setDashViolationsLocked(doc)
	joined := ""
	for _, is := range e.issues {
		joined += is.Code + "|" + is.Message + "\n"
	}
	if strings.Contains(joined, "dash-spec-old") {
		t.Errorf("stale dash issue not removed:\n%s", joined)
	}
	for _, want := range []string{"dash-spec-mpd-minbuffer|", "dash-spec-mpd-duration|", "keep-code|", "hls-spec-master|"} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing %q in:\n%s", want, joined)
		}
	}
	e.setDashViolationsLocked(nil)
	joined = ""
	for _, is := range e.issues {
		joined += is.Code + "\n"
	}
	if strings.Contains(joined, "dash-spec-") {
		t.Errorf("dash issues not cleared: %s", joined)
	}
	if !strings.Contains(joined, "keep-code") || !strings.Contains(joined, "hls-spec-master") {
		t.Errorf("unrelated issues lost: %s", joined)
	}
}

func TestDASHEngineDescriptorsFeatureAndSummary(t *testing.T) {
	mpd := `<?xml version="1.0"?>
<MPD xmlns="urn:mpeg:dash:schema:mpd:2011" type="static" mediaPresentationDuration="PT4S" minBufferTime="PT2S" profiles="urn:mpeg:dash:profile:isoff-main:2011">
  <ProgramInformation lang="en"><Title>Demo</Title><Source>Test</Source></ProgramInformation>
  <Period id="p0" start="PT0S" duration="PT4S">
    <AdaptationSet id="1" contentType="text" mimeType="text/vtt" lang="en">
      <GroupLabel id="1" lang="en">Captions</GroupLabel>
      <Label id="1" lang="en">English captions</Label>
      <Accessibility schemeIdUri="urn:example:acc" value="1"/>
      <Role schemeIdUri="urn:mpeg:dash:role:2011" value="subtitle"/>
      <Rating schemeIdUri="urn:example:rating" value="PG"/>
      <Viewpoint schemeIdUri="urn:example:view" value="main"/>
      <ContentComponent id="101" lang="fr" contentType="application" tag="cc">
        <Accessibility schemeIdUri="urn:example:cc-acc" value="1"/>
      </ContentComponent>
      <Representation id="sub" bandwidth="256">
        <BaseURL>sub.vtt</BaseURL>
        <SubRepresentation level="0" bandwidth="128"/>
      </Representation>
    </AdaptationSet>
    <Subset id="s1" contains="1"/>
  </Period>
</MPD>`
	srv, st := newDashValidateServer(t, mpd)
	defer srv.Close()
	cfg := DefaultConfig()
	cfg.URL = srv.URL + "/manifest.mpd"
	cfg.Segments = 1
	cfg.Concurrency = 2
	eng := New(cfg)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	eng.Start(ctx)
	eng.Wait()
	snap := eng.Snapshot()
	if snap.Status != "complete" || snap.Error != "" {
		t.Fatalf("status=%s err=%s issues=%+v", snap.Status, snap.Error, snap.Issues)
	}
	if st.vttHits < 1 {
		t.Errorf("sidecar not fetched")
	}
	for _, is := range snap.Issues {
		if strings.HasPrefix(is.Code, "dash-spec-") {
			t.Errorf("unexpected structural issue: %+v", is)
		}
	}
	foundFeat := false
	for _, f := range snap.Features {
		if f.Name == "DASH descriptors" && f.Status == "yes" &&
			strings.Contains(f.Detail, "ProgramInformation=1") &&
			strings.Contains(f.Detail, "labels=2") &&
			strings.Contains(f.Detail, "accessibility=1") &&
			strings.Contains(f.Detail, "viewpoints=1") &&
			strings.Contains(f.Detail, "ratings=1") &&
			strings.Contains(f.Detail, "subRepresentations=1") &&
			strings.Contains(f.Detail, "contentComponents=1") {
			foundFeat = true
		}
	}
	if !foundFeat {
		t.Errorf("DASH descriptors feature missing/wrong: %+v", snap.Features)
	}
	var root *model.ManifestInfo
	for _, mf := range snap.Manifests {
		if mf.ID == "root" {
			root = mf
			break
		}
	}
	if root == nil {
		t.Fatalf("root manifest missing: %+v", snap.Manifests)
	}
	var sections string
	for _, sec := range root.Sections {
		if sec.Title == "MPD" || sec.Title == "Periods" || sec.Title == "Representations" {
			for _, row := range sec.Rows {
				sections += row.Key + "=" + row.Value + "\n"
			}
		}
	}
	for _, want := range []string{"ProgramInformation=", "lang=en", "subsets=s1(contains=[1])", "labels=", "accessibility=1", "viewpoints=1", "ratings=1", "components=1", "subRepresentations=1"} {
		if !strings.Contains(sections, want) {
			t.Errorf("DASH summary missing %q:\n%s", want, sections)
		}
	}
}
