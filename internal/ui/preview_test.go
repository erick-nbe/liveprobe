package ui

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"liveprobe/internal/engine"
	"liveprobe/internal/model"
)

func encodeTestPNG(t *testing.T, w, h int, at func(x, y int) color.RGBA) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, at(x, y))
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func testPreviewSnap(t *testing.T) model.Snapshot {
	t.Helper()
	redBlue := encodeTestPNG(t, 32, 16, func(x, y int) color.RGBA {
		if x < 16 {
			return color.RGBA{255, 0, 0, 255}
		}
		return color.RGBA{0, 0, 255, 255}
	})
	green := encodeTestPNG(t, 16, 16, func(x, y int) color.RGBA {
		return color.RGBA{0, 200, 0, 255}
	})
	// 2x2 sprite with four distinct quadrants.
	sprite := encodeTestPNG(t, 32, 32, func(x, y int) color.RGBA {
		switch {
		case x < 16 && y < 16:
			return color.RGBA{255, 255, 0, 255}
		case x >= 16 && y < 16:
			return color.RGBA{0, 255, 255, 255}
		case x < 16 && y >= 16:
			return color.RGBA{255, 0, 255, 255}
		default:
			return color.RGBA{255, 255, 255, 255}
		}
	})
	return model.Snapshot{
		Previews: []model.PreviewFrame{
			{ID: "p1", VariantName: "thumbnails_102x58", Kind: "image", Mime: "image/png", Width: 32, Height: 16, Sequence: 1, Bytes: int64(len(redBlue)), Data: redBlue},
			{ID: "p2", VariantName: "thumbnails_256x144", Kind: "image", Mime: "image/png", Width: 16, Height: 16, Sequence: 1, Bytes: int64(len(green)), Data: green},
			{ID: "p3", VariantName: "sprite", Kind: "image", Mime: "image/png", Width: 32, Height: 32, Sequence: 2, TileCols: 2, TileRows: 2, Bytes: int64(len(sprite)), Data: sprite},
		},
	}
}

func TestPreviewImageRenderer(t *testing.T) {
	snap := testPreviewSnap(t)
	m := &Model{width: 120, height: 34, state: screenDash, haveSnap: true, snap: snap, previewLayout: 4, segFilterVar: -1, cfg: engine.DefaultConfig()}
	items := m.previewItems()
	if len(items) != 6 {
		t.Fatalf("items=%d want 2 + 4 tiles", len(items))
	}
	// Whole image, color mode.
	lines, err := m.renderPreviewItem(items[0], 32, 8, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 8 {
		t.Fatalf("padded lines=%d want 8", len(lines))
	}
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, "38;2;255;0;0") || !strings.Contains(joined, "0;0;255") {
		t.Errorf("truecolor preview missing red/blue cells: %q", joined[:min(200, len(joined))])
	}
	for i, l := range lines {
		if ansi.StringWidth(l) > 32 {
			t.Errorf("preview line %d too wide: %d", i, ansi.StringWidth(l))
		}
	}
	// Whole image, monochrome mode uses only ramp + spaces.
	mono, err := m.renderPreviewItem(items[0], 24, 6, false)
	if err != nil {
		t.Fatal(err)
	}
	for i, l := range mono {
		if strings.Contains(l, "\x1b") {
			t.Errorf("mono preview line %d contains ANSI escape", i)
		}
		if ansi.StringWidth(l) > 24 {
			t.Errorf("mono preview line %d too wide: %d", i, ansi.StringWidth(l))
		}
	}
	// Sliced tiles: tile 0 (yellow) must not contain magenta/cyan.
	tileLines, err := m.renderPreviewItem(items[2], 16, 4, true)
	if err != nil {
		t.Fatal(err)
	}
	tileJoined := strings.Join(tileLines, "\n")
	if !strings.Contains(tileJoined, "255;255;0") {
		t.Errorf("first sprite tile missing yellow: %q", tileJoined)
	}
	if strings.Contains(tileJoined, "255;0;255") || strings.Contains(tileJoined, "0;255;255") {
		t.Errorf("first sprite tile leaked other quadrant colors: %q", tileJoined)
	}
}

func TestPreviewTabLayoutAndKeys(t *testing.T) {
	snap := testPreviewSnap(t)
	for _, sz := range [][2]int{{80, 24}, {100, 30}, {120, 34}, {140, 38}} {
		w, h := sz[0], sz[1]
		m := &Model{width: w, height: h, state: screenDash, haveSnap: true, snap: snap, previewLayout: 4, segFilterVar: -1, cfg: engine.DefaultConfig()}
		m.tab = tabPreview
		// Numeric tab key selects Preview (tab index 4 -> key 5).
		m.handleDashKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("5")})
		if m.tab != tabPreview {
			t.Fatalf("%dx%d: key 5 selected tab %d", w, h, m.tab)
		}
		out := stripANSI(m.View())
		lines := strings.Split(out, "\n")
		if len(lines) != h {
			t.Errorf("%dx%d preview lines=%d want %d", w, h, len(lines), h)
		}
		for i, l := range lines {
			if ansi.StringWidth(l) > w {
				t.Errorf("%dx%d preview line %d too wide: %d", w, h, i, ansi.StringWidth(l))
			}
		}
		if !strings.Contains(out, "PREVIEW") {
			t.Errorf("%dx%d missing preview toolbar", w, h)
		}
		if w >= 100 && (!strings.Contains(out, "tile 1/4") || !strings.Contains(out, "thumbnails_102x58")) {
			t.Errorf("%dx%d missing preview labels:\n%s", w, h, out)
		}
	}
	// Navigation, layout cycle, zoom and autoplay advance.
	m := &Model{width: 120, height: 34, state: screenDash, haveSnap: true, snap: snap, previewLayout: 4, segFilterVar: -1, cfg: engine.DefaultConfig()}
	m.tab = tabPreview
	m.handleDashKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("pgdown")})
	if m.previewPage != 1 {
		t.Errorf("pgdown page=%d want 1", m.previewPage)
	}
	m.handleDashKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("pgup")})
	if m.previewPage != 0 {
		t.Errorf("pgup page=%d want 0", m.previewPage)
	}
	m.handleDashKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("g")})
	if m.previewLayout != 2 {
		t.Errorf("g layout=%d want 2", m.previewLayout)
	}
	m.handleDashKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(" ")})
	if !m.previewPlaying {
		t.Errorf("space should enable autoplay")
	}
	m.previewPage = 0
	m.advancePreview(1)
	if m.previewPage != 1 {
		// With layout 2 at 120x34: perPage=2, 6 items => 3 pages; advance 0->1.
		t.Errorf("advance page=%d want 1", m.previewPage)
	}
	m.handleDashKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("enter")})
	if m.modal == nil || !strings.Contains(m.modal.title, "Preview") {
		t.Fatalf("enter did not open preview modal: %+v", m.modal)
	}
	modalOut := stripANSI(m.viewModal())
	mline := strings.Split(modalOut, "\n")
	for i, l := range mline {
		if ansi.StringWidth(l) > m.width {
			t.Errorf("preview modal line %d too wide: %d", i, ansi.StringWidth(l))
		}
	}
	// Metadata-only frames (e.g. JSON export) degrade gracefully.
	empty := snap
	empty.Previews = []model.PreviewFrame{{ID: "nodata", VariantName: "thumb", Kind: "image", Mime: "image/jpeg", Width: 64, Height: 36, Bytes: 100}}
	m2 := &Model{width: 90, height: 26, state: screenDash, haveSnap: true, snap: empty, previewLayout: 4, segFilterVar: -1, cfg: engine.DefaultConfig()}
	m2.tab = tabPreview
	out := stripANSI(m2.View())
	if !strings.Contains(out, "preview unavailable") {
		t.Errorf("metadata-only preview should show unavailable placeholder:\n%s", out)
	}
}

func TestPreviewTextCueFrames(t *testing.T) {
	snap := model.Snapshot{
		Previews: []model.PreviewFrame{
			{ID: "s1:cue:1", VariantID: "subs", VariantName: "captions", Kind: "text", Mime: "text/vtt", Sequence: 1, Label: "cue 1", StartSec: 1, EndSec: 3, Text: "09:00:01.000 → 09:00:03.000\nHello from subtitle"},
			{ID: "s1:cue:2", VariantID: "subs", VariantName: "captions", Kind: "text", Mime: "text/vtt", Sequence: 1, Label: "cue 2", StartSec: 3, EndSec: 5, Text: "09:00:03.000 → 09:00:05.000\nSecond cue text"},
		},
	}
	m := &Model{width: 110, height: 30, state: screenDash, haveSnap: true, snap: snap, previewLayout: 4, segFilterVar: -1, cfg: engine.DefaultConfig()}
	m.tab = tabPreview
	out := stripANSI(m.View())
	if !strings.Contains(out, "cue 1") || !strings.Contains(out, "Hello from subtitle") || !strings.Contains(out, "Second cue text") {
		t.Errorf("subtitle text frames not rendered in preview tab:\n%s", out)
	}
	lines := strings.Split(out, "\n")
	if len(lines) != m.height {
		t.Errorf("preview text lines=%d want %d", len(lines), m.height)
	}
	for i, l := range lines {
		if ansi.StringWidth(l) > m.width {
			t.Errorf("line %d too wide: %d", i, ansi.StringWidth(l))
		}
	}
	m.handleDashKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("enter")})
	if m.modal == nil || !strings.Contains(m.modal.title, "cue 1") {
		t.Fatalf("zoom text preview modal=%+v", m.modal)
	}
	modal := stripANSI(m.viewModal())
	if !strings.Contains(modal, "Hello from subtitle") {
		t.Errorf("text zoom modal missing cue text:\n%s", modal)
	}
	// Text preview items must not be treated as tile grids and must label cue.
	items := m.previewItems()
	if len(items) != 2 || previewItemLabel(items[0]) != "captions #1 · cue 1" {
		t.Errorf("preview items=%+v label=%q", items, previewItemLabel(items[0]))
	}
}

func TestPreviewWebPDecode(t *testing.T) {
	data, err := os.ReadFile("testdata/preview.webp")
	if err != nil {
		t.Fatal(err)
	}
	snap := model.Snapshot{Previews: []model.PreviewFrame{{
		ID: "webp1", VariantName: "thumbnails_webp", Kind: "image", Mime: "image/webp",
		Width: 16, Height: 8, Sequence: 1, Bytes: int64(len(data)), Data: data,
	}}}
	m := &Model{width: 100, height: 30, state: screenDash, haveSnap: true, snap: snap, previewLayout: 4, segFilterVar: -1, cfg: engine.DefaultConfig()}
	img, err := m.decodePreview(snap.Previews[0])
	if err != nil {
		t.Fatalf("webp decode failed: %v", err)
	}
	if b := img.Bounds(); b.Dx() != 16 || b.Dy() != 8 {
		t.Fatalf("webp bounds=%v want 16x8", b)
	}
	lines, err := m.renderPreviewItem(m.previewItems()[0], 16, 4, true)
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, "38;2;") || !strings.Contains(joined, "▀") {
		t.Errorf("webp preview not rendered with truecolor half blocks: %q", joined)
	}
	for i, l := range lines {
		if ansi.StringWidth(l) > 16 {
			t.Errorf("webp preview line %d too wide: %d", i, ansi.StringWidth(l))
		}
	}
}
