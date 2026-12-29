//go:build manual

package media

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"liveprobe/internal/model"
)

func runInit(t *testing.T, path string) (*InitData, *model.SegmentResult) {
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	inc := NewIncremental(nil, "")
	inc.Feed(data)
	res := &model.SegmentResult{URL: path, Kind: model.KindInit}
	inc.Finish(res)
	id := ParseInitFile(data)
	return id, res
}

func runSeg(path string, init *InitData) *model.SegmentResult {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	inc := NewIncremental(init, "")
	// Feed in chunks to exercise incremental paths.
	for i := 0; i < len(data); i += 4096 {
		end := i + 4096
		if end > len(data) {
			end = len(data)
		}
		inc.Feed(data[i:end])
	}
	res := &model.SegmentResult{URL: path, Kind: model.KindSegment}
	inc.Finish(res)
	return res
}

func brief(r *model.SegmentResult) string {
	if r == nil {
		return "nil"
	}
	r2 := *r
	r2.Frames = nil
	r2.ChunkEvents = nil
	b, _ := json.MarshalIndent(r2, "", " ")
	return string(b)
}

func TestSamples(t *testing.T) {
	dir := os.Getenv("SAMPLES_DIR")
	if dir == "" {
		dir = "/tmp/opencode/samples"
	}
	for _, name := range []string{"mux_init.mp4", "skv_init.mp4", "skv_audio_init.mp4"} {
		id, res := runInit(t, filepath.Join(dir, name))
		fmt.Printf("\n=== INIT %s ===\nvalid=%v container=%s tracks=%d idnil=%v\n", name, res.Valid, res.Container, len(res.Tracks), id == nil)
		b, _ := json.MarshalIndent(res.Tracks, "", " ")
		fmt.Println(string(b))
		if len(res.Warnings) > 0 {
			fmt.Println("warnings:", res.Warnings)
		}
	}
	muxInit, _ := runInit(t, filepath.Join(dir, "mux_init.mp4"))
	skvInit, _ := runInit(t, filepath.Join(dir, "skv_init.mp4"))
	skvAInit, _ := runInit(t, filepath.Join(dir, "skv_audio_init.mp4"))
	for _, tc := range []struct {
		file string
		init *InitData
	}{{"mux_part.m4s", muxInit}, {"mux_seg.m4s", muxInit}, {"skv_seg.m4s", skvInit}, {"skv_audio_seg.m4s", skvAInit}, {"cinefy_seg.ts", nil}} {
		r := runSeg(filepath.Join(dir, tc.file), tc.init)
		if r == nil {
			continue
		}
		r2 := *r
		r2.Frames = nil
		b, _ := json.MarshalIndent(r2, "", " ")
		fmt.Printf("\n=== SEG %s ===\n%s\n", tc.file, string(b))
		if len(r.Frames) > 0 {
			fmt.Printf("frames[0..2]=%+v ... last=%+v\n", r.Frames[:min(3, len(r.Frames))], r.Frames[len(r.Frames)-1])
		}
	}
}
