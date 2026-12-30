package engine

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"liveprobe/internal/model"
	"time"
)

// TestDynamicSegmentList validates live scheduling for SegmentList dynamic MPDs
// (new SegmentURL entries appear across MPD refreshes and are picked up).
func TestDynamicSegmentList(t *testing.T) {
	seg1, err := os.ReadFile("testdata/ts/seg1.ts")
	if err != nil {
		t.Fatal(err)
	}
	seg2, err := os.ReadFile("testdata/ts/seg2.ts")
	if err != nil {
		t.Fatal(err)
	}
	var listHits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/list.mpd":
			n := listHits.Add(1)
			ast := time.Now().Add(-10 * time.Second).UTC().Format(time.RFC3339Nano)
			urls := `<SegmentURL media="/seg1.ts"/><SegmentURL media="/seg2.ts"/>`
			if n >= 2 {
				urls += `<SegmentURL media="/seg3.ts"/>`
			}
			w.Header().Set("Content-Type", "application/dash+xml")
			fmt.Fprintf(w, `<?xml version="1.0"?>
<MPD xmlns="urn:mpeg:dash:schema:mpd:2011" type="dynamic" availabilityStartTime="%s" minimumUpdatePeriod="PT0.2S" timeShiftBufferDepth="PT30S" minBufferTime="PT1S">
  <Period id="p0" start="PT0S">
    <AdaptationSet contentType="video" mimeType="video/mp2t">
      <SegmentList timescale="1000" duration="1000" startNumber="1">%s</SegmentList>
      <Representation id="v" bandwidth="300000"/>
    </AdaptationSet>
  </Period>
</MPD>`, ast, urls)
		case "/seg1.ts":
			w.Header().Set("Content-Type", "video/mp2t")
			w.Write(seg1)
		case "/seg2.ts", "/seg3.ts":
			w.Header().Set("Content-Type", "video/mp2t")
			w.Write(seg2)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cfg := DefaultConfig()
	cfg.URL = srv.URL + "/list.mpd"
	cfg.Segments = 2
	cfg.Concurrency = 8
	cfg.Poll = 60 * time.Millisecond
	cfg.Duration = 800 * time.Millisecond
	eng := New(cfg)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	eng.Start(ctx)
	eng.Wait()
	snap := eng.Snapshot()
	if snap.Status != "complete" {
		t.Fatalf("status=%s err=%s", snap.Status, snap.Error)
	}
	if listHits.Load() < 2 {
		t.Fatalf("MPD refresh hits=%d want >=2", listHits.Load())
	}
	validByURL := map[string]int{}
	for _, r := range snap.Segments {
		if r.Valid && r.Kind == "segment" {
			validByURL[r.URL]++
		}
	}
	for _, p := range []string{"/seg1.ts", "/seg2.ts", "/seg3.ts"} {
		if validByURL[srv.URL+p] != 1 {
			t.Errorf("segment %s valid downloads=%d want 1 (all=%v)", p, validByURL[srv.URL+p], validByURL)
		}
	}
	if len(snap.Variants) != 1 || snap.Variants[0].Valid < 3 {
		t.Errorf("variants=%+v", snap.Variants)
	}
	for _, is := range snap.Issues {
		if is.Code == "dash-mode" {
			t.Errorf("unexpected dash-mode warning: %s", is.Message)
		}
	}
	if snap.Head.Protocol != "DASH" || snap.Head.Mode != "live" {
		t.Errorf("head protocol=%s mode=%s", snap.Head.Protocol, snap.Head.Mode)
	}
}

// TestDynamicSegmentBase validates live scheduling for a SegmentBase dynamic
// MPD: init + sidx are fetched, subsegment byte ranges are derived from sidx and
// released according to availabilityStartTime + ATO.
func TestDynamicSegmentBase(t *testing.T) {
	file, err := os.ReadFile("testdata/fmp4/ondemand.mp4")
	if err != nil {
		t.Fatal(err)
	}
	ast := time.Now().Add(-2100 * time.Millisecond).UTC()
	astStr := ast.Format(time.RFC3339Nano)
	var indexHits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/dash/manifest.mpd":
			w.Header().Set("Content-Type", "application/dash+xml")
			fmt.Fprintf(w, `<?xml version="1.0"?>
<MPD xmlns="urn:mpeg:dash:schema:mpd:2011" type="dynamic" availabilityStartTime="%s" publishTime="%s" minimumUpdatePeriod="PT0.2S" timeShiftBufferDepth="PT30S" minBufferTime="PT1S" maxSegmentDuration="PT1S">
  <Period id="p0" start="PT0S">
    <AdaptationSet contentType="video" mimeType="video/mp4" codecs="avc1.42c00d" segmentAlignment="true" startWithSAP="1">
      <Representation id="v" bandwidth="300000" width="160" height="90">
        <BaseURL>ondemand.mp4</BaseURL>
        <SegmentBase timescale="12800" presentationTimeOffset="0" availabilityTimeOffset="0.5" availabilityTimeComplete="true" indexRange="771-858">
          <Initialization range="0-770"/>
        </SegmentBase>
      </Representation>
    </AdaptationSet>
  </Period>
</MPD>`, astStr, time.Now().UTC().Format(time.RFC3339Nano))
		case "/dash/ondemand.mp4":
			start, end := int64(0), int64(len(file)-1)
			if rng := r.Header.Get("Range"); strings.HasPrefix(rng, "bytes=") {
				parts := strings.SplitN(strings.TrimPrefix(rng, "bytes="), "-", 2)
				if len(parts) == 2 {
					if a, e1 := strconv.ParseInt(parts[0], 10, 64); e1 == nil {
						start = a
					}
					if b, e2 := strconv.ParseInt(parts[1], 10, 64); e2 == nil {
						end = b
					}
				}
				if end >= int64(len(file)) {
					end = int64(len(file)) - 1
				}
				if start < 0 || end < start || start >= int64(len(file)) {
					http.Error(w, "bad range", http.StatusRequestedRangeNotSatisfiable)
					return
				}
				if end == 858 {
					indexHits.Add(1)
				}
				w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(file)))
				w.Header().Set("Content-Length", strconv.FormatInt(end-start+1, 10))
				w.Header().Set("Accept-Ranges", "bytes")
				w.WriteHeader(http.StatusPartialContent)
				w.Write(file[start : end+1])
				return
			}
			w.Header().Set("Accept-Ranges", "bytes")
			w.Write(file)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cfg := DefaultConfig()
	cfg.URL = srv.URL + "/dash/manifest.mpd"
	cfg.Segments = 2
	cfg.Concurrency = 8
	cfg.Poll = 60 * time.Millisecond
	cfg.Duration = 2500 * time.Millisecond
	eng := New(cfg)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	eng.Start(ctx)
	eng.Wait()
	snap := eng.Snapshot()
	if snap.Status != "complete" {
		t.Fatalf("status=%s err=%s", snap.Status, snap.Error)
	}
	if len(snap.Variants) != 1 {
		t.Fatalf("variants=%d want 1: %+v", len(snap.Variants), snap.Variants)
	}
	v := snap.Variants[0]
	if v.Valid < 4 {
		t.Errorf("variant valid=%d want >=4 (sidx has 4 subsegments over 4s)", v.Valid)
	}
	initOK := false
	validSeq := map[int64]int64{}
	for _, r := range snap.Segments {
		if r.Kind == "init" && r.Valid {
			initOK = true
		}
		if r.Kind == "segment" && r.Valid {
			validSeq[r.Sequence]++
			if r.Range == "" || !strings.HasPrefix(r.Range, "bytes=") {
				t.Errorf("segment seq=%d missing byte-range: %+v", r.Sequence, r.Range)
			}
			if r.VideoSamples != 25 {
				t.Errorf("segment seq=%d video samples=%d want 25", r.Sequence, r.VideoSamples)
			}
		}
		if !r.Valid && r.Kind == "segment" {
			t.Logf("invalid seg seq=%d err=%s warn=%v url=%s range=%s", r.Sequence, r.Error, r.Warnings, r.URL, r.Range)
		}
	}
	if !initOK {
		t.Errorf("init segment was not loaded")
	}
	for seq := int64(1); seq <= 4; seq++ {
		if validSeq[seq] != 1 {
			t.Errorf("segment seq %d valid downloads=%d want 1 (all=%v)", seq, validSeq[seq], validSeq)
		}
	}
	if indexHits.Load() < 2 {
		t.Errorf("expected repeated sidx index refreshes, got %d", indexHits.Load())
	}
	if v.Errors != 0 {
		t.Errorf("variant errors=%d", v.Errors)
	}
}

// TestStaticSegmentBaseRepresentationIndexRange verifies SegmentBase with a
// RepresentationIndex element providing the index range (instead of
// SegmentBase@indexRange).
func TestStaticSegmentBaseRepresentationIndexRange(t *testing.T) {
	file, err := os.ReadFile("testdata/fmp4/ondemand.mp4")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/dash/manifest.mpd":
			w.Header().Set("Content-Type", "application/dash+xml")
			fmt.Fprint(w, `<?xml version="1.0"?>
<MPD xmlns="urn:mpeg:dash:schema:mpd:2011" type="static" mediaPresentationDuration="PT4S" minBufferTime="PT1S">
  <Period id="p0" start="PT0S">
    <AdaptationSet contentType="video" mimeType="video/mp4" codecs="avc1.42c00d" segmentAlignment="true" startWithSAP="1">
      <Representation id="v" bandwidth="300000" width="160" height="90">
        <BaseURL>ondemand.mp4</BaseURL>
        <SegmentBase timescale="12800" presentationTimeOffset="0">
          <RepresentationIndex range="771-858"/>
          <Initialization range="0-770"/>
        </SegmentBase>
      </Representation>
    </AdaptationSet>
  </Period>
</MPD>`)
		case "/dash/ondemand.mp4":
			start, end := int64(0), int64(len(file)-1)
			partial := false
			if rng := r.Header.Get("Range"); strings.HasPrefix(rng, "bytes=") {
				parts := strings.SplitN(strings.TrimPrefix(rng, "bytes="), "-", 2)
				a, e1 := strconv.ParseInt(parts[0], 10, 64)
				b := int64(len(file) - 1)
				if len(parts) > 1 && parts[1] != "" {
					if v, e2 := strconv.ParseInt(parts[1], 10, 64); e2 == nil {
						b = v
					}
				}
				if e1 != nil || a < 0 || b < a || a >= int64(len(file)) {
					http.Error(w, "bad range", http.StatusRequestedRangeNotSatisfiable)
					return
				}
				start, end, partial = a, b, true
				if end >= int64(len(file)) {
					end = int64(len(file)) - 1
				}
			}
			w.Header().Set("Accept-Ranges", "bytes")
			if partial {
				w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(file)))
				w.WriteHeader(http.StatusPartialContent)
			}
			w.Write(file[start : end+1])
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cfg := DefaultConfig()
	cfg.URL = srv.URL + "/dash/manifest.mpd"
	cfg.Segments = 2
	cfg.Concurrency = 6
	eng := New(cfg)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	eng.Start(ctx)
	eng.Wait()
	snap := eng.Snapshot()
	if snap.Status != "complete" || snap.Error != "" {
		t.Fatalf("status=%s err=%s", snap.Status, snap.Error)
	}
	validSeg, initOK := 0, false
	for _, r := range snap.Segments {
		if r.Kind == "init" && r.Valid {
			initOK = true
		}
		if r.Kind == "segment" && r.Valid {
			validSeg++
		}
		if !r.Valid {
			t.Logf("invalid %s err=%s warnings=%v range=%s", r.Kind, r.Error, r.Warnings, r.Range)
		}
	}
	if !initOK || validSeg != 2 {
		t.Errorf("initOK=%v validSeg=%d want 2 (results=%d)", initOK, validSeg, len(snap.Segments))
	}
	if len(snap.Variants) != 1 || snap.Variants[0].Valid != 3 {
		t.Errorf("variants=%+v", snap.Variants)
	}
}

// TestDASHEngineXLinkEventStreamResync validates xlink:href Period resolution
// through the engine HTTP client plus EventStream/Resync summary features.
func TestDASHEngineXLinkEventStreamResync(t *testing.T) {
	seg1, err := os.ReadFile("testdata/ts/seg1.ts")
	if err != nil {
		t.Fatal(err)
	}
	var remoteHits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/manifest.mpd":
			w.Header().Set("Content-Type", "application/dash+xml")
			fmt.Fprint(w, `<?xml version="1.0"?>
<MPD xmlns="urn:mpeg:dash:schema:mpd:2011" xmlns:xlink="http://www.w3.org/1999/xlink" type="static" mediaPresentationDuration="PT2S" minBufferTime="PT2S">
  <EventStream schemeIdUri="urn:example:events" timescale="1000"><Event presentationTime="500" messageData="hello"/></EventStream>
  <Period id="slot" start="PT0S" xlink:href="remote_period.xml" xlink:actuate="onLoad"/>
</MPD>`)
		case "/remote_period.xml":
			remoteHits.Add(1)
			w.Header().Set("Content-Type", "application/xml")
			fmt.Fprint(w, `<Period xmlns="urn:mpeg:dash:schema:mpd:2011"><AdaptationSet contentType="video" mimeType="video/mp2t"><Resync type="1" dT="1001"/><SegmentList timescale="1000" duration="1000"><SegmentURL media="/seg1.ts"/></SegmentList><Representation id="v" bandwidth="100000"/></AdaptationSet></Period>`)
		case "/seg1.ts":
			w.Header().Set("Content-Type", "video/mp2t")
			w.Write(seg1)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	cfg := DefaultConfig()
	cfg.URL = srv.URL + "/manifest.mpd"
	cfg.Segments = 2
	cfg.Concurrency = 4
	eng := New(cfg)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	eng.Start(ctx)
	eng.Wait()
	snap := eng.Snapshot()
	if snap.Status != "complete" || snap.Error != "" {
		t.Fatalf("status=%s err=%s", snap.Status, snap.Error)
	}
	if remoteHits.Load() != 1 {
		t.Errorf("remote xlink hits=%d want 1", remoteHits.Load())
	}
	if len(snap.Variants) != 1 || snap.Variants[0].Valid < 1 {
		t.Fatalf("xlink period variant not probed: %+v", snap.Variants)
	}
	feat := map[string]string{}
	for _, f := range snap.Features {
		feat[f.Name] = f.Status + "|" + f.Detail
	}
	for _, name := range []string{"EventStreams", "XLink", "Resync"} {
		if st, ok := feat[name]; !ok || !strings.HasPrefix(st, "yes") {
			t.Errorf("feature %s=%q ok=%v (all=%v)", name, st, ok, feat)
		}
	}
	if len(snap.Manifests) == 0 {
		t.Fatal("manifest missing")
	}
	foundES := false
	for _, sec := range snap.Manifests[0].Sections {
		if sec.Title == "EventStreams" && len(sec.Rows) == 1 && strings.Contains(sec.Rows[0].Value, "messageData=hello") {
			foundES = true
		}
	}
	if !foundES {
		t.Errorf("EventStream section missing/incorrect: %+v", snap.Manifests[0].Sections)
	}
	for _, is := range snap.Issues {
		if is.Code == "xlink-failed" {
			t.Errorf("unexpected xlink failure: %s", is.Message)
		}
	}
}

// TestStaticSegmentBaseWebM validates WebM/VP9+Opus DASH SegmentBase probing:
// init range parsing, Cues index -> cluster byte ranges, and native WebM
// cluster/block analysis.
func TestStaticSegmentBaseWebM(t *testing.T) {
	file, err := os.ReadFile("testdata/webm/webm_test.webm")
	if err != nil {
		t.Fatal(err)
	}
	// Fixture layout (see generator in README/testdata notes):
	//   init 0..663 (EBML+Segment headers+Info+Tracks), first Cluster at 664,
	//   Cues at 60366..60423, file size 60424. Segment payload starts at 48.
	const initRange = "0-663"
	const indexRange = "60366-60423"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/dash/manifest.mpd":
			w.Header().Set("Content-Type", "application/dash+xml")
			fmt.Fprintf(w, `<?xml version="1.0"?>
<MPD xmlns="urn:mpeg:dash:schema:mpd:2011" type="static" mediaPresentationDuration="PT3S" minBufferTime="PT1S">
  <Period id="p0" start="PT0S">
    <AdaptationSet contentType="video" mimeType="video/webm" codecs="vp09.00.10.08" segmentAlignment="true" startWithSAP="1">
      <Representation id="v" bandwidth="180000" width="160" height="90">
        <BaseURL>webm.webm</BaseURL>
        <SegmentBase timescale="1000" presentationTimeOffset="0" indexRange="%s">
          <Initialization range="%s"/>
        </SegmentBase>
      </Representation>
    </AdaptationSet>
  </Period>
</MPD>`, indexRange, initRange)
		case "/dash/webm.webm":
			start, end := int64(0), int64(len(file)-1)
			partial := false
			if rng := r.Header.Get("Range"); strings.HasPrefix(rng, "bytes=") {
				parts := strings.SplitN(strings.TrimPrefix(rng, "bytes="), "-", 2)
				a, e1 := strconv.ParseInt(parts[0], 10, 64)
				b := int64(len(file) - 1)
				if len(parts) > 1 && parts[1] != "" {
					if v, e2 := strconv.ParseInt(parts[1], 10, 64); e2 == nil {
						b = v
					}
				}
				if e1 != nil || a < 0 || b < a || a >= int64(len(file)) {
					http.Error(w, "bad range", http.StatusRequestedRangeNotSatisfiable)
					return
				}
				start, end, partial = a, b, true
				if end >= int64(len(file)) {
					end = int64(len(file)) - 1
				}
			}
			w.Header().Set("Accept-Ranges", "bytes")
			if partial {
				w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(file)))
				w.WriteHeader(http.StatusPartialContent)
			}
			w.Write(file[start : end+1])
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cfg := DefaultConfig()
	cfg.URL = srv.URL + "/dash/manifest.mpd"
	cfg.Segments = 2
	cfg.Concurrency = 6
	eng := New(cfg)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	eng.Start(ctx)
	eng.Wait()
	snap := eng.Snapshot()
	if snap.Status != "complete" || snap.Error != "" {
		t.Fatalf("status=%s err=%s", snap.Status, snap.Error)
	}
	if len(snap.Variants) != 1 {
		t.Fatalf("variants=%d want 1", len(snap.Variants))
	}
	v := snap.Variants[0]
	if v.Valid < 3 || v.Errors != 0 {
		t.Errorf("variant valid=%d errors=%d want valid>=3 errors=0 (%+v)", v.Valid, v.Errors, v)
	}
	if v.Container != "WebM" {
		t.Errorf("container=%q want WebM", v.Container)
	}
	initOK, segOK := false, 0
	for _, r := range snap.Segments {
		switch r.Kind {
		case "init":
			if r.Valid && len(r.Tracks) == 2 {
				initOK = true
			}
		case "segment":
			if r.Valid {
				segOK++
				if r.VideoSamples <= 0 || r.AudioSamples <= 0 {
					t.Errorf("webm cluster missing samples: video=%d audio=%d", r.VideoSamples, r.AudioSamples)
				}
				if r.Container != "WebM" || r.FPS <= 0 || r.MediaDuration <= 0 {
					t.Errorf("webm stats wrong: container=%s fps=%v dur=%v", r.Container, r.FPS, r.MediaDuration)
				}
			}
		}
		if !r.Valid {
			t.Logf("invalid %s err=%s warnings=%v range=%s", r.Kind, r.Error, r.Warnings, r.Range)
		}
	}
	if !initOK || segOK != 2 {
		t.Errorf("initOK=%v valid segments=%d want 2", initOK, segOK)
	}
}

type testSidxRef struct {
	typ  byte // 0 = media, 1 = nested sidx
	size uint32
	dur  uint32
}

// mkSidxBox builds a version-0 ISO BMFF sidx box.
func mkSidxBox(timescale uint32, earliest, firstOffset uint32, refs []testSidxRef) []byte {
	payload := make([]byte, 0, 20+12*len(refs))
	payload = append(payload, 0, 0, 0, 0) // version 0 + flags
	payload = binary.BigEndian.AppendUint32(payload, 1)
	payload = binary.BigEndian.AppendUint32(payload, timescale)
	payload = binary.BigEndian.AppendUint32(payload, earliest)
	payload = binary.BigEndian.AppendUint32(payload, firstOffset)
	payload = append(payload, 0, 0)
	payload = binary.BigEndian.AppendUint16(payload, uint16(len(refs)))
	for _, r := range refs {
		payload = binary.BigEndian.AppendUint32(payload, uint32(r.typ)<<31|(r.size&0x7fffffff))
		payload = binary.BigEndian.AppendUint32(payload, r.dur)
		payload = binary.BigEndian.AppendUint32(payload, 0x90000000) // starts_with_SAP=1, SAP type 1
	}
	box := make([]byte, 0, 8+len(payload))
	box = binary.BigEndian.AppendUint32(box, uint32(8+len(payload)))
	box = append(box, "sidx"...)
	box = append(box, payload...)
	return box
}

// TestHierarchicalSidx validates following reference_type=1 sidx entries into
// nested sidx boxes and expanding their leaf byte ranges.
func TestHierarchicalSidx(t *testing.T) {
	seg1, err := os.ReadFile("testdata/ts/seg1.ts")
	if err != nil {
		t.Fatal(err)
	}
	seg2, err := os.ReadFile("testdata/ts/seg2.ts")
	if err != nil {
		t.Fatal(err)
	}
	// Nested indexes each cover two 1s TS leaves (durations in ms).
	nested1 := mkSidxBox(1000, 0, 0, []testSidxRef{{size: uint32(len(seg1)), dur: 1000}, {size: uint32(len(seg2)), dur: 1000}})
	nested2 := mkSidxBox(1000, 2000, 0, []testSidxRef{{size: uint32(len(seg2)), dur: 1000}, {size: uint32(len(seg1)), dur: 1000}})
	top := mkSidxBox(1000, 0, 0, []testSidxRef{
		{typ: 1, size: uint32(len(nested1) + len(seg1) + len(seg2)), dur: 2000},
		{typ: 1, size: uint32(len(nested2) + len(seg2) + len(seg1)), dur: 2000},
	})
	var file []byte
	file = append(file, top...)
	leaf1Start := int64(len(file) + len(nested1))
	file = append(file, nested1...)
	file = append(file, seg1...)
	file = append(file, seg2...)
	leaf3Start := int64(len(file))
	file = append(file, nested2...)
	file = append(file, seg2...)
	file = append(file, seg1...)
	_ = leaf3Start

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/dash/manifest.mpd":
			w.Header().Set("Content-Type", "application/dash+xml")
			fmt.Fprintf(w, `<?xml version="1.0"?>
<MPD xmlns="urn:mpeg:dash:schema:mpd:2011" type="static" mediaPresentationDuration="PT4S" minBufferTime="PT1S">
  <Period id="p0" start="PT0S">
    <AdaptationSet contentType="video" mimeType="video/mp2t">
      <Representation id="v" bandwidth="300000">
        <BaseURL>hier.bin</BaseURL>
        <SegmentBase timescale="1000" indexRange="0-%d"/>
      </Representation>
    </AdaptationSet>
  </Period>
</MPD>`, len(top)-1)
		case "/dash/hier.bin":
			start, end := int64(0), int64(len(file)-1)
			partial := false
			if rng := r.Header.Get("Range"); strings.HasPrefix(rng, "bytes=") {
				parts := strings.SplitN(strings.TrimPrefix(rng, "bytes="), "-", 2)
				a, e1 := strconv.ParseInt(parts[0], 10, 64)
				b := int64(len(file) - 1)
				if len(parts) > 1 && parts[1] != "" {
					if v, e2 := strconv.ParseInt(parts[1], 10, 64); e2 == nil {
						b = v
					}
				}
				if e1 != nil || a < 0 || b < a || a >= int64(len(file)) {
					http.Error(w, "bad range", http.StatusRequestedRangeNotSatisfiable)
					return
				}
				start, end, partial = a, b, true
				if end >= int64(len(file)) {
					end = int64(len(file)) - 1
				}
			}
			w.Header().Set("Accept-Ranges", "bytes")
			if partial {
				w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(file)))
				w.WriteHeader(http.StatusPartialContent)
			}
			w.Write(file[start : end+1])
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cfg := DefaultConfig()
	cfg.URL = srv.URL + "/dash/manifest.mpd"
	cfg.Segments = 2 // sample 2 of the 4 expanded leaf segments
	cfg.Concurrency = 4
	eng := New(cfg)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	eng.Start(ctx)
	eng.Wait()
	snap := eng.Snapshot()
	if snap.Status != "complete" || snap.Error != "" {
		t.Fatalf("status=%s err=%s", snap.Status, snap.Error)
	}
	validRanges := map[string]bool{}
	for _, r := range snap.Segments {
		if r.Kind == "segment" && r.Valid {
			validRanges[r.Range] = true
		}
		if !r.Valid {
			t.Logf("invalid %s err=%s range=%s warnings=%v", r.Kind, r.Error, r.Range, r.Warnings)
		}
	}
	want1 := fmt.Sprintf("bytes=%d-%d", leaf1Start, leaf1Start+int64(len(seg1))-1)
	// Second sampled leaf is the fourth leaf (nested2 second reference = seg1).
	leaf4Start := leaf3Start + int64(len(nested2)) + int64(len(seg2))
	want4 := fmt.Sprintf("bytes=%d-%d", leaf4Start, leaf4Start+int64(len(seg1))-1)
	if len(validRanges) != 2 || !validRanges[want1] || !validRanges[want4] {
		t.Errorf("hierarchical sidx leaf ranges wrong: got=%v want=[%s %s]", validRanges, want1, want4)
	}
	if len(snap.Variants) != 1 || snap.Variants[0].Valid != 2 {
		t.Errorf("variant valid=%d want 2: %+v", snap.Variants[0].Valid, snap.Variants)
	}
}

// TestDASHEngineXLinkElements validates HTTP resolution of xlink:href on
// AdaptationSet, nested Representation (onRequest) and EventStream, including
// inherited attributes and EventStream side-loaded events.
func TestDASHEngineXLinkElements(t *testing.T) {
	seg1, err := os.ReadFile("testdata/ts/seg1.ts")
	if err != nil {
		t.Fatal(err)
	}
	var asHits, repHits, esHits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/live/manifest.mpd":
			w.Header().Set("Content-Type", "application/dash+xml")
			fmt.Fprint(w, `<?xml version="1.0"?>
<MPD xmlns="urn:mpeg:dash:schema:mpd:2011" xmlns:xlink="http://www.w3.org/1999/xlink" type="static" mediaPresentationDuration="PT2S" minBufferTime="PT2S">
  <EventStream schemeIdUri="urn:ext:events" timescale="1000" xlink:href="events.xml" xlink:actuate="onLoad"/>
  <Period id="p0" start="PT0S" duration="PT2S">
    <AdaptationSet id="as1" contentType="video" mimeType="video/mp2t" xlink:href="as.xml" xlink:actuate="onLoad"/>
  </Period>
</MPD>`)
		case "/live/events.xml":
			esHits.Add(1)
			w.Header().Set("Content-Type", "application/xml")
			fmt.Fprint(w, `<EventStream xmlns="urn:mpeg:dash:schema:mpd:2011"><Event presentationTime="1500" id="e1" messageData="remote-xlink-event"/></EventStream>`)
		case "/live/as.xml":
			asHits.Add(1)
			w.Header().Set("Content-Type", "application/xml")
			fmt.Fprint(w, `<AdaptationSet xmlns="urn:mpeg:dash:schema:mpd:2011" xmlns:xlink="http://www.w3.org/1999/xlink" width="320" height="180">
  <SegmentList timescale="1000" duration="1000"><SegmentURL media="/seg1.ts"/></SegmentList>
  <Representation id="r1" bandwidth="100000" xlink:href="rep.xml" xlink:actuate="onRequest"/>
</AdaptationSet>`)
		case "/live/rep.xml":
			repHits.Add(1)
			w.Header().Set("Content-Type", "application/xml")
			fmt.Fprint(w, `<Representation xmlns="urn:mpeg:dash:schema:mpd:2011" id="r1" bandwidth="120000" codecs="avc1.42c00d"/>`)
		case "/seg1.ts":
			w.Header().Set("Content-Type", "video/mp2t")
			w.Write(seg1)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	cfg := DefaultConfig()
	cfg.URL = srv.URL + "/live/manifest.mpd"
	cfg.Segments = 2
	cfg.Concurrency = 4
	eng := New(cfg)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	eng.Start(ctx)
	eng.Wait()
	snap := eng.Snapshot()
	if snap.Status != "complete" || snap.Error != "" {
		t.Fatalf("status=%s err=%s", snap.Status, snap.Error)
	}
	if asHits.Load() != 1 || repHits.Load() != 1 || esHits.Load() != 1 {
		t.Errorf("xlink fetch counts as=%d rep=%d es=%d want 1 each", asHits.Load(), repHits.Load(), esHits.Load())
	}
	if len(snap.Variants) != 1 || snap.Variants[0].Valid < 1 {
		t.Fatalf("xlink AdaptationSet/Representation variant not probed: %+v", snap.Variants)
	}
	v := snap.Variants[0]
	if v.Declared.Codecs != "avc1.42c00d" || v.Declared.Width != 320 || v.Declared.Height != 180 {
		t.Errorf("xlink inheritance wrong: %+v", v.Declared)
	}
	feat := map[string]string{}
	for _, f := range snap.Features {
		feat[f.Name] = f.Status + "|" + f.Detail
	}
	if st := feat["XLink"]; !strings.HasPrefix(st, "yes|3 resolved") || !strings.Contains(st, "AdaptationSet 1") || !strings.Contains(st, "Representation 1") || !strings.Contains(st, "EventStream 1") {
		t.Errorf("XLink feature=%q all=%v", st, feat)
	}
	if st := feat["EventStreams"]; !strings.HasPrefix(st, "yes|1 streams") {
		t.Errorf("EventStreams feature=%q", st)
	}
	sections := map[string][]model.KV{}
	for _, sec := range snap.Manifests[0].Sections {
		sections[sec.Title] = sec.Rows
	}
	foundEvent := false
	for _, row := range sections["EventStreams"] {
		if strings.Contains(row.Value, "remote-xlink-event") {
			foundEvent = true
		}
	}
	if !foundEvent {
		t.Errorf("EventStreams side-loaded event missing: %+v", sections["EventStreams"])
	}
	if rows := sections["XLink"]; len(rows) != 3 {
		t.Errorf("XLink summary rows=%d want 3: %+v", len(rows), rows)
	}
	for _, is := range snap.Issues {
		if is.Code == "xlink-failed" {
			t.Errorf("unexpected xlink failure: %s", is.Message)
		}
	}
}

// TestStaticSingleSegmentWebVTTBOM validates a Representation with only a
// BaseURL (no SegmentTemplate/List/Base) and a UTF-8 BOM sidecar WebVTT file.
func TestStaticSingleSegmentWebVTTBOM(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/manifest.mpd":
			w.Header().Set("Content-Type", "application/dash+xml")
			fmt.Fprint(w, `<?xml version="1.0"?>
<MPD xmlns="urn:mpeg:dash:schema:mpd:2011" type="static" mediaPresentationDuration="PT10S" minBufferTime="PT2S">
  <Period id="p0" start="PT0S" duration="PT10S">
    <AdaptationSet mimeType="text/vtt" lang="en">
      <Representation id="caption_en" bandwidth="256"><BaseURL>en.vtt</BaseURL></Representation>
    </AdaptationSet>
  </Period>
</MPD>`)
		case "/en.vtt":
			w.Header().Set("Content-Type", "text/vtt")
			w.Write(append([]byte{0xef, 0xbb, 0xbf}, []byte("WEBVTT\n\n00:00.000 --> 00:02.000\nhello\n")...))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	cfg := DefaultConfig()
	cfg.URL = srv.URL + "/manifest.mpd"
	cfg.Segments = 2
	cfg.Concurrency = 4
	eng := New(cfg)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	eng.Start(ctx)
	eng.Wait()
	snap := eng.Snapshot()
	if snap.Status != "complete" || snap.Error != "" {
		t.Fatalf("status=%s err=%s", snap.Status, snap.Error)
	}
	if len(snap.Variants) != 1 || snap.Variants[0].Valid != 1 || snap.Variants[0].Errors != 0 {
		t.Fatalf("single-segment sidecar variant wrong: %+v issues=%+v", snap.Variants, snap.Issues)
	}
	if snap.Variants[0].Container != "WebVTT" {
		t.Errorf("container=%q want WebVTT", snap.Variants[0].Container)
	}
	foundFeature := false
	for _, f := range snap.Features {
		if f.Name == "Single-segment BaseURL" && f.Status == "yes" {
			foundFeature = true
		}
	}
	if !foundFeature {
		t.Errorf("missing Single-segment BaseURL feature: %+v", snap.Features)
	}
}

// TestStaticDASHThumbnails validates image/jpeg DASH thumbnail representations:
// native JPEG parsing, declared resolution match and tile metadata reporting.
func TestStaticDASHThumbnails(t *testing.T) {
	jpg, err := os.ReadFile("testdata/images/tile.jpg")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/manifest.mpd":
			w.Header().Set("Content-Type", "application/dash+xml")
			fmt.Fprint(w, `<?xml version="1.0"?>
<MPD xmlns="urn:mpeg:dash:schema:mpd:2011" type="static" mediaPresentationDuration="PT4S" minBufferTime="PT2S" profiles="urn:mpeg:dash:profile:isoff-main:2011">
  <Period id="p0" start="PT0S" duration="PT4S">
    <AdaptationSet contentType="image" mimeType="image/jpeg">
      <SegmentTemplate timescale="1000" duration="2000" startNumber="1" media="$RepresentationID$/tile_$Number$.jpg"/>
      <Representation id="thumb" bandwidth="12000" width="64" height="36">
        <EssentialProperty schemeIdUri="http://dashif.org/thumbnail_tile" value="2x2"/>
      </Representation>
    </AdaptationSet>
  </Period>
</MPD>`)
		case "/thumb/tile_1.jpg", "/thumb/tile_2.jpg":
			w.Header().Set("Content-Type", "image/jpeg")
			w.Write(jpg)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	cfg := DefaultConfig()
	cfg.URL = srv.URL + "/manifest.mpd"
	cfg.Segments = 2
	cfg.Concurrency = 4
	eng := New(cfg)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	eng.Start(ctx)
	eng.Wait()
	snap := eng.Snapshot()
	if snap.Status != "complete" || snap.Error != "" {
		t.Fatalf("status=%s err=%s", snap.Status, snap.Error)
	}
	if len(snap.Variants) != 1 {
		t.Fatalf("variants=%d want 1: %+v", len(snap.Variants), snap.Variants)
	}
	v := snap.Variants[0]
	if v.Kind != "image" || v.Valid != 2 || v.Failed != 0 || v.Container != "JPEG" || v.Width != 64 || v.Height != 36 {
		t.Errorf("image variant wrong: %+v issues=%+v", v, snap.Issues)
	}
	found := false
	for _, f := range snap.Features {
		if f.Name == "Images / Thumbnails" && f.Status == "yes" && strings.Contains(f.Detail, "tile 2x2") && strings.Contains(f.Detail, "1 probed") {
			found = true
		}
	}
	if !found {
		t.Errorf("Images / Thumbnails feature missing: %+v", snap.Features)
	}
	if len(snap.Previews) != 2 {
		t.Fatalf("preview frames=%d want 2", len(snap.Previews))
	}
	pv := snap.Previews[0]
	if pv.Kind != "image" || pv.Mime != "image/jpeg" || pv.Width != 64 || pv.Height != 36 ||
		pv.TileCols != 2 || pv.TileRows != 2 || !strings.Contains(pv.VariantName, "thumb") || !bytes.Equal(pv.Data, jpg) {
		t.Errorf("preview frame wrong: %+v dataLen=%d", pv, len(pv.Data))
	}
	if pv.Bytes != int64(len(jpg)) || pv.Sequence == 0 {
		t.Errorf("preview metadata wrong: %+v", pv)
	}
	rawJSON, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(rawJSON, []byte("\"Data\"")) {
		t.Errorf("preview raw bytes leaked into JSON export")
	}
	if !bytes.Contains(rawJSON, []byte(`"previews"`)) || !bytes.Contains(rawJSON, []byte(`"tile_cols":2`)) {
		t.Errorf("preview metadata missing from JSON export")
	}
	foundPreviewFeat := false
	for _, f := range snap.Features {
		if f.Name == "Preview frames" && f.Status == "yes" && strings.Contains(f.Detail, "2 image frame") {
			foundPreviewFeat = true
		}
	}
	if !foundPreviewFeat {
		t.Errorf("Preview frames feature missing: %+v", snap.Features)
	}
	for _, is := range snap.Issues {
		if is.Severity == model.SevError || is.Severity == model.SevWarn {
			t.Errorf("unexpected issue for valid thumbnail: %s %s", is.Code, is.Message)
		}
	}
}

// TestDASHEngineContentSteeringSelection validates fetching the Content
// Steering JSON endpoint and re-resolving BaseURL@serviceLocation according to
// PATHWAY-PRIORITY.
func TestDASHEngineContentSteeringSelection(t *testing.T) {
	var base string
	var steeringHits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/manifest.mpd":
			w.Header().Set("Content-Type", "application/dash+xml")
			fmt.Fprintf(w, `<?xml version="1.0"?>
<MPD xmlns="urn:mpeg:dash:schema:mpd:2011" type="static" mediaPresentationDuration="PT4S" minBufferTime="PT2S">
  <ContentSteering defaultServiceLocation="alpha" queryBeforeStart="true">%s/steer.json</ContentSteering>
  <Period id="p0" start="PT0S" duration="PT4S">
    <BaseURL serviceLocation="alpha">%s/alpha/</BaseURL>
    <BaseURL serviceLocation="beta">%s/beta/</BaseURL>
    <AdaptationSet mimeType="text/vtt" lang="en">
      <Representation id="captions" bandwidth="256"><BaseURL>captions.vtt</BaseURL></Representation>
    </AdaptationSet>
  </Period>
</MPD>`, base, base, base)
		case "/steer.json":
			steeringHits.Add(1)
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"VERSION":1,"TTL":10,"RELOAD-URI":"/steer.json","PATHWAY-PRIORITY":["beta","alpha"]}`)
		case "/beta/captions.vtt":
			w.Header().Set("Content-Type", "text/vtt")
			w.Write(append([]byte{0xef, 0xbb, 0xbf}, []byte("WEBVTT\n\n00:00.000 --> 00:02.000\nsteered\n")...))
		case "/alpha/captions.vtt":
			http.Error(w, "wrong service location selected", http.StatusForbidden)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	base = srv.URL
	cfg := DefaultConfig()
	cfg.URL = base + "/manifest.mpd"
	cfg.Segments = 2
	cfg.Concurrency = 4
	eng := New(cfg)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	eng.Start(ctx)
	eng.Wait()
	snap := eng.Snapshot()
	if snap.Status != "complete" || snap.Error != "" {
		t.Fatalf("status=%s err=%s", snap.Status, snap.Error)
	}
	if steeringHits.Load() != 1 {
		t.Errorf("steering hits=%d want 1", steeringHits.Load())
	}
	if len(snap.Variants) != 1 || snap.Variants[0].Valid != 1 || snap.Variants[0].URL != base+"/beta/captions.vtt" {
		t.Fatalf("steered variant wrong: %+v issues=%+v", snap.Variants, snap.Issues)
	}
	found := false
	for _, f := range snap.Features {
		if f.Name == "Content Steering" && f.Status == "yes" && strings.Contains(f.Detail, "selected=beta") && strings.Contains(f.Detail, "priority=beta,alpha") && strings.Contains(f.Detail, "ttl=10s") {
			found = true
		}
	}
	if !found {
		t.Errorf("Content Steering feature missing/wrong: %+v", snap.Features)
	}
	for _, is := range snap.Issues {
		if is.Code == "steering-failed" || is.Severity == model.SevError {
			t.Errorf("unexpected issue: %s %s", is.Code, is.Message)
		}
	}
}

// TestDASHEngineMPDPatchRefresh validates MPD Patch XML delivery through
// PatchLocation and application of patch operations during a dynamic refresh.
func TestDASHEngineMPDPatchRefresh(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	ast := now.Add(-10 * time.Second).Format(time.RFC3339)
	oldPub := now.Add(-2 * time.Second).Format(time.RFC3339)
	newPub := now.Add(-1 * time.Second).Format(time.RFC3339)
	var patchHits atomic.Int64
	var base string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/manifest.mpd":
			w.Header().Set("Content-Type", "application/dash+xml")
			fmt.Fprintf(w, `<?xml version="1.0"?>
<MPD xmlns="urn:mpeg:dash:schema:mpd:2011" id="mpd-patch-1" type="dynamic" availabilityStartTime="%s" publishTime="%s" minimumUpdatePeriod="PT2S" minBufferTime="PT2S" timeShiftBufferDepth="PT1M">
  <PatchLocation ttl="60">/patch.mpp</PatchLocation>
  <Period id="P0" start="PT0S">
    <AdaptationSet id="1" contentType="video" mimeType="video/mp4">
      <SegmentTemplate timescale="1000" duration="2000" startNumber="0" media="$Number$.m4s" initialization="init.mp4"/>
      <Representation id="V" bandwidth="100000"/>
    </AdaptationSet>
  </Period>
</MPD>`, ast, oldPub)
		case r.URL.Path == "/patch.mpp":
			patchHits.Add(1)
			w.Header().Set("Content-Type", "application/dash-patch+xml")
			fmt.Fprintf(w, `<?xml version="1.0"?>
<Patch xmlns="urn:mpeg:dash:schema:mpd-patch:2020" mpdId="mpd-patch-1" originalPublishTime="%s" publishTime="%s">
  <replace sel="/MPD/@publishTime">%s</replace>
  <remove sel="/MPD/PatchLocation[1]"/>
  <replace sel="/MPD/Period[@id='P0']/AdaptationSet[@id='1']/SegmentTemplate/@duration">1000</replace>
</Patch>`, oldPub, newPub, newPub)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	base = srv.URL
	cfg := DefaultConfig()
	cfg.URL = base + "/manifest.mpd"
	cfg.Segments = 1
	cfg.Concurrency = 4
	cfg.Poll = 150 * time.Millisecond
	cfg.Duration = 600 * time.Millisecond
	eng := New(cfg)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	eng.Start(ctx)
	eng.Wait()
	snap := eng.Snapshot()
	if patchHits.Load() < 1 {
		t.Fatalf("patch endpoint not fetched (hits=%d) status=%s err=%s issues=%+v", patchHits.Load(), snap.Status, snap.Error, snap.Issues)
	}
	found := false
	for _, f := range snap.Features {
		if f.Name == "MPD Patching" && f.Status == "yes" && strings.Contains(f.Detail, "applied") {
			found = true
		}
	}
	if !found {
		t.Errorf("MPD Patching feature missing: %+v", snap.Features)
	}
	foundRow := false
	if len(snap.Manifests) > 0 {
		for _, sec := range snap.Manifests[0].Sections {
			if sec.Title == "MPD" {
				for _, row := range sec.Rows {
					if row.Key == "MPD Patching" && strings.Contains(row.Value, "patch(es) applied") {
						foundRow = true
					}
				}
			}
		}
	}
	if !foundRow {
		t.Errorf("MPD summary patching row missing: %+v", snap.Manifests)
	}
}

// TestDASHEnginePathwayClone validates synthesizing a Content Steering
// PATHWAY-CLONES BaseURL (HOST + PARAMS replacement) and selecting it by
// PATHWAY-PRIORITY.
func TestDASHEnginePathwayClone(t *testing.T) {
	var base string
	var steeringHits, mediaHits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/manifest.mpd":
			w.Header().Set("Content-Type", "application/dash+xml")
			fmt.Fprintf(w, `<?xml version="1.0"?>
<MPD xmlns="urn:mpeg:dash:schema:mpd:2011" type="static" mediaPresentationDuration="PT4S" minBufferTime="PT2S" profiles="urn:mpeg:dash:profile:isoff-main:2011">
  <Period id="p0" start="PT0S" duration="PT4S">
    <BaseURL serviceLocation="alpha">%s/alpha/</BaseURL>
    <BaseURL serviceLocation="beta">http://beta.invalid/live/</BaseURL>
    <AdaptationSet mimeType="text/vtt" lang="en">
      <Representation id="captions" bandwidth="256"><BaseURL>captions.vtt</BaseURL></Representation>
    </AdaptationSet>
  </Period>
  <ContentSteering defaultServiceLocation="alpha" queryBeforeStart="true">%s/steer.json</ContentSteering>
</MPD>`, base, base)
		case "/steer.json":
			steeringHits.Add(1)
			w.Header().Set("Content-Type", "application/json")
			host := strings.TrimPrefix(base, "http://")
			fmt.Fprintf(w, `{"VERSION":1,"TTL":10,"RELOAD-URI":"/steer.json","PATHWAY-PRIORITY":["beta-edge","alpha"],"PATHWAY-CLONES":[{"BASE-ID":"beta","ID":"beta-edge","URI-REPLACEMENT":{"HOST":"%s","PARAMS":{"token":"edge","lang":"en"}}}]}`, host)
		case "/live/captions.vtt":
			if r.URL.Query().Get("token") != "edge" || r.URL.Query().Get("lang") != "en" {
				http.Error(w, "missing clone PARAMS", http.StatusForbidden)
				return
			}
			mediaHits.Add(1)
			w.Header().Set("Content-Type", "text/vtt")
			w.Write(append([]byte{0xef, 0xbb, 0xbf}, []byte("WEBVTT\n\n00:00.000 --> 00:02.000\ncloned\n")...))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	base = srv.URL
	cfg := DefaultConfig()
	cfg.URL = base + "/manifest.mpd"
	cfg.Segments = 2
	cfg.Concurrency = 4
	eng := New(cfg)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	eng.Start(ctx)
	eng.Wait()
	snap := eng.Snapshot()
	if snap.Status != "complete" || snap.Error != "" {
		t.Fatalf("status=%s err=%s", snap.Status, snap.Error)
	}
	if steeringHits.Load() != 1 || mediaHits.Load() != 1 {
		t.Errorf("hits steering=%d media=%d want 1/1", steeringHits.Load(), mediaHits.Load())
	}
	wantURL := base + "/live/captions.vtt?lang=en&token=edge"
	if len(snap.Variants) != 1 || snap.Variants[0].Valid != 1 || snap.Variants[0].URL != wantURL {
		t.Fatalf("cloned variant wrong: %+v wantURL=%s issues=%+v", snap.Variants, wantURL, snap.Issues)
	}
	found := false
	for _, f := range snap.Features {
		if f.Name == "Content Steering" && f.Status == "yes" && strings.Contains(f.Detail, "selected=beta-edge") && strings.Contains(f.Detail, "clones=1") {
			found = true
		}
	}
	if !found {
		t.Errorf("Content Steering clone feature missing: %+v", snap.Features)
	}
	for _, is := range snap.Issues {
		if is.Code == "steering-failed" || is.Severity == model.SevError || is.Severity == model.SevWarn {
			t.Errorf("unexpected issue: %s %s", is.Code, is.Message)
		}
	}
}

// TestDASHEngineLazyOnRequestXLinkPeriod validates that an onRequest Period
// xlink is not fetched at initial MPD parse for a future period, and is
// resolved/probed lazily once that period becomes active.
func TestDASHEngineLazyOnRequestXLinkPeriod(t *testing.T) {
	now := time.Now().UTC()
	ast := now.Add(-1 * time.Second).Format(time.RFC3339)
	var remoteHits, p1MediaHits atomic.Int64
	var base string
	manifestXML := fmt.Sprintf(`<?xml version="1.0"?>
<MPD xmlns="urn:mpeg:dash:schema:mpd:2011" xmlns:xlink="http://www.w3.org/1999/xlink" type="dynamic" availabilityStartTime="%s" publishTime="%s" minimumUpdatePeriod="PT30S" minBufferTime="PT1S" timeShiftBufferDepth="PT1M">
  <Period id="p0" start="PT0S" duration="PT2S">
    <AdaptationSet mimeType="text/vtt" lang="en"><Representation id="p0cap" bandwidth="256"><BaseURL>p0.vtt</BaseURL></Representation></AdaptationSet>
  </Period>
  <Period id="p1" start="PT2S" duration="PT10S" xlink:href="remote_period.xml" xlink:actuate="onRequest"/>
</MPD>`, ast, now.Format(time.RFC3339))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/manifest.mpd":
			w.Header().Set("Content-Type", "application/dash+xml")
			fmt.Fprint(w, manifestXML)
		case "/remote_period.xml":
			remoteHits.Add(1)
			w.Header().Set("Content-Type", "application/xml")
			fmt.Fprint(w, `<Period xmlns="urn:mpeg:dash:schema:mpd:2011" id="p1" start="PT2S" duration="PT10S"><AdaptationSet mimeType="text/vtt" lang="en"><Representation id="p1cap" bandwidth="256"><BaseURL>p1.vtt</BaseURL></Representation></AdaptationSet></Period>`)
		case "/p0.vtt":
			w.Header().Set("Content-Type", "text/vtt")
			w.Write([]byte("WEBVTT\n\n00:00.000 --> 00:01.000\np0\n"))
		case "/p1.vtt":
			p1MediaHits.Add(1)
			w.Header().Set("Content-Type", "text/vtt")
			w.Write([]byte("WEBVTT\n\n00:00.000 --> 00:01.000\np1\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	base = srv.URL
	cfg := DefaultConfig()
	cfg.URL = base + "/manifest.mpd"
	cfg.Segments = 2
	cfg.Concurrency = 4
	cfg.Duration = 2600 * time.Millisecond
	eng := New(cfg)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// Initial parse must leave the future Period's onRequest xlink deferred.
	pre, perr := eng.parseDASH(ctx, []byte(manifestXML), base+"/manifest.mpd")
	if perr != nil {
		t.Fatal(perr)
	}
	if remoteHits.Load() != 0 {
		t.Fatalf("onRequest future Period fetched eagerly during parse (hits=%d)", remoteHits.Load())
	}
	deferredPeriod := false
	for _, xl := range pre.XLinks {
		if xl.Deferred && xl.Element == "Period" && xl.PeriodIndex == 1 {
			deferredPeriod = true
		}
	}
	if !deferredPeriod {
		t.Fatalf("future Period xlink not marked deferred: %+v", pre.XLinks)
	}
	eng.Start(ctx)
	eng.Wait()
	snap := eng.Snapshot()
	if remoteHits.Load() != 1 {
		t.Fatalf("remote onRequest Period hits=%d want 1 (lazy fetch when active)", remoteHits.Load())
	}
	if p1MediaHits.Load() != 1 {
		t.Errorf("lazy onRequest period media hits=%d want 1 issues=%+v", p1MediaHits.Load(), snap.Issues)
	}
	validP1 := false
	for _, v := range snap.Variants {
		if v.URL == base+"/p1.vtt" && v.Valid >= 1 {
			validP1 = true
		}
	}
	if !validP1 {
		t.Errorf("lazily resolved p1 variant missing/valid: %+v", snap.Variants)
	}
	for _, is := range snap.Issues {
		if is.Code == "xlink-failed" || is.Code == "xlink-lazy-failed" || is.Severity == model.SevError {
			t.Errorf("unexpected xlink/error issue: %s %s", is.Code, is.Message)
		}
	}
}

// TestDASHEngineClearKeyCENCDecryption validates ClearKey Laurl acquisition,
// CENC sample decryption and bitstream analysis of an encrypted fMP4 DASH
// representation.
func TestDASHEngineClearKeyCENCDecryption(t *testing.T) {
	initData, err := os.ReadFile("testdata/cenc/init.mp4")
	if err != nil {
		t.Fatal(err)
	}
	segData, err := os.ReadFile("testdata/cenc/seg1.m4s")
	if err != nil {
		t.Fatal(err)
	}
	kidBytes, _ := hex.DecodeString("aabbccddeeff00112233445566778899")
	keyBytes, _ := hex.DecodeString("00112233445566778899aabbccddeeff")
	kidB64 := base64.RawURLEncoding.EncodeToString(kidBytes)
	keyB64 := base64.RawURLEncoding.EncodeToString(keyBytes)
	var base string
	var licenseHits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/manifest.mpd":
			w.Header().Set("Content-Type", "application/dash+xml")
			fmt.Fprintf(w, `<?xml version="1.0"?>
<MPD xmlns="urn:mpeg:dash:schema:mpd:2011" xmlns:cenc="urn:mpeg:cenc:2013" xmlns:clearkey="http://dashif.org/guidelines/clearKey" type="static" mediaPresentationDuration="PT1S" minBufferTime="PT1S" profiles="urn:mpeg:dash:profile:isoff-main:2011">
  <Period id="p0" start="PT0S" duration="PT1S">
    <AdaptationSet contentType="video" mimeType="video/mp4" codecs="avc1.64000a">
      <ContentProtection schemeIdUri="urn:mpeg:dash:mp4protection:2011" value="cenc" cenc:default_KID="aabbccdd-eeff-0011-2233-445566778899"/>
      <ContentProtection schemeIdUri="urn:uuid:e2719d58-a985-b3c9-781a-b030af78d30e" value="ClearKey1.0">
        <clearkey:Laurl Lic_type="EME-1.0">%s/license</clearkey:Laurl>
      </ContentProtection>
      <SegmentTemplate timescale="10240" duration="5120" startNumber="1" media="seg$Number$.m4s" initialization="init.mp4"/>
      <Representation id="v" bandwidth="100000"/>
    </AdaptationSet>
  </Period>
</MPD>`, base)
		case "/license":
			if r.Method != http.MethodPost {
				http.Error(w, "POST required", http.StatusMethodNotAllowed)
				return
			}
			licenseHits.Add(1)
			body, _ := io.ReadAll(r.Body)
			if !strings.Contains(string(body), kidB64) {
				http.Error(w, "missing kid", http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"keys":[{"kty":"oct","kid":"%s","k":"%s"}],"type":"temporary"}`, kidB64, keyB64)
		case "/init.mp4":
			w.Header().Set("Content-Type", "video/mp4")
			w.Write(initData)
		case "/seg1.m4s", "/seg2.m4s":
			w.Header().Set("Content-Type", "video/iso.segment")
			w.Write(segData)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	base = srv.URL
	cfg := DefaultConfig()
	cfg.URL = base + "/manifest.mpd"
	cfg.Segments = 1
	cfg.Concurrency = 4
	eng := New(cfg)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	eng.Start(ctx)
	eng.Wait()
	snap := eng.Snapshot()
	if snap.Status != "complete" || snap.Error != "" {
		t.Fatalf("status=%s err=%s", snap.Status, snap.Error)
	}
	if licenseHits.Load() != 1 {
		t.Errorf("ClearKey license requests=%d want 1", licenseHits.Load())
	}
	if len(snap.Variants) != 1 {
		t.Fatalf("variants=%d", len(snap.Variants))
	}
	v := snap.Variants[0]
	if !v.Encrypted || v.Valid < 2 || v.Failed != 0 {
		t.Errorf("decrypted variant wrong: encrypted=%v valid=%d failed=%d issues=%+v", v.Encrypted, v.Valid, v.Failed, snap.Issues)
	}
	decSeg := 0
	for _, s := range snap.Segments {
		if s.Kind == "segment" {
			if s.DecryptedSamples != 5 || s.BFrames != 3 || s.Keyframes != 1 {
				t.Errorf("segment decryption stats wrong: decrypted=%d B=%d key=%d notes=%v", s.DecryptedSamples, s.BFrames, s.Keyframes, s.Notes)
			} else {
				decSeg++
			}
		}
	}
	if decSeg != 1 {
		t.Errorf("decrypted segments=%d want 1", decSeg)
	}
	feat := map[string]string{}
	for _, f := range snap.Features {
		feat[f.Name] = f.Status + "|" + f.Detail
	}
	if !strings.HasPrefix(feat["CENC decryption"], "yes|5 sample(s) decrypted") {
		t.Errorf("CENC decryption feature=%q", feat["CENC decryption"])
	}
	if !strings.HasPrefix(feat["ClearKey keys"], "yes|") {
		t.Errorf("ClearKey keys feature=%q", feat["ClearKey keys"])
	}
	for _, is := range snap.Issues {
		if is.Severity == model.SevError || is.Severity == model.SevWarn {
			t.Errorf("unexpected issue: %s %s", is.Code, is.Message)
		}
	}
}

func TestDASHEngineExplicitCENCKey(t *testing.T) {
	initData, err := os.ReadFile("testdata/cenc/init.mp4")
	if err != nil {
		t.Fatal(err)
	}
	segData, err := os.ReadFile("testdata/cenc/seg1.m4s")
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/manifest.mpd":
			w.Header().Set("Content-Type", "application/dash+xml")
			fmt.Fprint(w, `<MPD xmlns="urn:mpeg:dash:schema:mpd:2011" type="static" mediaPresentationDuration="PT0.5S" minBufferTime="PT0.5S">
  <Period id="p0" start="PT0S" duration="PT0.5S">
    <AdaptationSet contentType="video" mimeType="video/mp4" codecs="avc1.64000a">
      <SegmentTemplate timescale="10240" duration="5120" startNumber="1" media="seg$Number$.m4s" initialization="init.mp4"/>
      <Representation id="v" bandwidth="100000"/>
    </AdaptationSet>
  </Period>
</MPD>`)
		case "/init.mp4":
			w.Write(initData)
		case "/seg1.m4s":
			w.Write(segData)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	key, _ := hex.DecodeString("00112233445566778899aabbccddeeff")
	cfg := DefaultConfig()
	cfg.URL = srv.URL + "/manifest.mpd"
	cfg.Segments = 1
	cfg.Concurrency = 4
	cfg.Keys = map[string][]byte{"aabbccddeeff00112233445566778899": key}
	eng := New(cfg)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	eng.Start(ctx)
	eng.Wait()
	snap := eng.Snapshot()
	if snap.Status != "complete" || snap.Error != "" {
		t.Fatalf("status=%s err=%s", snap.Status, snap.Error)
	}
	dec := 0
	for _, s := range snap.Segments {
		if s.Kind == "segment" {
			dec += s.DecryptedSamples
		}
	}
	if dec != 5 {
		t.Fatalf("explicit key decrypted samples=%d want 5 issues=%+v", dec, snap.Issues)
	}
	for _, f := range snap.Features {
		if f.Name == "CENC decryption" && f.Status == "yes" {
			return
		}
	}
	t.Errorf("CENC decryption feature missing: %+v", snap.Features)
}

// TestDASHEngineRealPackagerSchemes validates explicit-key decryption of real
// fragmented MP4 vectors produced by Shaka Packager v3.9.3 (cenc/cens/cbc1/cbcs)
// through the DASH engine.
func TestDASHEngineRealPackagerSchemes(t *testing.T) {
	key, _ := hex.DecodeString("00112233445566778899aabbccddeeff")
	for _, scheme := range []string{"cenc", "cens", "cbc1", "cbcs"} {
		t.Run(scheme, func(t *testing.T) {
			dir := "../media/testdata/cenc_schemes/" + scheme + "/"
			initData, err := os.ReadFile(dir + "v_init.mp4")
			if err != nil {
				t.Fatal(err)
			}
			segData, err := os.ReadFile(dir + "v_1.m4s")
			if err != nil {
				t.Fatal(err)
			}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/manifest.mpd":
					w.Header().Set("Content-Type", "application/dash+xml")
					fmt.Fprintf(w, `<?xml version="1.0"?>
<MPD xmlns="urn:mpeg:dash:schema:mpd:2011" xmlns:cenc="urn:mpeg:cenc:2013" type="static" mediaPresentationDuration="PT1S" minBufferTime="PT1S">
  <Period id="p0" start="PT0S" duration="PT1S">
    <AdaptationSet contentType="video" mimeType="video/mp4" codecs="avc1.64000d">
      <ContentProtection schemeIdUri="urn:mpeg:dash:mp4protection:2011" value="%s" cenc:default_KID="00112233-4455-6677-8899-aabbccddeeff"/>
      <SegmentTemplate timescale="1024" duration="1024" startNumber="1" media="seg$Number$.m4s" initialization="init.mp4"/>
      <Representation id="v" bandwidth="200000"/>
    </AdaptationSet>
  </Period>
</MPD>`, scheme)
				case "/init.mp4":
					w.Write(initData)
				case "/seg1.m4s":
					w.Write(segData)
				default:
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()
			cfg := DefaultConfig()
			cfg.URL = srv.URL + "/manifest.mpd"
			cfg.Segments = 1
			cfg.Concurrency = 4
			cfg.Keys = map[string][]byte{"00112233445566778899aabbccddeeff": key}
			eng := New(cfg)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			eng.Start(ctx)
			eng.Wait()
			snap := eng.Snapshot()
			if snap.Status != "complete" || snap.Error != "" {
				t.Fatalf("status=%s err=%s", snap.Status, snap.Error)
			}
			dec := 0
			for _, s := range snap.Segments {
				if s.Kind == "segment" {
					dec += s.DecryptedSamples
					if s.DecryptedSamples != 24 || s.VideoSamples != 24 || s.Keyframes != 1 || s.BFrames != 15 {
						t.Errorf("%s segment wrong: dec=%d video=%d key=%d B=%d notes=%v warns=%v", scheme, s.DecryptedSamples, s.VideoSamples, s.Keyframes, s.BFrames, s.Notes, s.Warnings)
					}
				}
			}
			if dec != 24 {
				t.Fatalf("%s decrypted samples=%d want 24 issues=%+v", scheme, dec, snap.Issues)
			}
			found := false
			for _, f := range snap.Features {
				if f.Name == "CENC decryption" && f.Status == "yes" {
					found = true
				}
			}
			if !found {
				t.Errorf("%s CENC decryption feature missing: %+v", scheme, snap.Features)
			}
		})
	}
}
