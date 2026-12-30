package engine

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"liveprobe/internal/model"
)

func TestParseSubtitlePreviewFramesVTT(t *testing.T) {
	vtt := "\xef\xbb\xbfWEBVTT\n\nNOTE comment block\nmust be ignored\n\n00:00:01.000 --> 00:00:03.500 align:middle\n<v Speaker><c.yellow>Hello &amp; welcome</c></v>\nsecond line\n\n00:00:04.000 --> 00:00:05.250\nBye\n"
	res := &model.SegmentResult{VariantID: "v", VariantName: "subs", Container: "WebVTT", Mime: "text/vtt", Sequence: 2}
	frames := parseSubtitlePreviewFrames(res, []byte(vtt), 12)
	if len(frames) != 2 {
		t.Fatalf("frames=%d want 2: %+v", len(frames), frames)
	}
	f := frames[0]
	if f.Kind != "text" || f.Label != "cue 1" || f.StartSec != 1.0 || f.EndSec != 3.5 {
		t.Errorf("cue 1 metadata=%+v", f)
	}
	if !strings.Contains(f.Text, "Hello & welcome") || !strings.Contains(f.Text, "second line") || !strings.Contains(f.Text, "00:00:01.000") {
		t.Errorf("cue 1 text=%q", f.Text)
	}
	if frames[1].Label != "cue 2" || !strings.Contains(frames[1].Text, "Bye") {
		t.Errorf("cue 2=%+v", frames[1])
	}
}

func TestParseSubtitlePreviewFramesTTML(t *testing.T) {
	ttml := `<?xml version="1.0"?><tt xmlns="http://www.w3.org/ns/ttml"><body><div>
<p begin="00:00:01.000" end="00:00:03.000">Hello <span>world</span></p>
<p begin="4s" end="5.5s">Second &amp; cue</p>
</div></body></tt>`
	res := &model.SegmentResult{VariantID: "v", VariantName: "subs", Container: "TTML", Mime: "application/ttml+xml"}
	frames := parseSubtitlePreviewFrames(res, []byte(ttml), 12)
	if len(frames) != 2 {
		t.Fatalf("frames=%d want 2: %+v", len(frames), frames)
	}
	if !strings.Contains(frames[0].Text, "Hello world") || frames[0].StartSec != 1 || frames[0].EndSec != 3 {
		t.Errorf("ttml cue 1=%+v", frames[0])
	}
	if !strings.Contains(frames[1].Text, "Second & cue") || frames[1].StartSec != 4 || frames[1].EndSec != 5.5 {
		t.Errorf("ttml cue 2=%+v", frames[1])
	}
}

func TestDASHEngineSubtitlePreview(t *testing.T) {
	vtt := "WEBVTT\n\n00:00:00.000 --> 00:00:02.000\nHello subtitle\n\n00:00:02.000 --> 00:00:04.000\nSecond line\n"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/manifest.mpd":
			w.Header().Set("Content-Type", "application/dash+xml")
			fmt.Fprint(w, `<?xml version="1.0"?>
<MPD xmlns="urn:mpeg:dash:schema:mpd:2011" type="static" mediaPresentationDuration="PT4S" minBufferTime="PT2S">
  <Period id="p0" start="PT0S" duration="PT4S">
    <AdaptationSet contentType="text" mimeType="text/vtt" lang="en" codecs="wvtt">
      <Representation id="subs" bandwidth="256"><BaseURL>captions.vtt</BaseURL></Representation>
    </AdaptationSet>
  </Period>
</MPD>`)
		case "/captions.vtt":
			w.Header().Set("Content-Type", "text/vtt")
			fmt.Fprint(w, vtt)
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
		t.Fatalf("status=%s err=%s", snap.Status, snap.Error)
	}
	if len(snap.Previews) != 2 {
		t.Fatalf("subtitle previews=%d want 2: %+v issues=%+v", len(snap.Previews), snap.Previews, snap.Issues)
	}
	for i, p := range snap.Previews {
		if p.Kind != "text" || p.Mime != "text/vtt" || p.Label != fmt.Sprintf("cue %d", i+1) || p.VariantName == "" {
			t.Errorf("text preview %d metadata=%+v", i, p)
		}
	}
	if !strings.Contains(snap.Previews[0].Text, "Hello subtitle") || !strings.Contains(snap.Previews[1].Text, "Second line") {
		t.Errorf("subtitle preview texts=%+v", snap.Previews)
	}
	found := false
	for _, f := range snap.Features {
		if f.Name == "Preview frames" && strings.Contains(f.Detail, "2 subtitle cue(s)") {
			found = true
		}
	}
	if !found {
		t.Errorf("Preview frames feature missing subtitle cues: %+v", snap.Features)
	}
}
