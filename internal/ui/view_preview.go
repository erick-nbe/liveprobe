package ui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"liveprobe/internal/model"
)

func (m *Model) previewToolbarLines(items []previewItem, cols, rows int) string {
	perPage := cols * rows
	if perPage < 1 {
		perPage = 1
	}
	pages := 1
	if len(items) > 0 {
		pages = (len(items) + perPage - 1) / perPage
	}
	page := clamp(m.previewPage, 0, pages-1)
	left := " " + stAccent.Render("PREVIEW") + stFaint.Render(fmt.Sprintf("  %d frame(s) · %d source(s) · grid %dx%d · page %d/%d",
		len(items), len(m.snap.Previews), cols, rows, page+1, pages))
	play := "Play"
	if m.previewPlaying {
		play = "Pause"
	}
	layout := fmt.Sprintf("Grid %d", m.previewLayout)
	btns := []string{
		stBadgeDim.Render(" ◀ "),
		badge(fmt.Sprintf("%s", layout), stBadgeBlue),
		stBadgeDim.Render(" ▶ "),
		badge(play, map[bool]lipgloss.Style{true: stBadgeAmber, false: stBadgeTeal}[m.previewPlaying]),
		badge("Zoom", stBadge),
	}
	right := strings.Join(btns, " ")
	if swidth(left)+swidth(right)+1 <= m.width {
		gap := m.width - swidth(left) - swidth(right) - 1
		if gap < 1 {
			gap = 1
		}
		return left + strings.Repeat(" ", gap) + right
	}
	return padRight(left, m.width)
}

func (m *Model) viewPreview(bodyH int) string {
	if bodyH < 4 {
		bodyH = 4
	}
	cols, rows := m.previewGridDims(bodyH)
	perPage := cols * rows
	if perPage < 1 {
		perPage = 1
	}
	items := m.previewItems()
	pages := 1
	if len(items) > 0 {
		pages = (len(items) + perPage - 1) / perPage
	}
	m.previewPage = clamp(m.previewPage, 0, pages-1)
	m.previewFocus = clamp(m.previewFocus, 0, perPage-1)

	toolbar := m.previewToolbarLines(items, cols, rows)
	// Register toolbar button hotspots (toolbar is the first body line, screen y=5).
	m.hitText("btn:preview-prev", "button", toolbar, 5, "◀", "Previous page of preview frames — key pgup or [")
	m.hitText("btn:preview-grid", "button", toolbar, 5, "Grid", "Cycle preview grid layout 4 / 2 / 1 — key g")
	m.hitText("btn:preview-next", "button", toolbar, 5, "▶", "Next page of preview frames — key pgdown or ]")
	playLabel := "Play"
	if m.previewPlaying {
		playLabel = "Pause"
	}
	m.hitText("btn:preview-play", "button", toolbar, 5, playLabel, "Toggle automatic frame/page slideshow — key space")
	m.hitText("btn:preview-zoom", "button", toolbar, 5, "Zoom", "Zoom focused preview frame — key enter (or click a selected cell)")
	if len(items) == 0 {
		lines := []string{
			"",
			"  " + stTitle.Render("No previewable frames yet"),
			"",
			"  " + stDim.Render("Thumbnail / image representations are captured automatically while probing:"),
			"  " + stFaint.Render("• DASH image AdaptationSets (JPEG/PNG/GIF/WebP, including thumbnail_tile sprites)"),
			"  " + stFaint.Render("• HLS image resources (.jpg/.png segments) and JPEG/PNG sidecars"),
			"  " + stFaint.Render("• WebVTT / TTML subtitle cues rendered as text frames"),
			"",
			"  " + stFaint.Render("Tiles are split into individual frames and rendered with truecolor half-blocks."),
			"  " + stFaint.Render("Change the grid with [g], flip pages with [pgup/pgdn] or [ ], zoom with [enter]."),
			"  " + stFaint.Render("Use --segments 0 (or enough segments) to collect more thumbnails."),
		}
		return toolbar + "\n" + panel("Preview", lines, m.width, bodyH-1, colBorder, true)
	}

	gridH := bodyH - 1
	cellW := m.width / cols
	cellH := gridH / rows
	if cellW < 8 || cellH < 4 {
		return toolbar + "\n" + panel("Preview", []string{stDim.Render("Terminal too small for previews")}, m.width, bodyH-1, colBorder, true)
	}
	// Render each cell.
	start := m.previewPage * perPage
	var rowBlocks []string
	for r := 0; r < rows; r++ {
		var cells []string
		for c := 0; c < cols; c++ {
			ci := r*cols + c
			// Distribute rounding remainder to the last column/row.
			cw := cellW
			if c == cols-1 {
				cw = m.width - cellW*(cols-1)
			}
			ch := cellH
			if r == rows-1 {
				ch = gridH - cellH*(rows-1)
			}
			idx := start + ci
			// Grid starts one line below the toolbar (screen y=6).
			cellY := 6 + r*cellH
			cellX := c * cellW
			if idx < len(items) && cellY+ch <= m.height-1 {
				kindTip := "image frame"
				if items[idx].TileTotal > 1 {
					kindTip = "thumbnail_tile sprite frame"
				}
				tip := truncate(previewItemLabel(items[idx]), 60) + " · " + kindTip + " — click to select, click again to zoom"
				m.addHit(fmt.Sprintf("preview:cell:%d", ci), "cell", cellX, cellY, cw, ch, tip)
			}
			focused := ci == m.previewFocus && idx < len(items)
			var cell string
			if idx >= len(items) {
				cell = panel(fmt.Sprintf("Slot %d", ci+1), []string{"", stFaint.Render("empty preview slot")}, cw, ch, colBorder, false)
			} else {
				it := items[idx]
				f := it.Frame
				title := fmt.Sprintf("%d · %s", ci+1, previewItemLabel(it))
				innerW := cw - 4
				innerH := ch - 3
				var lines []string
				var renderErr error
				if innerW >= 2 && innerH >= 1 {
					if f.Kind == "text" {
						lines = padPreviewLines(wrapPlain(f.Text, innerW, ""), innerW, innerH)
					} else {
						lines, renderErr = m.renderPreviewItem(it, innerW, innerH, !m.noColor)
					}
				}
				if renderErr != nil {
					lines = []string{"", "  " + stWarn.Render("preview unavailable"), "  " + stFaint.Render(truncate(renderErr.Error(), max0(innerW-2)))}
				}
				if len(lines) < innerH {
					for len(lines) < innerH {
						lines = append(lines, "")
					}
				}
				if len(lines) > innerH {
					lines = lines[:innerH]
				}
				_ = f
				cell = panel(title, lines, cw, ch, colBorder, focused)
			}
			cells = append(cells, cell)
		}
		rowBlocks = append(rowBlocks, lipgloss.JoinHorizontal(lipgloss.Top, cells...))
	}
	grid := fitBlock(strings.Join(rowBlocks, "\n"), m.width, gridH)
	return toolbar + "\n" + grid
}

// buildPreviewModal renders the selected preview frame full-body in a modal.
func (m *Model) buildPreviewModal() *modalState {
	it := m.previewZoomedItem()
	if it == nil {
		return nil
	}
	f := it.Frame
	title := "Preview · " + previewItemLabel(*it)
	if f.Width > 0 && f.Height > 0 {
		title += fmt.Sprintf(" · %dx%d", f.Width, f.Height)
	}
	if f.TileCols > 1 && f.TileRows > 1 {
		title += fmt.Sprintf(" · sprite %dx%d", f.TileCols, f.TileRows)
	}
	if f.Mime != "" {
		title += " · " + f.Mime
	}
	w := m.width
	h := m.height - 1
	innerW := w - 4
	innerH := h - 3
	cols, rows := previewFit(f.Width, f.Height, innerW, innerH-1)
	_ = cols
	_ = rows
	var lines []string
	if f.Kind == "text" {
		lines = wrapPlain(f.Text, innerW, "")
	} else {
		imgLines, err := m.renderPreviewItem(*it, innerW, innerH-1, !m.noColor)
		if err != nil {
			lines = []string{"", stWarn.Render("  preview unavailable: " + err.Error())}
		} else {
			lines = imgLines
		}
	}
	meta := fmt.Sprintf("source %s · %s · %s", f.VariantName, previewMimeShort(f.Mime), formatBytes(f.Bytes))
	if f.URL != "" {
		meta += " · " + truncate(f.URL, max0(innerW-60))
	}
	lines = append(lines, stFaint.Render("  "+truncate(meta, max0(innerW-2))))
	return &modalState{title: title, lines: lines}
}

func (m *Model) advancePreview(delta int) {
	items := m.previewItems()
	if len(items) == 0 {
		m.previewPage = 0
		return
	}
	bodyH := m.height - 6
	if bodyH < 4 {
		bodyH = 4
	}
	cols, rows := m.previewGridDims(bodyH)
	perPage := cols * rows
	if perPage < 1 {
		perPage = 1
	}
	pages := (len(items) + perPage - 1) / perPage
	m.previewPage = (m.previewPage + delta) % pages
	if m.previewPage < 0 {
		m.previewPage += pages
	}
}

func (m *Model) handlePreviewKeys(key string) {
	items := m.previewItems()
	bodyH := m.height - 6
	if bodyH < 4 {
		bodyH = 4
	}
	cols, rows := m.previewGridDims(bodyH)
	perPage := cols * rows
	if perPage < 1 {
		perPage = 1
	}
	pages := 1
	if len(items) > 0 {
		pages = (len(items) + perPage - 1) / perPage
	}
	switch key {
	case "left", "h":
		if m.previewFocus%cols > 0 {
			m.previewFocus--
		}
	case "right", "l":
		if m.previewFocus%cols < cols-1 {
			m.previewFocus++
		}
	case "up", "k":
		if m.previewFocus >= cols {
			m.previewFocus -= cols
		}
	case "down", "j":
		if m.previewFocus+cols < perPage {
			m.previewFocus += cols
		}
	case "pgup", "[":
		m.previewPage--
	case "pgdown", "]", " ":
		if key == " " {
			if len(items) == 0 {
				return
			}
			m.previewPlaying = !m.previewPlaying
			return
		}
		m.previewPage++
	case "home":
		m.previewPage = 0
	case "end":
		m.previewPage = pages - 1
	case "g":
		m.cyclePreviewLayout()
	case "enter":
		if len(items) > 0 {
			m.modal = m.buildPreviewModal()
		}
	}
	m.previewPage = clamp(m.previewPage, 0, pages-1)
	m.previewFocus = clamp(m.previewFocus, 0, perPage-1)
}

var _ model.PreviewFrame
