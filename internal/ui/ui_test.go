package ui

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"liveprobe/internal/engine"
	"liveprobe/internal/model"
)

func loadPreviewSnap(t *testing.T) (int, int, *Model) {
	path := os.Getenv("UI_PREVIEW_JSON")
	if path == "" {
		t.Skip("UI_PREVIEW_JSON not set")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var rep model.Report
	if err := json.Unmarshal(b, &rep); err != nil {
		t.Fatal(err)
	}
	w, _ := strconv.Atoi(os.Getenv("UI_W"))
	if w == 0 {
		w = 120
	}
	h, _ := strconv.Atoi(os.Getenv("UI_H"))
	if h == 0 {
		h = 34
	}
	tab, _ := strconv.Atoi(os.Getenv("UI_TAB"))
	m := &Model{width: w, height: h, state: screenDash, haveSnap: true, snap: rep.Snapshot, segFilterVar: -1, cfg: engine.DefaultConfig()}
	m.tab = tabID(tab)
	cursor, _ := strconv.Atoi(os.Getenv("UI_CURSOR"))
	m.cursor[tabID(tab)] = cursor
	m.segKey = ""
	m.clampCursors()
	// Allow selecting active/first row explicitly.
	if sel, _ := strconv.Atoi(os.Getenv("UI_SEG_SEL")); sel > 0 {
		m.cursor[tabSegments] = sel
		m.segKey = ""
		m.clampCursors()
	}
	if v, _ := strconv.Atoi(os.Getenv("UI_SEG_VAR")); os.Getenv("UI_SEG_VAR") != "" {
		m.segFilterVar = v
		m.resetSegCursor()
	}
	return w, h, m
}

func TestPreview(t *testing.T) {
	w, h, m := loadPreviewSnap(t)
	mode := strings.ToLower(os.Getenv("UI_MODE"))
	switch mode {
	case "help":
		fmt.Println(stripANSI(m.viewHelp()))
		return
	case "modal":
		switch m.tab {
		case tabABR:
			if len(m.snap.ABR.Ladder) > 0 {
				m.modal = m.buildABRModal(m.snap.ABR.Ladder[clamp(m.cursor[tabABR], 0, len(m.snap.ABR.Ladder)-1)])
			}
		case tabPreview:
			m.modal = m.buildPreviewModal()
		case tabVariants:
			m.modal = m.buildVariantModal(m.cursor[tabVariants])
		case tabSegments:
			rows := m.segmentRows()
			if len(rows) > 0 {
				m.modal = m.buildSegmentModal(rows[clamp(m.cursor[tabSegments], 0, len(rows)-1)])
			}
		case tabManifest:
			m.modal = m.buildManifestModal(m.manifestIdx)
		case tabIssues:
			iss := m.filteredIssues()
			if len(iss) > 0 {
				m.modal = m.buildIssueModal(iss[clamp(m.cursor[tabIssues], 0, len(iss)-1)])
			}
		case tabConformance:
			if rows := m.conformanceRows(); len(rows) > 0 {
				m.modal = m.buildConformanceModal(rows[clamp(m.cursor[tabConformance], 0, len(rows)-1)].check)
			}
		}
		if m.modal == nil {
			// Tabs without data/selection fall back to the glossary modal so
			// modal layout can still be exercised for every tab.
			m.modal = m.buildGlossaryModal()
		}
		if m.modal == nil {
			t.Fatalf("no modal built for tab %d", m.tab)
		}
	}
	out := stripANSI(m.View())
	lines := strings.Split(out, "\n")
	fmt.Printf("=== %dx%d lines=%d tab=%d ===\n", w, h, len(lines), m.tab)
	for i, l := range lines {
		fmt.Printf("%02d|%s|\n", i, l)
	}
	for i, l := range lines {
		if got := ansi.StringWidth(l); got > w {
			t.Errorf("line %d too wide: %d > %d: %q", i, got, w, l)
		}
	}
	if len(lines) != h {
		t.Errorf("line count %d != height %d", len(lines), h)
	}
}

func stripANSI(s string) string { return ansi.Strip(s) }

func TestLandingAndEmptyDashboard(t *testing.T) {
	m := &Model{width: 100, height: 30, state: screenLanding, segFilterVar: -1, cfg: engine.DefaultConfig()}
	m.input = []rune("https://example.com/master.m3u8")
	out := stripANSI(m.viewLanding())
	lines := strings.Split(out, "\n")
	if len(lines) != 30 {
		t.Fatalf("landing height=%d want 30", len(lines))
	}
	if !strings.Contains(out, "stream probe") || !strings.Contains(out, "https://example.com/master.m3u8") {
		t.Fatalf("landing missing expected content:\n%s", out)
	}
	for i, l := range lines {
		if ansi.StringWidth(l) > 100 {
			t.Errorf("landing line %d too wide: %d", i, ansi.StringWidth(l))
		}
	}
	// Dashboard with no snapshot data should render every tab without panics and fit.
	for w := 60; w <= 160; w += 25 {
		for h := 20; h <= 40; h += 10 {
			m := &Model{width: w, height: h, state: screenDash, segFilterVar: -1, cfg: engine.DefaultConfig()}
			for tab := tabID(0); tab < tabCount; tab++ {
				m.tab = tab
				out := stripANSI(m.View())
				ls := strings.Split(out, "\n")
				if len(ls) != h {
					t.Errorf("empty dash w=%d h=%d tab=%d lines=%d", w, h, tab, len(ls))
				}
				for i, l := range ls {
					if ansi.StringWidth(l) > w {
						t.Errorf("empty dash w=%d h=%d tab=%d line %d too wide (%d)", w, h, tab, i, ansi.StringWidth(l))
					}
				}
			}
		}
	}
}

func TestLandingLogoResponsive(t *testing.T) {
	for _, sz := range [][2]int{{60, 20}, {80, 24}, {100, 30}, {140, 38}} {
		w, h := sz[0], sz[1]
		m := &Model{width: w, height: h, state: screenLanding, segFilterVar: -1, cfg: engine.DefaultConfig()}
		out := stripANSI(m.viewLanding())
		lines := strings.Split(out, "\n")
		if len(lines) != h {
			t.Errorf("landing %dx%d lines=%d want %d", w, h, len(lines), h)
		}
		foundBrand := strings.Contains(out, "LIVEPROBE") || strings.Contains(out, "▀") || strings.Contains(out, "▄")
		for i, l := range lines {
			if ansi.StringWidth(l) > w {
				t.Errorf("landing %dx%d line %d too wide: %d", w, h, i, ansi.StringWidth(l))
			}
		}
		if !foundBrand {
			t.Errorf("landing %dx%d missing brand/wordmark", w, h)
		}
		if w >= 68 && h >= 22 {
			if !strings.Contains(out, "▀") && !strings.Contains(out, "▄") {
				t.Errorf("landing %dx%d missing half-block wordmark", w, h)
			}
		}
	}
}
