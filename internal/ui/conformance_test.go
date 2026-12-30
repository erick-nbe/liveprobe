package ui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"liveprobe/internal/engine"
	"liveprobe/internal/model"
)

func testConformanceSnapshot() model.Snapshot {
	rep := model.ConformanceReport{
		Checks: []model.ConformanceCheck{
			{Spec: "HLS", ID: "hls.master", Requirement: "Multivariant playlist parses with variants/renditions", Status: "pass", Detail: "12 variant(s)/rendition(s) discovered"},
			{Spec: "HLS", ID: "hls.llhls-parts", Requirement: "LL-HLS partial segments, PART-TARGET and hold-back are valid", Status: "warn", Detail: "llhls-holdback: PART-HOLD-BACK 0.500s is below 2x PART-TARGET (1.000s)"},
			{Spec: "HLS", ID: "segment.timeline", Requirement: "Consecutive segments have a continuous timeline", Status: "fail", Detail: "timeline-gap: 0.250s gap between #4 and #5"},
			{Spec: "HLS", ID: "hls.steering", Requirement: "EXT-X-CONTENT-STEERING pathway/clone/refresh handling works", Status: "n/a", Detail: "not present"},
		},
		Passed: 1, Warnings: 1, Failed: 1, NotApplicable: 1, Score: 33, Summary: "4 checks · 1 pass · 1 warn · 1 fail · 0 info · 1 n/a · 0 pending · score 33%",
	}
	snap := testABRSnapshot()
	snap.Conformance = rep
	snap.Issues = []model.Issue{
		{Severity: model.SevWarn, Code: "llhls-holdback", Message: "PART-HOLD-BACK 0.500s is below 2x PART-TARGET"},
		{Severity: model.SevWarn, Code: "timeline-gap", Message: "0.250s gap between #4 and #5"},
	}
	return snap
}

func TestConformanceTabLayoutAndInteraction(t *testing.T) {
	snap := testConformanceSnapshot()
	for _, sz := range [][2]int{{80, 24}, {100, 30}, {120, 34}, {140, 38}} {
		w, h := sz[0], sz[1]
		m := &Model{width: w, height: h, state: screenDash, haveSnap: true, snap: snap, previewLayout: 4, segFilterVar: -1, cfg: engine.DefaultConfig()}
		m.tab = tabConformance
		out := stripANSI(m.View())
		lines := strings.Split(out, "\n")
		if len(lines) != h {
			t.Errorf("%dx%d conformance lines=%d want %d", w, h, len(lines), h)
		}
		for i, l := range lines {
			if ansi.StringWidth(l) > w {
				t.Errorf("%dx%d conformance line %d too wide: %d: %q", w, h, i, ansi.StringWidth(l), l)
			}
		}
		if !strings.Contains(out, "CONFORMANCE") || !strings.Contains(out, "33%") {
			t.Errorf("%dx%d missing conformance header:\n%s", w, h, out)
		}
		if w >= 120 && !strings.Contains(out, "hls.llhls-parts") {
			t.Errorf("%dx%d missing check row:\n%s", w, h, out)
		}
	}
	m := &Model{width: 120, height: 34, state: screenDash, haveSnap: true, snap: snap, previewLayout: 4, segFilterVar: -1, cfg: engine.DefaultConfig()}
	m.tab = tabConformance
	// filter cycles: all -> problems (2) -> passing (1) -> all
	m.View()
	m.handleDashKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("f")})
	if len(m.conformanceRows()) != 2 {
		t.Errorf("problems filter rows=%d want 2", len(m.conformanceRows()))
	}
	m.handleDashKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("f")})
	if len(m.conformanceRows()) != 1 {
		t.Errorf("passing filter rows=%d want 1", len(m.conformanceRows()))
	}
	m.handleDashKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("f")})
	if len(m.conformanceRows()) != 4 {
		t.Errorf("all filter rows=%d want 4", len(m.conformanceRows()))
	}
	// keyboard selection + modal
	m.handleDashKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("down")})
	if m.cursor[tabConformance] != 1 {
		t.Errorf("down cursor=%d want 1", m.cursor[tabConformance])
	}
	m.handleDashKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("enter")})
	if m.modal == nil || !strings.Contains(m.modal.title, "hls.llhls-parts") {
		t.Fatalf("enter modal=%+v", m.modal)
	}
	modalText := stripANSI(m.viewModal())
	for _, want := range []string{"REQUIREMENT", "EVIDENCE", "HOW IT IS EVALUATED", "llhls-holdback", "PART-TARGET"} {
		if !strings.Contains(modalText, want) {
			t.Errorf("conformance modal missing %q:\n%s", want, modalText)
		}
	}
	for i, l := range strings.Split(modalText, "\n") {
		if ansi.StringWidth(l) > m.width {
			t.Errorf("modal line %d too wide: %d", i, ansi.StringWidth(l))
		}
	}
	m.modal = nil
	// mouse click selects row then opens modal; wheel scrolls; 8th tab key selects.
	m2 := &Model{width: 130, height: 36, state: screenDash, haveSnap: true, snap: snap, previewLayout: 4, segFilterVar: -1, cfg: engine.DefaultConfig()}
	m2.tab = tabIssues
	m2.View()
	m2.handleDashKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("8")})
	if m2.tab != tabConformance {
		t.Fatalf("key 8 selected tab %d", m2.tab)
	}
	h := mustHit(t, m2, "row:conformance:2")
	clickCell(t, m2, h)
	if m2.cursor[tabConformance] != 2 {
		t.Errorf("click row cursor=%d want 2", m2.cursor[tabConformance])
	}
	h = mustHit(t, m2, "row:conformance:2")
	clickCell(t, m2, h)
	if m2.modal == nil || !strings.Contains(m2.modal.title, "segment.timeline") {
		t.Errorf("second click modal=%+v", m2.modal)
	}
	m2.modal = nil
	m2.View()
	m2.Update(tea.MouseMsg{Type: tea.MouseWheelDown, X: 10, Y: 10})
	if m2.cursor[tabConformance] != 3 {
		t.Errorf("wheel cursor=%d want 3", m2.cursor[tabConformance])
	}
	// Empty conformance snapshot renders an explanation.
	empty := &Model{width: 90, height: 26, state: screenDash, haveSnap: true, snap: model.Snapshot{}, previewLayout: 4, segFilterVar: -1, cfg: engine.DefaultConfig()}
	empty.tab = tabConformance
	if out := stripANSI(empty.View()); !strings.Contains(out, "Conformance checklist is built") {
		t.Errorf("empty conformance message missing:\n%s", out)
	}
}
