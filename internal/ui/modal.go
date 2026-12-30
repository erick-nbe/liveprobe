package ui

import (
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"liveprobe/internal/model"
)

// viewModal renders a full-screen-ish scrollable detail panel.
func (m *Model) viewModal() string {
	mod := m.modal
	if mod == nil {
		return ""
	}
	w := m.width
	h := m.height - 1
	if h < 6 {
		h = 6
	}
	innerW := w - 4
	innerH := h - 3 // title line + borders
	maxScroll := len(mod.lines) - innerH
	if maxScroll < 0 {
		maxScroll = 0
	}
	if mod.scroll > maxScroll {
		mod.scroll = maxScroll
	}
	if mod.scroll < 0 {
		mod.scroll = 0
	}
	start := mod.scroll
	end := start + innerH
	if end > len(mod.lines) {
		end = len(mod.lines)
	}
	var lines []string
	for i := start; i < end; i++ {
		lines = append(lines, truncate(mod.lines[i], innerW))
	}
	title := mod.title
	if len(mod.lines) > innerH {
		pct := 0
		if maxScroll > 0 {
			pct = start * 100 / maxScroll
		}
		title += fmt.Sprintf("   [%d–%d / %d · %d%%]", start+1, end, len(mod.lines), pct)
	}
	box := panel(title, lines, w, h, colTeal, true)
	// Footer with scroll hints + clickable Close button.
	var parts []string
	parts = append(parts, stDim.Render("↑↓/jk")+stFaint.Render(" scroll"))
	parts = append(parts, stDim.Render("pgup/pgdn")+stFaint.Render(" page"))
	parts = append(parts, stDim.Render("g/G")+stFaint.Render(" top/bottom"))
	parts = append(parts, stDim.Render("esc/enter")+stFaint.Render(" close"))
	hint := " " + strings.Join(parts, "  ·  ")
	closeBtn := stBadgeDim.Render("Close")
	if m.hoverID == "btn:modal-close" {
		closeBtn = stBadgeTeal.Render("Close")
	}
	if m.hoverTip != "" {
		hint = " " + stInfo.Render("ℹ ") + stDim.Render(truncate(m.hoverTip, max0(w-swidth(closeBtn)-8)))
	}
	var footer string
	if swidth(hint)+swidth(closeBtn)+2 <= w {
		footer = padRight(hint+strings.Repeat(" ", w-swidth(hint)-swidth(closeBtn)-1)+closeBtn, w)
	} else {
		footer = padRight(" "+closeBtn, w)
	}
	m.hitText("btn:modal-close", "button", footer, m.height-1, "Close", "Close the details modal — key esc or enter")
	return box + "\n" + footer
}

func (m *Model) viewHelp() string {
	all := helpLines(m.width - 4)
	h := m.height - 1
	if h < 6 {
		h = 6
	}
	innerH := h - 3
	maxScroll := len(all) - innerH
	if maxScroll < 0 {
		maxScroll = 0
	}
	if m.helpScroll > maxScroll {
		m.helpScroll = maxScroll
	}
	if m.helpScroll < 0 {
		m.helpScroll = 0
	}
	end := m.helpScroll + innerH
	if end > len(all) {
		end = len(all)
	}
	lines := all[m.helpScroll:end]
	title := "Help & key bindings"
	if len(all) > innerH {
		title += fmt.Sprintf("   [%d–%d / %d]", m.helpScroll+1, end, len(all))
	}
	box := panel(title, lines, m.width, h, colTeal, true)
	hint := " " + stDim.Render("↑↓/pgup/pgdn") + stFaint.Render(" scroll  ·  ") + stDim.Render("esc/?/enter") + stFaint.Render(" close help")
	closeBtn := stBadgeDim.Render("Close")
	if m.hoverID == "btn:help-close" {
		closeBtn = stBadgeTeal.Render("Close")
	}
	if m.hoverTip != "" {
		hint = " " + stInfo.Render("ℹ ") + stDim.Render(truncate(m.hoverTip, max0(m.width-swidth(closeBtn)-8)))
	}
	footer := ""
	if swidth(hint)+swidth(closeBtn)+2 <= m.width {
		footer = padRight(hint+strings.Repeat(" ", m.width-swidth(hint)-swidth(closeBtn)-1)+closeBtn, m.width)
	} else {
		footer = padRight(" "+closeBtn, m.width)
	}
	m.hitText("btn:help-close", "button", footer, m.height-1, "Close", "Close help and glossary — key esc or ?")
	return box + "\n" + footer
}

func helpLines(width int) []string {
	sec := func(t string) string { return stAccent.Render(t) }
	k := func(key, desc string) string {
		return "  " + stTitle.Render(padRight(key, 22)) + stDim.Render(truncate(desc, max0(width-24)))
	}
	bullet := func(text string) []string {
		return wrapPlain(text, max0(width-2), "  ")
	}
	lines := []string{
		stText.Bold(true).Render("LiveProbe — HLS / LL-HLS / LHLS / DASH / LL-DASH probe") + stFaint.Render("  v1.0.0"),
		"",
		sec("Navigation"),
		k("1 … 8", "Overview · Variants · ABR · Segments · Preview · Manifest · Issues · Conformance"),
		k("tab / shift+tab", "cycle tabs"),
		k("↑↓ / j k", "move cursor / scroll"),
		k("pgup/pgdn · g/G", "page · jump to top/bottom"),
		k("enter", "open details for selected row"),
		k("esc", "close details / cancel"),
		k("i", "open contextual glossary & technical term explanations"),
		k("mouse click", "tabs, toolbar buttons, preview cells, rows (click selected row again for details)"),
		k("mouse wheel", "scroll lists, modals, help, preview pages and manifest"),
		k("hover", "show context tooltip for controls and technical terms (glossary)"),
		"",
		sec("Tab actions"),
		k("v  (Segments)", "cycle variant filter (All → each variant)"),
		k("t  (Segments)", "cycle kind filter (All/Seg/Part/Prefetch/Init)"),
		k("c  (Segments)", "clear filters"),
		k("←→ / h l  (Manifest)", "switch between master and variant playlists"),
		k("s  (Issues)", "cycle severity filter (All/Warn+Error/Errors/Info)"),
		k("f  (Conformance)", "cycle checklist filter (All / Problems warn+fail / Passing)"),
		k("g  (Preview)", "cycle grid layout (4 / 2 / 1 simultaneous previews)"),
		k("space  (Preview)", "toggle automatic frame/page slideshow"),
		k("pgup/pgdn  [ ]  (Preview)", "previous / next page of frames"),
		k("enter  (Preview)", "zoom selected frame to full terminal preview"),
		"",
		sec("Probe controls"),
		k("p", "pause/resume UI snapshot (engine keeps probing)"),
		k("e", "export JSON report to file"),
		k("n", "start a new probe (edit URL)"),
		k("q / ctrl+c", "quit"),
		"",
		sec("What is measured"),
	}
	for _, b := range []string{
		"HLS/LL-HLS/LHLS: master refresh (token updates, new variants), I-frame playlists, parts, blocking reload, preload hints, LHLS prefetch, byte ranges, encryption, PDT, DATERANGE, rendition reports, delta updates.",
		"Native payload parsers (no ffprobe/ffmpeg): MPEG-TS, fMP4/CMAF, WebM/Matroska (VP8/VP9/Opus), ADTS/AAC, MP3, AC-3, WebVTT, TTML.",
		"Bitstream extraction: H.264/HEVC SPS (codec, profile, level, resolution, fps, bit depth, chroma, HDR), AAC AudioSpecificConfig.",
		"Per-sample NAL analysis: IDR/IRAP/CRA keyframes, B/P/I slices, GOP/keyframe intervals, DTS/PTS, composition offsets.",
		"Progressive downloads: live chunk arrival graph, bytes/samples observed while streaming, TTFB, throughput, HTTP/edge metadata.",
		"Checks: TS sync/continuity/PCR, container validity, decode timeline gaps/overlaps, keyframe-at-start, declared vs measured codec/res/fps.",
		"Encryption: AES-128/256-CBC/CTR, HLS SAMPLE-AES (MPEG-TS and fMP4/CENC) and ClearKey/CENC cenc/cens/cbc1/cbcs are decrypted for analysis with keys; non-identity DRM is flagged, not decrypted.",
		"DASH/ABR/preview: SegmentTemplate/Timeline/List/Base (sidx/WebM Cues), ContentSteering, expanded MPD Patch XPath, lazy xlink, EventStream/emsg, UTCTiming, availability, multi-period; ABR ladder validation; terminal preview of DASH thumbnails/tile sprites and HLS image segments.",
		"HLS Content Steering: EXT-X-CONTENT-STEERING/SERVER-URI (HTTP or data:), PATHWAY-ID filtering, PATHWAY-CLONES (HOST/PARAMS/PER-VARIANT-URIS/PER-RENDITION-URIS), TTL/RELOAD-URI refresh, _HLS_pathway/_HLS_throughput query params, 410/429 handling and 2-minute pathway penalization failover.",
	} {
		lines = append(lines, bullet("• "+b)...)
	}
	lines = append(lines, "", sec("Legend"),
		"  "+stGood.Render("●")+stDim.Render(" valid / streaming valid   ")+stErr.Render("✗")+stDim.Render(" invalid/failed   ")+stWarn.Render("◐")+stDim.Render(" in progress")+"   "+stInfo.Render("◆")+stDim.Render(" info"),
		"  "+stGood.Render("✓")+stDim.Render(" detected/passed   ")+stWarn.Render("!")+stDim.Render(" warning   ")+stFaint.Render("·")+stDim.Render(" absent/not detected   ")+stWarn.Render("▲")+stDim.Render(" issue"),
		"  "+stDim.Render("Segments: K/B = keyframes/B-frames; ≈ marks chunked/progressive transfers."),
	)
	return lines
}

func rule(width int, label string) string {
	label = " " + stLabel.Render(label) + " "
	l := swidth(label)
	if width <= l+2 {
		return stFaint.Render(strings.Repeat("─", max0(width)))
	}
	side := (width - l) / 2
	return stFaint.Render(strings.Repeat("─", side)) + label + stFaint.Render(strings.Repeat("─", width-l-side))
}

func kvLine(width int, key, val string, kvColor lipgloss.Style) string {
	keyW := 20
	if width < 76 {
		keyW = 16
	}
	return stDim.Render(padRight(key, keyW)) + kvColor.Render(val)
}

func wrapPlain(s string, width int, prefix string) []string {
	if width < 10 {
		return strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	}
	pad := strings.Repeat(" ", swidth(prefix))
	var out []string
	paras := strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	for pi, para := range paras {
		if para == "" {
			if len(paras) > 1 && pi > 0 && pi < len(paras)-1 {
				out = append(out, pad)
			}
			continue
		}
		r := []rune(para)
		for len(r) > 0 {
			avail := width
			if len(out) == 0 {
				avail -= swidth(prefix)
			}
			if avail < 10 {
				avail = 10
			}
			n := avail
			if n > len(r) {
				n = len(r)
			}
			chunk := string(r[:n])
			if len(out) == 0 {
				out = append(out, prefix+chunk)
			} else {
				out = append(out, pad+chunk)
			}
			r = r[n:]
		}
	}
	if len(out) == 0 {
		out = []string{prefix}
	}
	return out
}

func (m *Model) buildVariantModal(i int) *modalState {
	if i < 0 || i >= len(m.snap.Variants) {
		return nil
	}
	v := m.snap.Variants[i]
	width := m.width - 4
	ms := &modalState{title: "Variant · " + v.Name}
	add := func(lines ...string) { ms.lines = append(ms.lines, lines...) }
	add("")
	add(kvLine(width, "Variant ID", v.ID, stText) + stFaint.Render("   kind ") + stText.Render(v.Kind) + stFaint.Render("   protocol ") + stText.Render(v.Protocol))
	add(kvLine(width, "Status", v.Status, statusColor(v.Status)) + stFaint.Render("   message: ") + stText.Render(defaultStr(v.Message, "—")))
	add(kvLine(width, "Live / target", fmt.Sprintf("%v · %d segments per variant", v.Live, v.Target), stText))
	ms.lines = append(ms.lines, wrapPlainWithKey(width, "Playlist URL", defaultStr(v.PlaylistURL, "—"), stInfo)...)
	ms.lines = append(ms.lines, wrapPlainWithKey(width, "Media base URL", v.URL, stFaint)...)
	add("")
	add(rule(width, "DECLARED"))
	d := v.Declared
	add(kvLine(width, "Codecs", defaultStr(d.Codecs, "—"), stText))
	add(kvLine(width, "Resolution / FPS", joinNonEmpty([]string{fmtRes(d.Width, d.Height), defaultStr(fmtFPS(d.FrameRate), "—")}, " · "), stText))
	add(kvLine(width, "Bandwidth", joinNonEmpty([]string{fmtMbps(d.Bandwidth), func() string {
		if d.AvgBandwidth > 0 {
			return fmtMbps(d.AvgBandwidth) + " avg"
		}
		return ""
	}()}, " · ")+func() string {
		if d.Bandwidth == 0 && d.AvgBandwidth == 0 {
			return "—"
		}
		return ""
	}(), stText))
	add(kvLine(width, "Mime / language", defaultStr(joinNonEmpty([]string{d.Mime, d.Lang}, " · "), "—"), stText))
	add(kvLine(width, "Group / role", defaultStr(joinNonEmpty([]string{d.Group, d.Role}, " · "), "—"), stText))
	if d.PeriodID != "" || d.AdaptationSetID != "" {
		add(kvLine(width, "Period / AS", defaultStr(joinNonEmpty([]string{d.PeriodID, d.AdaptationSetID}, " · "), "—"), stText))
	}
	if d.Template != "" {
		add(kvLine(width, "Segment template", d.Template, stText))
	}
	if d.InitURL != "" {
		ms.lines = append(ms.lines, wrapPlainWithKey(width, "Init URL", d.InitURL, stFaint)...)
	}
	if d.DRM != "" {
		add(kvLine(width, "DRM", d.DRM, stWarn))
	}
	if d.AvailabilityOff != 0 || !d.AvailabilityCmp {
		add(kvLine(width, "Avail offset / complete", fmt.Sprintf("%.3fs (INF=%v) · complete=%v", d.AvailabilityOff, d.AvailabilityOff < 0, d.AvailabilityCmp), stText))
	}
	add("")
	add(rule(width, "MEASURED"))
	add(kvLine(width, "Video", defaultStr(v.VideoCodec, "—"), stText))
	add(kvLine(width, "Audio", defaultStr(v.AudioCodec, "—"), stText))
	pic := []string{fmtRes(v.Width, v.Height), fmtFPS(v.FPS), v.HDR, v.Container}
	if v.BitDepth > 0 {
		pic = append(pic, fmt.Sprintf("%d-bit", v.BitDepth))
	}
	add(kvLine(width, "Picture", defaultStr(joinNonEmpty(pic, " · "), "—"), stText))
	add(kvLine(width, "Frames / keyframes / B", fmt.Sprintf("%d / %d / %d  (B-frames present: %v, last segment keyframe-first: %v)", v.Frames, v.Keyframes, v.BFrames, v.HasBFrames, v.KeyframeFirst), stText))
	add(kvLine(width, "Media duration (last)", fmtDur(v.MediaDuration), stText) + stFaint.Render("   latency est. ") + stText.Render(fmtMs(v.LatencyMs)))
	add("")
	add(rule(width, "ACTIVITY"))
	add(kvLine(width, "Tasks", fmt.Sprintf("scheduled %d · completed %d · valid %d · failed %d · active %d", v.Scheduled, v.Completed, v.Valid, v.Failed, v.Active), stText))
	add(kvLine(width, "Segments / parts / prefetch", fmt.Sprintf("%d / %d / %d", v.Completed-v.Parts-v.Prefetches, v.Parts, v.Prefetches), stText))
	add(kvLine(width, "Bytes / avg TTFB", fmt.Sprintf("%s · %s", formatBytes(v.Bytes), fmtMs(v.AvgTTFBMs))+"   avg speed "+fmtBps(v.AvgSpeedBps), stText))
	if v.Encrypted || v.Encryption != "" {
		add(kvLine(width, "Encryption", defaultStr(v.Encryption, "encrypted"), stWarn))
	}
	// Playlist summary + features.
	if v.Playlist != nil {
		add("")
		pl := v.Playlist
		add(rule(width, "PLAYLIST · "+manifestLabel(pl)))
		if pl.Title != "" {
			add(kvLine(width, "Title", pl.Title, stText))
		}
		ms.lines = append(ms.lines, wrapPlainWithKey(width, "URL", pl.URL, stInfo)...)
		for _, sec := range pl.Sections {
			add("")
			add(stAccent.Render(sec.Title))
			for _, row := range sec.Rows {
				add(kvLine(width, row.Key, row.Value, stText))
			}
		}
	}
	// Issues for variant.
	var vIssues []model.Issue
	for _, is := range m.snap.Issues {
		if is.VariantID == v.ID {
			vIssues = append(vIssues, is)
		}
	}
	if len(vIssues) > 0 {
		add("")
		add(rule(width, fmt.Sprintf("ISSUES (%d)", len(vIssues))))
		for _, is := range vIssues {
			icon, ist := sevIcon(is.Severity)
			add(ist.Render(icon+" "+strings.ToUpper(is.Severity)) + " " + stDim.Render(is.Code) + "  " + stText.Render(is.Message))
		}
	}
	return ms
}

func wrapPlainWithKey(width int, key, val string, valStyle lipgloss.Style) []string {
	keyW := 20
	if width < 76 {
		keyW = 16
	}
	avail := width - keyW
	if avail < 12 {
		avail = 12
	}
	r := []rune(val)
	var out []string
	first := true
	for len(r) > 0 {
		n := avail
		if n > len(r) {
			n = len(r)
		}
		chunk := string(r[:n])
		if first {
			out = append(out, stDim.Render(padRight(key, keyW))+valStyle.Render(chunk))
			first = false
		} else {
			out = append(out, strings.Repeat(" ", keyW)+valStyle.Render(chunk))
		}
		r = r[n:]
	}
	if len(out) == 0 {
		out = []string{stDim.Render(padRight(key, keyW)) + stFaint.Render("—")}
	}
	return out
}

func statusColor(status string) lipgloss.Style {
	switch status {
	case "live", "running", "done", "complete":
		return stGood
	case "error":
		return stErr
	case "loading", "starting":
		return stInfo
	case "skipped":
		return stFaint
	}
	return stWarn
}

func (m *Model) buildSegmentModal(row segRow) *modalState {
	width := m.width - 4
	if row.active != nil {
		return m.buildActiveModal(row.active, width)
	}
	r := row.res
	if r == nil {
		return nil
	}
	seq := seqHead(r.Kind, r.Sequence, r.PartIndex)
	if r.IsHint {
		seq += " (preload hint)"
	}
	title := fmt.Sprintf("%s %s · %s", strings.ToUpper(r.Kind), seq, r.VariantName)
	ms := &modalState{title: title}
	add := func(lines ...string) { ms.lines = append(ms.lines, lines...) }
	add("")
	status := stGood.Render("● VALID")
	if !r.Valid {
		if r.Error != "" {
			status = stErr.Render("✗ FAILED")
		} else {
			status = stErr.Render("✗ INVALID")
		}
	}
	line := " " + status + stFaint.Render("  ·  ") + stText.Render(defaultStr(r.Container, "unknown container")) + stFaint.Render("  ·  ") + stText.Render(defaultStr(r.Mime, "—"))
	if r.Error != "" {
		line += stFaint.Render("  ·  ") + stErr.Render(r.Error)
	}
	add(line)
	add(kvLine(width, "Variant", fmt.Sprintf("%s  (%s)", r.VariantName, r.VariantID), stText))
	add(kvLine(width, "Task", fmt.Sprintf("id %s · kind %s · seq %d · part %d · order %.4f", r.ID, r.Kind, r.Sequence, r.PartIndex, r.Order), stDim))
	add(kvLine(width, "Started / completed", fmt.Sprintf("%s → %s (%.1f ms)", r.StartedAt.Format("15:04:05.000"), r.CompletedAt.Format("15:04:05.000"), r.DurationMs), stText))
	lat := ""
	if r.LiveLatencyMs > 0 {
		lat = stFaint.Render("   live latency ") + stViolet.Render(fmt.Sprintf("~%.0f ms", r.LiveLatencyMs))
	}
	add(kvLine(width, "Transfer", fmt.Sprintf("%s in %.1f ms (%.1f ms TTFB) · %s · %d read ops", formatBytes(r.Bytes), r.DurationMs, r.TTFBMs, fmtBps(r.SpeedBps), r.ReadOps), stText) + lat)
	cl := "unknown"
	if r.ContentLength >= 0 {
		cl = formatBytes(r.ContentLength)
	}
	te := defaultStr(r.TransferEncoding, "h2/stream")
	add(kvLine(width, "HTTP", fmt.Sprintf("%d %s · declared length %s · transfer %s · streaming=%v", r.HTTPStatus, defaultStr(r.ContentType, "—"), cl, te, r.Streaming), stText))
	add(kvLine(width, "Cache / edge", fmt.Sprintf("%s · server %s · ranges %s · content-encoding %s", defaultStr(r.CacheStatus, "—"), defaultStr(r.Server, "—"), defaultStr(r.AcceptRanges, "—"), defaultStr(r.ContentEncoding, "identity")), stDim))
	if r.Encryption != "" {
		add(kvLine(width, "Encryption", defaultStr(r.Encryption, "—")+"  key "+defaultStr(r.KeyURI, "—"), stWarn))
	}
	if r.IsHint {
		add(kvLine(width, "Hint", "resource fetched from EXT-X-PRELOAD-HINT before appearing as a playlist part", stInfo))
	}
	ms.lines = append(ms.lines, wrapPlainWithKey(width, "URL", r.URL, stInfo)...)
	if r.FinalURL != "" && r.FinalURL != r.URL {
		ms.lines = append(ms.lines, wrapPlainWithKey(width, "Final URL", r.FinalURL, stFaint)...)
	}
	if r.Range != "" {
		add(kvLine(width, "Range", r.Range, stDim))
	}
	if !r.ProgramDateTime.IsZero() {
		add(kvLine(width, "Program-Date-Time", r.ProgramDateTime.Format("2006-01-02 15:04:05.000 MST"), stDim))
	}
	add("")
	add(rule(width, "FORMAT & TIMING"))
	add(kvLine(width, "Container / brand", fmt.Sprintf("%s · brand %s · boxes %d", defaultStr(r.Container, "—"), defaultStr(r.Brand, "—"), r.BoxCount), stText))
	add(kvLine(width, "Top-level boxes", defaultStr(r.TopBoxes, "—"), stDim))
	if r.DeclaredDuration > 0 || r.MediaDuration > 0 {
		add(kvLine(width, "Duration", fmt.Sprintf("declared %s · measured %s", fmtDur(r.DeclaredDuration), fmtDur(r.MediaDuration)), stText))
	}
	if r.FPS > 0 || r.FPSMethod != "" {
		add(kvLine(width, "Frame rate", fmt.Sprintf("%.3f fps  (method: %s)", r.FPS, defaultStr(r.FPSMethod, "—")), stText))
	}
	if r.VideoSamples > 0 || r.AudioSamples > 0 || r.SubtitleSamples > 0 {
		add(kvLine(width, "Samples", fmt.Sprintf("video %d · audio %d · subtitle %d · total %d", r.VideoSamples, r.AudioSamples, r.SubtitleSamples, r.SampleCount), stText))
		bf := "no"
		if r.HasBFrames {
			bf = "yes"
		}
		kf := "no"
		if r.KeyframeFirst {
			kf = "yes"
		}
		add(kvLine(width, "Video picture types", fmt.Sprintf("keyframes %d (IDR %d, CRA %d) · I %d · P %d · B %d · B-frames: %s · first frame keyframe: %s", r.Keyframes, r.IDRFrames, r.CRAFrames, r.IFrames, r.PFrames, r.BFrames, bf, kf), stText))
		if r.KFIntervalMax > 0 || r.KFIntervalAvg > 0 {
			add(kvLine(width, "Keyframe interval", fmt.Sprintf("max %.3fs · avg %.3fs", r.KFIntervalMax, r.KFIntervalAvg), stText))
		}
		add(kvLine(width, "Timeline (s)", fmt.Sprintf("DTS %.4f → %.4f · PTS %.4f → %.4f · decode span %.4f → %.4f", r.DTSStart, r.DTSEnd, r.PTSStart, r.PTSEnd, r.TimelineStart, r.TimelineEnd), stDim))
	}
	// Tracks.
	if len(r.Tracks) > 0 {
		add("")
		add(rule(width, fmt.Sprintf("TRACKS (%d)", len(r.Tracks))))
		for _, t := range r.Tracks {
			ms.lines = append(ms.lines, trackDetailLines(t, width)...)
		}
	}
	// Container specifics.
	var spec []string
	if r.TSPackets > 0 || r.Container == "MPEG-TS" {
		spec = append(spec, fmt.Sprintf("TS packets %d · PAT %v · PMT %v · continuity errors %d · sync loss %d bytes", r.TSPackets, r.PATSeen, r.PMTSeen, r.ContinuityErrors, r.SyncLossBytes))
		spec = append(spec, fmt.Sprintf("PCR count %d · PES count %d · ADTS frames %d · ADTS errors %d · SCTE-35 %d · CC embedded %v", r.PCRCount, r.PESCount, r.ADTSFrames, r.ADTSErrors, r.SCTEEvents, r.CCDetected))
	}
	if r.Moofs > 0 || r.Fragments > 0 || r.Container == "fMP4" {
		spec = append(spec, fmt.Sprintf("moof %d · fragments %d · trun %d · sidx %d · emsg %d · prft %d (age %.0f ms)", r.Moofs, r.Fragments, r.Truns, r.SidxCount, r.EmsgCount, r.PRFTCount, r.PRFTAgeMs))
	}
	if r.ADTSFrames > 0 && r.TSPackets == 0 {
		spec = append(spec, fmt.Sprintf("ADTS frames %d · errors %d", r.ADTSFrames, r.ADTSErrors))
	}
	if r.AudioFrameErrors > 0 {
		spec = append(spec, fmt.Sprintf("audio frame sync errors %d", r.AudioFrameErrors))
	}
	if len(spec) > 0 {
		add("")
		add(rule(width, "CONTAINER / ELEMENTARY DETAILS"))
		for _, s := range spec {
			add("  " + stText.Render(s))
		}
	}
	// Chunk arrival graph.
	if len(r.ChunkEvents) > 0 {
		add("")
		add(rule(width, fmt.Sprintf("CHUNK ARRIVAL · %d events", len(r.ChunkEvents))))
		add(chunkSummaryLine(r.ChunkEvents, width))
		graph := chunkArrivalGraph(r.ChunkEvents, width-2, 5)
		for _, gl := range graph {
			add("  " + gl)
		}
		add("  " + stFaint.Render(truncate(fmt.Sprintf("events: %s", chunkEventsInline(r.ChunkEvents, width-10)), width-2)))
	}
	// Frames table.
	if len(r.Frames) > 0 {
		add("")
		add(rule(width, fmt.Sprintf("PICTURE / SAMPLE TABLE · showing %d", len(r.Frames))))
		add(frameTable(r, width, 80)...)
	}
	if len(r.Warnings) > 0 {
		add("")
		add(rule(width, "WARNINGS"))
		for _, w := range r.Warnings {
			for _, l := range wrapPlain(w, width-2, "  ") {
				add(stWarn.Render("▲ ") + stText.Render(strings.TrimPrefix(l, "  ")))
			}
		}
	}
	if len(r.Notes) > 0 {
		add("")
		add(rule(width, "NOTES"))
		for _, n := range r.Notes {
			add("  " + stDim.Render(truncate(n, width-2)))
		}
	}
	return ms
}

func (m *Model) buildActiveModal(a *model.ActiveDownload, width int) *modalState {
	title := fmt.Sprintf("Downloading · %s %s", strings.ToUpper(a.Kind), seqHead(a.Kind, a.Sequence, a.PartIndex))
	ms := &modalState{title: title}
	add := func(lines ...string) { ms.lines = append(ms.lines, lines...) }
	add("")
	add(" " + stWarn.Bold(true).Render(spinnerFrame(m.spinner)+" IN PROGRESS") + stFaint.Render("  ·  live analysis updates while bytes arrive"))
	add(kvLine(width, "Variant", a.VariantName+"  ("+a.VariantID+")", stText))
	add(kvLine(width, "Started", fmt.Sprintf("%s · elapsed %.0f ms", a.StartedAt.Format("15:04:05.000"), a.ElapsedMs), stText))
	add(kvLine(width, "Transfer", fmt.Sprintf("%s received · %s · TTFB %s · streaming=%v", formatBytes(a.Bytes), fmtBps(a.SpeedBps), fmtMs(a.TTFBMs), a.Streaming), stText))
	add(kvLine(width, "Live analysis so far", fmt.Sprintf("samples %d · keyframes %d · B-frames %d", a.Samples, a.Keyframes, a.BFrames), stText))
	ms.lines = append(ms.lines, wrapPlainWithKey(width, "URL", a.URL, stInfo)...)
	if a.Range != "" {
		add(kvLine(width, "Range", a.Range, stDim))
	}
	if len(a.ChunkEvents) > 0 {
		add("")
		add(rule(width, fmt.Sprintf("CHUNK ARRIVAL · %d events so far", len(a.ChunkEvents))))
		add(chunkSummaryLine(a.ChunkEvents, width))
		for _, gl := range chunkArrivalGraph(a.ChunkEvents, width-2, 5) {
			add("  " + gl)
		}
		add("  " + stFaint.Render(truncate("events: "+chunkEventsInline(a.ChunkEvents, width-10), width-2)))
	}
	add("")
	add(" " + stDim.Render("Close the modal (esc) and wait for completion to see the full technical analysis."))
	return ms
}

func trackDetailLines(t model.Track, width int) []string {
	kind := stInfo
	switch t.Kind {
	case "video":
		kind = stAccent
	case "audio":
		kind = stViolet
	case "subtitle":
		kind = stWarn
	}
	head := " " + kind.Render(strings.ToUpper(t.Kind)) + "  " + stText.Bold(true).Render(defaultStr(t.Display(), t.Codec))
	if t.Profile != "" || t.Level != "" {
		head += stFaint.Render("  profile ") + stText.Render(defaultStr(t.Profile, "—")) + stFaint.Render(" level ") + stText.Render(defaultStr(t.Level, "—"))
	}
	out := []string{head}
	det := []string{}
	if t.Family != "" {
		det = append(det, "family "+t.Family)
	}
	if t.Codec != "" {
		det = append(det, "codec "+t.Codec)
	}
	if t.Width > 0 {
		det = append(det, fmt.Sprintf("picture %dx%d", t.Width, t.Height))
	}
	if t.FPS > 0 {
		det = append(det, fmt.Sprintf("fps %.3f", t.FPS))
	}
	if t.BitDepth > 0 {
		det = append(det, fmt.Sprintf("%d-bit %s", t.BitDepth, t.Chroma))
	}
	if t.SampleRate > 0 {
		det = append(det, fmt.Sprintf("%d Hz × %d ch", t.SampleRate, t.Channels))
	}
	if t.BitrateKbps > 0 {
		det = append(det, fmt.Sprintf("%d kbps", t.BitrateKbps))
	}
	if t.HDR != "" {
		det = append(det, t.HDR)
	}
	if len(det) > 0 {
		out = append(out, "    "+stDim.Render(truncate(strings.Join(det, " · "), width-4)))
	}
	det = nil
	if t.Timescale > 0 {
		det = append(det, fmt.Sprintf("timescale %d", t.Timescale))
	}
	if t.TrackID > 0 {
		det = append(det, fmt.Sprintf("track_id %d", t.TrackID))
	}
	if t.PID > 0 {
		det = append(det, fmt.Sprintf("PID %d", t.PID))
	}
	if t.StreamType > 0 {
		det = append(det, fmt.Sprintf("stream_type 0x%02x", t.StreamType))
	}
	if t.Lang != "" {
		det = append(det, "lang "+t.Lang)
	}
	if t.Encrypted {
		det = append(det, fmt.Sprintf("encrypted %s %s", t.EncScheme, t.EncOriginal))
	}
	if t.RawConfig != "" {
		det = append(det, t.RawConfig)
	}
	if t.ColorPrim != "" || t.Transfer != "" || t.Matrix != "" {
		det = append(det, fmt.Sprintf("color %s/%s/%s", defaultStr(t.ColorPrim, "?"), defaultStr(t.Transfer, "?"), defaultStr(t.Matrix, "?")))
	}
	if len(det) > 0 {
		out = append(out, "    "+stFaint.Render(truncate(strings.Join(det, " · "), width-4)))
	}
	return out
}

// Chunk arrival rendering -----------------------------------------------------------

func chunkSummaryLine(events []model.ChunkEvent, width int) string {
	if len(events) == 0 {
		return ""
	}
	last := events[len(events)-1]
	first := events[0]
	firstMs := first.AtMs - int64(float64(first.Bytes)/math.Max(1, 1))
	_ = firstMs
	avgRate := 0.0
	span := float64(last.AtMs-first.AtMs) / 1000.0
	if span > 0 {
		avgRate = float64(last.Cumulative-first.Cumulative) / span
	}
	msg := fmt.Sprintf("first data at %d ms · last event at %d ms · %s total · avg %s", first.AtMs, last.AtMs, formatBytes(last.Cumulative), fmtBps(avgRate))
	return "  " + stDim.Render(truncate(msg, width-2))
}

// chunkArrivalGraph renders cumulative bytes over time in a small block grid
// (width columns × height rows), similar to a terminal area chart.
func chunkArrivalGraph(events []model.ChunkEvent, width, height int) []string {
	if len(events) == 0 || width < 8 || height < 2 {
		return nil
	}
	if width > 120 {
		width = 120
	}
	last := events[len(events)-1]
	total := float64(last.Cumulative)
	if total <= 0 {
		return nil
	}
	maxMs := float64(last.AtMs)
	if maxMs <= 0 {
		maxMs = 1
	}
	// For each column, compute cumulative bytes at that time bucket.
	cols := make([]float64, width)
	ei := 0
	cur := 0.0
	for x := 0; x < width; x++ {
		t := (float64(x+1) / float64(width)) * maxMs
		for ei < len(events) && float64(events[ei].AtMs) <= t {
			cur = float64(events[ei].Cumulative)
			ei++
		}
		cols[x] = cur
	}
	blocks := []rune(" ▁▂▃▄▅▆▇█")
	rows := make([]string, height)
	for r := 0; r < height; r++ {
		rowLevel := height - 1 - r
		var b strings.Builder
		for _, v := range cols {
			// height in sub-levels using vertical 8ths: each row is 1/height of total.
			frac := (v / total) * float64(height)
			level := frac - float64(rowLevel)
			if level <= 0 {
				b.WriteByte(' ')
			} else if level >= 1 {
				b.WriteRune('█')
			} else {
				idx := int(math.Round(level * 8))
				if idx < 1 {
					idx = 1
				}
				if idx > 8 {
					idx = 8
				}
				b.WriteRune(blocks[idx])
			}
		}
		rows[r] = b.String()
	}
	// Overlay axis labels on the left margin: 100% top, 50% middle, 0% bottom.
	style := lipgloss.NewStyle().Foreground(lipgloss.Color(colTeal))
	dim := lipgloss.NewStyle().Foreground(lipgloss.Color(colFaint))
	out := make([]string, height)
	for r := 0; r < height; r++ {
		label := "    "
		if r == 0 {
			label = "100%"
		} else if r == height/2 {
			label = " 50%"
		} else if r == height-1 {
			label = "  0%"
		}
		out[r] = dim.Render(label) + " " + style.Render(rows[r])
	}
	return out
}

func chunkEventsInline(events []model.ChunkEvent, maxWidth int) string {
	if len(events) == 0 {
		return ""
	}
	// Downsample to at most 14 events.
	step := 1
	if len(events) > 14 {
		step = len(events) / 14
	}
	var parts []string
	for i := 0; i < len(events); i += step {
		e := events[i]
		parts = append(parts, fmt.Sprintf("%dms:%s(s%d)", e.AtMs, formatBytes(int64(e.Bytes)), e.Samples))
	}
	last := events[len(events)-1]
	if (len(events)-1)%step != 0 {
		parts = append(parts, fmt.Sprintf("%dms:%s(s%d)", last.AtMs, formatBytes(int64(last.Bytes)), last.Samples))
	}
	s := strings.Join(parts, " → ")
	r := []rune(s)
	if len(r) > maxWidth && maxWidth > 8 {
		s = string(r[:maxWidth-1]) + "…"
	}
	return s
}

// Frame table -----------------------------------------------------------------------
func frameTable(r *model.SegmentResult, width, maxRows int) []string {
	if len(r.Frames) == 0 {
		return nil
	}
	ts := 90000.0
	if r.VideoSamples > 0 && r.DTSStart > 0 && len(r.Frames) > 0 {
		// derive timescale from first frame duration if plausible
	}
	for _, t := range r.Tracks {
		if t.Kind == "video" && t.Timescale > 0 {
			ts = float64(t.Timescale)
			break
		}
	}
	out := []string{}
	hdr := "  " + stKey.Render(fmt.Sprintf("%-6s %-4s %-2s %-2s %-9s %-7s %-13s %-13s %s", "#", "type", "K", "B", "size", "dur", "DTS(s)", "PTS(s)", "NAL"))
	out = append(out, hdr)
	lines := len(r.Frames)
	show := lines
	if show > maxRows {
		show = maxRows
	}
	// Choose subset: first half + keyframes + last few.
	indices := make([]int, 0, show)
	if lines <= show {
		for i := 0; i < lines; i++ {
			indices = append(indices, i)
		}
	} else {
		half := show / 2
		for i := 0; i < half; i++ {
			indices = append(indices, i)
		}
		// keyframes in the middle
		for i := half; i < lines-show/4 && len(indices) < show-8; i++ {
			if r.Frames[i].Keyframe {
				indices = append(indices, i)
			}
		}
		for i := lines - 8; i < lines; i++ {
			indices = append(indices, i)
		}
		sort.Ints(indices)
		// dedupe
		var uniq []int
		for _, idx := range indices {
			if len(uniq) == 0 || uniq[len(uniq)-1] != idx {
				uniq = append(uniq, idx)
			}
		}
		indices = uniq
	}
	prev := -1
	for _, i := range indices {
		if i < 0 || i >= len(r.Frames) {
			continue
		}
		if prev >= 0 && i > prev+1 {
			out = append(out, "  "+stFaint.Render(fmt.Sprintf("… %d frames omitted …", i-prev-1)))
		}
		prev = i
		f := r.Frames[i]
		nal := f.NALSummary
		typ := f.SliceType
		if typ == "" && f.Keyframe {
			typ = "I"
		}
		mark := ""
		if f.Keyframe {
			mark = "◆"
		}
		line := fmt.Sprintf("  %-6d %-4s %-2s %-2s %-9s %-7d %-13.4f %-13.4f %s", f.Index, defaultStr(typ, "?"), boolMark(f.Keyframe), boolMark(f.BFrames), formatBytes(int64(f.Size)), f.Duration, float64(f.DTS)/ts, float64(f.PTS)/ts, nal)
		if f.Keyframe {
			line = fmt.Sprintf("  %-6d %-4s %-2s %-2s %-9s %-7d %-13.4f %-13.4f %s", f.Index, defaultStr(typ, "?"), mark, boolMark(f.BFrames), formatBytes(int64(f.Size)), f.Duration, float64(f.DTS)/ts, float64(f.PTS)/ts, nal)
			line = stGood.Render(line)
		} else {
			line = stText.Render(line)
		}
		// use full frame index from stored list if present
		out = append(out, truncate(line, width))
	}
	if len(r.Frames) < r.VideoSamples {
		out = append(out, "  "+stFaint.Render(fmt.Sprintf("(stored first %d of %d video samples)", len(r.Frames), r.VideoSamples)))
	}
	return out
}

func boolMark(b bool) string {
	if b {
		return "●"
	}
	return "·"
}

func (m *Model) buildManifestModal(idx int) *modalState {
	mfs := m.snap.Manifests
	if idx < 0 || idx >= len(mfs) {
		return nil
	}
	mf := mfs[idx]
	width := m.width - 4
	ms := &modalState{title: fmt.Sprintf("Manifest [%d/%d] · %s", idx+1, len(mfs), manifestLabel(mf))}
	add := func(lines ...string) { ms.lines = append(ms.lines, lines...) }
	add("")
	add(" " + badge(map[bool]string{true: "LIVE", false: "VOD"}[mf.Live], map[bool]lipgloss.Style{true: stBadgeRed, false: stBadgeBlue}[mf.Live]) + stFaint.Render(fmt.Sprintf("  %s · %d bytes · HTTP %d · fetch %.1f ms · refresh #%d", defaultStr(mf.Kind, "—"), mf.Size, mf.HTTPStatus, mf.FetchMs, mf.RefreshNum)))
	ms.lines = append(ms.lines, wrapPlainWithKey(width, "URL", mf.URL, stInfo)...)
	if mf.ETag != "" {
		add(kvLine(width, "ETag", mf.ETag, stDim))
	}
	add("")
	for _, sec := range mf.Sections {
		add(rule(width, strings.ToUpper(sec.Title)))
		for _, row := range sec.Rows {
			// Wrap long values.
			keyW := 22
			if width < 76 {
				keyW = 18
			}
			if swidth(row.Value) <= width-keyW-1 {
				add(stDim.Render(padRight(row.Key, keyW)) + " " + stText.Render(row.Value))
			} else {
				ms.lines = append(ms.lines, wrapPlainWithKey(width, row.Key, row.Value, stText)...)
			}
		}
		add("")
	}
	if len(mf.Features) > 0 {
		add(rule(width, "FEATURES"))
		for _, f := range mf.Features {
			icon, ist := featureIcon(f.Status)
			line := ist.Render(icon) + " " + stText.Render(padRight(f.Name, 22)) + " " + stDim.Render(f.Detail)
			add(line)
		}
		add("")
	}
	add(rule(width, fmt.Sprintf("RAW MANIFEST · %d bytes", len(mf.Raw))))
	raw := strings.Split(strings.ReplaceAll(mf.Raw, "\r\n", "\n"), "\n")
	for _, l := range raw {
		if swidth(l) <= width {
			add(stDim.Render(l))
		} else {
			r := []rune(l)
			for len(r) > 0 {
				n := width
				if n > len(r) {
					n = len(r)
				}
				add(stDim.Render(string(r[:n])))
				r = r[n:]
			}
		}
	}
	return ms
}

func (m *Model) buildIssueModal(is model.Issue) *modalState {
	width := m.width - 4
	ms := &modalState{title: "Issue · " + is.Code}
	add := func(lines ...string) { ms.lines = append(ms.lines, lines...) }
	icon, ist := sevIcon(is.Severity)
	add("")
	add(" " + ist.Render(icon+" "+strings.ToUpper(is.Severity)) + stFaint.Render("  ·  ") + stTitle.Render(is.Code))
	add("")
	add(kvLine(width, "Time", is.Time.Format("2006-01-02 15:04:05.000 MST"), stText))
	add(kvLine(width, "Variant", m.variantNameByID(is.VariantID)+"  ("+defaultStr(is.VariantID, "stream-level")+")", stText))
	add("")
	add(rule(width, "MESSAGE"))
	for _, l := range wrapPlain(is.Message, width, "") {
		add("  " + stText.Render(l))
	}
	add("")
	add(rule(width, "CONTEXT"))
	expl := issueExplanation(is.Code)
	if expl != "" {
		for _, l := range wrapPlain(expl, width, "") {
			add("  " + stDim.Render(l))
		}
	}
	return ms
}

func issueExplanation(code string) string {
	switch code {
	case "codec-mismatch":
		return "The manifest CODECS/Representation@codecs string does not match the codec parameters measured in the bitstream. Players may reject the stream or choose the wrong decoder when the declared profile/level/object type differs."
	case "resolution-mismatch":
		return "Declared resolution differs from the coded picture size extracted from the SPS or init section. Check manifest generation and transcoding ladder metadata."
	case "fps-mismatch":
		return "Declared frame rate differs (>12%) from the frame rate measured from sample durations / timestamps. This can cause ABR switching heuristics and player timing assumptions to misbehave."
	case "duration-mismatch":
		return "The playlist EXTINF duration differs from the measured media duration (tolerance max(0.35s, 12%)). Can cause drift, buffering, or timeline gaps on players that trust EXTINF."
	case "timeline-gap", "timeline-overlap":
		return "Decode timestamps between consecutive segments are not contiguous beyond the tolerance. A gap or overlap can cause stalls, repeated frames, or A/V desync."
	case "keyframe-start":
		return "A full segment did not begin with a random-access picture (IDR/IRAP). Players relying on segments being independently decodable may show artefacts when switching or seeking."
	case "part-independent":
		return "A partial segment declared INDEPENDENT=YES does not start with a keyframe. LL-HLS players use INDEPENDENT parts as switch points."
	case "invalid-media", "fetch-failed":
		return "The downloaded resource failed HTTP or payload validation. See the Segments tab for the full technical detail of this task."
	case "init-failed":
		return "The initialization segment (moov / EXT-X-MAP / DASH Initialization) could not be fetched or parsed. Media fragments cannot be fully interpreted without it."
	case "llhls-holdback", "hls-holdback":
		return "Hold-back recommendations from RFC 8216bis / Apple LL-HLS authoring: HOLD-BACK should be at least 2-3x target duration and PART-HOLD-BACK at least 2-3x PART-TARGET; lower values increase rebuffer risk."
	case "llhls-partinf":
		return "LL-HLS requires EXT-X-PART-INF with PART-TARGET when partial segments are present."
	}
	return ""
}

// Silence unused-import guards for helpers kept for extension.
