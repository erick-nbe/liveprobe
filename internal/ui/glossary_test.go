package ui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"liveprobe/internal/engine"
)

func TestGlossaryEntriesAndContexts(t *testing.T) {
	seen := map[string]bool{}
	for _, e := range glossaryEntries {
		if strings.TrimSpace(e.Term) == "" || len(e.Def) < 15 {
			t.Errorf("bad glossary entry: %+v", e)
		}
		k := strings.ToLower(e.Term)
		if seen[k] {
			t.Errorf("duplicate glossary term %q", e.Term)
		}
		seen[k] = true
		if glossaryDef(e.Term) == "" {
			t.Errorf("glossaryDef missing for %q", e.Term)
		}
	}
	// Every contextual term referenced by the UI must resolve.
	snap := mouseTestSnapshot(t)
	m := testModel(t, snap)
	for tab := tabID(0); tab < tabCount; tab++ {
		m.tab = tab
		for _, term := range m.contextGlossaryTerms() {
			if glossaryDef(term) == "" {
				t.Errorf("tab %d contextual term %q has no glossary definition", tab, term)
			}
		}
	}
}

func TestGlossaryHoverTooltips(t *testing.T) {
	snap := mouseTestSnapshot(t)
	m := testModel(t, snap)
	m.tab = tabOverview
	m.View()
	var termHit *hotspot
	for i := range m.hits {
		h := &m.hits[i]
		if strings.HasPrefix(h.ID, "tip:glossary:") && (strings.Contains(h.Tip, "LL-HLS") || strings.Contains(h.Tip, "TTFB") || strings.Contains(h.Tip, "ABR")) {
			termHit = h
			break
		}
	}
	if termHit == nil {
		t.Fatalf("expected glossary hover hotspots in overview; got %d hits", len(m.hits))
	}
	m.Update(tea.MouseMsg{X: termHit.X + termHit.W/2, Y: termHit.Y, Action: tea.MouseActionMotion})
	if m.hoverID != termHit.ID || m.hoverTip != termHit.Tip {
		t.Fatalf("hover not updated: id=%q tip=%q want %q", m.hoverID, m.hoverTip, termHit.Tip)
	}
	footer := stripANSI(strings.Split(m.View(), "\n")[m.height-1])
	if !strings.Contains(footer, "ℹ") || !strings.Contains(footer, "—") {
		t.Errorf("footer missing hover tooltip: %q", footer)
	}
	// KPI card tooltip region.
	var kpi *hotspot
	for i := range m.hits {
		if m.hits[i].ID == "tip:kpi:0" {
			kpi = &m.hits[i]
			break
		}
	}
	if kpi == nil || !strings.Contains(kpi.Tip, "Stream protocol") {
		t.Fatalf("KPI Stream tooltip missing: %+v", kpi)
	}
	m.Update(tea.MouseMsg{X: kpi.X + 1, Y: kpi.Y + 1, Action: tea.MouseActionMotion})
	if !strings.Contains(m.hoverTip, "Stream protocol") {
		t.Errorf("KPI hover tip=%q", m.hoverTip)
	}
	// ABR column header glossary tooltip (Declared / Measured / KF / Res).
	m.tab = tabABR
	m.View()
	foundHeader := false
	for i := range m.hits {
		h := &m.hits[i]
		if h.Y == 7 && strings.Contains(h.Tip, "Declared bandwidth") {
			m.Update(tea.MouseMsg{X: h.X + 1, Y: h.Y, Action: tea.MouseActionMotion})
			if !strings.Contains(m.hoverTip, "Declared bandwidth") {
				t.Errorf("ABR header hover tip=%q", m.hoverTip)
			}
			foundHeader = true
			break
		}
	}
	if !foundHeader {
		t.Errorf("ABR header glossary tooltip not registered")
	}
}

func TestGlossaryModalAndHelpTooltips(t *testing.T) {
	snap := mouseTestSnapshot(t)
	m := testModel(t, snap)
	m.tab = tabABR
	m.View()
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("i")})
	if m.modal == nil || !strings.Contains(m.modal.title, "Glossary") {
		t.Fatalf("i did not open glossary modal: %+v", m.modal)
	}
	modalView := stripANSI(m.viewModal())
	if !strings.Contains(modalView, "CONTEXT") || !strings.Contains(modalView, "ABR") || !strings.Contains(modalView, "Measured bitrate") {
		t.Errorf("glossary modal missing context entries:\n%s", modalView[:min(600, len(modalView))])
	}
	for i, l := range strings.Split(modalView, "\n") {
		if ansi.StringWidth(l) > m.width {
			t.Errorf("glossary modal line %d too wide: %d", i, ansi.StringWidth(l))
		}
	}
	// Mouse over a glossary term inside the modal shows its definition in the
	// modal footer while keeping the Close button visible.
	out := m.View()
	_ = out
	var tip *hotspot
	for i := range m.hits {
		h := &m.hits[i]
		if strings.HasPrefix(h.ID, "tip:glossary:") {
			tip = h
			break
		}
	}
	if tip == nil {
		t.Fatalf("glossary modal has no hover terms")
	}
	m.Update(tea.MouseMsg{X: tip.X, Y: tip.Y, Action: tea.MouseActionMotion})
	if m.hoverTip != tip.Tip {
		t.Fatalf("modal hover tip=%q want %q", m.hoverTip, tip.Tip)
	}
	mv := stripANSI(m.View())
	last := strings.Split(mv, "\n")[m.height-1]
	if !strings.Contains(last, "ℹ") || !strings.Contains(last, "Close") {
		t.Errorf("modal footer should show tooltip and Close: %q", last)
	}
	// Help view exposes tooltips for technical text and documents mouse + i.
	m.modal = nil
	m.help = true
	m.tab = tabOverview
	m.View()
	helpTip := false
	for i := range m.hits {
		if m.hits[i].Kind == "tip" && strings.HasPrefix(m.hits[i].ID, "tip:glossary:") {
			helpTip = true
			break
		}
	}
	if !helpTip {
		t.Errorf("help view has no glossary hover hotspots")
	}
	helpText := stripANSI(m.viewHelp())
	for _, want := range []string{"mouse click", "mouse wheel", "glossary"} {
		if !strings.Contains(helpText, want) {
			t.Errorf("help text missing %q", want)
		}
	}
}

func TestLandingGlossaryHover(t *testing.T) {
	m := &Model{width: 100, height: 28, state: screenLanding, segFilterVar: -1, cfg: engine.DefaultConfig()}
	m.View()
	var tip *hotspot
	for i := range m.hits {
		h := &m.hits[i]
		if strings.HasPrefix(h.ID, "tip:glossary:") {
			tip = h
			break
		}
	}
	if tip == nil {
		t.Fatalf("landing screen has no glossary hotspots")
	}
	m.Update(tea.MouseMsg{X: tip.X, Y: tip.Y, Action: tea.MouseActionMotion})
	if m.hoverTip != tip.Tip {
		t.Fatalf("landing hover tip=%q want %q", m.hoverTip, tip.Tip)
	}
	last := stripANSI(strings.Split(m.View(), "\n")[m.height-1])
	if !strings.Contains(last, "ℹ") {
		t.Errorf("landing hover tooltip not shown on last line: %q", last)
	}
}
