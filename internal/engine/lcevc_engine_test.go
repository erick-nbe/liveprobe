package engine

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"liveprobe/internal/model"
)

func TestDASHEngineLCEVCEnhancementLayer(t *testing.T) {
	initData, err := os.ReadFile("testdata/lcevc/init_lvc1.mp4")
	if err != nil {
		t.Fatal(err)
	}
	segData, err := os.ReadFile("testdata/lcevc/seg1.m4s")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/manifest.mpd":
			w.Header().Set("Content-Type", "application/dash+xml")
			fmt.Fprint(w, `<?xml version="1.0"?>
<MPD xmlns="urn:mpeg:dash:schema:mpd:2011" type="static" mediaPresentationDuration="PT0.06S" minBufferTime="PT0.06S">
  <Period id="p0" start="PT0S" duration="PT0.06S">
    <AdaptationSet contentType="video" mimeType="video/mp4" codecs="lvc1" width="1920" height="1080" frameRate="30">
      <SegmentTemplate timescale="15360" duration="1024" startNumber="1" media="seg$Number$.m4s" initialization="init.mp4"/>
      <Representation id="enh" bandwidth="4392488" width="1920" height="1080" codecs="lvc1"/>
    </AdaptationSet>
  </Period>
</MPD>`)
		case "/init.mp4":
			w.Header().Set("Content-Type", "video/mp4")
			w.Write(initData)
		case "/seg1.m4s":
			w.Header().Set("Content-Type", "video/iso.segment")
			w.Write(segData)
		default:
			http.NotFound(w, r)
		}
	}))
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
	if len(snap.Variants) != 1 || !snap.Variants[0].LCEVC || snap.Variants[0].Valid < 2 || snap.Variants[0].Failed != 0 {
		t.Fatalf("LCEVC variant wrong: %+v issues=%+v", snap.Variants, snap.Issues)
	}
	segFound := false
	for _, r := range snap.Segments {
		if r.Kind != model.KindSegment {
			continue
		}
		segFound = true
		if !r.Valid || r.LCEVCPictures != 2 || r.LCEVCKeyframes != 1 || r.LCEVCEncodedBlocks != 2 ||
			r.LCEVCEncodedBytes != 1656 || r.LCEVCParamSets != 2 ||
			r.LCEVCConfigErrors != 0 || r.LCEVCSampleErrors != 0 {
			t.Errorf("LCEVC segment stats wrong: %+v", r)
		}
	}
	if !segFound {
		t.Fatalf("no segment result: %+v", snap.Segments)
	}
	featOK := false
	for _, f := range snap.Features {
		if f.Name == "LCEVC Enhancement" && f.Status == "yes" &&
			strings.Contains(f.Detail, "lvc1 1920x1080 LCEVC Main L2 4:2:0 8-bit") &&
			strings.Contains(f.Detail, "base-ref=[1]") &&
			strings.Contains(f.Detail, "2 pictures / 1 IDR / 2 encoded block(s) 1.6 KiB") {
			featOK = true
		}
	}
	if !featOK {
		t.Errorf("LCEVC Enhancement feature detail wrong: %+v", snap.Features)
	}
	for _, is := range snap.Issues {
		if strings.HasPrefix(is.Code, "lcevc") && (is.Severity == model.SevWarn || is.Severity == model.SevError) {
			t.Errorf("unexpected LCEVC issue: %+v", is)
		}
	}
}
