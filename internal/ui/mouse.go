package ui

import (
	"strconv"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

var tabTooltips = map[tabID]string{
	tabOverview:    "Overview — stream health, throughput, latency, codecs and protocol features",
	tabVariants:    "Variants — declared vs measured renditions, codecs, resolution and bitrate",
	tabABR:         "ABR ladder — bandwidth steps, measured bitrate and switching checks",
	tabSegments:    "Segments — downloaded segments/parts/prefetch with timing and payload analysis",
	tabPreview:     "Preview — terminal rendering of thumbnail/image frames and tile sprites",
	tabManifest:    "Manifest — parsed playlist/MPD sections, features and raw text",
	tabIssues:      "Issues — validation findings sorted by severity",
	tabConformance: "Conformance — Apple HLS / RFC 8216bis and DASH-IF checklist with evidence",
}

// hotspot is a clickable/tooltip region in screen cell coordinates.
type hotspot struct {
	ID   string
	Kind string // tab, button, row, cell, preview
	X, Y int
	W, H int
	Tip  string
}

func (m *Model) addHit(id, kind string, x, y, w, h int, tip string) {
	if w <= 0 || h <= 0 {
		return
	}
	m.hits = append(m.hits, hotspot{ID: id, Kind: kind, X: x, Y: y, W: w, H: h, Tip: tip})
}

// hitAt returns the topmost hotspot at terminal cell (x,y).
func (m *Model) hitAt(x, y int) *hotspot {
	for i := len(m.hits) - 1; i >= 0; i-- {
		h := &m.hits[i]
		if x >= h.X && x < h.X+h.W && y >= h.Y && y < h.Y+h.H {
			return h
		}
	}
	return nil
}

// hitText registers a hotspot around the first occurrence of sub in a rendered line.
func (m *Model) hitText(id, kind string, line string, y int, sub, tip string) *hotspot {
	plain := ansi.Strip(line)
	idx := strings.Index(plain, sub)
	if idx < 0 {
		return nil
	}
	x := ansi.StringWidth(plain[:idx])
	w := ansi.StringWidth(sub)
	m.addHit(id, kind, x, y, w, 1, tip)
	return &m.hits[len(m.hits)-1]
}

// m.mouseAction normalizes modern MouseAction/Button and legacy Type fields.
func mouseActionType(msg tea.MouseMsg) (action tea.MouseAction, button tea.MouseButton) {
	action, button = msg.Action, msg.Button
	if msg.Type != 0 && action == tea.MouseActionPress && button == tea.MouseButtonNone {
		switch msg.Type {
		case tea.MouseLeft:
			action, button = tea.MouseActionPress, tea.MouseButtonLeft
		case tea.MouseRight:
			action, button = tea.MouseActionPress, tea.MouseButtonRight
		case tea.MouseMiddle:
			action, button = tea.MouseActionPress, tea.MouseButtonMiddle
		case tea.MouseRelease:
			action, button = tea.MouseActionRelease, tea.MouseButtonLeft
		case tea.MouseWheelUp:
			action, button = tea.MouseActionPress, tea.MouseButtonWheelUp
		case tea.MouseWheelDown:
			action, button = tea.MouseActionPress, tea.MouseButtonWheelDown
		case tea.MouseWheelLeft:
			action, button = tea.MouseActionPress, tea.MouseButtonWheelLeft
		case tea.MouseWheelRight:
			action, button = tea.MouseActionPress, tea.MouseButtonWheelRight
		case tea.MouseMotion:
			action, button = tea.MouseActionMotion, tea.MouseButtonNone
		}
	}
	if tea.MouseEvent(msg).IsWheel() {
		action = tea.MouseActionPress
		button = msg.Button
	}
	return action, button
}

func (m *Model) handleMouse(msg tea.MouseMsg) (tea.Model, tea.Cmd) {
	action, button := mouseActionType(msg)
	switch button {
	case tea.MouseButtonWheelUp:
		m.handleWheel(-1)
		return m, nil
	case tea.MouseButtonWheelDown:
		m.handleWheel(1)
		return m, nil
	case tea.MouseButtonWheelLeft:
		m.handleWheel(-1)
		m.handleWheel(-1)
		return m, nil
	case tea.MouseButtonWheelRight:
		m.handleWheel(1)
		m.handleWheel(1)
		return m, nil
	}
	switch action {
	case tea.MouseActionMotion:
		if h := m.hitAt(msg.X, msg.Y); h != nil {
			if m.hoverID != h.ID || m.hoverTip != h.Tip {
				m.hoverID = h.ID
				m.hoverTip = h.Tip
			}
		} else if m.hoverID != "" || m.hoverTip != "" {
			m.hoverID = ""
			m.hoverTip = ""
		}
	case tea.MouseActionPress:
		if button != tea.MouseButtonLeft {
			return m, nil
		}
		h := m.hitAt(msg.X, msg.Y)
		if h == nil {
			return m, nil
		}
		m.lastClickID = h.ID
		m.hoverID = h.ID
		m.hoverTip = h.Tip
		m.activateHotspot(h.ID)
	}
	return m, nil
}

func (m *Model) handleWheel(dy int) {
	if m.help {
		m.helpScroll += dy * 3
		if m.helpScroll < 0 {
			m.helpScroll = 0
		}
		return
	}
	if m.modal != nil {
		m.modal.scroll += dy * 3
		if m.modal.scroll < 0 {
			m.modal.scroll = 0
		}
		return
	}
	if m.state != screenDash {
		return
	}
	switch m.tab {
	case tabVariants:
		if len(m.snap.Variants) > 0 {
			m.cursor[tabVariants] = clamp(m.cursor[tabVariants]+dy, 0, len(m.snap.Variants)-1)
		}
	case tabABR:
		if len(m.snap.ABR.Ladder) > 0 {
			m.cursor[tabABR] = clamp(m.cursor[tabABR]+dy, 0, len(m.snap.ABR.Ladder)-1)
		}
	case tabSegments:
		rows := m.segmentRows()
		if len(rows) > 0 {
			m.cursor[tabSegments] = clamp(m.cursor[tabSegments]+dy, 0, len(rows)-1)
			m.segKey = rows[m.cursor[tabSegments]].key
		}
	case tabIssues:
		issues := m.filteredIssues()
		if len(issues) > 0 {
			m.cursor[tabIssues] = clamp(m.cursor[tabIssues]+dy, 0, len(issues)-1)
		}
	case tabConformance:
		rows := m.conformanceRows()
		if len(rows) > 0 {
			m.cursor[tabConformance] = clamp(m.cursor[tabConformance]+dy, 0, len(rows)-1)
		}
	case tabPreview:
		if len(m.previewItems()) > 0 {
			m.advancePreview(dy)
		}
	case tabManifest:
		m.manifestScroll += dy * 3
		if m.manifestScroll < 0 {
			m.manifestScroll = 0
		}
	case tabOverview:
		m.overviewScroll += dy
		if m.overviewScroll < 0 {
			m.overviewScroll = 0
		}
	}
}

func (m *Model) activateHotspot(id string) {
	switch {
	case strings.HasPrefix(id, "tab:"):
		if n, err := strconv.Atoi(strings.TrimPrefix(id, "tab:")); err == nil && n >= 0 && n < int(tabCount) {
			m.tab = tabID(n)
		}
	case id == "btn:pause":
		m.paused = !m.paused
		if !m.paused {
			m.refreshSnapshot(true)
		}
	case id == "btn:export":
		m.exportReport()
	case id == "btn:new":
		m.newProbe()
	case id == "btn:help":
		m.help = true
		m.helpScroll = 0
	case id == "btn:probe":
		m.startProbe(string(m.input))
	case id == "btn:landing-clear":
		m.input = nil
		m.inputErr = ""
	case id == "btn:manifest-prev":
		m.manifestStep(-1)
	case id == "btn:manifest-next":
		m.manifestStep(1)
	case id == "btn:manifest-open":
		if len(m.snap.Manifests) > 0 {
			m.modal = m.buildManifestModal(m.manifestIdx)
		}
	case id == "btn:preview-prev":
		m.advancePreview(-1)
	case id == "btn:preview-next":
		m.advancePreview(1)
	case id == "btn:preview-grid":
		m.cyclePreviewLayout()
	case id == "btn:preview-play":
		if len(m.previewItems()) > 0 {
			m.previewPlaying = !m.previewPlaying
		}
	case id == "btn:preview-zoom":
		if mod := m.buildPreviewModal(); mod != nil {
			m.modal = mod
		}
	case id == "btn:modal-close":
		m.modal = nil
	case id == "btn:help-close":
		m.help = false
	case strings.HasPrefix(id, "row:variants:"):
		if n, err := strconv.Atoi(strings.TrimPrefix(id, "row:variants:")); err == nil && n >= 0 && n < len(m.snap.Variants) {
			if m.cursor[tabVariants] == n {
				m.modal = m.buildVariantModal(n)
			} else {
				m.cursor[tabVariants] = n
			}
		}
	case strings.HasPrefix(id, "row:abr:"):
		if n, err := strconv.Atoi(strings.TrimPrefix(id, "row:abr:")); err == nil && n >= 0 && n < len(m.snap.ABR.Ladder) {
			if m.cursor[tabABR] == n {
				m.modal = m.buildABRModal(m.snap.ABR.Ladder[n])
			} else {
				m.cursor[tabABR] = n
			}
		}
	case strings.HasPrefix(id, "row:segments:"):
		if n, err := strconv.Atoi(strings.TrimPrefix(id, "row:segments:")); err == nil {
			rows := m.segmentRows()
			if n >= 0 && n < len(rows) {
				if m.cursor[tabSegments] == n && m.segKey == rows[n].key {
					m.modal = m.buildSegmentModal(rows[n])
				} else {
					m.cursor[tabSegments] = n
					m.segKey = rows[n].key
				}
			}
		}
	case strings.HasPrefix(id, "row:conformance:"):
		if n, err := strconv.Atoi(strings.TrimPrefix(id, "row:conformance:")); err == nil {
			rows := m.conformanceRows()
			if n >= 0 && n < len(rows) {
				if m.cursor[tabConformance] == n {
					m.modal = m.buildConformanceModal(rows[n].check)
				} else {
					m.cursor[tabConformance] = n
				}
			}
		}
	case strings.HasPrefix(id, "row:issues:"):
		if n, err := strconv.Atoi(strings.TrimPrefix(id, "row:issues:")); err == nil {
			issues := m.filteredIssues()
			if n >= 0 && n < len(issues) {
				if m.cursor[tabIssues] == n {
					m.modal = m.buildIssueModal(issues[n])
				} else {
					m.cursor[tabIssues] = n
				}
			}
		}
	case strings.HasPrefix(id, "preview:cell:"):
		if n, err := strconv.Atoi(strings.TrimPrefix(id, "preview:cell:")); err == nil {
			if m.previewFocus == n {
				if mod := m.buildPreviewModal(); mod != nil {
					m.modal = mod
				}
			} else {
				m.previewFocus = n
			}
		}
	}
}

func (m *Model) newProbe() {
	prev := m.cfg.URL
	if m.haveSnap && m.snap.Head.URL != "" {
		prev = m.snap.Head.URL
	}
	m.cancelEngine()
	m.eng = nil
	m.state = screenLanding
	m.modal = nil
	m.help = false
	m.input = []rune(prev)
	m.inputErr = ""
	m.toast = ""
	m.hoverID = ""
	m.hoverTip = ""
}

func (m *Model) manifestStep(delta int) {
	mf := m.snap.Manifests
	if len(mf) == 0 {
		return
	}
	m.manifestIdx = (m.manifestIdx + delta) % len(mf)
	if m.manifestIdx < 0 {
		m.manifestIdx += len(mf)
	}
	m.manifestScroll = 0
}

func (m *Model) cyclePreviewLayout() {
	switch m.previewLayout {
	case 4:
		m.previewLayout = 2
	case 2:
		m.previewLayout = 1
	default:
		m.previewLayout = 4
	}
	m.previewFocus = 0
	m.previewPage = 0
	m.previewPlaying = false
}
