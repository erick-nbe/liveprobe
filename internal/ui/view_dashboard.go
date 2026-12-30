package ui

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"

	"liveprobe/internal/model"
)

// segRow is a unified row for active and completed downloads.
type segRow struct {
	key     string
	active  *model.ActiveDownload
	res     *model.SegmentResult
	varIdx  int
	variant string
	kind    string
	seq     int64
	part    int
}

func segKeyFor(id string, started time.Time, active bool) string {
	return fmt.Sprintf("%s|%d", id, started.UnixNano())
}

func (m *Model) segmentRows() []segRow {
	data := m.snap
	var rows []segRow
	matchVar := func(vid string) (int, bool) {
		if m.segFilterVar < 0 {
			return -1, true
		}
		if m.segFilterVar >= len(data.Variants) {
			return -1, false
		}
		return m.segFilterVar, data.Variants[m.segFilterVar].ID == vid
	}
	kindMatch := func(kind string, hint bool) bool {
		switch m.segFilterKind {
		case 0:
			return true
		case 1:
			return kind == model.KindSegment
		case 2:
			return kind == model.KindPart
		case 3:
			return kind == model.KindPrefetch
		case 4:
			return kind == model.KindInit
		}
		return true
	}
	// Active downloads first.
	for i := range data.Active {
		a := data.Active[i]
		vi, ok := matchVar(a.VariantID)
		if !ok || !kindMatch(a.Kind, false) {
			continue
		}
		ac := a
		rows = append(rows, segRow{
			key: segKeyFor(a.ID, a.StartedAt, true), active: &ac, varIdx: vi,
			variant: a.VariantName, kind: a.Kind, seq: a.Sequence, part: a.PartIndex,
		})
	}
	for i := range data.Segments {
		r := &data.Segments[i]
		vi, ok := matchVar(r.VariantID)
		if !ok || !kindMatch(r.Kind, r.IsHint) {
			continue
		}
		rows = append(rows, segRow{
			key: segKeyFor(r.ID, r.StartedAt, false), res: r, varIdx: vi,
			variant: r.VariantName, kind: r.Kind, seq: r.Sequence, part: r.PartIndex,
		})
	}
	return rows
}

func fitBlock(s string, w, h int) string {
	if h <= 0 {
		return ""
	}
	lines := strings.Split(s, "\n")
	if len(lines) > h {
		lines = lines[:h]
	}
	for len(lines) < h {
		lines = append(lines, "")
	}
	for i := range lines {
		lines[i] = padRight(lines[i], w)
	}
	return strings.Join(lines, "\n")
}

func joinPanels(left, right string) string {
	return lipgloss.JoinHorizontal(lipgloss.Top, left, right)
}

func (m *Model) View() string {
	if m.width <= 0 || m.height <= 0 {
		return ""
	}
	m.hits = m.hits[:0]
	var out string
	if m.state == screenLanding {
		out = m.viewLanding()
	} else if m.help {
		out = m.viewHelp()
	} else if m.modal != nil {
		out = m.viewModal()
	} else {
		out = m.viewDashboard()
	}
	m.registerGlossaryHits(out)
	return out
}

func (m *Model) viewDashboard() string {
	header := m.viewHeader()
	tabs := m.viewTabs()
	bodyH := m.height - 6
	if bodyH < 4 {
		bodyH = 4
	}
	var body string
	if m.haveSnap && m.snap.Status == "error" {
		body = m.viewProbeError(bodyH)
	} else {
		switch m.tab {
		case tabOverview:
			body = m.viewOverview(bodyH)
		case tabVariants:
			body = m.viewVariants(bodyH)
		case tabABR:
			body = m.viewABR(bodyH)
		case tabSegments:
			body = m.viewSegments(bodyH)
		case tabPreview:
			body = m.viewPreview(bodyH)
		case tabManifest:
			body = m.viewManifest(bodyH)
		case tabIssues:
			body = m.viewIssues(bodyH)
		case tabConformance:
			body = m.viewConformance(bodyH)
		default:
			body = ""
		}
	}
	body = fitBlock(body, m.width, bodyH)
	footer := m.viewFooter()
	out := strings.Join([]string{header, tabs, body, footer}, "\n")
	return out
}

func protocolBadge(proto string) string {
	if proto == "" {
		proto = "…"
	}
	switch {
	case strings.Contains(proto, "LL-"):
		return badge(proto, stBadgeTeal)
	case strings.HasPrefix(proto, "LHLS"):
		return badge(proto, stBadge)
	case proto == "HLS" || proto == "DASH":
		return badge(proto, stBadgeBlue)
	}
	return badge(proto, stBadgeDim)
}

func (m *Model) viewHeader() string {
	s := m.snap
	w := m.width
	innerW := w - 4
	if innerW < 10 {
		return fitBlock("", w, 4)
	}
	proto := s.Head.Protocol
	live := s.Head.Live
	mode := strings.ToUpper(s.Head.Mode)
	if mode == "" {
		mode = "…"
	}
	liveBadge := badge(mode, stBadgeDim)
	if live {
		liveBadge = badge("● LIVE", stBadgeRed)
	} else if mode == "VOD" {
		liveBadge = badge("VOD", stBadgeBlue)
	}
	spin := ""
	if s.Status == "starting" || s.Status == "running" {
		frames := []rune("⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏")
		spin = lipgloss.NewStyle().Foreground(lipgloss.Color(colTeal)).Render(string(frames[m.spinner%len(frames)]))
	}
	elapsed := fmtSecs(s.ElapsedMs / 1000.0)
	left1 := stBrand.Render("◆ LIVEPROBE") + " " + protocolBadge(proto) + " " + liveBadge + " " + statusPill(s.Status, live) + " " + spin + " " + stText.Bold(true).Render(elapsed)
	if m.paused {
		left1 += " " + badge("PAUSED", stBadgeAmber)
	}
	// Health on the right of line 2.
	hc := colGreen
	switch {
	case s.Health.Score < 55:
		hc = colRed
	case s.Health.Score < 75:
		hc = colAmber
	case s.Health.Score < 90:
		hc = colAmber
	}
	health := ""
	if s.Health.Score > 0 || s.Stats.Completed > 0 || s.Status == "complete" {
		bar := progressBar(float64(s.Health.Score)/100.0, 8, hc)
		health = stDim.Render("health ") + bar + " " + lipgloss.NewStyle().Foreground(lipgloss.Color(hc)).Bold(true).Render(fmt.Sprintf("%d", s.Health.Score)) + " " + stDim.Render(s.Health.Label)
	}
	urlStr := s.Head.URL
	if urlStr == "" {
		urlStr = m.cfg.URL
	}
	meta := fmt.Sprintf("%d variants · %d/%d tasks · %s", len(s.Variants), s.Stats.Completed, s.Stats.Scheduled, formatBytes(s.Stats.Bytes))
	if s.Status == "error" {
		meta = "probe failed"
	}
	rightW := swidth(health)
	avail := innerW
	if rightW > 0 && innerW > rightW+24 {
		avail = innerW - rightW - 2
	} else {
		health = ""
		rightW = 0
	}
	sepStr := "  ·  "
	metaW := swidth(meta)
	urlW := avail - metaW - swidth(sepStr)
	if urlW < 16 {
		metaW = clamp(avail/2, 8, metaW)
		meta = truncate(meta, metaW)
		urlW = avail - metaW - swidth(sepStr)
	}
	if urlW < 6 {
		urlW = 6
	}
	left2 := stFaint.Render(padRight(truncate(urlStr, urlW), urlW)) + stFaint.Render(sepStr) + stDim.Render(padRight(meta, max0(avail-urlW-swidth(sepStr))))
	left2 = padRight(truncate(left2, avail), avail)
	if health != "" {
		left2 = left2 + "  " + health
	}
	line1 := padRight(left1, innerW)
	line2 := padRight(left2, innerW)
	return panel("", []string{line1, line2}, w, 4, colBorder, false)
}

var tabShortNames = []string{"Ovw", "Var", "ABR", "Seg", "Prv", "Mfd", "Iss", "Cnf"}

func (m *Model) viewTabs() string {
	type btn struct {
		id, label string
		style     lipgloss.Style
		tip       string
	}
	pauseLabel := "Pause"
	pauseStyle := stBadgeDim
	if m.paused {
		pauseLabel = "Resume"
		pauseStyle = stBadgeAmber
	}
	allBtns := []btn{
		{"btn:pause", pauseLabel, pauseStyle, "Pause/resume the UI snapshot (engine keeps probing) — key p"},
		{"btn:export", "Export", stBadgeBlue, "Export the current JSON report — key e"},
		{"btn:new", "New", stBadge, "Start a new probe — key n"},
		{"btn:help", "?", stBadgeTeal, "Open help, shortcuts and glossary — key ?"},
	}
	var btns []btn
	switch {
	case m.width >= 126:
		btns = allBtns
	case m.width >= 120:
		btns = []btn{allBtns[0], allBtns[1], allBtns[3]}
	case m.width >= 72:
		btns = []btn{allBtns[0], allBtns[3]}
	default:
		btns = []btn{allBtns[3]}
	}
	rightW := 0
	for i, b := range btns {
		if i > 0 {
			rightW++
		}
		rightW += swidth(b.style.Render(b.label))
	}
	availLeft := m.width - rightW
	if rightW > 0 {
		availLeft--
	}
	if availLeft < 20 {
		availLeft = 20
	}
	type th struct {
		idx, x, w int
	}
	build := func(names []string) (string, []th) {
		var b strings.Builder
		var hs []th
		x := 1
		b.WriteByte(' ')
		for i := 0; i < int(tabCount); i++ {
			if i > 0 {
				sep := stFaint.Render("│")
				b.WriteString(sep)
				x += swidth(sep)
			}
			nm := ""
			if i < len(names) {
				nm = names[i]
			}
			label := fmt.Sprintf("%d", i+1)
			if nm != "" {
				label = fmt.Sprintf("%d %s", i+1, nm)
			}
			st := stTabIdle
			if tabID(i) == m.tab {
				st = stTabActive
			} else if m.hoverID == fmt.Sprintf("tab:%d", i) {
				st = stTabIdle.Foreground(lipgloss.Color(colTeal)).Underline(true)
			}
			rendered := st.Render(label)
			hs = append(hs, th{idx: i, x: x, w: swidth(rendered)})
			b.WriteString(rendered)
			x += swidth(rendered)
		}
		return b.String(), hs
	}
	left, hits := build(tabNames)
	if swidth(left) > availLeft {
		left, hits = build(tabShortNames)
	}
	if swidth(left) > availLeft {
		tiny := make([]string, int(tabCount))
		left, hits = build(tiny)
	}
	if swidth(left) > availLeft {
		left = padRight(left, availLeft)
		hits = nil
	}
	for _, h := range hits {
		if h.x+h.w > m.width {
			continue
		}
		tip := fmt.Sprintf("Tab %d · %s", h.idx+1, tabNames[h.idx])
		if t, ok := tabTooltips[tabID(h.idx)]; ok {
			tip = t
		}
		m.addHit(fmt.Sprintf("tab:%d", h.idx), "tab", h.x, 4, h.w, 1, tip)
	}
	var right strings.Builder
	if len(btns) > 0 {
		gap := m.width - swidth(left) - rightW
		if gap < 1 {
			gap = 1
		}
		right.WriteString(strings.Repeat(" ", gap))
		x := swidth(left) + gap
		for i, b := range btns {
			if i > 0 {
				right.WriteByte(' ')
				x++
			}
			st := b.style
			if m.hoverID == b.id {
				st = st.Underline(true)
			}
			rendered := st.Render(b.label)
			w := swidth(rendered)
			if x+w <= m.width {
				m.addHit(b.id, "button", x, 4, w, 1, b.tip)
			}
			right.WriteString(rendered)
			x += w
		}
	} else {
		gap := m.width - swidth(left)
		if gap > 0 {
			right.WriteString(strings.Repeat(" ", gap))
		}
	}
	return padRight(left+right.String(), m.width)
}

func (m *Model) viewFooter() string {
	if m.toast != "" {
		return padRight(" "+stGood.Render("✦ "+m.toast), m.width)
	}
	if m.hoverTip != "" {
		return padRight(" "+stInfo.Render("ℹ ")+stDim.Render(truncate(m.hoverTip, max0(m.width-4))), m.width)
	}
	var hints string
	switch m.tab {
	case tabOverview:
		hints = "[1-8/tab] tabs  [p] pause  [e] export  [n] new  [?] help  [q] quit"
	case tabVariants:
		hints = "[↑↓/jk] select  [enter] details  [1-8/tab] tabs  [p] pause  [e] export  [n] new  [?] help  [q] quit"
	case tabABR:
		hints = "[↑↓/jk] select rung  [enter] details  [1-8/tab] tabs  [e] export  [?] help  [q] quit"
	case tabSegments:
		hints = "[↑↓/jk] select  [enter] details  [v] variant  [t] kind  [c] clear filters  [p] pause  [e] export  [?] help  [q] quit"
	case tabPreview:
		hints = "[arrows/hjkl] cell  [pgup/pgdn/[]] page  [g] grid  [space] play  [enter] zoom  [e] export  [?] help  [q] quit"
	case tabManifest:
		hints = "[←→/hl] switch manifest  [↑↓] scroll  [enter] raw/details  [1-8/tab] tabs  [e] export  [?] help  [q] quit"
	case tabIssues:
		hints = "[↑↓/jk] select  [enter] details  [s] severity filter  [1-8/tab] tabs  [e] export  [?] help  [q] quit"
	case tabConformance:
		hints = "[↑↓/jk] select  [enter] details  [f] filter  [1-8/tab] tabs  [e] export  [?] help  [q] quit"
	}
	if swidth(hints) > m.width-2 {
		hints = "[1-8] tabs [↑↓] select [enter] details [?] help [q] quit"
	}
	return padRight(" "+stFaint.Render(hints), m.width)
}

func (m *Model) viewProbeError(bodyH int) string {
	w := m.width
	innerW := w - 8
	if innerW < 20 {
		innerW = 20
	}
	lines := []string{
		"",
		" " + stErr.Bold(true).Render("✗ Could not probe this URL"),
		"",
	}
	msg := m.snap.Error
	if msg == "" {
		msg = "unknown error"
	}
	for _, l := range wrapPlain(msg, innerW, "   ") {
		lines = append(lines, stText.Render(l))
	}
	lines = append(lines, "")
	url := m.snap.Head.URL
	if url != "" {
		for _, l := range wrapPlain(url, innerW, "   ") {
			lines = append(lines, stFaint.Render(l))
		}
	}
	lines = append(lines, "",
		"   "+stDim.Render("Check the URL, network/DNS, TLS, required headers (-H) or authentication."),
		"   "+stDim.Render("Press ")+stTitle.Render("n")+stDim.Render(" to edit the URL and try again, or ")+stTitle.Render("q")+stDim.Render(" to quit."),
	)
	return panel("Probe failed", lines, w, bodyH, colRed, true)
}

// KPI cards -------------------------------------------------------------------------

func kpiCard(label, value, sub string, width, height int, accent string) string {
	innerH := height - 2
	innerW := width - 4
	if innerW < 1 || innerH < 1 {
		return ""
	}
	lines := []string{
		lipgloss.NewStyle().Foreground(lipgloss.Color(accent)).Bold(true).Render(truncate(strings.ToUpper(label), innerW)),
		lipgloss.NewStyle().Foreground(lipgloss.Color(colText)).Bold(true).Render(truncate(value, innerW)),
	}
	if innerH >= 3 {
		lines = append(lines, stDim.Render(truncate(sub, innerW)))
	}
	for len(lines) < innerH {
		lines = append(lines, "")
	}
	if len(lines) > innerH {
		lines = lines[:innerH]
	}
	st := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(lipgloss.Color("#263449")).
		Padding(0, 1).
		Width(width - 2).
		Height(innerH)
	return st.Render(strings.Join(lines, "\n"))
}

func codecNice(codec string) string {
	l := strings.ToLower(strings.TrimSpace(codec))
	switch {
	case strings.HasPrefix(l, "avc"), strings.HasPrefix(l, "h264"):
		return "H.264"
	case strings.HasPrefix(l, "hvc"), strings.HasPrefix(l, "hev"), strings.HasPrefix(l, "hevc"):
		return "HEVC"
	case strings.HasPrefix(l, "av01"), strings.HasPrefix(l, "av1"):
		return "AV1"
	case strings.HasPrefix(l, "vp09"), strings.HasPrefix(l, "vp9"):
		return "VP9"
	case strings.HasPrefix(l, "mp4a.40"):
		return "AAC"
	case strings.HasPrefix(l, "mp4a.6"), strings.HasPrefix(l, "mp3"):
		return "MP3"
	case strings.HasPrefix(l, "ac-3"):
		return "AC-3"
	case strings.HasPrefix(l, "ec-3"):
		return "E-AC-3"
	case strings.HasPrefix(l, "opus"):
		return "Opus"
	case strings.HasPrefix(l, "wvtt"), strings.HasPrefix(l, "webvtt"):
		return "WebVTT"
	case strings.HasPrefix(l, "stpp"):
		return "TTML"
	case strings.Contains(l, "vtt"):
		return "WebVTT"
	}
	if i := strings.IndexByte(codec, ' '); i > 0 {
		return codec[:i]
	}
	if codec == "" {
		return "—"
	}
	return codec
}

func uniqueNiceness(list []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, c := range list {
		n := codecNice(c)
		if n != "—" && !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	return out
}

func (m *Model) viewOverview(bodyH int) string {
	s := m.snap
	w := m.width
	if !m.haveSnap {
		return panel("Overview", []string{"", "  " + stDim.Render("Connecting and fetching manifest…")}, w, bodyH, colBorder, false)
	}
	// KPI grid.
	cols := 6
	if w < 168 {
		cols = 3
	}
	if w < 84 {
		cols = 2
	}
	rows := (6 + cols - 1) / cols
	cardH := 5
	if rows*cardH > bodyH-6 && cardH > 4 {
		cardH = 4
	}
	// Build KPI content.
	st := s.Stats
	proto := s.Head.Protocol
	if proto == "" {
		proto = "…"
	}
	mode := strings.ToUpper(s.Head.Mode)
	if mode == "" {
		mode = "…"
	}
	healthVal := fmt.Sprintf("%d %s", s.Health.Score, s.Health.Label)
	healthSub := fmt.Sprintf("%d errors · %d warnings", s.Health.Errors, s.Health.Warnings)
	healthCol := colGreen
	if s.Health.Score < 90 {
		healthCol = colAmber
	}
	if s.Health.Score < 55 {
		healthCol = colRed
	}
	speedNow := st.SpeedBps
	if speedNow <= 0 && len(s.Series) > 0 && s.Status != "complete" {
		speedNow = s.Series[len(s.Series)-1].Bps
	}
	speedVal := fmtBps(speedNow)
	if s.Status == "complete" && speedNow <= 0 {
		speedVal = fmtBps(st.AvgSpeedBps)
	}
	speedSub := fmt.Sprintf("avg %s · peak %s", fmtBps(st.AvgSpeedBps), fmtBps(st.PeakSpeedBps))
	dlSub := fmt.Sprintf("%d seg · %d part · %d pref · %d init", st.Segments, st.Parts, st.Prefetches, st.Inits)
	latLabel := "LIVE LATENCY"
	latVal := "—"
	latSub := fmt.Sprintf("TTFB p50 %s · p95 %s", fmtMs(st.TTFBP50Ms), fmtMs(st.TTFBP95Ms))
	if s.Head.Live {
		if s.Head.LatencyMs > 0 {
			latVal = fmt.Sprintf("%.2fs est.", s.Head.LatencyMs/1000.0)
		}
		latSub = "TTFB p50 " + fmtMs(st.TTFBP50Ms) + " · p95 " + fmtMs(st.TTFBP95Ms)
	} else {
		latLabel = "TTFB"
		latVal = fmtMs(st.TTFBP50Ms)
		latSub = "p95 " + fmtMs(st.TTFBP95Ms) + " · avg " + fmtMs(st.TTFBAvgMs)
	}
	vn := uniqueNiceness(s.Codecs.Video)
	an := uniqueNiceness(s.Codecs.Audio)
	codecVal := joinNonEmpty([]string{strings.Join(vn, "/"), strings.Join(an, "/")}, " · ")
	if codecVal == "" {
		codecVal = "—"
	}
	if len(codecVal) > 18 && cols <= 3 {
		// keep short
		if len(vn) > 0 {
			codecVal = vn[0]
			if len(vn) > 1 {
				codecVal += "+"
			}
		}
	}
	codecSub := fmt.Sprintf("%d resolutions · %s B-frames", len(s.Codecs.Resolutions), fmtInt(st.BFrames))
	streamVal := proto + " · " + mode
	streamSub := fmt.Sprintf("%d variants · %d tasks", len(s.Variants), st.Scheduled)
	cards := [][4]string{
		{"Stream", streamVal, streamSub, colTeal},
		{"Health", healthVal, healthSub, healthCol},
		{"Throughput", speedVal, speedSub, colCyan},
		{"Downloaded", formatBytes(st.Bytes), dlSub, colBlue},
		{latLabel, latVal, latSub, colViolet},
		{"Codecs", codecVal, codecSub, colPink},
	}
	var gridLines []string
	for r := 0; r < rows; r++ {
		var rowCards []string
		for c := 0; c < cols; c++ {
			idx := r*cols + c
			cw := w / cols
			if c == cols-1 {
				cw = w - cw*(cols-1)
			}
			if idx >= len(cards) {
				rowCards = append(rowCards, fitBlock("", cw, cardH))
				continue
			}
			card := cards[idx]
			rowCards = append(rowCards, kpiCard(card[0], card[1], card[2], cw, cardH, card[3]))
		}
		gridLines = append(gridLines, lipgloss.JoinHorizontal(lipgloss.Top, rowCards...))
	}
	grid := fitBlock(strings.Join(gridLines, "\n"), w, rows*cardH)
	kpiTips := []string{
		"Stream protocol and mode: HLS / LL-HLS / LHLS or DASH / LL-DASH, VOD vs live.",
		"Health score (0–100) derived from validation checks; warnings and errors reduce the score.",
		"Observed transfer throughput: current, average and peak bytes per second while downloading.",
		"Total downloaded payload and task counts: segments, parts, prefetch items and init sections.",
		"Live latency estimate from EXT-X-PROGRAM-DATE-TIME + hold-back; for VOD it shows TTFB (time to first byte).",
		"Observed video/audio codec families, resolution count and B-frames (bidirectional frames add reorder delay).",
	}
	for idx := 0; idx < len(cards); idx++ {
		r, c := idx/cols, idx%cols
		cw := w / cols
		if c == cols-1 {
			cw = w - cw*(cols-1)
		}
		x := c * (w / cols)
		y := 5 + r*cardH
		if y+cardH <= 5+bodyH && idx < len(kpiTips) {
			m.addHit(fmt.Sprintf("tip:kpi:%d", idx), "tip", x, y, cw, cardH, kpiTips[idx])
		}
	}
	remH := bodyH - rows*cardH
	if remH < 4 {
		return grid
	}
	if w < 102 {
		// Narrow: charts on top, features below.
		chartH := remH
		featureH := 0
		if remH >= 12 {
			chartH = 8
			featureH = remH - chartH
		}
		out := grid
		out += "\n" + panel("Throughput & timing", m.chartLines(w-4, chartH-3), w, chartH, colBorder, false)
		if featureH >= 4 {
			out += "\n" + panel("Stream profile", m.profileLines(w-4, featureH-3), w, featureH, colBorder, false)
		}
		return out
	}
	leftW := int(float64(w) * 0.58)
	rightW := w - leftW
	var leftCol, rightCol string
	if remH >= 17 {
		chartH := remH / 2
		if chartH < 9 {
			chartH = 9
		}
		activeH := remH - chartH
		actTitle := "Active downloads"
		if len(s.Active) == 0 {
			actTitle = "Recent completions"
		}
		leftCol = panel("Throughput & timing", m.chartLines(leftW-4, chartH-3), leftW, chartH, colBorder, false) + "\n" +
			panel(actTitle, m.activeLines(leftW-4, activeH-3), leftW, activeH, colBorder, false)
	} else {
		leftCol = panel("Throughput & timing", m.chartLines(leftW-4, remH-3), leftW, remH, colBorder, false)
	}
	featH := remH
	issueH := 0
	nFeat := len(s.Features)
	if remH >= 15 {
		featH = nFeat + 4
		if featH > remH-5 {
			featH = remH - 5
		}
		if featH < 8 {
			featH = 8
		}
		issueH = remH - featH
	}
	rightCol = panel("Stream profile", m.profileLines(rightW-4, featH-3), rightW, featH, colBorder, false)
	if issueH >= 4 {
		rightCol += "\n" + panel("Latest issues", m.overviewIssueLines(rightW-4, issueH-3), rightW, issueH, colBorder, false)
	}
	lower := joinPanels(fitBlock(leftCol, leftW, remH), fitBlock(rightCol, rightW, remH))
	return grid + "\n" + fitBlock(lower, w, remH)
}

func (m *Model) chartLines(width, height int) []string {
	if width < 8 || height < 1 {
		return nil
	}
	s := m.snap
	series := s.Series
	var out []string
	lineHdr := func(label string, right string) string {
		l := stDim.Render(label)
		r := stText.Render(truncate(right, width/2))
		gap := width - swidth(l) - swidth(r)
		if gap < 1 {
			gap = 1
		}
		return l + strings.Repeat(" ", gap) + r
	}
	addSeries := func(label, right string, vals []float64, color string) bool {
		if len(out)+2 > height {
			return false
		}
		out = append(out, lineHdr(label, right))
		out = append(out, sparkline(vals, width, color))
		return true
	}
	// Throughput.
	var bps, tasks, ttfb []float64
	for _, p := range series {
		bps = append(bps, p.Bps)
		tasks = append(tasks, float64(p.Tasks))
		ttfb = append(ttfb, p.TTFBMs)
	}
	st := s.Stats
	now := st.SpeedBps
	if now <= 0 && len(series) > 0 && s.Status != "complete" {
		now = series[len(series)-1].Bps
	}
	if s.Status == "complete" && now <= 0 {
		now = st.AvgSpeedBps
	}
	addSeries("Throughput", "now "+fmtBps(now)+"  peak "+fmtBps(st.PeakSpeedBps), bps, colTeal)
	addSeries("TTFB p50", "p50 "+fmtMs(st.TTFBP50Ms)+"  p95 "+fmtMs(st.TTFBP95Ms), ttfb, colAmber)
	addSeries("Activity", fmt.Sprintf("active %d  done %s  failed %s", st.ActiveTasks, fmtInt(st.Completed), fmtInt(st.Failed)), tasks, colViolet)
	// Extra summary line(s).
	extra := []string{
		"avg " + fmtBps(st.AvgSpeedBps) + "  ·  " + fmt.Sprint(st.StreamingTasks) + " streaming  ·  " + fmt.Sprint(st.EncryptedTasks) + " encrypted  ·  " + fmt.Sprint(st.PlaylistFetches) + " playlist fetches",
	}
	if len(out) < height {
		out = append(out, stFaint.Render(truncate(extra[0], width)))
	}
	return out
}

func (m *Model) profileLines(width, height int) []string {
	s := m.snap
	if len(s.Features) == 0 {
		return []string{stDim.Render("Detecting protocol features…")}
	}
	var out []string
	// Two columns if wide.
	twoCol := width >= 64
	nameW := 24
	if twoCol {
		nameW = 21
	}
	add := func(f model.Feature) string {
		icon, ist := featureIcon(f.Status)
		name := padRight(truncate(f.Name, nameW), nameW)
		det := ""
		if f.Detail != "" && !twoCol {
			det = " " + stFaint.Render(f.Detail)
		}
		return ist.Render(icon) + " " + stText.Render(name) + det
	}
	if !twoCol {
		for _, f := range s.Features {
			if len(out) >= height {
				break
			}
			out = append(out, add(f))
		}
		return out
	}
	// Two-column features.
	for i := 0; i < len(s.Features) && len(out) < height; i += 2 {
		left := add(s.Features[i])
		right := ""
		if i+1 < len(s.Features) {
			right = add(s.Features[i+1])
		}
		if swidth(left)+swidth(right)+2 > width {
			out = append(out, left)
			if right != "" && len(out) < height {
				out = append(out, "  "+right)
			}
		} else {
			out = append(out, padRight(left, width-swidth(right))+right)
		}
	}
	// If room, list observed codecs / resolutions line.
	extra := []string{}
	if len(s.Codecs.Resolutions) > 0 {
		extra = append(extra, stFaint.Render("resolutions ")+stDim.Render(truncate(strings.Join(s.Codecs.Resolutions, " · "), width-12)))
	}
	if s.Head.DRM != "" {
		extra = append(extra, stWarn.Render("DRM ")+stDim.Render(truncate(s.Head.DRM, width-5)))
	}
	for _, e := range extra {
		if len(out) >= height {
			break
		}
		out = append(out, e)
	}
	return out
}

func (m *Model) overviewIssueLines(width, height int) []string {
	s := m.snap
	if len(s.Issues) == 0 {
		return []string{stGood.Render("✓ No issues detected")}
	}
	issues := m.filteredIssues()
	var out []string
	for i := len(issues) - 1; i >= 0 && len(out) < height; i-- {
		is := issues[i]
		icon, st := sevIcon(is.Severity)
		msg := truncate(is.Message, width-4)
		out = append(out, st.Render(icon)+" "+stText.Render(msg))
	}
	if len(out) == 0 {
		out = append(out, stGood.Render("✓ No issues detected"))
	}
	return out
}

func (m *Model) activeLines(width, height int) []string {
	if width < 10 || height < 1 {
		return nil
	}
	s := m.snap
	var out []string
	if len(s.Active) > 0 {
		shown := 0
		for _, a := range s.Active {
			if shown >= height {
				break
			}
			shown++
			name := padRight(truncate(a.VariantName, 15), 15)
			kind := kindShort(a.Kind)
			seq := seqText(a.Kind, a.Sequence, a.PartIndex)
			left := stText.Render(name) + " " + kindStyle(a.Kind).Render(padRight(kind, 4)) + " " + stDim.Render(seq)
			right := fmtBps(a.SpeedBps) + "  " + formatBytes(a.Bytes)
			if a.Bytes == 0 && !a.HeadersAt {
				right = "waiting…"
			} else if a.Bytes == 0 {
				right = "ttfb " + fmtMs(a.TTFBMs)
			}
			gap := width - swidth(left) - swidth(right)
			if gap < 1 {
				gap = 1
			}
			out = append(out, truncate(left+strings.Repeat(" ", gap)+stGood.Render(right), width))
			if shown < height && height-shown >= 1 && shown < 4 {
				// progress line showing live samples / keyframes / bframes and timing bar.
				p := fmt.Sprintf("  ↳ %s  samples %d  K%d  B%d  TTFB %s", spinnerFrame(m.spinner), a.Samples, a.Keyframes, a.BFrames, fmtMs(a.TTFBMs))
				if a.Bytes == 0 && !a.HeadersAt {
					p = fmt.Sprintf("  ↳ %s  waiting for response headers…", spinnerFrame(m.spinner))
				}
				out = append(out, stFaint.Render(truncate(p, width)))
				if len(out) >= height {
					break
				}
			}
		}
		return out
	}
	out = append(out, stFaint.Render("◇ no active downloads"))
	// Show a few recent completions.
	n := 0
	for i := 0; i < len(s.Segments) && len(out) < height && n < 8; i++ {
		r := &s.Segments[i]
		n++
		icon, ist := stateIcon(r.Valid, r.Error)
		name := padRight(truncate(r.VariantName, 15), 15)
		line := ist.Render(icon) + " " + stText.Render(name) + " " + kindStyle(r.Kind).Render(padRight(kindShort(r.Kind), 4)) + " " + stDim.Render(truncate(seqText(r.Kind, r.Sequence, r.PartIndex), 9)) + " " + stFaint.Render(truncate(tracksBrief(r), 28)) + "  " + stDim.Render(fmtMs(r.TTFBMs)) + " " + stFaint.Render(formatBytes(r.Bytes))
		out = append(out, truncate(line, width))
	}
	return out
}

func spinnerFrame(i int) string {
	frames := []rune("⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏")
	return string(frames[i%len(frames)])
}

func kindShort(kind string) string {
	switch kind {
	case model.KindSegment:
		return "SEG"
	case model.KindPart:
		return "PART"
	case model.KindPrefetch:
		return "PREF"
	case model.KindInit:
		return "INIT"
	}
	return strings.ToUpper(kind)
}

func kindStyle(kind string) lipgloss.Style {
	switch kind {
	case model.KindSegment:
		return stInfo
	case model.KindPart:
		return stAccent
	case model.KindPrefetch:
		return stViolet
	case model.KindInit:
		return stFaint
	}
	return stDim
}

func seqText(kind string, seq int64, part int) string {
	switch kind {
	case model.KindInit:
		return "init"
	case model.KindPart:
		return fmt.Sprintf("#%d.%d", seq, part)
	case model.KindPrefetch:
		return fmt.Sprintf("#%d", seq)
	}
	if seq == 0 {
		return "—"
	}
	return fmt.Sprintf("#%d", seq)
}

func seqHead(kind string, seq int64, part int) string {
	if kind == model.KindInit {
		return "init"
	}
	if kind == model.KindPart {
		if seq == 0 {
			return fmt.Sprintf("hint.%d", part)
		}
		return fmt.Sprintf("#%d.%d", seq, part)
	}
	return fmt.Sprintf("#%d", seq)
}

// Variants tab ---------------------------------------------------------------------

type colSpec struct {
	name string
	w    int
}

func fitCols(total int, specs []colSpec, sep int, flexIdx int) []colSpec {
	if len(specs) == 0 {
		return specs
	}
	sum := 0
	for _, c := range specs {
		sum += c.w
	}
	sum += sep * (len(specs) - 1)
	if flexIdx >= 0 && flexIdx < len(specs) {
		rem := total - sum
		specs[flexIdx].w += rem
		if specs[flexIdx].w < 6 {
			specs[flexIdx].w = 6
		}
	}
	return specs
}

func (m *Model) viewVariants(bodyH int) string {
	s := m.snap
	w := m.width
	if !m.haveSnap {
		return panel("Variants", []string{stDim.Render("Waiting for manifest…")}, w, bodyH, colBorder, false)
	}
	vs := s.Variants
	if len(vs) == 0 {
		return panel("Variants", []string{stDim.Render("No variants discovered")}, w, bodyH, colBorder, false)
	}
	wide := w >= 134
	detailH := 0
	tableW, tableH := w, bodyH
	if wide {
		tableW = int(float64(w) * 0.58)
		detailH = bodyH
	} else if bodyH >= 16 {
		tableH = bodyH - 10
		detailH = 10
	}
	// Build table.
	var cols []colSpec
	sep := 2
	tw := tableW - 2 // inside panel: border 2; title not in table? panel reserves 1; content width = tableW-4
	_ = tw
	innerW := tableW - 4
	switch {
	case innerW >= 112:
		cols = []colSpec{{"", 1}, {"Name", 17}, {"Declared", 27}, {"Measured", 27}, {"Done", 8}, {"Fail", 4}, {"Bytes", 9}, {"TTFB", 6}}
		cols = fitCols(innerW, cols, sep, 3)
	case innerW >= 80:
		cols = []colSpec{{"", 1}, {"Name", 15}, {"Declared", 20}, {"Measured", 22}, {"Done", 7}, {"Bytes", 8}, {"TTFB", 6}}
		cols = fitCols(innerW, cols, sep, 3)
	case innerW >= 60:
		cols = []colSpec{{"", 1}, {"Name", 12}, {"Measured", 22}, {"Done", 7}, {"Bytes", 9}}
		cols = fitCols(innerW, cols, sep, 2)
	default:
		cols = []colSpec{{"", 1}, {"Name", 11}, {"Done", 7}, {"Bytes", 8}}
		cols = fitCols(innerW, cols, sep, 1)
	}
	sel := clamp(m.cursor[tabVariants], 0, len(vs)-1)
	visible := tableH - 4
	if visible < 1 {
		visible = 1
	}
	start := 0
	if len(vs) > visible {
		start = clamp(sel-visible/2, 0, len(vs)-visible)
	}
	header := formatRow(plainCols(cols, true), cols, sep, nil)
	lines := []string{stKey.Render(header)}
	for i := start; i < len(vs) && len(lines)-1 < visible; i++ {
		v := vs[i]
		selected := i == sel
		plain := make([]string, len(cols))
		for ci, c := range cols {
			plain[ci] = padRight(variantCell(v, c.name, c.w, innerW), c.w)
		}
		var line string
		if selected {
			plain[0] = "▸"
			line = stSelected.Render(padRight(strings.Join(plain, strings.Repeat(" ", sep)), innerW))
		} else {
			line = styledVariantRow(v, cols, plain, sep, innerW)
		}
		lines = append(lines, line)
		rowY := 5 + 3 + (i - start)
		if rowY < 5+tableH-1 && rowY < m.height-1 {
			tip := fmt.Sprintf("%s · %s · declared %s · measured %s — click to select, click again for details",
				v.Name, v.Kind, shortCodecs(v.Declared.Codecs), measuredShort(v))
			m.addHit(fmt.Sprintf("row:variants:%d", i), "row", 1, rowY, max0(tableW-2), 1, tip)
		}
	}
	title := fmt.Sprintf("Variants (%d)", len(vs))
	table := panel(title, lines, tableW, tableH, colBorder, true)
	if detailH <= 0 {
		return table
	}
	linesDetail := m.variantDetailLines(vs[sel], detailW(wide, w)-4, detailH-3)
	var detailStr string
	if wide {
		detailStr = panel("Variant details", linesDetail, w-tableW, detailH, colBorder, false)
		return joinPanels(table, detailStr)
	}
	detailStr = panel("Variant details", linesDetail, w, detailH, colBorder, false)
	return table + "\n" + detailStr
}

func detailW(wide bool, w int) int {
	if wide {
		return w - int(float64(w)*0.58)
	}
	return w
}

func plainCols(cols []colSpec, header bool) []string {
	out := make([]string, len(cols))
	for i, c := range cols {
		out[i] = c.name
	}
	return out
}

func formatRow(cells []string, cols []colSpec, sep int, plain []string) string {
	return strings.Join(cells, strings.Repeat(" ", sep))
}

func variantCell(v model.VariantSnapshot, col string, w, innerW int) string {
	switch col {
	case "":
		return ""
	case "Name":
		return v.Name
	case "Declared":
		d := v.Declared
		parts := []string{}
		if d.Codecs != "" {
			parts = append(parts, shortCodecs(d.Codecs))
		}
		if d.Width > 0 {
			parts = append(parts, fmt.Sprintf("%dx%d", d.Width, d.Height))
		}
		if d.FrameRate > 0 {
			parts = append(parts, fmt.Sprintf("%.0f", d.FrameRate))
		}
		if d.Bandwidth > 0 {
			parts = append(parts, fmt.Sprintf("%.1fM", float64(d.Bandwidth)/1e6))
		}
		if len(parts) == 0 {
			return "—"
		}
		return strings.Join(parts, " ")
	case "Measured":
		return measuredShort(v)
	case "Kind":
		return v.Kind
	case "Done":
		return fmt.Sprintf("%d/%d", v.Completed, v.Scheduled)
	case "Fail":
		return fmt.Sprintf("%d", v.Failed)
	case "Bytes":
		return formatBytes(v.Bytes)
	case "TTFB":
		return fmtMs(v.AvgTTFBMs)
	}
	return ""
}

func styledVariantRow(v model.VariantSnapshot, cols []colSpec, plain []string, sep, innerW int) string {
	stName := stText.Bold(true)
	if v.Status == "error" {
		stName = stErr.Bold(true)
	} else if v.Status == "skipped" {
		stName = stFaint
	}
	parts := make([]string, len(cols))
	for i, c := range cols {
		cell := plain[i]
		st := stText
		switch c.name {
		case "":
			st = stCursor
			cell = " "
		case "Name":
			st = stName
		case "Declared", "Measured":
			st = stDim
			if c.name == "Measured" {
				st = stText
			}
			if v.Status == "skipped" {
				st = stFaint
			}
		case "Done":
			st = stGood
			if v.Failed > 0 {
				st = stWarn
			}
			if v.Completed == 0 {
				st = stFaint
			}
		case "Fail":
			st = stDim
			if v.Failed > 0 {
				st = stErr
			}
		case "Bytes", "TTFB":
			st = stDim
		default:
			st = stDim
		}
		if c.name == "Name" {
			parts[i] = st.Render(cell)
		} else if c.name == "" {
			parts[i] = stCursor.Render(" ")
		} else {
			parts[i] = st.Render(padRight(cell, c.w))
		}
	}
	return strings.Join(parts, strings.Repeat(" ", sep))
}

func measuredShort(v model.VariantSnapshot) string {
	var parts []string
	if v.VideoCodec != "" {
		fam := codecNice(v.VideoCodec)
		// Add profile/level hint for HEVC Main10 and unusual H.264 profiles.
		if strings.Contains(v.VideoCodec, "High 10") || strings.Contains(v.VideoCodec, "Main 10") {
			fam += " 10b"
		} else if strings.Contains(v.VideoCodec, "Baseline") && fam == "H.264" {
			fam += " BL"
		}
		parts = append(parts, fam)
	}
	if v.AudioCodec != "" && (v.Kind == "audio" || v.VideoCodec == "") {
		a := codecNice(v.AudioCodec)
		if v.Channels > 0 {
			a += fmt.Sprintf(" %dch", v.Channels)
		}
		parts = append(parts, a)
	}
	if v.Width > 0 {
		parts = append(parts, fmt.Sprintf("%dx%d", v.Width, v.Height))
	}
	if v.FPS > 0 {
		parts = append(parts, fmt.Sprintf("%.0ffps", v.FPS))
	}
	if v.HDR != "" && v.HDR != "SDR" {
		parts = append(parts, v.HDR)
	}
	if v.Container != "" {
		parts = append(parts, v.Container)
	}
	if len(parts) == 0 {
		if v.Status == "loading" {
			return "…"
		}
		return "—"
	}
	return strings.Join(parts, " ")
}

func shortCodecs(codecs string) string {
	if codecs == "" {
		return ""
	}
	parts := strings.Split(codecs, ",")
	var out []string
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		// keep first codec token compact
		if len(p) > 13 {
			p = p[:13]
		}
		out = append(out, p)
		if len(out) >= 2 {
			break
		}
	}
	return strings.Join(out, ",")
}

func (m *Model) variantDetailLines(v model.VariantSnapshot, width, height int) []string {
	var out []string
	add := func(s string) {
		if len(out) < height {
			out = append(out, s)
		}
	}
	state := v.Status
	if state == "live" {
		state = "LIVE"
	}
	if state == "skipped" {
		state = "SKIPPED"
	}
	line := stTitle.Render(v.Name) + "  " + stDim.Render("["+strings.ToUpper(state)+"]")
	if v.LatencyMs > 0 {
		line += "  " + stInfo.Render(fmt.Sprintf("lat ~%.0fms", v.LatencyMs))
	}
	add(line)
	if v.Message != "" {
		add(stWarn.Render("! " + v.Message))
	}
	// Declared vs measured.
	d := v.Declared
	add(stLabel.Render("DECLARED ") + stDim.Render(truncate(joinNonEmpty([]string{
		d.Codecs, fmtRes(d.Width, d.Height), fmtFPS(d.FrameRate), fmtMbps(d.Bandwidth), d.Mime,
	}, " · "), max0(width-10))))
	meas := joinNonEmpty([]string{v.VideoCodec, v.AudioCodec, fmtRes(v.Width, v.Height), fmtFPS(v.FPS), v.Container, v.HDR}, " · ")
	add(stLabel.Render("MEASURED ") + stText.Render(truncate(meas, max0(width-10))))
	prog := fmt.Sprintf("%d done / %d sched  %d valid  %d failed  %d active", v.Completed, v.Scheduled, v.Valid, v.Failed, v.Active)
	add(stDim.Render(truncate(prog, width)))
	barW := clamp(width-24, 8, 28)
	pctSched := 0.0
	if v.Scheduled > 0 {
		pctSched = float64(v.Completed) / float64(v.Scheduled)
	}
	bar := progressBar(pctSched, barW, colTeal)
	validFrac := 0.0
	if v.Completed > 0 {
		validFrac = float64(v.Valid) / float64(v.Completed)
	}
	add(stFaint.Render("progress ") + bar + " " + stGood.Render(fmt.Sprintf("valid %.0f%%", validFrac*100)))
	stats := fmt.Sprintf("%s · avg TTFB %s · %s", formatBytes(v.Bytes), fmtMs(v.AvgTTFBMs), fmtBps(v.AvgSpeedBps))
	if v.AvgSpeedBps > 0 {
		stats = fmt.Sprintf("%s · avg TTFB %s · avg %s", formatBytes(v.Bytes), fmtMs(v.AvgTTFBMs), fmtBps(v.AvgSpeedBps))
	}
	add(stDim.Render(truncate(stats, width)))
	if v.BFrames > 0 || v.Frames > 0 {
		add(stDim.Render(truncate(fmt.Sprintf("frames %d · keyframes %d · B-frames %d · keyframe-first %s", v.Frames, v.Keyframes, v.BFrames, yesNoUI(v.KeyframeFirst)), width)))
	}
	if v.Playlist != nil {
		pl := v.Playlist
		meta := fmt.Sprintf("%s · target %.2fs", map[bool]string{true: "LIVE playlist", false: "VOD playlist"}[pl.Live], 0.0)
		// Find target duration in sections.
		for _, sec := range pl.Sections {
			for _, row := range sec.Rows {
				if row.Key == "Target duration" {
					meta = fmt.Sprintf("%s · target %s · %d refresh", map[bool]string{true: "LIVE playlist", false: "VOD playlist"}[pl.Live], row.Value, pl.RefreshNum)
				}
			}
		}
		add(stDim.Render(truncate(meta, width)))
	}
	if v.Parts > 0 || v.Prefetches > 0 || v.Encrypted {
		add(stFaint.Render(truncate(fmt.Sprintf("parts %d · prefetch %d · encryption %s", v.Parts, v.Prefetches, defaultStr(v.Encryption, "none")), width)))
	}
	addr := joinNonEmpty([]string{d.InitURL, v.PlaylistURL}, "  →  ")
	if addr != "" {
		add(stFaint.Render(truncate("URL "+addr, width)))
	}
	// Issues for this variant.
	nIss := 0
	for _, is := range m.snap.Issues {
		if is.VariantID != v.ID {
			continue
		}
		icon, ist := sevIcon(is.Severity)
		add(ist.Render(icon) + " " + stDim.Render(truncate(is.Message, max0(width-2))))
		nIss++
		if nIss >= 4 || len(out) >= height {
			break
		}
	}
	return out
}

func yesNoUI(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

func defaultStr(s, d string) string {
	if s == "" {
		return d
	}
	return s
}

func fmtRes(w, h int) string {
	if w > 0 && h > 0 {
		return fmt.Sprintf("%dx%d", w, h)
	}
	return ""
}

func fmtFPS(f float64) string {
	if f > 0 {
		if math.Abs(f-math.Round(f)) < 0.02 {
			return fmt.Sprintf("%.0ffps", f)
		}
		return fmt.Sprintf("%.3ffps", f)
	}
	return ""
}

func fmtMbps(bw int) string {
	if bw > 0 {
		return fmt.Sprintf("%.2f Mbps", float64(bw)/1e6)
	}
	return ""
}

// Segments tab ----------------------------------------------------------------------

func (m *Model) viewSegments(bodyH int) string {
	rows := m.segmentRows()
	allCount := len(m.snap.Segments) + len(m.snap.Active)
	// Filter line.
	var filterParts []string
	vname := "All"
	if m.segFilterVar >= 0 && m.segFilterVar < len(m.snap.Variants) {
		vname = m.snap.Variants[m.segFilterVar].Name
	}
	filterParts = append(filterParts, stLabel.Render("variant ")+stText.Render("["+vname+"]"))
	kindNames := []string{"All", "Segments", "Parts", "Prefetch", "Init"}
	filterParts = append(filterParts, stLabel.Render("kind ")+stText.Render("["+kindNames[clamp(m.segFilterKind, 0, 4)]+"]"))
	left := " " + strings.Join(filterParts, stFaint.Render("  ·  ")) + "  " + stFaint.Render(fmt.Sprintf("· showing %d of %d", len(rows), allCount))
	right := stFaint.Render("v variant · t kind · enter inspect")
	filterLine := left
	if swidth(left)+swidth(right)+1 < m.width {
		filterLine = left + strings.Repeat(" ", m.width-swidth(left)-swidth(right)-1) + right
	}
	filterLine = padRight(filterLine, m.width)
	tableH := bodyH - 1
	if tableH < 4 {
		tableH = 4
	}
	lines := []string{}
	innerW := m.width - 4
	sep := 2
	type segCol struct {
		name string
		w    int
	}
	var cols []segCol
	mkCols := func(fixed []segCol, flexIdx, flexMin int) []segCol {
		sum := sep * (len(fixed) - 1)
		for _, c := range fixed {
			sum += c.w
		}
		flexW := innerW - sum
		if flexW < flexMin {
			flexW = flexMin
		}
		fixed[flexIdx].w = flexW
		return fixed
	}
	switch {
	case innerW >= 129:
		cols = mkCols([]segCol{{"", 1}, {"St", 2}, {"Variant", 15}, {"Kind", 5}, {"Seq", 9}, {"Duration", 14}, {"Cont", 6}, {"Tracks", 0}, {"K/B", 9}, {"Bytes", 10}, {"TTFB", 6}, {"Speed", 12}}, 7, 18)
	case innerW >= 98:
		cols = mkCols([]segCol{{"", 1}, {"St", 2}, {"Variant", 14}, {"Kind", 5}, {"Seq", 9}, {"Duration", 12}, {"Tracks", 0}, {"K/B", 8}, {"Bytes", 9}, {"TTFB", 6}}, 6, 14)
	case innerW >= 72:
		cols = mkCols([]segCol{{"", 1}, {"St", 2}, {"Variant", 12}, {"Kind", 5}, {"Seq", 9}, {"Duration", 10}, {"Tracks", 0}, {"Bytes", 9}}, 6, 10)
	case innerW >= 46:
		cols = mkCols([]segCol{{"", 1}, {"St", 2}, {"Variant", 10}, {"Kind", 4}, {"Seq", 7}, {"Tracks", 0}, {"Bytes", 8}}, 5, 6)
	default:
		cols = mkCols([]segCol{{"", 1}, {"St", 2}, {"Variant", 7}, {"Tracks", 0}, {"Bytes", 7}}, 3, 4)
	}
	// Header.
	var hdr []string
	for _, c := range cols {
		hdr = append(hdr, padRight(c.name, c.w))
	}
	lines = append(lines, stKey.Render(strings.Join(hdr, strings.Repeat(" ", sep))))
	visible := tableH - 4
	if visible < 1 {
		visible = 1
	}
	if len(rows) == 0 {
		lines = append(lines, "")
		lines = append(lines, stDim.Render("  No downloads match this filter."))
		if len(m.snap.Segments) == 0 && len(m.snap.Active) == 0 && m.snap.Status != "error" {
			lines = append(lines, stFaint.Render("  Waiting for media segments…"))
		}
		title := fmt.Sprintf("Segments & chunks · %d", 0)
		return filterLine + "\n" + panel(title, lines, m.width, tableH, colBorder, true)
	}
	sel := clamp(m.cursor[tabSegments], 0, len(rows)-1)
	start := 0
	if len(rows) > visible {
		start = clamp(sel-visible/2, 0, len(rows)-visible)
	}
	// Column names map to cell indices.
	allCols := []string{"", "St", "Variant", "Kind", "Seq", "Duration", "Cont", "Tracks", "K/B", "Bytes", "TTFB", "Speed"}
	// Build per-layout selected column set with widths.
	type fullCol struct {
		name string
		w    int
	}
	colSet := make([]fullCol, len(cols))
	for i, c := range cols {
		colSet[i] = fullCol{c.name, c.w}
	}
	for ri := start; ri < len(rows) && len(lines)-1 < visible; ri++ {
		row := rows[ri]
		selected := ri == sel
		cells := make([]string, len(colSet))
		styled := make([]string, len(colSet))
		for ci, c := range colSet {
			val, st := segCell(row, c.name, c.w, innerW)
			_ = allCols
			cells[ci] = padRight(val, c.w)
			if selected {
				styled[ci] = cells[ci]
			} else if c.name == "" {
				if row.active != nil {
					styled[ci] = stWarn.Bold(true).Render(" ")
				} else {
					styled[ci] = stCursor.Render(" ")
				}
			} else {
				styled[ci] = st.Render(cells[ci])
			}
		}
		line := strings.Join(styled, strings.Repeat(" ", sep))
		if selected {
			// Replace the cursor cell (width 1) with the pointer, keep exact width.
			plainCells := append([]string{"▸"}, cells[1:]...)
			plainLine := padRight(strings.Join(plainCells, strings.Repeat(" ", sep)), innerW)
			line = stSelected.Render(plainLine)
		}
		lines = append(lines, line)
		rowY := 5 + 4 + (ri - start) // filter line + panel border/title/header
		if rowY < m.height-1 {
			tip := fmt.Sprintf("%s %s %s — click to select, click again for details", row.variant, kindShort(row.kind), seqText(row.kind, row.seq, row.part))
			m.addHit(fmt.Sprintf("row:segments:%d", ri), "row", 1, rowY, max0(m.width-2), 1, tip)
		}
	}
	title := fmt.Sprintf("Segments & chunks · showing %d of %d · %d active", len(rows), allCount, len(m.snap.Active))
	return filterLine + "\n" + panel(title, lines, m.width, tableH, colBorder, true)
}

func segCell(row segRow, col string, w, innerW int) (string, lipgloss.Style) {
	if row.active != nil {
		a := row.active
		switch col {
		case "":
			return " ", stWarn
		case "St":
			return spinnerFrame(int(a.StartedAt.UnixNano()/1e8) + 0), stWarn.Bold(true)
		case "Variant":
			return a.VariantName, stText
		case "Kind":
			return kindShort(a.Kind), kindStyle(a.Kind)
		case "Seq":
			return seqText(a.Kind, a.Sequence, a.PartIndex), stDim
		case "Duration":
			return fmt.Sprintf("… %.2fs", a.ElapsedMs/1000), stDim
		case "Cont":
			return "…", stFaint
		case "Tracks":
			s := fmt.Sprintf("↓ %s  %d smp", formatBytes(a.Bytes), a.Samples)
			if a.Keyframes > 0 || a.BFrames > 0 {
				s += fmt.Sprintf(" K%d B%d", a.Keyframes, a.BFrames)
			}
			return s, stText
		case "K/B":
			return fmt.Sprintf("%d/%d/%d", a.Samples, a.Keyframes, a.BFrames), stDim
		case "Bytes":
			return formatBytes(a.Bytes), stText
		case "TTFB":
			if a.TTFBMs > 0 {
				return fmtMs(a.TTFBMs), stDim
			}
			return "…", stFaint
		case "Speed":
			return fmtBps(a.SpeedBps), stGood
		}
		return "", stText
	}
	r := row.res
	switch col {
	case "":
		return " ", stCursor
	case "St":
		icon, st := stateIcon(r.Valid, r.Error)
		return icon, st
	case "Variant":
		return r.VariantName, stText
	case "Kind":
		if r.IsHint {
			return "HINT", stWarn
		}
		return kindShort(r.Kind), kindStyle(r.Kind)
	case "Seq":
		if r.IsHint {
			return fmt.Sprintf("hint.%d", r.PartIndex), stDim
		}
		return seqText(r.Kind, r.Sequence, r.PartIndex), stDim
	case "Duration":
		return durationCell(r), stDim
	case "Cont":
		if r.Container == "" {
			if r.Error != "" {
				return "—", stErr
			}
			return "…", stFaint
		}
		return containerShort(r.Container), stDim
	case "Tracks":
		if r.Error != "" {
			return r.Error, stErr
		}
		return tracksBrief(r), stText
	case "K/B":
		if r.Kind == model.KindInit {
			return "init", stFaint
		}
		if r.VideoSamples > 0 {
			s := fmt.Sprintf("%d", r.VideoSamples)
			if r.Keyframes > 0 || r.BFrames > 0 {
				s += fmt.Sprintf(" %d/%d", r.Keyframes, r.BFrames)
			}
			return s, stDim
		}
		if r.AudioSamples > 0 {
			return fmt.Sprintf("a%d", r.AudioSamples), stDim
		}
		if r.SubtitleSamples > 0 {
			return fmt.Sprintf("s%d", r.SubtitleSamples), stDim
		}
		return "—", stFaint
	case "Bytes":
		return formatBytes(r.Bytes), stText
	case "TTFB":
		if r.TTFBMs > 0 {
			return fmtMs(r.TTFBMs), stDim
		}
		return "—", stFaint
	case "Speed":
		if r.Streaming {
			return "≈" + fmtBps(r.SpeedBps), stGood
		}
		return fmtBps(r.SpeedBps), stDim
	}
	return "", stText
}

func durationCell(r *model.SegmentResult) string {
	if r.DeclaredDuration > 0 && r.MediaDuration > 0 {
		if math.Abs(r.DeclaredDuration-r.MediaDuration) > 0.15 {
			return fmt.Sprintf("%.2f/%.2fs", r.DeclaredDuration, r.MediaDuration)
		}
		return fmt.Sprintf("%.2fs", r.MediaDuration)
	}
	if r.MediaDuration > 0 {
		return fmt.Sprintf("%.2fs", r.MediaDuration)
	}
	if r.DeclaredDuration > 0 {
		return fmt.Sprintf("%.2fs", r.DeclaredDuration)
	}
	return "—"
}

func containerShort(c string) string {
	switch {
	case strings.Contains(c, "MPEG-TS"):
		return "TS"
	case strings.Contains(c, "fMP4"):
		return "fMP4"
	case strings.Contains(c, "WebVTT"):
		return "VTT"
	case strings.Contains(c, "ADTS"):
		return "ADTS"
	}
	if len(c) > 6 {
		return c[:6]
	}
	return c
}

func tracksBrief(r *model.SegmentResult) string {
	if len(r.Tracks) == 0 {
		if r.SampleCount > 0 {
			return fmt.Sprintf("%d samples", r.SampleCount)
		}
		return "—"
	}
	var vt, at, st *model.Track
	for i := range r.Tracks {
		t := &r.Tracks[i]
		switch t.Kind {
		case "video":
			if vt == nil {
				vt = t
			}
		case "audio":
			if at == nil {
				at = t
			}
		case "subtitle":
			if st == nil {
				st = t
			}
		}
	}
	var parts []string
	if vt != nil {
		s := codecNice(vt.Codec)
		if vt.Profile != "" && vt.Profile != "Main" && codecNice(vt.Codec) == "HEVC" {
			s += " " + strings.TrimPrefix(vt.Profile, "Main ")
			if vt.Profile == "Main" {
				s = "HEVC"
			}
		} else if vt.Profile == "High 10" || vt.Profile == "Main 10" {
			s += " 10b"
		}
		if vt.Width > 0 {
			s += fmt.Sprintf(" %dp", vt.Height)
			if r.FPS > 0 {
				s += fmt.Sprintf("%.0f", r.FPS)
			}
		}
		parts = append(parts, s)
	}
	if at != nil {
		a := codecNice(at.Codec)
		if at.Channels > 0 {
			a += fmt.Sprintf(" %dch", at.Channels)
		}
		parts = append(parts, a)
	} else if vt != nil && len(r.Tracks) > 0 && r.AudioSamples > 0 {
		// muxed with audio track pointer maybe at is set; ignore
	}
	if st != nil && vt == nil && at == nil {
		parts = append(parts, codecNice(st.Codec))
	}
	if len(parts) == 0 {
		return codecNice(r.Tracks[0].Codec)
	}
	return strings.Join(parts, " + ")
}

// Manifest tab ----------------------------------------------------------------------

func (m *Model) viewManifest(bodyH int) string {
	mfs := m.snap.Manifests
	if len(mfs) == 0 {
		return panel("Manifest", []string{stDim.Render("Waiting for manifest…")}, m.width, bodyH, colBorder, true)
	}
	idx := clamp(m.manifestIdx, 0, len(mfs)-1)
	mf := mfs[idx]
	sel := " " + stAccent.Render("◀") + " " + stTitle.Render(fmt.Sprintf("[%d/%d] %s", idx+1, len(mfs), manifestLabel(mf))) + " " + stAccent.Render("▶") + "  " + stFaint.Render("←/→ switch")
	if mf.Live {
		sel += "  " + badge("LIVE", stBadgeRed)
	} else {
		sel += "  " + badge("VOD", stBadgeBlue)
	}
	if mf.RefreshNum > 1 {
		sel += "  " + stFaint.Render(fmt.Sprintf("refresh #%d", mf.RefreshNum))
	}
	if mf.FetchMs > 0 {
		sel += "  " + stFaint.Render(fmt.Sprintf("%.0fms", mf.FetchMs))
	}
	sel = padRight(sel, m.width)
	if len(mfs) > 0 {
		m.addHit("btn:manifest-open", "button", 0, 5, m.width, 1, "Manifest selector — click to open full parsed/raw manifest")
		m.hitText("btn:manifest-prev", "button", sel, 5, "◀", "Previous manifest — key ← or h")
		m.hitText("btn:manifest-next", "button", sel, 5, "▶", "Next manifest — key → or l")
	}
	tblH := bodyH - 1
	if tblH < 4 {
		tblH = 4
	}
	if m.width >= 112 {
		leftW := int(float64(m.width) * 0.58)
		rightW := m.width - leftW
		// Left: sections, scrollable.
		secLines := manifestSectionLines(mf, leftW-4)
		maxScroll := len(secLines) - (tblH - 3)
		if maxScroll < 0 {
			maxScroll = 0
		}
		if m.manifestScroll > maxScroll {
			m.manifestScroll = maxScroll
		}
		if m.manifestScroll < 0 {
			m.manifestScroll = 0
		}
		vis := secLines
		if len(vis) > tblH-3 {
			vis = vis[m.manifestScroll : m.manifestScroll+tblH-3]
		}
		left := panel("Parsed · scroll ↑↓ · enter raw", vis, leftW, tblH, colBorder, true)
		// Right: features + raw preview.
		featH := 0
		if len(mf.Features) > 0 {
			featH = len(mf.Features) + 3
			if featH > tblH-4 {
				featH = tblH - 4
			}
			if featH < 4 {
				featH = 0
			}
		}
		rawH := tblH - featH
		var rightCol string
		if featH > 0 {
			var fl []string
			for _, f := range mf.Features {
				icon, ist := featureIcon(f.Status)
				line := ist.Render(icon) + " " + stText.Render(truncate(f.Name, 22)) + " " + stFaint.Render(truncate(f.Detail, rightW-34))
				fl = append(fl, line)
				if len(fl) >= featH-3 {
					break
				}
			}
			rightCol = panel("Features", fl, rightW, featH, colBorder, false)
		}
		if rawH >= 4 {
			raw := strings.Split(strings.ReplaceAll(mf.Raw, "\r\n", "\n"), "\n")
			var rl []string
			for i := 0; i < len(raw) && i < rawH-3; i++ {
				rl = append(rl, stFaint.Render(truncate(raw[i], rightW-4)))
			}
			if len(rl) == 0 {
				rl = []string{stFaint.Render("(empty)")}
			}
			rawP := panel(fmt.Sprintf("Raw preview · %d lines · enter full", len(raw)), rl, rightW, rawH, colBorder, false)
			if rightCol != "" {
				rightCol += "\n" + rawP
			} else {
				rightCol = rawP
			}
		}
		if rightCol == "" {
			rightCol = fitBlock("", rightW, tblH)
		}
		return sel + "\n" + joinPanels(fitBlock(left, leftW, tblH), fitBlock(rightCol, rightW, tblH))
	}
	// Narrow: sections + features as scrollable lines.
	secLines := manifestSectionLines(mf, m.width-4)
	if len(mf.Features) > 0 {
		var fl []string
		fl = append(fl, stLabel.Render("FEATURES"))
		for _, f := range mf.Features {
			icon, ist := featureIcon(f.Status)
			fl = append(fl, ist.Render(icon)+" "+stText.Render(f.Name)+" "+stFaint.Render(truncate(f.Detail, m.width-30)))
		}
		fl = append(fl, "")
		secLines = append(fl, secLines...)
	}
	maxScroll := len(secLines) - (tblH - 3)
	if maxScroll < 0 {
		maxScroll = 0
	}
	if m.manifestScroll > maxScroll {
		m.manifestScroll = maxScroll
	}
	vis := secLines
	if len(vis) > tblH-3 {
		vis = vis[m.manifestScroll : m.manifestScroll+tblH-3]
	}
	return sel + "\n" + panel("Parsed · scroll ↑↓ · enter raw", vis, m.width, tblH, colBorder, true)
}

func manifestLabel(mf *model.ManifestInfo) string {
	if mf.Title != "" {
		return mf.Title
	}
	if mf.Kind == "master" {
		return "Master playlist"
	}
	if mf.Kind == "media" {
		return "Media playlist"
	}
	if mf.Kind == "mpd" {
		return "MPD manifest"
	}
	return mf.Kind
}

func manifestSectionLines(mf *model.ManifestInfo, width int) []string {
	var out []string
	for si, sec := range mf.Sections {
		if si > 0 {
			out = append(out, "")
		}
		out = append(out, stLabel.Render(strings.ToUpper(sec.Title)))
		keyW := 22
		if width < 70 {
			keyW = 18
		}
		for _, row := range sec.Rows {
			k := padRight(truncate(row.Key, keyW), keyW)
			v := row.Value
			if swidth(v) > width-keyW-1 {
				v = truncate(v, width-keyW-1)
			}
			out = append(out, stDim.Render(k)+" "+stText.Render(v))
		}
	}
	return out
}

// Issues tab ------------------------------------------------------------------------

func (m *Model) viewIssues(bodyH int) string {
	issues := m.filteredIssues()
	filters := []string{"All", "Warn+Error", "Errors", "Info"}
	var left strings.Builder
	left.WriteString(" " + stLabel.Render("severity "))
	for i, f := range filters {
		if i == m.issueFilter {
			left.WriteString(stTabActive.Render(f))
		} else {
			left.WriteString(stFaint.Render(f))
		}
		left.WriteString(" ")
	}
	left.WriteString(stFaint.Render(fmt.Sprintf("· showing %d of %d", len(issues), len(m.snap.Issues))))
	right := stFaint.Render("s filter · enter details")
	filterLine := left.String()
	if swidth(filterLine)+swidth(right)+1 < m.width {
		filterLine += strings.Repeat(" ", m.width-swidth(filterLine)-swidth(right)-1) + right
	}
	filterLine = padRight(filterLine, m.width)
	tblH := bodyH - 1
	if tblH < 4 {
		tblH = 4
	}
	innerW := m.width - 4
	sep := 2
	type icol struct {
		name string
		w    int
	}
	var cols []icol
	if innerW >= 100 {
		cols = []icol{{"", 1}, {"", 2}, {"Severity", 8}, {"Age", 6}, {"Code", 18}, {"Variant", 18}, {"Message", 20}}
		sum := sep * (len(cols) - 1)
		for _, c := range cols {
			sum += c.w
		}
		cols[len(cols)-1].w += innerW - sum
	} else if innerW >= 74 {
		cols = []icol{{"", 1}, {"", 2}, {"Severity", 8}, {"Code", 17}, {"Message", 20}}
		sum := sep * (len(cols) - 1)
		for _, c := range cols {
			sum += c.w
		}
		cols[len(cols)-1].w += innerW - sum
	} else {
		cols = []icol{{"", 1}, {"", 2}, {"Severity", 6}, {"Message", 12}}
		sum := sep * (len(cols) - 1)
		for _, c := range cols {
			sum += c.w
		}
		cols[len(cols)-1].w += innerW - sum
	}
	var hdr []string
	for _, c := range cols {
		hdr = append(hdr, padRight(c.name, c.w))
	}
	lines := []string{stKey.Render(strings.Join(hdr, strings.Repeat(" ", sep)))}
	if len(issues) == 0 {
		lines = append(lines, "")
		lines = append(lines, stGood.Render("  ✓ No issues match this filter"))
		if len(m.snap.Issues) == 0 {
			lines = append(lines, stFaint.Render("  Playlist structure, payload validity, timing and manifest consistency are being checked."))
		}
		return filterLine + "\n" + panel("Issues · 0", lines, m.width, tblH, colBorder, true)
	}
	visible := tblH - 4
	if visible < 1 {
		visible = 1
	}
	sel := clamp(m.cursor[tabIssues], 0, len(issues)-1)
	start := 0
	if len(issues) > visible {
		start = clamp(sel-visible/2, 0, len(issues)-visible)
	}
	now := time.Now()
	for ri := start; ri < len(issues) && len(lines)-1 < visible; ri++ {
		is := issues[ri]
		icon, ist := sevIcon(is.Severity)
		cells := make([]string, len(cols))
		for ci, c := range cols {
			var val string
			switch c.name {
			case "":
				val = ""
			case "Severity":
				val = is.Severity
			case "Age":
				val = ageStr(now.Sub(is.Time))
			case "Code":
				val = is.Code
			case "Variant":
				val = m.variantNameByID(is.VariantID)
			case "Message":
				val = is.Message
			}
			cells[ci] = padRight(val, c.w)
		}
		rowY := 5 + 4 + (ri - start)
		if rowY < m.height-1 {
			m.addHit(fmt.Sprintf("row:issues:%d", ri), "row", 1, rowY, max0(m.width-2), 1,
				fmt.Sprintf("[%s] %s — click to select, click again for details", is.Severity, is.Code))
		}
		if ri == sel {
			plain := append([]string{"▸", "  "}, cells[2:]...)
			lines = append(lines, stSelected.Render(padRight(strings.Join(plain, strings.Repeat(" ", sep)), innerW)))
			continue
		}
		// Styled row.
		var parts []string
		for ci, c := range cols {
			switch c.name {
			case "":
				parts = append(parts, " ")
			case "Severity":
				parts = append(parts, ist.Render(padRight(icon+" "+is.Severity, c.w)))
			case "Age", "Code":
				parts = append(parts, stDim.Render(cells[ci]))
			case "Variant":
				parts = append(parts, stText.Render(cells[ci]))
			case "Message":
				parts = append(parts, stText.Render(cells[ci]))
			default:
				parts = append(parts, cells[ci])
			}
		}
		lines = append(lines, truncate(strings.Join(parts, strings.Repeat(" ", sep)), innerW))
	}
	title := fmt.Sprintf("Issues · showing %d of %d", len(issues), len(m.snap.Issues))
	return filterLine + "\n" + panel(title, lines, m.width, tblH, colBorder, true)
}

func (m *Model) variantNameByID(id string) string {
	if id == "" {
		return "stream"
	}
	for _, v := range m.snap.Variants {
		if v.ID == id {
			return v.Name
		}
	}
	return id
}

func ageStr(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
	if d < time.Hour {
		return fmt.Sprintf("%dm%02ds", int(d.Minutes()), int(d.Seconds())%60)
	}
	return fmt.Sprintf("%dh%02dm", int(d.Hours()), int(d.Minutes())%60)
}
