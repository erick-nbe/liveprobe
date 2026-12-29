package ui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"liveprobe/internal/engine"
	"liveprobe/internal/model"
)

func testABRSnapshot() model.Snapshot {
	return model.Snapshot{
		ABR: model.ABRReport{
			Groups: 1, TotalRungs: 3, Warnings: 1, Infos: 1, Score: 85, Label: "Good",
			Summary: "3 rungs · 1 group(s) · 1 warning(s) · 1 info · score 85",
			Ladder: []model.ABRLadderEntry{
				{Group: "main", GroupLabel: "ABR", Rank: 1, VariantID: "v1", VariantName: "360p", Kind: "video", Width: 640, Height: 360, FPS: 30, Codec: "avc1.64001e", Container: "MPEG-TS", DeclaredBandwidth: 800000, MeasuredBitrateBps: 640000, MeasuredRatio: 0.80, Bytes: 160000, MediaDurationSec: 2, Segments: 2, Keyframes: 2, BFrames: 4, KeyframeInterval: 2.0, KeyframeFirst: true},
				{Group: "main", GroupLabel: "ABR", Rank: 2, VariantID: "v2", VariantName: "720p", Kind: "video", Width: 1280, Height: 720, FPS: 30, Codec: "avc1.64001f", Container: "MPEG-TS", DeclaredBandwidth: 1600000, MeasuredBitrateBps: 1280000, MeasuredRatio: 0.80, Bytes: 320000, MediaDurationSec: 2, Segments: 2, Keyframes: 2, BFrames: 4, KeyframeInterval: 2.0, KeyframeFirst: true},
				{Group: "main", GroupLabel: "ABR", Rank: 3, VariantID: "v3", VariantName: "1080p", Kind: "video", Width: 1920, Height: 1080, FPS: 30, Codec: "avc1.640028", Container: "MPEG-TS", DeclaredBandwidth: 6000000, MeasuredBitrateBps: 7600000, MeasuredRatio: 1.27, Bytes: 1900000, MediaDurationSec: 2, Segments: 2, Keyframes: 2, BFrames: 4, KeyframeInterval: 4.2, KeyframeFirst: true},
			},
			Checks: []model.ABRCheck{
				{Severity: model.SevWarn, Code: "abr-spacing", Group: "main", GroupLabel: "ABR", VariantID: "v3", Message: "720p → 1080p bandwidth gap is 3.75x; consider an intermediate rung"},
				{Severity: model.SevInfo, Code: "abr-keyframe", Group: "main", GroupLabel: "ABR", Message: "keyframe interval varies 2.00s–4.20s across rungs"},
			},
		},
	}
}

func TestABRTabLayoutAndInteraction(t *testing.T) {
	snap := testABRSnapshot()
	for _, sz := range [][2]int{{80, 24}, {100, 30}, {120, 34}, {140, 38}} {
		w, h := sz[0], sz[1]
		m := &Model{width: w, height: h, state: screenDash, haveSnap: true, snap: snap, previewLayout: 4, segFilterVar: -1, cfg: engine.DefaultConfig()}
		m.tab = tabABR
		out := stripANSI(m.View())
		lines := strings.Split(out, "\n")
		if len(lines) != h {
			t.Errorf("%dx%d lines=%d want %d", w, h, len(lines), h)
		}
		for i, l := range lines {
			if ansi.StringWidth(l) > w {
				t.Errorf("%dx%d line %d too wide: %d > %d: %q", w, h, i, ansi.StringWidth(l), w, l)
			}
		}
		if !strings.Contains(out, "ABR ladder") || !strings.Contains(out, "85") {
			t.Errorf("%dx%d missing ABR header:\n%s", w, h, out)
		}
		if w >= 100 && !strings.Contains(out, "1080p") {
			t.Errorf("%dx%d missing ladder row:\n%s", w, h, out)
		}
	}
	m := &Model{width: 120, height: 34, state: screenDash, haveSnap: true, snap: snap, previewLayout: 4, segFilterVar: -1, cfg: engine.DefaultConfig()}
	m.tab = tabABR
	m.handleDashKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("down")})
	if m.cursor[tabABR] != 1 {
		t.Errorf("down cursor=%d want 1", m.cursor[tabABR])
	}
	m.handleDashKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("end")})
	if m.cursor[tabABR] != 2 {
		t.Errorf("end cursor=%d want 2", m.cursor[tabABR])
	}
	m.handleDashKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("enter")})
	if m.modal == nil || !strings.Contains(m.modal.title, "ABR rung #3") {
		t.Fatalf("enter modal=%+v", m.modal)
	}
	modalText := stripANSI(m.viewModal())
	if !strings.Contains(modalText, "Measured/declared") || !strings.Contains(modalText, "abr-bitrate-over") && !strings.Contains(modalText, "abr-spacing") {
		t.Errorf("ABR modal missing details:\n%s", modalText)
	}
	for i, l := range strings.Split(modalText, "\n") {
		if ansi.StringWidth(l) > m.width {
			t.Errorf("ABR modal line %d too wide: %d", i, ansi.StringWidth(l))
		}
	}
	// Empty ABR state.
	empty := &Model{width: 80, height: 24, state: screenDash, haveSnap: true, snap: model.Snapshot{}, previewLayout: 4, segFilterVar: -1, cfg: engine.DefaultConfig()}
	empty.tab = tabABR
	if out := stripANSI(empty.View()); !strings.Contains(out, "No adaptive bitrate ladder") {
		t.Errorf("empty ABR state missing message:\n%s", out)
	}
}
