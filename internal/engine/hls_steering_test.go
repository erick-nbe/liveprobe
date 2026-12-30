package engine

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"liveprobe/internal/dash"
	"liveprobe/internal/hls"
	"liveprobe/internal/model"
)

func TestHLSBuildMasterViewPathwaysAndClones(t *testing.T) {
	m := &hls.Master{
		Steering: &hls.ContentSteering{ServerURI: "https://master.example/steer.json", PathwayID: "A"},
		Variants: []hls.Variant{
			{URI: "https://a.example/live/v360.m3u8?token=a&foo=1", Bandwidth: 800000, Width: 640, Height: 360, Audio: "aud", PathwayID: "A", StableVariantID: "var-360"},
			{URI: "https://a.example/live/v720.m3u8?token=a", Bandwidth: 2000000, Width: 1280, Height: 720, Audio: "aud", PathwayID: "A", StableVariantID: "var-720"},
			{URI: "https://b.example/live/v360.m3u8", Bandwidth: 800000, Width: 640, Height: 360, Audio: "audb", PathwayID: "B", StableVariantID: "b-360"},
			{URI: "https://default.example/live/v240.m3u8", Bandwidth: 400000, Width: 426, Height: 240, Audio: "audd"},
		},
		IFrameVariants: []hls.IFrameVariant{
			{URI: "https://a.example/iframe-a.m3u8", Bandwidth: 100000, Width: 640, Height: 360, PathwayID: "A", StableVariantID: "iframe-a"},
		},
		Media: []hls.Media{
			{Type: "AUDIO", GroupID: "aud", Name: "English", Language: "en", StableRenditionID: "aud-en", URI: "https://a.example/audio/en.m3u8?token=a"},
			{Type: "AUDIO", GroupID: "aud", Name: "Spanish", Language: "es", StableRenditionID: "aud-es", URI: "https://a.example/audio/es.m3u8?token=a"},
			{Type: "AUDIO", GroupID: "audb", Name: "French", Language: "fr", StableRenditionID: "aud-fr", URI: "https://b.example/audio/fr.m3u8?token=b"},
			{Type: "AUDIO", GroupID: "orphan", Name: "Unreferenced", URI: "https://shared.example/orphan.m3u8"},
		},
		ImageVariants: []hls.ImageVariant{{URI: "https://img.example/tiles.m3u8", Bandwidth: 5000, Width: 64, Height: 36, Codecs: "jpeg"}},
	}
	resp, err := dash.ParseContentSteeringResponse([]byte(`{
		"VERSION":1,"TTL":120,"RELOAD-URI":"/steer2.json","PATHWAY-PRIORITY":["C","B","A"],
		"PATHWAY-CLONES":[
			{"BASE-ID":"A","ID":"C","URI-REPLACEMENT":{
				"HOST":"cdn-c.example","PARAMS":{"token":"new","z":"9"},
				"PER-VARIANT-URIS":{"var-720":"https://special.example/v720.m3u8"},
				"PER-RENDITION-URIS":{"aud-en":"https://special.example/en.m3u8"}
			}},
			{"BASE-ID":"missing","ID":"BAD","URI-REPLACEMENT":{"HOST":"bad.example"}}
		]
	}`))
	if err != nil {
		t.Fatal(err)
	}
	view, selected, avail := buildHLSMasterView(m, resp, "", "A")
	if selected != "C" {
		t.Fatalf("selected=%q want C (available=%v)", selected, avail)
	}
	if strings.Join(avail, ",") != "A,B,C,." && strings.Join(avail, ",") != ".,A,B,C" {
		t.Errorf("available=%v", avail)
	}
	if len(view.Variants) != 2 || view.Variants[0].PathwayID != "C" || view.Variants[1].PathwayID != "C" {
		t.Fatalf("cloned variants=%+v", view.Variants)
	}
	v0, v1 := view.Variants[0], view.Variants[1]
	u0, _ := url.Parse(v0.URI)
	if u0.Host != "cdn-c.example" || u0.Path != "/live/v360.m3u8" || u0.Query().Get("token") != "new" || u0.Query().Get("z") != "9" || u0.Query().Get("foo") != "1" {
		t.Errorf("clone variant host/params URI=%q", v0.URI)
	}
	if !strings.Contains(v0.URI, "foo=1&token=new&z=9") {
		t.Errorf("clone params not sorted/replaced: %q", v0.URI)
	}
	if v1.URI != "https://special.example/v720.m3u8" {
		t.Errorf("PER-VARIANT-URIS override=%q", v1.URI)
	}
	if len(view.IFrameVariants) != 1 || !strings.HasPrefix(view.IFrameVariants[0].URI, "https://cdn-c.example/iframe-a.m3u8") {
		t.Errorf("cloned iframe=%+v", view.IFrameVariants)
	}
	// Cloned group aud has both renditions; audb is excluded; unreferenced media stays.
	if len(view.Media) != 3 {
		t.Fatalf("cloned media=%+v want 3", view.Media)
	}
	if view.Media[0].URI != "https://special.example/en.m3u8" || view.Media[0].StableRenditionID != "aud-en" || view.Media[0].GroupID != "aud" {
		t.Errorf("cloned per-rendition media=%+v", view.Media[0])
	}
	u1, _ := url.Parse(view.Media[1].URI)
	if u1.Host != "cdn-c.example" || u1.Query().Get("token") != "new" || u1.Query().Get("z") != "9" {
		t.Errorf("cloned media host/params=%q", view.Media[1].URI)
	}
	if view.Media[2].Name != "Unreferenced" {
		t.Errorf("unreferenced media missing: %+v", view.Media)
	}
	if len(view.ImageVariants) != 1 {
		t.Errorf("image variants should pass through: %+v", view.ImageVariants)
	}

	// Priority skips unknown/clone-with-unknown-base IDs and chooses B.
	resp2 := &dash.ContentSteeringResponse{Version: 1, PathwayPriority: []string{"BAD", "UNKNOWN", "B", "A"}}
	viewB, selB, _ := buildHLSMasterView(m, resp2, "", "A")
	if selB != "B" || len(viewB.Variants) != 1 || viewB.Variants[0].PathwayID != "B" {
		t.Fatalf("pathway B view sel=%q variants=%+v", selB, viewB.Variants)
	}
	if len(viewB.Media) != 2 || viewB.Media[0].Name != "French" || viewB.Media[1].Name != "Unreferenced" {
		t.Errorf("pathway B media=%+v", viewB.Media)
	}

	// No response/current: initial pathway is used.
	viewI, selI, _ := buildHLSMasterView(m, nil, "", "A")
	if selI != "A" || len(viewI.Variants) != 2 || len(viewI.Media) != 3 {
		t.Errorf("initial pathway A sel=%q variants=%d media=%d", selI, len(viewI.Variants), len(viewI.Media))
	}
	// Unrecognized priority with no current/initial falls back to default pathway '.'.
	viewD, selD, _ := buildHLSMasterView(m, &dash.ContentSteeringResponse{Version: 1, PathwayPriority: []string{"NOPE"}}, "", "")
	if selD != "." || len(viewD.Variants) != 1 || viewD.Variants[0].PathwayID != "." {
		t.Errorf("default pathway fallback sel=%q variants=%+v", selD, viewD.Variants)
	}
}

func TestHLSContentSteeringHelpers(t *testing.T) {
	inline := "data:application/json;base64," + base64.StdEncoding.EncodeToString([]byte(`{"VERSION":1,"TTL":5,"PATHWAY-PRIORITY":["."]}`))
	b, err := decodeHLSDataURI(inline)
	if err != nil || !strings.Contains(string(b), `"PATHWAY-PRIORITY"`) {
		t.Fatalf("base64 data URI decode=%q err=%v", string(b), err)
	}
	pct := "data:application/json,%7B%22VERSION%22%3A1%7D"
	b, err = decodeHLSDataURI(pct)
	if err != nil || string(b) != `{"VERSION":1}` {
		t.Fatalf("percent data URI decode=%q err=%v", string(b), err)
	}
	if _, err := decodeHLSDataURI("data:bad"); err == nil {
		t.Errorf("bad data URI should fail")
	}
	got := addHLSContentSteeringQuery("https://s.example/steer.json?asset=1&_HLS_pathway=OLD", "A", 2500000)
	u, _ := url.Parse(got)
	if u.Query().Get("_HLS_pathway") != "A" || u.Query().Get("_HLS_throughput") != "2500000" || u.Query().Get("asset") != "1" {
		t.Errorf("query augmented URL=%q", got)
	}
	if addHLSContentSteeringQuery("data:application/json,x", "A", 1) != "data:application/json,x" {
		t.Errorf("data URI should not get query params")
	}
	if !validHLSPathwayID("CDN-A_1.2-x") || validHLSPathwayID("bad/id") || validHLSPathwayID("") {
		t.Errorf("pathway ID validation wrong")
	}
	if got := parseRetryAfterHeader("7", time.Now()); got != 7*time.Second {
		t.Errorf("Retry-After seconds=%v", got)
	}
	future := time.Now().Add(2 * time.Second).UTC().Truncate(time.Second)
	if got := parseRetryAfterHeader(future.Format(http.TimeFormat), time.Now()); got < time.Second || got > 3*time.Second {
		t.Errorf("Retry-After date=%v", got)
	}
}

func TestHLSEngineContentSteeringSwitchAndReload(t *testing.T) {
	seg, err := os.ReadFile("testdata/ts/seg1.ts")
	if err != nil {
		t.Fatal(err)
	}
	var (
		steeringHits atomic.Int64
		reloadHits   atomic.Int64
		bHits        atomic.Int64
		seenB        atomic.Bool
		mu           sync.Mutex
		steerQueries []string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/master.m3u8":
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			fmt.Fprint(w, "#EXTM3U\n#EXT-X-VERSION:8\n#EXT-X-CONTENT-STEERING:SERVER-URI=\"/steer.json\",PATHWAY-ID=\"A\"\n#EXT-X-STREAM-INF:BANDWIDTH=800000,RESOLUTION=640x360,CODECS=\"avc1.64001e\",PATHWAY-ID=\"A\"\n/a/live.m3u8\n#EXT-X-STREAM-INF:BANDWIDTH=800000,RESOLUTION=640x360,CODECS=\"avc1.64001e\",PATHWAY-ID=\"B\"\n/b/live.m3u8\n")
		case "/steer.json":
			steeringHits.Add(1)
			mu.Lock()
			steerQueries = append(steerQueries, r.URL.Query().Get("_HLS_pathway"))
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"VERSION":1,"TTL":0.25,"RELOAD-URI":"/steer2.json","PATHWAY-PRIORITY":["A","B"]}`)
		case "/steer2.json":
			reloadHits.Add(1)
			mu.Lock()
			steerQueries = append(steerQueries, r.URL.Query().Get("_HLS_pathway"))
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"VERSION":1,"TTL":60,"PATHWAY-PRIORITY":["B","A"]}`)
		case "/a/live.m3u8":
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			fmt.Fprint(w, "#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:1\n#EXT-X-MEDIA-SEQUENCE:1\n#EXTINF:1.0,\n/a/seg1.ts\n")
		case "/b/live.m3u8":
			bHits.Add(1)
			seenB.Store(true)
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			fmt.Fprint(w, "#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:1\n#EXT-X-MEDIA-SEQUENCE:1\n#EXTINF:1.0,\n/b/seg1.ts\n")
		case "/a/seg1.ts", "/b/seg1.ts":
			w.Header().Set("Content-Type", "video/mp2t")
			w.Write(seg)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	cfg := DefaultConfig()
	cfg.URL = srv.URL + "/master.m3u8"
	cfg.Segments = 1
	cfg.Concurrency = 4
	cfg.Poll = 100 * time.Millisecond
	eng := New(cfg)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	eng.Start(ctx)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if seenB.Load() && reloadHits.Load() > 0 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	eng.Stop()
	eng.Wait()
	snap := eng.Snapshot()
	if steeringHits.Load() < 1 || reloadHits.Load() < 1 || !seenB.Load() {
		t.Fatalf("steering fetch=%d reload=%d bHits=%d issue=%+v", steeringHits.Load(), reloadHits.Load(), bHits.Load(), snap.Issues)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(steerQueries) < 2 || steerQueries[0] != "A" {
		t.Errorf("steering _HLS_pathway queries=%v want first A", steerQueries)
	}
	foundCS, foundFeature, foundIssue := false, false, false
	for _, mf := range snap.Manifests {
		for _, sec := range mf.Sections {
			if sec.Title == "Content Steering" {
				foundCS = true
				vals := map[string]string{}
				for _, row := range sec.Rows {
					vals[row.Key] = row.Value
				}
				if vals["Applied pathway"] != "B" || !strings.Contains(vals["Pathway priority"], "B → A") || !strings.Contains(vals["Reload URI"], "/steer2.json") || vals["Manifest fetches"] != "2" {
					t.Errorf("steering section rows=%v", vals)
				}
			}
		}
	}
	for _, f := range snap.Features {
		if f.Name == "Content Steering" && f.Status == "yes" && strings.Contains(f.Detail, "pathway=B") && strings.Contains(f.Detail, "priority=B,A") {
			foundFeature = true
		}
	}
	for _, is := range snap.Issues {
		if is.Code == "steering-switch" && strings.Contains(is.Message, "A → B") {
			foundIssue = true
		}
	}
	if !foundCS || !foundFeature || !foundIssue {
		t.Errorf("steering summary missing details: cs=%v feature=%v issue=%v features=%+v issues=%+v", foundCS, foundFeature, foundIssue, snap.Features, snap.Issues)
	}
	// Runner URI should have moved to pathway B while keeping one logical variant.
	switched := false
	for _, v := range snap.Variants {
		if strings.Contains(v.PlaylistURL, "/b/live.m3u8") {
			switched = true
		}
	}
	if !switched {
		t.Errorf("variant playlist URL not updated to pathway B: %+v", snap.Variants)
	}
}

func TestHLSEngineContentSteeringDataInitialAndFallback(t *testing.T) {
	seg, err := os.ReadFile("testdata/ts/seg1.ts")
	if err != nil {
		t.Fatal(err)
	}
	var aHits, bHits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/a/v.m3u8":
			aHits.Add(1)
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			fmt.Fprint(w, "#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:1\n#EXT-X-PLAYLIST-TYPE:VOD\n#EXTINF:1.0,\n/a/seg.ts\n#EXT-X-ENDLIST\n")
		case "/b/v.m3u8":
			bHits.Add(1)
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			fmt.Fprint(w, "#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:1\n#EXT-X-PLAYLIST-TYPE:VOD\n#EXTINF:1.0,\n/b/seg.ts\n#EXT-X-ENDLIST\n")
		case "/a/seg.ts", "/b/seg.ts":
			w.Header().Set("Content-Type", "video/mp2t")
			w.Write(seg)
		case "/master-data.m3u8":
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			inline := `{"VERSION":1,"TTL":60,"PATHWAY-PRIORITY":["A","B"]}`
			uri := "data:application/json;base64," + base64.StdEncoding.EncodeToString([]byte(inline))
			fmt.Fprintf(w, "#EXTM3U\n#EXT-X-VERSION:8\n#EXT-X-CONTENT-STEERING:SERVER-URI=\"%s\",PATHWAY-ID=\"B\"\n#EXT-X-STREAM-INF:BANDWIDTH=800000,RESOLUTION=640x360,CODECS=\"avc1.64001e\",PATHWAY-ID=\"A\"\n/a/v.m3u8\n#EXT-X-STREAM-INF:BANDWIDTH=800000,RESOLUTION=640x360,CODECS=\"avc1.64001e\",PATHWAY-ID=\"B\"\n/b/v.m3u8\n", uri)
		case "/master-fail.m3u8":
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			fmt.Fprint(w, "#EXTM3U\n#EXT-X-VERSION:8\n#EXT-X-CONTENT-STEERING:SERVER-URI=\"/steer-500.json\",PATHWAY-ID=\"B\"\n#EXT-X-STREAM-INF:BANDWIDTH=800000,RESOLUTION=640x360,CODECS=\"avc1.64001e\",PATHWAY-ID=\"A\"\n/a/v.m3u8\n#EXT-X-STREAM-INF:BANDWIDTH=800000,RESOLUTION=640x360,CODECS=\"avc1.64001e\",PATHWAY-ID=\"B\"\n/b/v.m3u8\n")
		case "/steer-500.json":
			http.Error(w, "boom", http.StatusInternalServerError)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	// Inline data: SERVER-URI: priority picks A even though initial PATHWAY-ID is B.
	cfg := DefaultConfig()
	cfg.URL = srv.URL + "/master-data.m3u8"
	cfg.Segments = 1
	cfg.Concurrency = 4
	eng := New(cfg)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	eng.Start(ctx)
	eng.Wait()
	snap := eng.Snapshot()
	if aHits.Load() < 1 || bHits.Load() != 0 {
		t.Fatalf("data: steering priority should probe only A: a=%d b=%d status=%s issues=%+v", aHits.Load(), bHits.Load(), snap.Status, snap.Issues)
	}
	featureOK := false
	for _, f := range snap.Features {
		if f.Name == "Content Steering" && f.Status == "yes" && strings.Contains(f.Detail, "pathway=A") {
			featureOK = true
		}
	}
	if !featureOK {
		t.Errorf("data: steering feature missing pathway A: %+v", snap.Features)
	}

	// Steering fetch failure falls back to initial PATHWAY-ID B and reports warn.
	aHits.Store(0)
	bHits.Store(0)
	cfg2 := DefaultConfig()
	cfg2.URL = srv.URL + "/master-fail.m3u8"
	cfg2.Segments = 1
	cfg2.Concurrency = 4
	eng2 := New(cfg2)
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	eng2.Start(ctx2)
	eng2.Wait()
	snap2 := eng2.Snapshot()
	if bHits.Load() < 1 || aHits.Load() != 0 {
		t.Fatalf("failed steering should fall back to initial B: a=%d b=%d status=%s err=%s", aHits.Load(), bHits.Load(), snap2.Status, snap2.Error)
	}
	warnFeature, warnIssue := false, false
	for _, f := range snap2.Features {
		if f.Name == "Content Steering" && f.Status == "warn" && strings.Contains(f.Detail, "error=") && strings.Contains(f.Detail, "pathway=B") {
			warnFeature = true
		}
	}
	for _, is := range snap2.Issues {
		if is.Code == "steering-failed" && is.Severity == model.SevWarn {
			warnIssue = true
		}
	}
	if !warnFeature || !warnIssue {
		t.Errorf("steering failure reporting wrong: feature=%v issue=%v features=%+v issues=%+v", warnFeature, warnIssue, snap2.Features, snap2.Issues)
	}
	// Ensure the manifest JSON round-trips the steering section.
	if b, err := json.Marshal(snap2); err != nil || !strings.Contains(string(b), "steering-failed") {
		t.Errorf("snapshot JSON issue missing: err=%v", err)
	}
}

func TestHLSEngineContentSteeringClone(t *testing.T) {
	seg, err := os.ReadFile("testdata/ts/seg1.ts")
	if err != nil {
		t.Fatal(err)
	}
	var baseURL string
	var cloneHits, aHits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/master.m3u8":
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			fmt.Fprint(w, "#EXTM3U\n#EXT-X-VERSION:8\n#EXT-X-CONTENT-STEERING:SERVER-URI=\"/steer.json\",PATHWAY-ID=\"A\"\n#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID=\"aud\",NAME=\"English\",LANGUAGE=\"en\",STABLE-RENDITION-ID=\"aud-en\",URI=\"/a/audio.m3u8\"\n#EXT-X-STREAM-INF:BANDWIDTH=800000,RESOLUTION=320x180,CODECS=\"avc1.42c00c,mp4a.40.2\",AUDIO=\"aud\",PATHWAY-ID=\"A\",STABLE-VARIANT-ID=\"main\"\n/a/video.m3u8\n")
		case "/steer.json":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"VERSION":1,"TTL":60,"PATHWAY-PRIORITY":["C"],"PATHWAY-CLONES":[{"BASE-ID":"A","ID":"C","URI-REPLACEMENT":{"PER-VARIANT-URIS":{"main":"%s/clone/video.m3u8"},"PER-RENDITION-URIS":{"aud-en":"%s/clone/audio.m3u8"}}}]}`, baseURL, baseURL)
		case "/clone/video.m3u8":
			cloneHits.Add(1)
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			fmt.Fprint(w, "#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:1\n#EXT-X-PLAYLIST-TYPE:VOD\n#EXTINF:1.0,\n/clone/video.ts\n#EXT-X-ENDLIST\n")
		case "/clone/audio.m3u8":
			cloneHits.Add(1)
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			fmt.Fprint(w, "#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:1\n#EXT-X-PLAYLIST-TYPE:VOD\n#EXTINF:1.0,\n/clone/audio.ts\n#EXT-X-ENDLIST\n")
		case "/clone/video.ts", "/clone/audio.ts":
			w.Header().Set("Content-Type", "video/mp2t")
			w.Write(seg)
		case "/a/video.m3u8", "/a/audio.m3u8", "/a/segment.ts":
			aHits.Add(1)
			http.NotFound(w, r)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	baseURL = srv.URL
	cfg := DefaultConfig()
	cfg.URL = srv.URL + "/master.m3u8"
	cfg.Segments = 1
	cfg.Concurrency = 4
	eng := New(cfg)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	eng.Start(ctx)
	eng.Wait()
	snap := eng.Snapshot()
	if snap.Status != "complete" || snap.Error != "" {
		t.Fatalf("status=%s err=%s issues=%+v", snap.Status, snap.Error, snap.Issues)
	}
	if aHits.Load() != 0 || cloneHits.Load() < 2 {
		t.Fatalf("clone routing wrong: aHits=%d cloneHits=%d variants=%+v", aHits.Load(), cloneHits.Load(), snap.Variants)
	}
	foundVideo, foundAudio := false, false
	for _, v := range snap.Variants {
		if strings.Contains(v.PlaylistURL, "/clone/video.m3u8") {
			foundVideo = true
		}
		if strings.Contains(v.PlaylistURL, "/clone/audio.m3u8") {
			foundAudio = true
		}
	}
	if !foundVideo || !foundAudio {
		t.Errorf("clone variant URLs missing: video=%v audio=%v variants=%+v", foundVideo, foundAudio, snap.Variants)
	}
	foundFeat, foundSec := false, false
	for _, f := range snap.Features {
		if f.Name == "Content Steering" && f.Status == "yes" && strings.Contains(f.Detail, "pathway=C") && strings.Contains(f.Detail, "clones=1") {
			foundFeat = true
		}
	}
	for _, mf := range snap.Manifests {
		for _, sec := range mf.Sections {
			if sec.Title != "Content Steering" {
				continue
			}
			vals := map[string]string{}
			for _, row := range sec.Rows {
				vals[row.Key] = row.Value
			}
			if vals["Applied pathway"] == "C" && vals["Pathway clones"] == "1" && strings.Contains(vals["Recognized pathways"], "A") && strings.Contains(vals["Recognized pathways"], "C") {
				foundSec = true
			}
		}
	}
	if !foundFeat || !foundSec {
		t.Errorf("clone summary missing: feat=%v sec=%v features=%+v", foundFeat, foundSec, snap.Features)
	}
}

func TestHLSEngineContentSteeringGoneAnd429(t *testing.T) {
	seg, err := os.ReadFile("testdata/ts/seg1.ts")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name     string
		status   int
		retry    string
		wantText string
	}{
		{"410", http.StatusGone, "", "disabled=410"},
		{"429", http.StatusTooManyRequests, "3", "HTTP 429"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var steerHits atomic.Int64
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/master.m3u8":
					w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
					fmt.Fprint(w, "#EXTM3U\n#EXT-X-VERSION:8\n#EXT-X-CONTENT-STEERING:SERVER-URI=\"/steer.json\",PATHWAY-ID=\"A\"\n#EXT-X-STREAM-INF:BANDWIDTH=800000,RESOLUTION=320x180,CODECS=\"avc1.42c00c\",PATHWAY-ID=\"A\"\n/a/v.m3u8\n")
				case "/steer.json":
					steerHits.Add(1)
					if tc.retry != "" {
						w.Header().Set("Retry-After", tc.retry)
					}
					http.Error(w, "steering error", tc.status)
				case "/a/v.m3u8":
					w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
					fmt.Fprint(w, "#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:1\n#EXT-X-PLAYLIST-TYPE:VOD\n#EXTINF:1.0,\n/a/seg.ts\n#EXT-X-ENDLIST\n")
				case "/a/seg.ts":
					w.Header().Set("Content-Type", "video/mp2t")
					w.Write(seg)
				default:
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()
			cfg := DefaultConfig()
			cfg.URL = srv.URL + "/master.m3u8"
			cfg.Segments = 1
			cfg.Concurrency = 4
			eng := New(cfg)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			eng.Start(ctx)
			eng.Wait()
			snap := eng.Snapshot()
			if steerHits.Load() != 1 {
				t.Errorf("steering hits=%d want 1", steerHits.Load())
			}
			if len(snap.Variants) == 0 || snap.Variants[0].Failed > 0 {
				t.Errorf("fallback variant should still be probed: %+v", snap.Variants)
			}
			found := false
			for _, f := range snap.Features {
				if f.Name == "Content Steering" && f.Status == "warn" && strings.Contains(f.Detail, tc.wantText) && strings.Contains(f.Detail, "pathway=A") {
					found = true
				}
			}
			if !found {
				t.Errorf("Content Steering feature missing %q: %+v", tc.wantText, snap.Features)
			}
			issueFound := false
			for _, is := range snap.Issues {
				if is.Code == "steering-failed" && is.Severity == model.SevWarn {
					issueFound = true
				}
			}
			if !issueFound {
				t.Errorf("steering-failed issue missing: %+v", snap.Issues)
			}
			if tc.status == http.StatusGone {
				if snap.Head.URL == "" {
					t.Errorf("head URL missing")
				}
			}
		})
	}
}

func TestHLSEngineContentSteeringPenaltyFailover(t *testing.T) {
	seg, err := os.ReadFile("testdata/ts/seg1.ts")
	if err != nil {
		t.Fatal(err)
	}
	var aHits, bHits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/master.m3u8":
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			fmt.Fprint(w, "#EXTM3U\n#EXT-X-VERSION:8\n#EXT-X-CONTENT-STEERING:SERVER-URI=\"/steer.json\",PATHWAY-ID=\"A\"\n#EXT-X-STREAM-INF:BANDWIDTH=800000,RESOLUTION=320x180,CODECS=\"avc1.42c00c\",PATHWAY-ID=\"A\"\n/a/v.m3u8\n#EXT-X-STREAM-INF:BANDWIDTH=800000,RESOLUTION=320x180,CODECS=\"avc1.42c00c\",PATHWAY-ID=\"B\"\n/b/v.m3u8\n")
		case "/steer.json":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"VERSION":1,"TTL":60,"PATHWAY-PRIORITY":["A","B"]}`)
		case "/a/v.m3u8":
			aHits.Add(1)
			http.Error(w, "cdn a down", http.StatusBadGateway)
		case "/b/v.m3u8":
			bHits.Add(1)
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			fmt.Fprint(w, "#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:1\n#EXT-X-PLAYLIST-TYPE:VOD\n#EXTINF:1.0,\n/b/seg.ts\n#EXT-X-ENDLIST\n")
		case "/b/seg.ts":
			w.Header().Set("Content-Type", "video/mp2t")
			w.Write(seg)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	cfg := DefaultConfig()
	cfg.URL = srv.URL + "/master.m3u8"
	cfg.Segments = 1
	cfg.Concurrency = 4
	eng := New(cfg)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	eng.Start(ctx)
	done := make(chan struct{})
	go func() { eng.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		eng.Stop()
		<-done
	}
	snap := eng.Snapshot()
	if aHits.Load() == 0 || bHits.Load() == 0 {
		t.Fatalf("penalty failover did not reach B: aHits=%d bHits=%d issues=%+v", aHits.Load(), bHits.Load(), snap.Issues)
	}
	validB, failedA := false, false
	for _, v := range snap.Variants {
		if strings.Contains(v.PlaylistURL, "/b/v.m3u8") && v.Valid > 0 {
			validB = true
		}
		if strings.Contains(v.PlaylistURL, "/a/v.m3u8") && v.Status == "error" {
			failedA = true
		}
	}
	if !validB || !failedA {
		t.Errorf("penalty failover variants wrong: validB=%v failedA=%v variants=%+v", validB, failedA, snap.Variants)
	}
	penaltyIssue := false
	for _, is := range snap.Issues {
		if is.Code == "steering-switch" && strings.Contains(is.Message, "penalized pathway A") && strings.Contains(is.Message, "switched to B") {
			penaltyIssue = true
		}
	}
	if !penaltyIssue {
		t.Errorf("penalty switch issue missing: %+v", snap.Issues)
	}
	featOK := false
	for _, f := range snap.Features {
		if f.Name == "Content Steering" && strings.Contains(f.Detail, "pathway=B") && strings.Contains(f.Detail, "penalized=A") {
			featOK = true
		}
	}
	if !featOK {
		t.Errorf("penalty feature detail missing: %+v", snap.Features)
	}
}
