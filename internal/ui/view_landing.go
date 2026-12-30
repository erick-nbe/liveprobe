package ui

import (
	"fmt"
	"math"
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// logoGlyphs defines a compact 5x5 pixel font used to draw the LIVEPROBE
// wordmark with Unicode half-block cells (5 pixel rows -> 3 terminal rows).
var logoGlyphs = map[rune][5]string{
	'L': {"10000", "10000", "10000", "10000", "11111"},
	'I': {"11111", "00100", "00100", "00100", "11111"},
	'V': {"10001", "10001", "10001", "01010", "00100"},
	'E': {"11111", "10000", "11110", "10000", "11111"},
	'P': {"11110", "10001", "11110", "10000", "10000"},
	'R': {"11110", "10001", "11110", "10100", "10011"},
	'O': {"01110", "10001", "10001", "10001", "01110"},
	'B': {"11110", "10001", "11110", "10001", "11110"},
}

var logoGradient = []string{"#5EEAD4", "#67E8F9", "#7DD3FC", "#93C5FD", "#A78BFA", "#C084FC"}

func logoGrid(word string) [][]bool {
	const gh = 5
	width := 0
	for i := range []rune(word) {
		if i > 0 {
			width++
		}
		width += 5
	}
	grid := make([][]bool, gh)
	for r := range grid {
		grid[r] = make([]bool, width)
	}
	x := 0
	first := true
	for _, ch := range word {
		g, ok := logoGlyphs[ch]
		if !ok {
			continue
		}
		if !first {
			x++
		}
		first = false
		for r := 0; r < gh; r++ {
			for c := 0; c < 5 && c < len(g[r]); c++ {
				if g[r][c] == '1' {
					grid[r][x+c] = true
				}
			}
		}
		x += 5
	}
	return grid
}

func hexRGB(h string) (int, int, int) {
	h = strings.TrimPrefix(h, "#")
	var r, g, b int
	_, _ = fmt.Sscanf(h, "%02x%02x%02x", &r, &g, &b)
	return r, g, b
}

func gradientAt(stops []string, t float64) string {
	if len(stops) == 0 {
		return colTeal
	}
	if t <= 0 {
		return stops[0]
	}
	if t >= 1 {
		return stops[len(stops)-1]
	}
	pos := t * float64(len(stops)-1)
	i := int(math.Floor(pos))
	f := pos - float64(i)
	r1, g1, b1 := hexRGB(stops[i])
	r2, g2, b2 := hexRGB(stops[i+1])
	r := int(math.Round(float64(r1) + (float64(r2)-float64(r1))*f))
	g := int(math.Round(float64(g1) + (float64(g2)-float64(g1))*f))
	b := int(math.Round(float64(b1) + (float64(b2)-float64(b1))*f))
	return fmt.Sprintf("#%02x%02x%02x", r, g, b)
}

// renderWordmark renders "LIVEPROBE" using half-block pixels with a teal to
// violet gradient. It returns 3 lines and the display width of the grid.
func renderWordmark(word string) ([]string, int) {
	grid := logoGrid(word)
	if len(grid) == 0 || len(grid[0]) == 0 {
		return nil, 0
	}
	cols := len(grid[0])
	rows := (len(grid) + 1) / 2
	out := make([]string, rows)
	for r := 0; r < rows; r++ {
		var b strings.Builder
		for x := 0; x < cols; x++ {
			top := grid[r*2][x]
			bottom := false
			if r*2+1 < len(grid) {
				bottom = grid[r*2+1][x]
			}
			if !top && !bottom {
				b.WriteByte(' ')
				continue
			}
			ct := gradientAt(logoGradient, float64(x)/math.Max(1, float64(cols-1)))
			cb := gradientAt(logoGradient, float64(x)/math.Max(1, float64(cols-1)))
			st := lipgloss.NewStyle()
			switch {
			case top && bottom:
				b.WriteString(st.Foreground(lipgloss.Color(ct)).Render("█"))
			case top:
				b.WriteString(st.Foreground(lipgloss.Color(ct)).Render("▀"))
			default:
				b.WriteString(st.Foreground(lipgloss.Color(cb)).Render("▄"))
			}
		}
		out[r] = b.String()
	}
	return out, cols
}

func (m *Model) viewLanding() string {
	w, h := m.width, m.height
	var lines []string
	compact := w < 68 || h < 22
	lines = append(lines, "")
	if compact {
		title := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(colTeal)).Render("◉ LIVEPROBE")
		lines = append(lines, center(title, w))
		lines = append(lines, center(stDim.Render("native stream probe · HLS · DASH"), w))
	} else {
		mark, mw := renderWordmark("LIVEPROBE")
		for _, l := range mark {
			lines = append(lines, center(l, w))
		}
		_ = mw
		lines = append(lines, "")
		lines = append(lines, center(stDim.Render("native stream probe  ·  HLS · LL-HLS · LHLS · DASH · LL-DASH"), w))
	}
	lines = append(lines, "")

	// Capability chips.
	var chips []string
	for _, c := range []struct {
		name string
		st   lipgloss.Style
	}{
		{"Native parsers", stBadgeTeal}, {"ABR", stBadgeBlue}, {"Preview", stBadge}, {"ClearKey / CENC", stBadgeAmber},
	} {
		chips = append(chips, c.st.Render(" "+c.name+" "))
	}
	// Drop chips that do not fit on one line.
	for len(chips) > 0 && swidth(strings.Join(chips, " ")) > w-4 {
		chips = chips[:len(chips)-1]
	}
	if len(chips) > 0 {
		lines = append(lines, center(strings.Join(chips, " "), w))
		lines = append(lines, "")
	}

	// Input card.
	cardW := 84
	if cardW > w-6 {
		cardW = w - 6
	}
	if cardW < 36 {
		cardW = 36
	}
	innerW := cardW - 4
	label := stAccent.Render("MANIFEST URL")
	if swidth(label) < innerW {
		label += stFaint.Render(strings.Repeat("─", max0(innerW-swidth(label)-1)))
	}
	prompt := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(colTeal)).Render("› ")
	inputText := string(m.input)
	avail := innerW - 3
	if swidth(inputText) > avail {
		r := []rune(inputText)
		if len(r) > avail {
			r = r[len(r)-avail:]
		}
		inputText = string(r)
	}
	var inputLine string
	if len(m.input) == 0 {
		inputLine = prompt + stFaint.Render("https://example.com/live/master.m3u8") + lipgloss.NewStyle().Foreground(lipgloss.Color(colTeal)).Render("▌")
	} else {
		inputLine = prompt + stText.Render(inputText) + lipgloss.NewStyle().Foreground(lipgloss.Color(colTeal)).Render("▌")
	}
	cardLines := []string{
		" " + label,
		"",
		" " + inputLine,
		"",
		" " + stFaint.Render("Paste an HLS (.m3u8) or DASH (.mpd) URL and press Enter"),
	}
	card := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(lipgloss.Color(colTeal)).
		Padding(0, 1).
		Width(cardW - 2).
		Render(strings.Join(cardLines, "\n"))
	for _, cl := range strings.Split(card, "\n") {
		lines = append(lines, strings.Repeat(" ", max0((w-swidth(cl))/2))+cl)
	}
	if m.inputErr != "" {
		lines = append(lines, "")
		lines = append(lines, center(stErr.Render("✗ "+m.inputErr), w))
	}
	lines = append(lines, "")
	// Action buttons (clickable in mouse mode).
	probeBtn := stTabActive.Render("  Enter · Probe  ")
	clearBtn := stFaint.Render("[ Ctrl+U clear ]")
	buttonLineIdx := len(lines)
	lines = append(lines, center(probeBtn+"  "+clearBtn, w))
	lines = append(lines, "")

	// Active options.
	prefetch := "on"
	if m.cfg.NoPrefetch || !m.cfg.PrefetchHints {
		prefetch = "off"
	}
	segs := fmtInt(int64(m.cfg.Segments))
	if m.cfg.Segments == 0 {
		segs = "all"
	}
	opt := fmt.Sprintf("workers %s  ·  segments %s  ·  prefetch %s", fmtInt(int64(m.cfg.Concurrency)), segs, prefetch)
	if m.cfg.Duration > 0 {
		opt += "  ·  limit " + m.cfg.Duration.String()
	}
	lines = append(lines, center(stFaint.Render(opt), w))
	lines = append(lines, "")
	keys := stDim.Render("enter") + stFaint.Render(" probe   ") +
		stDim.Render("?") + stFaint.Render(" help   ") +
		stDim.Render("ctrl+c") + stFaint.Render(" quit")
	lines = append(lines, center(keys, w))

	// Pad/center vertically when room allows.
	contentH := len(lines)
	top := 0
	if h > contentH {
		top = (h - contentH) / 3
	}
	out := make([]string, 0, h)
	for i := 0; i < top; i++ {
		out = append(out, "")
	}
	out = append(out, lines...)
	for len(out) < h {
		out = append(out, "")
	}
	if len(out) > h {
		out = out[:h]
	}
	// Register clickable hotspots for the action row.
	btnY := top + buttonLineIdx
	if btnY < h {
		rowW := swidth(probeBtn) + 2 + swidth(clearBtn)
		x0 := max0((w - rowW) / 2)
		pw := swidth(probeBtn)
		cw := swidth(clearBtn)
		m.addHit("btn:probe", "button", x0, btnY, pw, 1, "Start probing the manifest URL — key Enter")
		m.addHit("btn:landing-clear", "button", x0+pw+2, btnY, cw, 1, "Clear the URL input — key Ctrl+U")
	}
	// Hover tooltip on the last line while the mouse is over a technical term.
	if m.hoverTip != "" && len(out) > 0 {
		out[len(out)-1] = center(stInfo.Render("ℹ ")+stDim.Render(truncate(m.hoverTip, max0(w-4))), w)
	}
	return strings.Join(out, "\n")
}

func max0(v int) int {
	if v < 0 {
		return 0
	}
	return v
}
