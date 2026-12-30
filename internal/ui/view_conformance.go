package ui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"liveprobe/internal/model"
)

type conformanceRow struct {
	idx   int
	check model.ConformanceCheck
}

func (m *Model) conformanceRows() []conformanceRow {
	if !m.haveSnap || len(m.snap.Conformance.Checks) == 0 {
		return nil
	}
	var out []conformanceRow
	for i, c := range m.snap.Conformance.Checks {
		switch m.confFilter {
		case 1: // problems only
			if c.Status != "warn" && c.Status != "fail" {
				continue
			}
		case 2: // passes only
			if c.Status != "pass" {
				continue
			}
		}
		out = append(out, conformanceRow{idx: i, check: c})
	}
	return out
}

func conformStatusIcon(status string) (string, lipgloss.Style) {
	switch status {
	case "pass":
		return "✓", stGood.Bold(true)
	case "warn":
		return "▲", stWarn.Bold(true)
	case "fail":
		return "✗", stErr.Bold(true)
	case "info":
		return "◆", stInfo
	case "pending":
		return "◌", stWarn
	}
	return "·", stFaint
}

func (m *Model) viewConformance(bodyH int) string {
	if bodyH < 4 {
		bodyH = 4
	}
	rep := m.snap.Conformance
	if !m.haveSnap || len(rep.Checks) == 0 {
		lines := []string{
			"",
			"  " + stTitle.Render("Conformance checklist is built from the live probe snapshot"),
			"",
			"  " + stDim.Render("It evaluates Apple HLS / RFC 8216bis and DASH-IF IOP requirements from the"),
			"  " + stDim.Render("features, issues, segment samples, ABR validation, DRM and LCEVC results."),
			"",
			"  " + stFaint.Render("Start a probe to see pass/warn/fail/n-a checks with evidence."),
		}
		return panel("Conformance checklist", lines, m.width, bodyH, colBorder, true)
	}
	rows := m.conformanceRows()
	filterNames := []string{"All", "Problems (warn/fail)", "Passing"}
	fl := m.confFilter
	if fl < 0 || fl >= len(filterNames) {
		fl = 0
	}
	scoreCol := colGreen
	if rep.Score < 90 {
		scoreCol = colAmber
	}
	if rep.Score < 55 {
		scoreCol = colRed
	}
	left := " " + stAccent.Render("CONFORMANCE") +
		" " + lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(scoreCol)).Render(fmt.Sprintf("%d%%", rep.Score)) +
		stFaint.Render(fmt.Sprintf("  %d checks · %d pass · %d warn · %d fail · %d info · %d n/a · %d pending",
			len(rep.Checks), rep.Passed, rep.Warnings, rep.Failed, rep.Info, rep.NotApplicable, rep.Pending)) +
		stDim.Render("  filter ["+filterNames[fl]+"]")
	right := stFaint.Render(fmt.Sprintf("%d shown · f filter · enter details", len(rows)))
	top := left
	if swidth(left)+swidth(right)+1 < m.width {
		top += strings.Repeat(" ", m.width-swidth(left)-swidth(right)-1) + right
	}
	top = padRight(top, m.width)
	tableH := bodyH - 1
	if tableH < 4 {
		tableH = 4
	}
	innerW := m.width - 4
	sep := 2
	type col struct {
		name string
		w    int
	}
	var cols []col
	switch {
	case innerW >= 112:
		cols = []col{{"", 1}, {"St", 3}, {"Spec", 7}, {"ID", 29}, {"Requirement", 28}, {"Detail", 0}}
	case innerW >= 76:
		cols = []col{{"", 1}, {"St", 3}, {"Spec", 7}, {"ID", 26}, {"Detail", 0}}
	default:
		cols = []col{{"", 1}, {"St", 3}, {"Spec", 6}, {"ID", 0}}
	}
	sum := sep * (len(cols) - 1)
	flex := -1
	for i, c := range cols {
		sum += c.w
		if c.w == 0 {
			flex = i
		}
	}
	if flex >= 0 {
		cols[flex].w = innerW - sum
		if cols[flex].w < 6 {
			cols[flex].w = 6
		}
	}
	lines := make([]string, 0, tableH-2)
	hdr := make([]string, len(cols))
	for i, c := range cols {
		hdr[i] = padRight(c.name, c.w)
	}
	lines = append(lines, stKey.Render(strings.Join(hdr, strings.Repeat(" ", sep))))
	if len(rows) == 0 {
		lines = append(lines, "", stDim.Render("  No checks match this filter."))
	} else {
		visible := tableH - 4
		if visible < 1 {
			visible = 1
		}
		sel := clamp(m.cursor[tabConformance], 0, len(rows)-1)
		start := 0
		if len(rows) > visible {
			start = clamp(sel-visible/2, 0, len(rows)-visible)
		}
		for ri := start; ri < len(rows) && len(lines)-1 < visible; ri++ {
			row := rows[ri]
			c := row.check
			icon, ist := conformStatusIcon(c.Status)
			selected := ri == sel
			plain := make([]string, len(cols))
			styled := make([]string, len(cols))
			for ci, col := range cols {
				val := ""
				switch col.name {
				case "":
					val = " "
				case "St":
					val = icon
				case "Spec":
					val = c.Spec
				case "ID":
					val = c.ID
				case "Requirement":
					val = c.Requirement
				case "Detail":
					val = c.Detail
					if val == "" {
						val = c.Requirement
					}
				}
				val = padRight(truncate(val, col.w), col.w)
				if selected {
					plain[ci] = val
					if col.name == "" {
						plain[ci] = "▸"
					}
					if col.name == "St" {
						plain[ci] = padRight(icon, col.w)
					}
				} else {
					st := stText
					switch col.name {
					case "", "Spec":
						st = stDim
					case "St":
						st = ist
					case "ID":
						st = stText.Bold(true)
					case "Requirement":
						st = stDim
					case "Detail":
						st = stFaint
					}
					styled[ci] = st.Render(val)
				}
			}
			if selected {
				line := strings.Join(plain, strings.Repeat(" ", sep))
				lines = append(lines, stSelected.Render(padRight(line, innerW)))
			} else {
				lines = append(lines, strings.Join(styled, strings.Repeat(" ", sep)))
			}
			rowY := 5 + 4 + (ri - start)
			if rowY < m.height-1 {
				tip := fmt.Sprintf("[%s] %s · %s — click to select, click again for details", c.Status, c.Spec, c.ID)
				m.addHit(fmt.Sprintf("row:conformance:%d", ri), "row", 1, rowY, max0(m.width-2), 1, tip)
			}
		}
	}
	title := fmt.Sprintf("Conformance · showing %d of %d · %s", len(rows), len(rep.Checks), rep.Summary)
	return top + "\n" + panel(title, lines, m.width, tableH, colBorder, true)
}

func (m *Model) handleConformanceKeys(key string) {
	rows := m.conformanceRows()
	switch key {
	case "up", "k":
		m.cursor[tabConformance]--
	case "down", "j":
		m.cursor[tabConformance]++
	case "pgup":
		m.cursor[tabConformance] -= 12
	case "pgdown":
		m.cursor[tabConformance] += 12
	case "home", "g":
		m.cursor[tabConformance] = 0
	case "end", "G":
		m.cursor[tabConformance] = len(rows) - 1
	case "f":
		m.confFilter = (m.confFilter + 1) % 3
		m.cursor[tabConformance] = 0
		return
	case "enter":
		if len(rows) > 0 {
			i := clamp(m.cursor[tabConformance], 0, len(rows)-1)
			m.modal = m.buildConformanceModal(rows[i].check)
		}
		return
	default:
		return
	}
	if len(rows) == 0 {
		m.cursor[tabConformance] = 0
	} else {
		m.cursor[tabConformance] = clamp(m.cursor[tabConformance], 0, len(rows)-1)
	}
}

func conformanceContext(id string) string {
	switch {
	case strings.HasPrefix(id, "delivery"):
		return "Evaluated from download tasks: any failed or invalid resource makes this check fail; media warnings degrade it to warn."
	case strings.HasPrefix(id, "manifest."):
		return "Compares manifest declarations (codec, resolution, FPS, duration) with values parsed from the init/samples."
	case strings.HasPrefix(id, "segment."):
		return "Evaluated from probed full segments: first picture type, segment timing gaps/overlaps and keyframe alignment."
	case strings.HasPrefix(id, "protection."):
		return "Encrypted content is inspected via EXT-X-KEY/ContentProtection/tenc/senc. ClearKey/CENC/AES/SAMPLE-AES decrypted samples count as pass; DRM without keys/CDM is reported as warn."
	case strings.HasPrefix(id, "abr."):
		return "Uses the ABR ladder report (ordering, spacing, measured vs declared bitrate, keyframe alignment, codec/HDR/FPS factors)."
	case strings.HasPrefix(id, "lcevc."):
		return "Uses lvcC configuration, sbas track reference and parsed enhancement sample stats (pictures, IDR, encoded data, parameter-set consistency)."
	case strings.HasPrefix(id, "steering") || strings.HasSuffix(id, ".steering"):
		return "Uses Content Steering fetch/parse results, PAYWAY priority selection and pathway clone/refresh state."
	case strings.HasPrefix(id, "dash."):
		return "Checks DASH-IF/ISO 23009-1 manifest features and media results observed in this probe."
	case id == "hls.playlist-structure":
		return "Uses hls-spec-* (and legacy hls-holdback/llhls-partinf/llhls-holdback) issues from the playlist validator: versions, required tags/attributes, rendition groups and references, keys/maps, parts/server-control, skip, hints, reports, date ranges and mixed playlist tags."
	case id == "dash.mpd-structure":
		return "Uses dash-spec-* issues from the MPD validator: ISO 23009-1 / DASH-IF structural checks for MPD/Period/AdaptationSet/Representation, SegmentTemplate/Timeline/List/Base, descriptors, ContentProtection, UTCTiming, ContentSteering, PatchLocation and EventStream."
	case strings.HasPrefix(id, "hls."):
		return "Checks Apple HLS / RFC 8216bis playlist features and segment validation observed in this probe."
	case strings.HasPrefix(id, "health."):
		return "Overall health combines warnings/errors accumulated from all validation rules."
	}
	return "Derived from the probe snapshot (features, issues and segment samples)."
}

func (m *Model) buildConformanceModal(c model.ConformanceCheck) *modalState {
	width := m.width - 4
	icon, ist := conformStatusIcon(c.Status)
	ms := &modalState{title: fmt.Sprintf("Conformance · %s · %s", c.Spec, c.ID)}
	add := func(lines ...string) { ms.lines = append(ms.lines, lines...) }
	add("")
	add(" " + ist.Render(icon+" "+strings.ToUpper(c.Status)) + stFaint.Render("  ·  ") + stTitle.Render(c.Spec) + stFaint.Render("  ·  ") + stText.Render(c.ID))
	add("")
	add(rule(width, "REQUIREMENT"))
	for _, l := range wrapPlain(c.Requirement, width, " ") {
		add(stText.Render(l))
	}
	add("")
	add(rule(width, "EVIDENCE"))
	if strings.TrimSpace(c.Detail) == "" {
		add(" " + stFaint.Render("—"))
	} else {
		for _, l := range wrapPlain(c.Detail, width, " ") {
			add(stDim.Render(l))
		}
	}
	add("")
	add(rule(width, "HOW IT IS EVALUATED"))
	for _, l := range wrapPlain(conformanceContext(c.ID), width, " ") {
		add(stFaint.Render(l))
	}
	if len(m.snap.Issues) > 0 && (c.Status == "warn" || c.Status == "fail") {
		add("")
		add(rule(width, "RELATED ISSUES"))
		n := 0
		for _, is := range m.snap.Issues {
			if (is.Severity == model.SevWarn || is.Severity == model.SevError) && strings.Contains(c.Detail, is.Code) {
				add(stWarn.Render(" ▲ ") + stDim.Render(is.Code) + " " + stText.Render(truncate(is.Message, max0(width-22))))
				n++
				if n >= 8 {
					break
				}
			}
		}
		if n == 0 {
			add(" " + stFaint.Render("—"))
		}
	}
	return ms
}

func (m *Model) conformanceSummaryLine() string {
	rep := m.snap.Conformance
	if len(rep.Checks) == 0 {
		return "conformance pending"
	}
	return fmt.Sprintf("%s", rep.Summary)
}
