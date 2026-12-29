package ui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"liveprobe/internal/model"
)

func (m *Model) viewABR(bodyH int) string {
	if bodyH < 4 {
		bodyH = 4
	}
	if !m.haveSnap {
		return panel("ABR ladder", []string{stDim.Render("Waiting for manifest and variant measurements…")}, m.width, bodyH, colBorder, true)
	}
	abr := m.snap.ABR
	if len(abr.Ladder) == 0 {
		lines := []string{
			"",
			"  " + stTitle.Render("No adaptive bitrate ladder yet"),
			"",
			"  " + stDim.Render("ABR validation needs video or audio renditions with declared bandwidths."),
			"  " + stFaint.Render("HLS: master playlist EXT-X-STREAM-INF variants · DASH: video/audio Representations."),
			"  " + stFaint.Render("Once segments download, declared bandwidth is compared with measured bitrate."),
		}
		return panel("ABR ladder", lines, m.width, bodyH, colBorder, true)
	}
	w := m.width
	wide := w >= 112
	tableW, tableH := w, bodyH
	sideW, sideH := 0, 0
	if wide {
		tableW = int(float64(w) * 0.64)
		sideW = w - tableW
		sideH = bodyH
	} else if bodyH >= 18 {
		tableH = bodyH - 8
		sideH = 8
		sideW = w
	}
	tableLines := m.abrTableLines(tableW-4, tableH-3)
	table := panel(fmt.Sprintf("ABR ladder · %d rungs · score %d %s", abr.TotalRungs, abr.Score, abr.Label), tableLines, tableW, tableH, colBorder, true)
	// Register ladder row hotspots (panel starts at y=5; title/header occupy 2 lines).
	visible := max0(tableH - 4)
	if visible > 0 {
		n := len(abr.Ladder)
		sel := clamp(m.cursor[tabABR], 0, n-1)
		start := 0
		if n > visible {
			start = clamp(sel-visible/2, 0, n-visible)
		}
		for i := start; i < n && i-start < visible; i++ {
			e := abr.Ladder[i]
			rowY := 5 + 3 + (i - start)
			if rowY < 5+tableH-1 && rowY < m.height-1 {
				tip := fmt.Sprintf("#%d %s %dx%d %s declared %s measured %s — click to select, click again for details",
					e.Rank, e.VariantName, e.Width, e.Height, shortCodecs(e.Codec), abrFmtRate(float64(e.DeclaredBandwidth)), abrFmtRate(e.MeasuredBitrateBps))
				m.addHit(fmt.Sprintf("row:abr:%d", i), "row", 1, rowY, max0(tableW-2), 1, tip)
			}
		}
	}
	if sideH <= 0 {
		return table
	}
	side := panel("ABR validation", m.abrSideLines(sideW-4, sideH-3), sideW, sideH, colBorder, false)
	if wide {
		return joinPanels(table, side)
	}
	return table + "\n" + side
}

func (m *Model) abrTableLines(width, height int) []string {
	abr := m.snap.ABR
	if width < 8 || height < 1 {
		return nil
	}
	sep := 1
	full := width >= 86
	showGroup := abr.Groups > 1 && width >= 74
	type col struct {
		name string
		w    int
	}
	var cols []col
	if full {
		cols = []col{{"", 1}, {"Variant", 16}, {"Res", 9}, {"FPS", 4}, {"Codec", 13}, {"Decl", 8}, {"Meas", 8}, {"Ratio", 5}, {"KF", 5}, {"B", 4}, {"Bar", 0}}
	} else if width >= 60 {
		cols = []col{{"", 1}, {"Variant", 12}, {"Res", 8}, {"Codec", 9}, {"Decl", 7}, {"Meas", 7}, {"Ratio", 5}}
	} else {
		cols = []col{{"", 1}, {"Variant", 9}, {"Res", 7}, {"Decl", 6}, {"Meas", 6}}
	}
	if showGroup {
		cols = append([]col{{"Group", 8}}, cols...)
	}
	sum := 0
	for i, c := range cols {
		sum += c.w
		if i > 0 {
			sum += sep
		}
	}
	flex := -1
	for i := range cols {
		if cols[i].w == 0 {
			flex = i
		}
	}
	if flex >= 0 {
		cols[flex].w = width - sum
		if cols[flex].w < 4 {
			cols[flex].w = 4
		}
	} else if sum < width {
		// Grow the Variant column (first non-cursor column, or after Group).
		gi := 1
		if showGroup {
			gi = 2
		}
		cols[gi].w += width - sum
	}
	var out []string
	var hdr []string
	for _, c := range cols {
		hdr = append(hdr, padRight(c.name, c.w))
	}
	out = append(out, stKey.Render(strings.Join(hdr, strings.Repeat(" ", sep))))
	visible := height - 1
	if visible < 1 {
		visible = 1
	}
	sel := clamp(m.cursor[tabABR], 0, len(abr.Ladder)-1)
	start := 0
	if len(abr.Ladder) > visible {
		start = clamp(sel-visible/2, 0, len(abr.Ladder)-visible)
	}
	maxBW := 0.0
	for _, e := range abr.Ladder {
		if float64(e.DeclaredBandwidth) > maxBW {
			maxBW = float64(e.DeclaredBandwidth)
		}
	}
	for i := start; i < len(abr.Ladder) && len(out)-1 < visible; i++ {
		e := abr.Ladder[i]
		rowSel := i == sel
		vals := make([]string, len(cols))
		styles := make([]lipgloss.Style, len(cols))
		for ci, c := range cols {
			switch c.name {
			case "":
				vals[ci] = " "
				styles[ci] = stCursor
			case "Group":
				vals[ci] = e.GroupLabel
				styles[ci] = stDim
			case "Variant":
				vals[ci] = e.VariantName
				styles[ci] = stText.Bold(true)
			case "Res":
				if e.Width > 0 && e.Height > 0 {
					vals[ci] = fmt.Sprintf("%dx%d", e.Width, e.Height)
				} else {
					vals[ci] = "—"
				}
				styles[ci] = stText
			case "FPS":
				if e.FPS > 0 {
					vals[ci] = fmt.Sprintf("%.0f", e.FPS)
				} else {
					vals[ci] = "—"
				}
				styles[ci] = stDim
			case "Codec":
				vals[ci] = shortCodecs(e.Codec)
				styles[ci] = stDim
			case "Decl":
				vals[ci] = abrFmtRate(float64(e.DeclaredBandwidth))
				styles[ci] = stDim
			case "Meas":
				if e.MeasuredBitrateBps > 0 {
					vals[ci] = abrFmtRate(e.MeasuredBitrateBps)
					styles[ci] = stGood
					if e.DeclaredBandwidth > 0 && (e.MeasuredRatio > 1.10 || e.MeasuredRatio < 0.30) {
						styles[ci] = stWarn
					}
				} else {
					vals[ci] = "—"
					styles[ci] = stFaint
				}
			case "Ratio":
				if e.MeasuredRatio > 0 {
					vals[ci] = fmt.Sprintf("%.0f%%", e.MeasuredRatio*100)
					styles[ci] = stDim
					if e.MeasuredRatio > 1.10 || e.MeasuredRatio < 0.30 {
						styles[ci] = stWarn
					}
				} else {
					vals[ci] = "—"
					styles[ci] = stFaint
				}
			case "KF":
				if e.KeyframeInterval > 0 {
					vals[ci] = fmt.Sprintf("%.2fs", e.KeyframeInterval)
					styles[ci] = stDim
				} else {
					vals[ci] = "—"
					styles[ci] = stFaint
				}
			case "B":
				if e.BFrames > 0 {
					vals[ci] = fmt.Sprintf("%d", e.BFrames)
					styles[ci] = stDim
				} else {
					vals[ci] = "·"
					styles[ci] = stFaint
				}
			case "Bar":
				bw := 0.0
				if maxBW > 0 {
					bw = float64(e.DeclaredBandwidth) / maxBW
				}
				vals[ci] = ""
				styles[ci] = stText
				_ = bw
			}
		}
		if rowSel {
			plain := make([]string, len(cols))
			for ci, c := range cols {
				if c.name == "" {
					plain[ci] = "▸"
				} else {
					plain[ci] = padRight(vals[ci], c.w)
				}
			}
			out = append(out, stSelected.Render(padRight(strings.Join(plain, strings.Repeat(" ", sep)), width)))
			continue
		}
		var parts []string
		for ci, c := range cols {
			if c.name == "" {
				parts = append(parts, " ")
				continue
			}
			if c.name == "Bar" {
				barW := c.w
				if barW > 0 {
					frac := 0.0
					if maxBW > 0 {
						frac = float64(e.DeclaredBandwidth) / maxBW
					}
					parts = append(parts, progressBar(frac, barW, colTeal))
				}
				continue
			}
			parts = append(parts, styles[ci].Render(padRight(truncate(vals[ci], c.w), c.w)))
		}
		out = append(out, strings.Join(parts, strings.Repeat(" ", sep)))
	}
	return out
}

func (m *Model) abrSideLines(width, height int) []string {
	if width < 8 || height < 1 {
		return nil
	}
	abr := m.snap.ABR
	var out []string
	add := func(s string) {
		if len(out) < height {
			out = append(out, s)
		}
	}
	col := colGreen
	if abr.Score < 90 {
		col = colAmber
	}
	if abr.Score < 55 {
		col = colRed
	}
	add(lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(col)).Render(fmt.Sprintf("%d/100  %s", abr.Score, abr.Label)) + stFaint.Render("  "+truncate(abr.Summary, max0(width-22))))
	add(stDim.Render("ladder ") + progressBar(float64(abr.Score)/100.0, clamp(width-12, 8, 30), col))
	if len(abr.Checks) == 0 {
		add(stGood.Render("✓ no ladder issues detected"))
	} else {
		for _, c := range abr.Checks {
			icon, ist := featureIcon(map[string]string{model.SevWarn: "warn", model.SevInfo: "info"}[c.Severity])
			msg := fmt.Sprintf("%s %s: %s", icon, c.Code, c.Message)
			for _, l := range wrapPlain(msg, width, "") {
				_ = l
				add(ist.Render(icon) + " " + stDim.Render(truncate(strings.TrimPrefix(strings.TrimPrefix(l, icon+" "), " "), max0(width-2))))
			}
		}
	}
	// Ladder spacing visualisation.
	if len(abr.Ladder) > 1 && len(out) < height {
		add(stFaint.Render(strings.Repeat("─", width)))
		var vals []float64
		for _, e := range abr.Ladder {
			vals = append(vals, float64(e.DeclaredBandwidth))
		}
		add(stDim.Render("bitrate steps ") + sparkline(vals, clamp(width-16, 8, 32), colCyan))
	}
	return out
}

func abrFmtRate(bps float64) string {
	if bps <= 0 {
		return "—"
	}
	if bps >= 1e6 {
		return fmt.Sprintf("%.2fM", bps/1e6)
	}
	return fmt.Sprintf("%.0fk", bps/1e3)
}

func (m *Model) handleABRKeys(key string) {
	n := len(m.snap.ABR.Ladder)
	if n == 0 {
		return
	}
	switch key {
	case "up", "k":
		m.cursor[tabABR]--
	case "down", "j":
		m.cursor[tabABR]++
	case "pgup":
		m.cursor[tabABR] -= 8
	case "pgdown":
		m.cursor[tabABR] += 8
	case "home", "g":
		m.cursor[tabABR] = 0
	case "end", "G":
		m.cursor[tabABR] = n - 1
	case "enter":
		i := clamp(m.cursor[tabABR], 0, n-1)
		m.modal = m.buildABRModal(m.snap.ABR.Ladder[i])
		return
	default:
		return
	}
	m.cursor[tabABR] = clamp(m.cursor[tabABR], 0, n-1)
}

func (m *Model) buildABRModal(e model.ABRLadderEntry) *modalState {
	width := m.width - 4
	ms := &modalState{title: fmt.Sprintf("ABR rung #%d · %s", e.Rank, e.VariantName)}
	add := func(lines ...string) { ms.lines = append(ms.lines, lines...) }
	add("")
	add(" " + stAccent.Render(fmt.Sprintf("#%d", e.Rank)) + stFaint.Render("  ") + stTitle.Render(e.VariantName) + stFaint.Render(fmt.Sprintf("  ·  %s", e.VariantID)))
	add("")
	add(rule(width, "LADDER POSITION"))
	add(kvLine(width, "Group", defaultStr(e.GroupLabel, "ABR"), stText))
	res := "—"
	if e.Width > 0 && e.Height > 0 {
		res = fmt.Sprintf("%dx%d", e.Width, e.Height)
	}
	if e.FPS > 0 {
		res += fmt.Sprintf(" @ %.2f fps", e.FPS)
	}
	add(kvLine(width, "Resolution / FPS", res, stText))
	add(kvLine(width, "Codec", defaultStr(e.Codec, "—"), stText))
	add(kvLine(width, "Container / HDR", joinNonEmpty([]string{e.Container, e.HDR}, " · "), stText))
	add(kvLine(width, "Kind / encrypted", fmt.Sprintf("%s · encrypted=%v", defaultStr(e.Kind, "—"), e.Encrypted), stText))
	add("")
	add(rule(width, "BANDWIDTH"))
	decl := "—"
	if e.DeclaredBandwidth > 0 {
		decl = abrFmtRate(float64(e.DeclaredBandwidth)) + "bps"
		if e.DeclaredAvgBand > 0 {
			decl += fmt.Sprintf("  (avg %.2f Mbps)", float64(e.DeclaredAvgBand)/1e6)
		}
	}
	add(kvLine(width, "Declared", decl, stText))
	if e.MeasuredBitrateBps > 0 {
		add(kvLine(width, "Measured media", abrFmtRate(e.MeasuredBitrateBps)+"bps", stGood))
		add(kvLine(width, "Measured/declared", fmt.Sprintf("%.1f%%", e.MeasuredRatio*100), stText))
	} else {
		add(kvLine(width, "Measured media", "— (no completed segments yet)", stFaint))
	}
	add(kvLine(width, "Bytes / duration", fmt.Sprintf("%s · %.3fs · %d segments", formatBytes(e.Bytes), e.MediaDurationSec, e.Segments), stDim))
	add("")
	add(rule(width, "PICTURE / STREAM METRICS"))
	add(kvLine(width, "Keyframes / B-frames", fmt.Sprintf("%d / %d", e.Keyframes, e.BFrames), stText))
	kf := "—"
	if e.KeyframeInterval > 0 {
		kf = fmt.Sprintf("%.3fs max interval", e.KeyframeInterval)
	}
	add(kvLine(width, "Keyframe interval", kf, stText))
	add(kvLine(width, "Keyframe-first", fmt.Sprintf("%v", e.KeyframeFirst), stText))
	var related []model.ABRCheck
	for _, c := range m.snap.ABR.Checks {
		if c.VariantID == e.VariantID || (c.VariantID == "" && c.Group == e.Group) {
			related = append(related, c)
		}
	}
	if len(related) > 0 {
		add("")
		add(rule(width, fmt.Sprintf("ABR CHECKS (%d)", len(related))))
		for _, c := range related {
			icon, ist := featureIcon(map[string]string{model.SevWarn: "warn", model.SevInfo: "info"}[c.Severity])
			for _, l := range wrapPlain(fmt.Sprintf("%s  %s", c.Code, c.Message), width, "") {
				add(ist.Render(icon) + " " + stDim.Render(l))
			}
		}
	}
	return ms
}
