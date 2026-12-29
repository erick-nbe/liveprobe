package ui

import (
	"fmt"
	"math"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// Palette — dark terminal friendly with teal/violet accents.
const (
	colTeal     = "#5EEAD4"
	colCyan     = "#67E8F9"
	colBlue     = "#60A5FA"
	colViolet   = "#A78BFA"
	colPink     = "#F472B6"
	colAmber    = "#FBBF24"
	colRed      = "#F87171"
	colGreen    = "#4ADE80"
	colText     = "#E2E8F0"
	colDim      = "#94A3B8"
	colFaint    = "#64748B"
	colBorder   = "#334155"
	colBorderHi = "#5EEAD4"
	colInk      = "#0B1220"
)

var (
	stBrand      = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(colTeal))
	stBrandDim   = lipgloss.NewStyle().Foreground(lipgloss.Color(colFaint))
	stTitle      = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(colText))
	stText       = lipgloss.NewStyle().Foreground(lipgloss.Color(colText))
	stDim        = lipgloss.NewStyle().Foreground(lipgloss.Color(colDim))
	stFaint      = lipgloss.NewStyle().Foreground(lipgloss.Color(colFaint))
	stGood       = lipgloss.NewStyle().Foreground(lipgloss.Color(colGreen))
	stWarn       = lipgloss.NewStyle().Foreground(lipgloss.Color(colAmber))
	stErr        = lipgloss.NewStyle().Foreground(lipgloss.Color(colRed))
	stInfo       = lipgloss.NewStyle().Foreground(lipgloss.Color(colCyan))
	stAccent     = lipgloss.NewStyle().Foreground(lipgloss.Color(colTeal)).Bold(true)
	stViolet     = lipgloss.NewStyle().Foreground(lipgloss.Color(colViolet))
	stLabel      = lipgloss.NewStyle().Foreground(lipgloss.Color(colDim)).Bold(true)
	stValue      = lipgloss.NewStyle().Foreground(lipgloss.Color(colText))
	stKey        = lipgloss.NewStyle().Foreground(lipgloss.Color(colFaint)).Bold(true)
	stSelected   = lipgloss.NewStyle().Background(lipgloss.Color("#173042")).Foreground(lipgloss.Color("#F8FAFC")).Bold(true)
	stCursor     = lipgloss.NewStyle().Foreground(lipgloss.Color(colTeal)).Bold(true)
	stTabActive  = lipgloss.NewStyle().Background(lipgloss.Color(colTeal)).Foreground(lipgloss.Color(colInk)).Bold(true).Padding(0, 1)
	stTabIdle    = lipgloss.NewStyle().Foreground(lipgloss.Color(colDim)).Padding(0, 1)
	stBadge      = lipgloss.NewStyle().Background(lipgloss.Color(colViolet)).Foreground(lipgloss.Color(colInk)).Bold(true).Padding(0, 1)
	stBadgeTeal  = lipgloss.NewStyle().Background(lipgloss.Color(colTeal)).Foreground(lipgloss.Color(colInk)).Bold(true).Padding(0, 1)
	stBadgeBlue  = lipgloss.NewStyle().Background(lipgloss.Color(colBlue)).Foreground(lipgloss.Color(colInk)).Bold(true).Padding(0, 1)
	stBadgeRed   = lipgloss.NewStyle().Background(lipgloss.Color(colRed)).Foreground(lipgloss.Color(colInk)).Bold(true).Padding(0, 1)
	stBadgeDim   = lipgloss.NewStyle().Background(lipgloss.Color("#334155")).Foreground(lipgloss.Color("#E2E8F0")).Bold(true).Padding(0, 1)
	stBadgeAmber = lipgloss.NewStyle().Background(lipgloss.Color(colAmber)).Foreground(lipgloss.Color(colInk)).Bold(true).Padding(0, 1)
	stBadgeGreen = lipgloss.NewStyle().Background(lipgloss.Color(colGreen)).Foreground(lipgloss.Color(colInk)).Bold(true).Padding(0, 1)
)

// truncate clips a (possibly styled) string to width columns.
func truncate(s string, w int) string {
	if w <= 0 {
		return ""
	}
	if ansi.StringWidth(s) <= w {
		return s
	}
	tail := "…"
	if w < 2 {
		tail = ""
	}
	return ansi.Truncate(s, w, tail)
}

func swidth(s string) int { return ansi.StringWidth(s) }

// padRight / padLeft work on styled strings (they only add/truncate raw cells).
func padRight(s string, w int) string {
	s = truncate(s, w)
	if d := w - ansi.StringWidth(s); d > 0 {
		return s + strings.Repeat(" ", d)
	}
	return s
}

func padLeft(s string, w int) string {
	s = truncate(s, w)
	if d := w - ansi.StringWidth(s); d > 0 {
		return strings.Repeat(" ", d) + s
	}
	return s
}

func center(s string, w int) string {
	s = truncate(s, w)
	if d := w - ansi.StringWidth(s); d > 0 {
		l := d / 2
		return strings.Repeat(" ", l) + s + strings.Repeat(" ", d-l)
	}
	return s
}

// panel renders a rounded, padded box occupying exactly width x height cells.
// The first content line is the title (styled accent), unless title is empty.
func panel(title string, lines []string, width, height int, borderColor string, focused bool) string {
	if width < 6 || height < 3 {
		return ""
	}
	innerW := width - 4
	innerH := height - 2
	content := make([]string, 0, innerH)
	if title != "" {
		titleStyle := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(colTeal))
		if !focused {
			titleStyle = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(colDim))
		}
		content = append(content, titleStyle.Render(truncate(title, innerW)))
		innerH--
	}
	for i := 0; i < innerH; i++ {
		if i < len(lines) {
			content = append(content, truncate(lines[i], innerW))
		} else {
			content = append(content, "")
		}
	}
	bc := lipgloss.Color(borderColor)
	if borderColor == "" {
		bc = lipgloss.Color(colBorder)
	}
	if focused {
		bc = lipgloss.Color(colTeal)
	}
	st := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(bc).
		Padding(0, 1).
		Width(width - 2).
		Height(height - 2)
	return st.Render(strings.Join(content, "\n"))
}

func badge(text string, style lipgloss.Style) string { return style.Render(" " + text + " ") }

func statusPill(status string, live bool) string {
	switch status {
	case "error":
		return stBadgeRed.Render(" ERROR ")
	case "complete":
		return stBadgeTeal.Render(" COMPLETE ")
	case "stopped":
		return stBadgeAmber.Render(" STOPPED ")
	case "starting":
		return stBadgeDim.Render(" STARTING ")
	case "running":
		if live {
			return stBadgeGreen.Render(" ● RUNNING ")
		}
		return stBadgeBlue.Render(" SCANNING ")
	}
	return stBadgeDim.Render(" " + strings.ToUpper(status) + " ")
}

func sevStyle(sev string) lipgloss.Style {
	switch sev {
	case "error":
		return stErr.Bold(true)
	case "warn":
		return stWarn
	case "ok", "yes":
		return stGood
	case "no":
		return stFaint
	}
	return stInfo
}

func featureIcon(status string) (string, lipgloss.Style) {
	switch status {
	case "yes", "ok":
		return "✓", stGood.Bold(true)
	case "warn":
		return "!", stWarn.Bold(true)
	case "no":
		return "·", stFaint
	case "error":
		return "✗", stErr.Bold(true)
	}
	return "◆", stInfo
}

func sevIcon(sev string) (string, lipgloss.Style) {
	switch sev {
	case "error":
		return "✗", stErr.Bold(true)
	case "warn":
		return "▲", stWarn.Bold(true)
	case "info":
		return "◆", stInfo
	case "ok", "yes":
		return "✓", stGood.Bold(true)
	}
	return "·", stDim
}

func stateIcon(valid bool, errText string) (string, lipgloss.Style) {
	if valid {
		return "●", stGood
	}
	if errText != "" {
		return "✗", stErr.Bold(true)
	}
	return "✗", stErr
}

const barBlocks = "▁▂▃▄▅▆▇█"

var sparkRunes = []rune(barBlocks)

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func clampF(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// sparkline renders a unicode block sparkline of exactly width columns.
func sparkline(vals []float64, width int, color string) string {
	if width <= 0 {
		return ""
	}
	if len(vals) == 0 {
		return lipgloss.NewStyle().Foreground(lipgloss.Color(colFaint)).Render(strings.Repeat("·", width))
	}
	if len(vals) > width {
		vals = vals[len(vals)-width:]
	}
	maxV := 0.0
	for _, v := range vals {
		if v > maxV {
			maxV = v
		}
	}
	var b strings.Builder
	style := lipgloss.NewStyle().Foreground(lipgloss.Color(color))
	if maxV <= 0 {
		return style.Render(string(sparkRunes[0]) + strings.Repeat(" ", width-1))
	}
	for _, v := range vals {
		if v < 0 {
			v = 0
		}
		idx := int(math.Round(v / maxV * float64(len(sparkRunes)-1)))
		idx = clamp(idx, 0, len(sparkRunes)-1)
		b.WriteRune(sparkRunes[idx])
	}
	if pad := width - len(vals); pad > 0 {
		b.WriteString(strings.Repeat(" ", pad))
	}
	return style.Render(b.String())
}

// sparkBars renders bars using the same block characters but full column style.
func sparkBars(vals []float64, width int, color string) string { return sparkline(vals, width, color) }

// progressBar renders a textual bar of given width using block chars.
func progressBar(frac float64, width int, color string) string {
	if width <= 0 {
		return ""
	}
	frac = clampF(frac, 0, 1)
	filled := int(math.Round(frac * float64(width)))
	var b strings.Builder
	b.WriteString(lipgloss.NewStyle().Foreground(lipgloss.Color(color)).Render(strings.Repeat("█", filled)))
	b.WriteString(lipgloss.NewStyle().Foreground(lipgloss.Color("#2B3B50")).Render(strings.Repeat("░", width-filled)))
	return b.String()
}

func fmtDur(sec float64) string {
	if sec <= 0 || math.IsNaN(sec) {
		return "—"
	}
	if sec >= 60 {
		return fmt.Sprintf("%.0f:%04.1f", math.Floor(sec/60), math.Mod(sec, 60))
	}
	if sec < 10 {
		return fmt.Sprintf("%.3fs", sec)
	}
	return fmt.Sprintf("%.2fs", sec)
}

func fmtSecs(sec float64) string {
	if sec < 0 {
		sec = 0
	}
	h := int(sec) / 3600
	mm := (int(sec) % 3600) / 60
	ss := int(sec) % 60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, mm, ss)
	}
	return fmt.Sprintf("%02d:%02d", mm, ss)
}

func fmtMs(ms float64) string {
	if ms <= 0 {
		return "—"
	}
	if ms >= 1000 {
		return fmt.Sprintf("%.2fs", ms/1000)
	}
	return fmt.Sprintf("%.0fms", ms)
}

func fmtBps(bps float64) string {
	return formatBytes(int64(bps)) + "/s"
}

func formatBytes(b int64) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := int64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(b)/float64(div), "KMGTPE"[exp])
}

func fmtInt(n int64) string {
	neg := n < 0
	if neg {
		n = -n
	}
	s := fmt.Sprintf("%d", n)
	var out []byte
	for i, c := range []byte(s) {
		if i > 0 && (len(s)-i)%3 == 0 {
			out = append(out, ',')
		}
		out = append(out, c)
	}
	if neg {
		return "-" + string(out)
	}
	return string(out)
}

func joinNonEmpty(parts []string, sep string) string {
	var out []string
	for _, p := range parts {
		if strings.TrimSpace(p) != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, sep)
}

func plural(n int, one, many string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, one)
	}
	return fmt.Sprintf("%d %s", n, many)
}
