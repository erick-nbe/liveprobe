package engine

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"liveprobe/internal/model"
)

func TestHLSImagePlaylistPreview(t *testing.T) {
	// 128x72 sprite with 2x2 tiles (each tile 64x36) matching declared RESOLUTION.
	img := image.NewRGBA(image.Rect(0, 0, 128, 72))
	quads := []color.RGBA{{255, 0, 0, 255}, {0, 255, 0, 255}, {0, 0, 255, 255}, {255, 255, 0, 255}}
	for y := 0; y < 72; y++ {
		for x := 0; x < 128; x++ {
			q := 0
			if x >= 64 {
				q++
			}
			if y >= 36 {
				q += 2
			}
			img.SetRGBA(x, y, quads[q])
		}
	}
	var jb bytes.Buffer
	if err := jpeg.Encode(&jb, img, &jpeg.Options{Quality: 85}); err != nil {
		t.Fatal(err)
	}
	jpg := jb.Bytes()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/master.m3u8":
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			fmt.Fprint(w, "#EXTM3U\n#EXT-X-VERSION:7\n#EXT-X-STREAM-INF:BANDWIDTH=1800000,RESOLUTION=1280x720,CODECS=\"avc1.64001f,mp4a.40.2\"\n/video.m3u8\n#EXT-X-IMAGE-STREAM-INF:BANDWIDTH=12000,RESOLUTION=64x36,CODECS=\"jpeg\",URI=\"/tiles.m3u8\"\n")
		case "/video.m3u8":
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			fmt.Fprint(w, "#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:1\n#EXT-X-PLAYLIST-TYPE:VOD\n#EXTINF:1.0,\n/unused.ts\n#EXT-X-ENDLIST\n")
		case "/unused.ts":
			http.NotFound(w, r)
		case "/tiles.m3u8":
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			fmt.Fprint(w, "#EXTM3U\n#EXT-X-VERSION:7\n#EXT-X-TARGETDURATION:4\n#EXT-X-MEDIA-SEQUENCE:0\n#EXT-X-PLAYLIST-TYPE:VOD\n#EXT-X-IMAGES-ONLY\n#EXTINF:4.0,\n#EXT-X-TILES:RESOLUTION=64x36,LAYOUT=2x2,DURATION=1.0\n/sprite.jpg\n#EXT-X-ENDLIST\n")
		case "/sprite.jpg":
			w.Header().Set("Content-Type", "image/jpeg")
			w.Write(jpg)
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
	if snap.Status != "complete" || snap.Error != "" {
		t.Fatalf("status=%s err=%s", snap.Status, snap.Error)
	}
	var iv *model.VariantSnapshot
	for i := range snap.Variants {
		if snap.Variants[i].Kind == "image" {
			iv = &snap.Variants[i]
		}
	}
	if iv == nil {
		t.Fatalf("image variant missing: %+v", snap.Variants)
	}
	if iv.Valid != 1 || iv.Failed != 0 || iv.Width != 128 || iv.Height != 72 || iv.Declared.Width != 64 || iv.Declared.Height != 36 || iv.Declared.ThumbnailTile != "2x2" || iv.Container != "JPEG" {
		t.Errorf("HLS image variant wrong: %+v issues=%+v", iv, snap.Issues)
	}
	for _, is := range snap.Issues {
		if (is.Severity == model.SevWarn || is.Severity == model.SevError) && (is.Code == "resolution-mismatch" || is.Code == "image" || is.Code == "invalid-media") {
			t.Errorf("unexpected issue for HLS image playlist: %+v", is)
		}
	}
	if len(snap.Previews) != 1 {
		t.Fatalf("previews=%d want 1: %+v", len(snap.Previews), snap.Previews)
	}
	p := snap.Previews[0]
	if p.Kind != "image" || p.TileCols != 2 || p.TileRows != 2 || p.Width != 128 || p.Height != 72 || p.Mime != "image/jpeg" || !bytes.Equal(p.Data, jpg) {
		t.Errorf("HLS tile preview wrong: %+v", p)
	}
	foundImg, foundPrev, foundManifest := false, false, false
	for _, f := range snap.Features {
		if f.Name == "Images / Thumbnails" && f.Status == "yes" && strings.Contains(f.Detail, "HLS image playlist") {
			foundImg = true
		}
		if f.Name == "Preview frames" && strings.Contains(f.Detail, "1 tiled thumbnail sprite") {
			foundPrev = true
		}
	}
	for _, mf := range snap.Manifests {
		for _, sec := range mf.Sections {
			for _, row := range sec.Rows {
				if row.Key == "Tiled image sprites" && strings.Contains(row.Value, "1 segment") {
					foundManifest = true
				}
			}
		}
	}
	if !foundImg || !foundPrev || !foundManifest {
		t.Errorf("features/manifest missing HLS image details: img=%v prev=%v manifest=%v features=%+v", foundImg, foundPrev, foundManifest, snap.Features)
	}
}
