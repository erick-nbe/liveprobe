package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"liveprobe/internal/engine"
	"liveprobe/internal/model"
)

func mouseTestSnapshot(t *testing.T) model.Snapshot {
	t.Helper()
	snap := model.Snapshot{
		Status:   "complete",
		Head:     model.StreamHead{URL: "https://example.test/master.m3u8", Protocol: "HLS", Mode: "vod"},
		Stats:    model.Stats{Scheduled: 4, Completed: 4, Valid: 4, Segments: 3, Bytes: 1 << 20},
		Health:   model.Health{Score: 100, Label: "Excellent", Checks: 2, Passed: 2},
		Features: []model.Feature{{Name: "ABR ladder", Status: "yes", Detail: "3 rungs"}},
		Variants: []model.VariantSnapshot{
			{ID: "v1", Name: "360p", Kind: "video", Status: "done", Width: 640, Height: 360, FPS: 30, VideoCodec: "avc1.64001e", Container: "MPEG-TS", Valid: 1, Completed: 1, Scheduled: 1, Declared: model.VariantSpec{Bandwidth: 800000, Width: 640, Height: 360, FrameRate: 30, Codecs: "avc1.64001e,mp4a.40.2"}, Bytes: 100000},
			{ID: "v2", Name: "720p", Kind: "video", Status: "done", Width: 1280, Height: 720, FPS: 30, VideoCodec: "avc1.64001f", Container: "MPEG-TS", Valid: 1, Completed: 1, Scheduled: 1, Declared: model.VariantSpec{Bandwidth: 1600000, Width: 1280, Height: 720, FrameRate: 30, Codecs: "avc1.64001f,mp4a.40.2"}, Bytes: 200000},
			{ID: "v3", Name: "1080p", Kind: "video", Status: "done", Width: 1920, Height: 1080, FPS: 30, VideoCodec: "avc1.640028", Container: "MPEG-TS", Valid: 1, Completed: 1, Scheduled: 1, Declared: model.VariantSpec{Bandwidth: 4000000, Width: 1920, Height: 1080, FrameRate: 30, Codecs: "avc1.640028,mp4a.40.2"}, Bytes: 500000},
		},
		Segments: []model.SegmentResult{
			{ID: "s1", VariantID: "v1", VariantName: "360p", Kind: model.KindSegment, Sequence: 1, Order: 1, URL: "https://example.test/1.ts", Valid: true, Status: model.StatusDone, Container: "MPEG-TS", VideoSamples: 25, AudioSamples: 47, MediaDuration: 1, DeclaredDuration: 1, Bytes: 100000, TTFBMs: 10, StartedAt: time.Now()},
			{ID: "s2", VariantID: "v2", VariantName: "720p", Kind: model.KindSegment, Sequence: 1, Order: 1, URL: "https://example.test/2.ts", Valid: true, Status: model.StatusDone, Container: "MPEG-TS", VideoSamples: 25, AudioSamples: 47, MediaDuration: 1, DeclaredDuration: 1, Bytes: 200000, TTFBMs: 12, StartedAt: time.Now()},
		},
		Issues: []model.Issue{
			{Time: time.Now(), Severity: model.SevWarn, Code: "abr-spacing", VariantID: "v3", Message: "bandwidth gap"},
			{Time: time.Now(), Severity: model.SevInfo, Code: "media-note", Message: "informational"},
		},
		Manifests: []*model.ManifestInfo{
			{ID: "root", Kind: "master", Title: "Master playlist", Raw: "#EXTM3U\n", Sections: []model.ManifestSection{{Title: "Playlist", Rows: []model.KV{{Key: "Version", Value: "3"}}}}, Features: []model.Feature{{Name: "ABR", Status: "yes"}}},
			{ID: "pl:v1", Kind: "media", Title: "360p playlist", Raw: "#EXTM3U\n#EXTINF:1.0,\n", Sections: []model.ManifestSection{{Title: "Playlist", Rows: []model.KV{{Key: "Segments", Value: "1"}}}}},
		},
		Previews: testPreviewSnap(t).Previews,
	}
	snap.ABR = testABRSnapshot().ABR
	return snap
}

func testModel(t *testing.T, snap model.Snapshot) *Model {
	t.Helper()
	return &Model{width: 120, height: 36, state: screenDash, haveSnap: true, snap: snap, previewLayout: 4, segFilterVar: -1, cfg: engine.DefaultConfig()}
}

func mustHit(t *testing.T, m *Model, id string) hotspot {
	t.Helper()
	m.View()
	for i := len(m.hits) - 1; i >= 0; i-- {
		if m.hits[i].ID == id {
			return m.hits[i]
		}
	}
	var ids []string
	for _, h := range m.hits {
		ids = append(ids, h.ID)
	}
	t.Fatalf("hotspot %q not found; have %v", id, ids)
	return hotspot{}
}

func clickCell(t *testing.T, m *Model, h hotspot) {
	t.Helper()
	m.Update(tea.MouseMsg{X: h.X + h.W/2, Y: h.Y, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
}

func TestMouseTabsButtonsAndLanding(t *testing.T) {
	snap := mouseTestSnapshot(t)
	m := testModel(t, snap)
	// Hover a tab: hover state + footer tooltip.
	h := mustHit(t, m, "tab:4")
	m.Update(tea.MouseMsg{X: h.X + 1, Y: h.Y, Action: tea.MouseActionMotion})
	if m.hoverID != "tab:4" || !strings.Contains(m.hoverTip, "Preview") {
		t.Fatalf("hover tab state id=%q tip=%q", m.hoverID, m.hoverTip)
	}
	footer := stripANSI(strings.Split(m.View(), "\n")[m.height-1])
	if !strings.Contains(footer, "Preview —") {
		t.Errorf("footer does not show hover tooltip: %q", footer)
	}
	// Click Preview tab.
	h = mustHit(t, m, "tab:4")
	clickCell(t, m, h)
	if m.tab != tabPreview {
		t.Fatalf("click tab:4 selected tab %d", m.tab)
	}
	// Click Pause button.
	h = mustHit(t, m, "btn:pause")
	clickCell(t, m, h)
	if !m.paused {
		t.Errorf("Pause button did not pause")
	}
	h = mustHit(t, m, "btn:pause")
	if !strings.Contains(stripANSI(m.View()), "Resume") {
		t.Errorf("pause button label should switch to Resume")
	}
	clickCell(t, m, h)
	if m.paused {
		t.Errorf("Resume button did not unpause")
	}
	// Export button writes JSON.
	dir := t.TempDir()
	m.jsonPath = filepath.Join(dir, "report.json")
	h = mustHit(t, m, "btn:export")
	clickCell(t, m, h)
	if _, err := os.Stat(m.jsonPath); err != nil {
		t.Errorf("export button did not write report: %v", err)
	}
	// Help button opens help; Close button closes.
	h = mustHit(t, m, "btn:help")
	clickCell(t, m, h)
	if !m.help {
		t.Fatalf("help button did not open help")
	}
	h = mustHit(t, m, "btn:help-close")
	clickCell(t, m, h)
	if m.help {
		t.Errorf("help Close button did not close help")
	}
	// New button returns to landing with previous URL.
	h = mustHit(t, m, "btn:new")
	clickCell(t, m, h)
	if m.state != screenLanding || !strings.Contains(string(m.input), "example.test") {
		t.Errorf("New button state=%d input=%q", m.state, string(m.input))
	}
	// Landing clear button.
	land := &Model{width: 100, height: 28, state: screenLanding, segFilterVar: -1, cfg: engine.DefaultConfig()}
	land.input = []rune("https://example.test/master.m3u8")
	h = mustHit(t, land, "btn:landing-clear")
	clickCell(t, land, h)
	if len(land.input) != 0 {
		t.Errorf("landing clear button did not clear input: %q", string(land.input))
	}
	// Landing probe button with empty input produces validation error (no network).
	h = mustHit(t, land, "btn:probe")
	clickCell(t, land, h)
	if land.inputErr == "" {
		t.Errorf("landing probe with empty input should set inputErr")
	}
}

func TestMouseRowsAndPreview(t *testing.T) {
	snap := mouseTestSnapshot(t)
	m := testModel(t, snap)
	// Variants: click selects then opens details on second click.
	m.tab = tabVariants
	h := mustHit(t, m, "row:variants:1")
	clickCell(t, m, h)
	if m.cursor[tabVariants] != 1 || m.modal != nil {
		t.Fatalf("first row click cursor=%d modal=%v", m.cursor[tabVariants], m.modal != nil)
	}
	h = mustHit(t, m, "row:variants:1")
	clickCell(t, m, h)
	if m.modal == nil || !strings.Contains(m.modal.title, "Variant") {
		t.Fatalf("second row click should open variant modal, modal=%+v", m.modal)
	}
	h = mustHit(t, m, "btn:modal-close")
	clickCell(t, m, h)
	if m.modal != nil {
		t.Errorf("modal Close button did not close modal")
	}
	// ABR row.
	m.tab = tabABR
	h = mustHit(t, m, "row:abr:1")
	clickCell(t, m, h)
	if m.cursor[tabABR] != 1 {
		t.Errorf("ABR row click cursor=%d want 1", m.cursor[tabABR])
	}
	h = mustHit(t, m, "row:abr:1")
	clickCell(t, m, h)
	if m.modal == nil || !strings.Contains(m.modal.title, "ABR rung #2") {
		t.Errorf("ABR row modal=%+v", m.modal)
	}
	m.modal = nil
	// Segments row.
	m.tab = tabSegments
	h = mustHit(t, m, "row:segments:1")
	clickCell(t, m, h)
	if m.cursor[tabSegments] != 1 {
		t.Errorf("segment row click cursor=%d want 1", m.cursor[tabSegments])
	}
	h = mustHit(t, m, "row:segments:1")
	clickCell(t, m, h)
	if m.modal == nil || !strings.Contains(m.modal.title, "SEGMENT") {
		t.Errorf("segment row modal=%+v", m.modal)
	}
	m.modal = nil
	// Issues row.
	m.tab = tabIssues
	h = mustHit(t, m, "row:issues:1")
	clickCell(t, m, h)
	if m.cursor[tabIssues] != 1 {
		t.Errorf("issue row click cursor=%d want 1", m.cursor[tabIssues])
	}
	h = mustHit(t, m, "row:issues:1")
	clickCell(t, m, h)
	if m.modal == nil || !strings.Contains(m.modal.title, "Issue") {
		t.Errorf("issue row modal=%+v", m.modal)
	}
	m.modal = nil
	// Manifest arrows and open.
	m.tab = tabManifest
	h = mustHit(t, m, "btn:manifest-next")
	clickCell(t, m, h)
	if m.manifestIdx != 1 {
		t.Errorf("manifest next idx=%d want 1", m.manifestIdx)
	}
	h = mustHit(t, m, "btn:manifest-prev")
	clickCell(t, m, h)
	if m.manifestIdx != 0 {
		t.Errorf("manifest prev idx=%d want 0", m.manifestIdx)
	}
	h = mustHit(t, m, "btn:manifest-open")
	clickCell(t, m, h)
	if m.modal == nil || !strings.Contains(m.modal.title, "Manifest") {
		t.Errorf("manifest open modal=%+v", m.modal)
	}
	m.modal = nil
	// Preview cells and toolbar buttons.
	m.tab = tabPreview
	h = mustHit(t, m, "preview:cell:1")
	clickCell(t, m, h)
	if m.previewFocus != 1 {
		t.Errorf("preview cell click focus=%d want 1", m.previewFocus)
	}
	h = mustHit(t, m, "preview:cell:1")
	clickCell(t, m, h)
	if m.modal == nil || !strings.Contains(m.modal.title, "Preview") {
		t.Errorf("preview cell double click modal=%+v", m.modal)
	}
	h = mustHit(t, m, "btn:modal-close")
	clickCell(t, m, h)
	m.previewFocus = 0
	h = mustHit(t, m, "btn:preview-grid")
	clickCell(t, m, h)
	if m.previewLayout != 2 {
		t.Errorf("preview grid button layout=%d want 2", m.previewLayout)
	}
	h = mustHit(t, m, "btn:preview-play")
	clickCell(t, m, h)
	if !m.previewPlaying {
		t.Errorf("preview play button did not enable autoplay")
	}
	h = mustHit(t, m, "btn:preview-next")
	clickCell(t, m, h)
	if m.previewPage != 1 {
		t.Errorf("preview next button page=%d want 1", m.previewPage)
	}
	h = mustHit(t, m, "btn:preview-prev")
	clickCell(t, m, h)
	if m.previewPage != 0 {
		t.Errorf("preview prev button page=%d want 0", m.previewPage)
	}
	h = mustHit(t, m, "btn:preview-zoom")
	clickCell(t, m, h)
	if m.modal == nil || !strings.Contains(m.modal.title, "Preview") {
		t.Errorf("preview zoom button modal=%+v", m.modal)
	}
}

func TestMouseWheelAndLegacyEvents(t *testing.T) {
	snap := mouseTestSnapshot(t)
	m := testModel(t, snap)
	m.tab = tabVariants
	m.View()
	// Legacy wheel message (Type only).
	m.Update(tea.MouseMsg{Type: tea.MouseWheelDown, X: 5, Y: 10})
	if m.cursor[tabVariants] != 1 {
		t.Errorf("wheel down cursor=%d want 1", m.cursor[tabVariants])
	}
	m.Update(tea.MouseMsg{Type: tea.MouseWheelUp, X: 5, Y: 10})
	if m.cursor[tabVariants] != 0 {
		t.Errorf("wheel up cursor=%d want 0", m.cursor[tabVariants])
	}
	// Preview wheel advances page.
	m.tab = tabPreview
	m.previewLayout = 2
	m.View()
	m.Update(tea.MouseMsg{Type: tea.MouseWheelDown, X: 20, Y: 10})
	if m.previewPage != 1 {
		t.Errorf("preview wheel page=%d want 1", m.previewPage)
	}
	// Modal wheel scroll (modern event struct).
	m.tab = tabABR
	m.View()
	h := mustHit(t, m, "row:abr:0")
	clickCell(t, m, h)
	if m.modal == nil {
		t.Fatal("expected ABR modal")
	}
	m.View()
	m.Update(tea.MouseMsg{X: 10, Y: 10, Action: tea.MouseActionPress, Button: tea.MouseButtonWheelDown})
	if m.modal.scroll != 3 {
		t.Errorf("modal wheel scroll=%d want 3", m.modal.scroll)
	}
	// Motion legacy event sets hover; empty area clears it.
	m.modal = nil
	m.tab = tabOverview
	m.View()
	tab := mustHit(t, m, "tab:2")
	m.Update(tea.MouseMsg{Type: tea.MouseMotion, X: tab.X + 1, Y: tab.Y})
	if m.hoverID != "tab:2" {
		t.Errorf("legacy motion hover=%q want tab:2", m.hoverID)
	}
	m.Update(tea.MouseMsg{Type: tea.MouseMotion, X: 0, Y: m.height - 1})
	if m.hoverID != "" || m.hoverTip != "" {
		t.Errorf("empty motion did not clear hover: %q %q", m.hoverID, m.hoverTip)
	}
}
