package engine

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

const cmafE2EMPD = `<?xml version="1.0"?>
<MPD xmlns="urn:mpeg:dash:schema:mpd:2011" type="static" mediaPresentationDuration="PT4S" minBufferTime="PT2S" profiles="urn:mpeg:dash:profile:cmaf:2019,urn:mpeg:dash:profile:isoff-live:2011">
  <Period id="p0" start="PT0S" duration="PT4S">
    <AdaptationSet id="1" contentType="video" mimeType="video/mp4" codecs="avc1.64001f" segmentAlignment="true" startWithSAP="1" width="160" height="90" frameRate="25" par="16:9">
      <SegmentTemplate timescale="1" duration="4" media="seg$Number$.m4s" initialization="init.mp4" startNumber="1"/>
      <Representation id="v" bandwidth="100000" width="160" height="90" frameRate="25" sar="1:1"/>
    </AdaptationSet>
  </Period>
</MPD>`

func TestDASHEngineCMAFBrandsAndSidx(t *testing.T) {
	initData, err := os.ReadFile("testdata/fmp4/aes_cbc_init.mp4")
	if err != nil {
		t.Fatal(err)
	}
	segData, err := os.ReadFile("testdata/fmp4/aes_cbc_seg.m4s")
	if err != nil {
		t.Fatal(err)
	}
	patchedInit := append([]byte(nil), initData...)
	if i := bytes.Index(patchedInit[:32], []byte("dash")); i >= 0 {
		copy(patchedInit[i:i+4], []byte("cmf2"))
	} else {
		t.Fatal("ftyp compatible brand 'dash' not found in fixture")
	}
	run := func(init []byte) map[string]string {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/manifest.mpd":
				w.Header().Set("Content-Type", "application/dash+xml")
				fmt.Fprint(w, cmafE2EMPD)
			case "/init.mp4":
				w.Header().Set("Content-Type", "video/mp4")
				w.Write(init)
			case "/seg1.m4s":
				w.Header().Set("Content-Type", "video/mp4")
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
		found := map[string]string{}
		for _, is := range snap.Issues {
			if is.Code == "cmaf-brand" || is.Code == "cmaf-sidx" {
				found[is.Code] = is.Message
			}
		}
		return found
	}
	bad := run(initData)
	if _, ok := bad["cmaf-brand"]; !ok || !strings.Contains(bad["cmaf-brand"], "cmfc/cmf2") {
		t.Errorf("CMAF init without structural brand not reported: %+v", bad)
	}
	if _, ok := bad["cmaf-sidx"]; ok {
		t.Errorf("valid sidx reported as cmaf-sidx: %+v", bad)
	}
	good := run(patchedInit)
	if len(good) != 0 {
		t.Errorf("CMAF-branded init + valid sidx reported issues: %+v", good)
	}
}
