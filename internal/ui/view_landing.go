package ui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
)

var logoSolid = []string{
	"██╗     ██╗██╗   ██╗███████╗    ██████╗ ██████╗  ██████╗ ██████╗ ███████╗",
	"██║     ██║██║   ██║██╔════╝    ██╔══██╗██╔══██╗██╔═══██╗██╔══██╗██╔════╝",
	"██║     ██║██║   ██║█████╗      ██████╔╝██████╔╝██║   ██║██████╔╝█████╗  ",
	"██║     ██║╚██╗ ██╔╝██╔══╝      ██╔═══╝ ██╔══██╗██║   ██║██╔══██╗██╔══╝  ",
	"███████╗██║ ╚████╔╝ ███████╗    ██║     ██║  ██║╚██████╔╝██║  ██║███████╗",
	"╚══════╝╚═╝  ╚═══╝  ╚══════╝    ╚═╝     ╚═╝  ╚═╝ ╚═════╝ ╚═╝  ╚═╝╚══════╝",
}

var logoGradient = []string{"#5EEAD4", "#67E8F9", "#7DD3FC", "#93C5FD", "#A78BFA", "#C084FC"}

func (m *Model) viewLanding() string {
	w, h := m.width, m.height
	var lines []string
	compact := w < 86 || h < 26
	if compact {
		lines = append(lines, "", "")
		title := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(colTeal)).Render("◆ LIVEPROBE")
		lines = append(lines, center(title, w))
		lines = append(lines, center(stDim.Render("stream probe · HLS · LL-HLS · LHLS · DASH · LL-DASH"), w))
	} else {
		lines = append(lines, "", "")
		for i, l := range logoSolid {
			st := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(logoGradient[i]))
			lines = append(lines, center(st.Render(strings.TrimRight(l, " ")), w))
		}
		lines = append(lines, "")
		lines = append(lines, center(stDim.Render("stream probe  ·  HLS · LL-HLS · LHLS · DASH · LL-DASH"), w))
	}
	lines = append(lines, "")

	// Feature chips row.
	var chips []string
	for _, c := range []struct {
		name string
		st   lipgloss.Style
	}{
		{"HLS", stBadgeBlue}, {"LL-HLS", stBadgeTeal}, {"LHLS", stBadge}, {"DASH", stBadgeBlue}, {"LL-DASH", stBadgeTeal},
	} {
		chips = append(chips, c.st.Render(" "+c.name+" "))
	}
	lines = append(lines, center(strings.Join(chips, " "), w))
	lines = append(lines, "")

	// Input card.
	cardW := 86
	if cardW > w-6 {
		cardW = w - 6
	}
	if cardW < 36 {
		cardW = 36
	}
	innerW := cardW - 4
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
		"",
		inputLine,
		"",
		stFaint.Render("Paste an HLS or DASH manifest URL and press Enter"),
		"",
	}
	card := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(lipgloss.Color(colTeal)).
		Padding(0, 1).
		Width(cardW - 2).
		Render(strings.Join(cardLines, "\n"))
	// Center the card manually (avoid lipgloss.Place background artifacts).
	for _, cl := range strings.Split(card, "\n") {
		lines = append(lines, strings.Repeat(" ", max0((w-swidth(cl))/2))+cl)
	}
	if m.inputErr != "" {
		lines = append(lines, "")
		lines = append(lines, center(stErr.Render("✗ "+m.inputErr), w))
	}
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
	opt := "workers " + fmtInt(int64(m.cfg.Concurrency)) + "  ·  segments " + segs + "  ·  prefetch " + prefetch
	if m.cfg.Duration > 0 {
		opt += "  ·  limit " + m.cfg.Duration.String()
	}
	lines = append(lines, center(stFaint.Render(opt), w))
	lines = append(lines, "")
	keys := stDim.Render("enter") + stFaint.Render(" probe   ") +
		stDim.Render("ctrl+u") + stFaint.Render(" clear   ") +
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
	return strings.Join(out, "\n")
}

func max0(v int) int {
	if v < 0 {
		return 0
	}
	return v
}
