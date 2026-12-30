// Package ui implements the Bubble Tea terminal interface for LiveProbe.
package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"liveprobe/internal/engine"
	"liveprobe/internal/model"
)

type screenState int

const (
	screenLanding screenState = iota
	screenDash
)

type tabID int

const (
	tabOverview tabID = iota
	tabVariants
	tabABR
	tabSegments
	tabPreview
	tabManifest
	tabIssues
	tabConformance
	tabCount
)

var tabNames = []string{"Overview", "Variants", "ABR", "Segments", "Preview", "Manifest", "Issues", "Conformance"}

type modalState struct {
	title  string
	lines  []string
	scroll int
}

type Model struct {
	parent   context.Context
	cfg      engine.Config
	noColor  bool
	jsonPath string

	width  int
	height int

	state    screenState
	input    []rune
	inputErr string

	eng      *engine.Engine
	cancel   context.CancelFunc
	snap     model.Snapshot
	haveSnap bool
	paused   bool

	tab            tabID
	cursor         [tabCount]int
	overviewScroll int
	segKey         string
	segFilterVar   int // -1 = all, else variant index
	segFilterKind  int // 0 all, 1 segment, 2 part, 3 prefetch, 4 init
	issueFilter    int // 0 all, 1 issues (warn+error), 2 errors only, 3 info
	confFilter     int // 0 all, 1 problems only, 2 passes only
	manifestIdx    int
	manifestScroll int
	modal          *modalState
	help           bool
	helpScroll     int
	toast          string
	toastUntil     time.Time
	spinner        int

	previewLayout      int // 4 / 2 / 1 grid cells per page
	previewFocus       int
	previewPage        int
	previewPlaying     bool
	previewTick        int
	previewDecodeCache map[string]*decodedPreview
	previewRenderCache map[previewRenderKey][]string

	hits        []hotspot
	hoverID     string
	hoverTip    string
	lastClickID string
}

// Run starts the TUI. If cfg.URL is non-empty the probe starts immediately.
func Run(ctx context.Context, cfg engine.Config, noColor bool, jsonPath string) error {
	if noColor {
		lipgloss.SetColorProfile(termenv.Ascii)
	}
	m := &Model{parent: ctx, cfg: cfg, noColor: noColor, jsonPath: jsonPath, width: 120, height: 36, segFilterVar: -1, previewLayout: 4}
	if strings.TrimSpace(cfg.URL) != "" {
		m.startProbe(cfg.URL)
	}
	p := tea.NewProgram(m, tea.WithAltScreen(), tea.WithMouseAllMotion())
	go func() {
		<-ctx.Done()
		p.Quit()
	}()
	_, err := p.Run()
	m.cancelEngine()
	if jsonPath != "" && jsonPath != "-" && m.eng != nil {
		// Auto-save the final report when --json was supplied to a TUI run.
		select {
		case <-m.eng.Done():
		case <-time.After(700 * time.Millisecond):
		}
		rep := model.Report{GeneratedAt: time.Now(), Snapshot: m.eng.Snapshot()}
		if b, merr := json.MarshalIndent(rep, "", "  "); merr == nil {
			_ = os.WriteFile(jsonPath, b, 0o644)
		}
	}
	return err
}

type tickMsg time.Time

func tickCmd() tea.Cmd {
	return tea.Tick(125*time.Millisecond, func(t time.Time) tea.Msg { return tickMsg(t) })
}

func (m *Model) Init() tea.Cmd { return tickCmd() }

func (m *Model) cancelEngine() {
	if m.cancel != nil {
		m.cancel()
		m.cancel = nil
	}
}

func (m *Model) startProbe(raw string) {
	url := strings.TrimSpace(raw)
	if url == "" {
		m.inputErr = "enter an HLS (.m3u8) or DASH (.mpd) URL"
		return
	}
	if !strings.HasPrefix(url, "http://") && !strings.HasPrefix(url, "https://") {
		url = "https://" + url
	}
	m.cancelEngine()
	cfg := m.cfg
	cfg.URL = url
	m.cfg = cfg
	eng := engine.New(cfg)
	ctx, cancel := context.WithCancel(m.parent)
	m.eng = eng
	m.cancel = cancel
	m.state = screenDash
	m.tab = tabOverview
	m.cursor = [tabCount]int{}
	m.segKey = ""
	m.segFilterVar = -1
	m.segFilterKind = 0
	m.issueFilter = 0
	m.manifestIdx = 0
	m.manifestScroll = 0
	m.overviewScroll = 0
	m.modal = nil
	m.help = false
	m.paused = false
	m.haveSnap = false
	m.snap = model.Snapshot{}
	m.inputErr = ""
	m.previewFocus = 0
	m.previewPage = 0
	m.previewPlaying = false
	m.previewTick = 0
	m.previewDecodeCache = nil
	m.previewRenderCache = nil
	eng.Start(ctx)
}

func (m *Model) refreshSnapshot(force bool) {
	if m.eng == nil || (m.paused && !force) {
		return
	}
	s := m.eng.Snapshot()
	m.snap = s
	m.haveSnap = true
	m.clampCursors()
}

func (m *Model) clampCursors() {
	n := len(m.snap.Variants)
	if n == 0 {
		m.cursor[tabVariants] = 0
	} else if m.cursor[tabVariants] >= n {
		m.cursor[tabVariants] = n - 1
	}
	if abrN := len(m.snap.ABR.Ladder); abrN == 0 {
		m.cursor[tabABR] = 0
	} else if m.cursor[tabABR] >= abrN {
		m.cursor[tabABR] = abrN - 1
	}
	if m.segFilterVar >= n {
		m.segFilterVar = n - 1
	}
	if m.segFilterVar < -1 {
		m.segFilterVar = -1
	}
	issues := m.filteredIssues()
	if len(issues) == 0 {
		m.cursor[tabIssues] = 0
	} else if m.cursor[tabIssues] >= len(issues) {
		m.cursor[tabIssues] = len(issues) - 1
	}
	mf := len(m.snap.Manifests)
	if mf == 0 {
		m.manifestIdx = 0
	} else {
		if m.manifestIdx >= mf {
			m.manifestIdx = mf - 1
		}
		if m.manifestIdx < 0 {
			m.manifestIdx = 0
		}
	}
	if rows := m.conformanceRows(); len(rows) == 0 {
		m.cursor[tabConformance] = 0
	} else if m.cursor[tabConformance] >= len(rows) {
		m.cursor[tabConformance] = len(rows) - 1
	}
	if m.previewLayout <= 0 {
		m.previewLayout = 4
	}
	if items := m.previewItems(); len(items) > 0 {
		bodyH := m.height - 6
		if bodyH < 4 {
			bodyH = 4
		}
		pc, pr := m.previewGridDims(bodyH)
		perPage := pc * pr
		if perPage < 1 {
			perPage = 1
		}
		pages := (len(items) + perPage - 1) / perPage
		m.previewPage = clamp(m.previewPage, 0, pages-1)
		m.previewFocus = clamp(m.previewFocus, 0, perPage-1)
	} else {
		m.previewPage = 0
		m.previewFocus = 0
	}
	rows := m.segmentRows()
	if len(rows) == 0 {
		m.cursor[tabSegments] = 0
		m.segKey = ""
		return
	}
	if m.segKey != "" {
		found := -1
		for i, r := range rows {
			if r.key == m.segKey {
				found = i
				break
			}
		}
		if found >= 0 {
			m.cursor[tabSegments] = found
		} else {
			if m.cursor[tabSegments] >= len(rows) {
				m.cursor[tabSegments] = len(rows) - 1
			}
			m.segKey = rows[m.cursor[tabSegments]].key
		}
	} else {
		m.cursor[tabSegments] = clamp(m.cursor[tabSegments], 0, len(rows)-1)
		m.segKey = rows[m.cursor[tabSegments]].key
	}
}

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		if m.width < 40 {
			m.width = 40
		}
		if m.height < 16 {
			m.height = 16
		}
		return m, nil
	case tickMsg:
		m.spinner++
		if m.state == screenDash && m.eng != nil && !m.paused {
			m.refreshSnapshot(false)
		}
		if m.state == screenDash && m.tab == tabPreview && m.previewPlaying && !m.paused {
			m.previewTick++
			if m.previewTick >= 8 {
				m.previewTick = 0
				m.advancePreview(1)
			}
		}
		if m.toast != "" && time.Now().After(m.toastUntil) {
			m.toast = ""
		}
		return m, tickCmd()
	case tea.KeyMsg:
		return m.handleKey(msg)
	case tea.MouseMsg:
		return m.handleMouse(msg)
	}
	return m, nil
}

func (m *Model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	if key == "ctrl+c" {
		m.cancelEngine()
		return m, tea.Quit
	}
	if m.help {
		visible := m.height - 4
		if visible < 1 {
			visible = 1
		}
		switch key {
		case "esc", "?", "enter", "q":
			m.help = false
			m.helpScroll = 0
		case "up", "k":
			m.helpScroll--
		case "down", "j":
			m.helpScroll++
		case "pgup", "ctrl+u":
			m.helpScroll -= visible - 2
		case "pgdown", "ctrl+d", " ":
			m.helpScroll += visible - 2
		case "home", "g":
			m.helpScroll = 0
		case "end", "G":
			m.helpScroll = 1 << 30
		}
		if m.helpScroll < 0 {
			m.helpScroll = 0
		}
		return m, nil
	}
	if m.modal != nil {
		switch key {
		case "esc", "enter":
			m.modal = nil
		case "up", "k":
			if m.modal.scroll > 0 {
				m.modal.scroll--
			}
		case "down", "j":
			m.modal.scroll++
		case "pgup", "ctrl+u":
			m.modal.scroll -= 12
			if m.modal.scroll < 0 {
				m.modal.scroll = 0
			}
		case "pgdown", "ctrl+d", " ":
			m.modal.scroll += 12
		case "home", "g":
			m.modal.scroll = 0
		case "end", "G":
			m.modal.scroll = 1 << 30
		}
		if m.modal != nil {
			maxScroll := len(m.modal.lines) - (m.height - 8)
			if maxScroll < 0 {
				maxScroll = 0
			}
			if m.modal.scroll > maxScroll {
				m.modal.scroll = maxScroll
			}
			if m.modal.scroll < 0 {
				m.modal.scroll = 0
			}
		}
		return m, nil
	}
	if m.state == screenLanding {
		return m.handleLandingKey(msg)
	}
	return m.handleDashKey(msg)
}

func (m *Model) handleLandingKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	switch key {
	case "ctrl+c":
		m.cancelEngine()
		return m, tea.Quit
	case "enter":
		m.startProbe(string(m.input))
	case "esc":
		m.input = nil
		m.inputErr = ""
	case "backspace", "ctrl+h":
		if len(m.input) > 0 {
			m.input = m.input[:len(m.input)-1]
		}
		m.inputErr = ""
	case "ctrl+u":
		m.input = nil
		m.inputErr = ""
	case "ctrl+v":
		// Clipboard paste is delivered via PasteMsg/bracketed paste; ignore here.
	default:
		if msg.Type == tea.KeyRunes {
			m.input = append(m.input, msg.Runes...)
			m.inputErr = ""
		} else if msg.Type == tea.KeySpace {
			m.input = append(m.input, ' ')
		}
		if msg.Paste && len(msg.Runes) > 0 {
			// handled above by KeyRunes
		}
	}
	return m, nil
}

func (m *Model) handleDashKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	switch key {
	case "q":
		m.cancelEngine()
		return m, tea.Quit
	case "?":
		m.help = true
		m.helpScroll = 0
		return m, nil
	case "i":
		m.modal = m.buildGlossaryModal()
		m.modal.scroll = 0
		return m, nil
	case "p":
		m.paused = !m.paused
		if !m.paused {
			m.refreshSnapshot(true)
		}
		return m, nil
	case "e":
		m.exportReport()
		return m, nil
	case "n":
		m.newProbe()
		return m, nil
	default:
		if len(key) == 1 && key[0] >= '1' && key[0] <= '9' {
			t := tabID(int(key[0] - '1'))
			if t >= 0 && t < tabCount {
				m.tab = t
			}
			return m, nil
		}
		switch key {
		case "tab":
			m.tab = (m.tab + 1) % tabCount
			return m, nil
		case "shift+tab":
			m.tab = (m.tab + tabCount - 1) % tabCount
			return m, nil
		}
	}
	if !m.haveSnap {
		m.refreshSnapshot(true)
	}
	switch m.tab {
	case tabOverview:
		// no cursor; optional scroll on tiny screens ignored
	case tabVariants:
		m.handleVariantKeys(key)
	case tabABR:
		m.handleABRKeys(key)
	case tabSegments:
		m.handleSegmentKeys(key)
	case tabPreview:
		m.handlePreviewKeys(key)
	case tabManifest:
		m.handleManifestKeys(key)
	case tabIssues:
		m.handleIssueKeys(key)
	case tabConformance:
		m.handleConformanceKeys(key)
	}
	return m, nil
}

func (m *Model) handleVariantKeys(key string) {
	n := len(m.snap.Variants)
	if n == 0 {
		return
	}
	switch key {
	case "up", "k":
		m.cursor[tabVariants]--
	case "down", "j":
		m.cursor[tabVariants]++
	case "pgup":
		m.cursor[tabVariants] -= 10
	case "pgdown":
		m.cursor[tabVariants] += 10
	case "home", "g":
		m.cursor[tabVariants] = 0
	case "end", "G":
		m.cursor[tabVariants] = n - 1
	case "enter":
		i := clamp(m.cursor[tabVariants], 0, n-1)
		m.modal = m.buildVariantModal(i)
		return
	default:
		return
	}
	m.cursor[tabVariants] = clamp(m.cursor[tabVariants], 0, n-1)
}

func (m *Model) hasSegmentFilter() bool {
	return m.segFilterVar >= 0 || m.segFilterKind != 0
}

func (m *Model) resetSegCursor() {
	m.segKey = ""
	m.cursor[tabSegments] = 0
	m.clampCursors()
}

func (m *Model) handleSegmentKeys(key string) {
	rows := m.segmentRows()
	switch key {
	case "up", "k":
		m.cursor[tabSegments]--
	case "down", "j":
		m.cursor[tabSegments]++
	case "pgup":
		m.cursor[tabSegments] -= 12
	case "pgdown":
		m.cursor[tabSegments] += 12
	case "home", "g":
		m.cursor[tabSegments] = 0
	case "end", "G":
		m.cursor[tabSegments] = len(rows) - 1
	case "enter":
		if len(rows) > 0 {
			i := clamp(m.cursor[tabSegments], 0, len(rows)-1)
			m.segKey = rows[i].key
			m.modal = m.buildSegmentModal(rows[i])
		}
		return
	case "v":
		n := len(m.snap.Variants)
		if n == 0 {
			return
		}
		m.segFilterVar++
		if m.segFilterVar >= n {
			m.segFilterVar = -1
		}
		m.resetSegCursor()
		return
	case "t":
		m.segFilterKind = (m.segFilterKind + 1) % 5
		m.resetSegCursor()
		return
	case "c":
		m.segFilterVar = -1
		m.segFilterKind = 0
		m.resetSegCursor()
		return
	default:
		return
	}
	if len(rows) == 0 {
		m.cursor[tabSegments] = 0
		m.segKey = ""
		return
	}
	m.cursor[tabSegments] = clamp(m.cursor[tabSegments], 0, len(rows)-1)
	m.segKey = rows[m.cursor[tabSegments]].key
}

func (m *Model) handleManifestKeys(key string) {
	mf := m.snap.Manifests
	switch key {
	case "left", "h", "[":
		if len(mf) > 0 {
			m.manifestIdx = (m.manifestIdx + len(mf) - 1) % len(mf)
			m.manifestScroll = 0
		}
	case "right", "l", "]":
		if len(mf) > 0 {
			m.manifestIdx = (m.manifestIdx + 1) % len(mf)
			m.manifestScroll = 0
		}
	case "up", "k":
		if m.manifestScroll > 0 {
			m.manifestScroll--
		}
	case "down", "j":
		m.manifestScroll++
	case "pgup":
		m.manifestScroll -= 15
		if m.manifestScroll < 0 {
			m.manifestScroll = 0
		}
	case "pgdown":
		m.manifestScroll += 15
	case "home", "g":
		m.manifestScroll = 0
	case "enter", " ":
		if len(mf) > 0 {
			m.modal = m.buildManifestModal(m.manifestIdx)
		}
	}
}

func (m *Model) handleIssueKeys(key string) {
	issues := m.filteredIssues()
	switch key {
	case "up", "k":
		m.cursor[tabIssues]--
	case "down", "j":
		m.cursor[tabIssues]++
	case "pgup":
		m.cursor[tabIssues] -= 10
	case "pgdown":
		m.cursor[tabIssues] += 10
	case "home", "g":
		m.cursor[tabIssues] = 0
	case "end", "G":
		m.cursor[tabIssues] = len(issues) - 1
	case "s":
		m.issueFilter = (m.issueFilter + 1) % 4
		m.cursor[tabIssues] = 0
		return
	case "enter":
		if len(issues) > 0 {
			i := clamp(m.cursor[tabIssues], 0, len(issues)-1)
			m.modal = m.buildIssueModal(issues[i])
		}
		return
	default:
		return
	}
	if len(issues) == 0 {
		m.cursor[tabIssues] = 0
	} else {
		m.cursor[tabIssues] = clamp(m.cursor[tabIssues], 0, len(issues)-1)
	}
}

func (m *Model) filteredIssues() []model.Issue {
	if !m.haveSnap {
		return nil
	}
	var out []model.Issue
	for _, is := range m.snap.Issues {
		switch m.issueFilter {
		case 1:
			if is.Severity != model.SevWarn && is.Severity != model.SevError {
				continue
			}
		case 2:
			if is.Severity != model.SevError {
				continue
			}
		case 3:
			if is.Severity != model.SevInfo {
				continue
			}
		}
		out = append(out, is)
	}
	// Most recent / severe first.
	for i := 0; i < len(out); i++ {
		for j := i + 1; j < len(out); j++ {
			si, sj := sevRank(out[i].Severity), sevRank(out[j].Severity)
			if sj > si || (sj == si && out[j].Time.After(out[i].Time)) {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}

func sevRank(s string) int {
	switch s {
	case "error":
		return 4
	case "warn":
		return 3
	case "info":
		return 2
	case "ok":
		return 1
	}
	return 0
}

func (m *Model) exportReport() {
	m.refreshSnapshot(true)
	rep := model.Report{GeneratedAt: time.Now(), Snapshot: m.snap}
	b, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		m.setToast("export failed: " + err.Error())
		return
	}
	path := m.jsonPath
	if path == "" || path == "-" {
		path = fmt.Sprintf("liveprobe-report-%s.json", time.Now().Format("20060102-150405"))
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		m.setToast("export failed: " + err.Error())
		return
	}
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	m.setToast("report saved → " + path)
}

func (m *Model) setToast(s string) {
	m.toast = s
	m.toastUntil = time.Now().Add(4 * time.Second)
}

func (m *Model) tabFromName(name string) tabID {
	for i, n := range tabNames {
		if n == name {
			return tabID(i)
		}
	}
	return tabOverview
}
