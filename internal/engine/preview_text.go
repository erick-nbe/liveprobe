package engine

import (
	"bytes"
	"fmt"
	"html"
	"regexp"
	"strings"

	"liveprobe/internal/model"
)

var (
	ttmlCueRe   = regexp.MustCompile(`(?is)<p\b([^>]*)>(.*?)</p>`)
	ttmlBeginRe = regexp.MustCompile(`(?i)begin\s*=\s*"([^"]+)"`)
	ttmlEndRe   = regexp.MustCompile(`(?i)end\s*=\s*"([^"]+)"`)
	xmlTagRe    = regexp.MustCompile(`(?s)<[^>]+>`)
	multiSpace  = regexp.MustCompile(`[ \t]+`)
)

func parseSubtitlePreviewFrames(res *model.SegmentResult, data []byte, maxCues int) []model.PreviewFrame {
	if maxCues <= 0 {
		maxCues = 12
	}
	container := strings.ToLower(strings.TrimSpace(res.Container))
	mime := strings.ToLower(res.Mime)
	if strings.Contains(mime, "ttml") || container == "ttml" || (container == "" && containsTTML(data)) {
		return parseTTMLPreview(res, data, maxCues)
	}
	return parseVTTPreview(res, data, maxCues)
}

func containsTTML(data []byte) bool {
	l := strings.ToLower(string(data))
	return strings.Contains(l, "<tt") && (strings.Contains(l, "</tt>") || strings.Contains(l, "xmlns"))
}

func previewBaseFrame(res *model.SegmentResult) model.PreviewFrame {
	return model.PreviewFrame{
		VariantID: res.VariantID, VariantName: res.VariantName, Kind: "text",
		URL: res.FinalURL, Mime: res.Mime, Sequence: res.Sequence, PartIndex: res.PartIndex,
	}
}

func parseVTTPreview(res *model.SegmentResult, data []byte, maxCues int) []model.PreviewFrame {
	data = bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	blocks := strings.Split(text, "\n\n")
	var frames []model.PreviewFrame
	cueNo := 0
	for _, b := range blocks {
		b = strings.TrimSpace(b)
		if b == "" || strings.HasPrefix(b, "WEBVTT") || strings.HasPrefix(b, "NOTE") || strings.HasPrefix(b, "STYLE") || strings.HasPrefix(b, "REGION") {
			continue
		}
		lines := strings.Split(b, "\n")
		tsIdx := -1
		for i, l := range lines {
			if strings.Contains(l, "-->") {
				tsIdx = i
				break
			}
		}
		if tsIdx < 0 {
			continue
		}
		startS, endS := "", ""
		parts := strings.SplitN(lines[tsIdx], "-->", 2)
		if len(parts) == 2 {
			startS = strings.TrimSpace(parts[0])
			endPart := strings.TrimSpace(parts[1])
			fields := strings.Fields(endPart)
			if len(fields) > 0 {
				endS = fields[0]
			}
		}
		if tsIdx+1 >= len(lines) {
			continue
		}
		bodyLines := lines[tsIdx+1:]
		clean := make([]string, 0, len(bodyLines))
		for _, bl := range bodyLines {
			cl := strings.TrimSpace(html.UnescapeString(xmlTagRe.ReplaceAllString(bl, "")))
			if cl != "" {
				clean = append(clean, cl)
			}
		}
		if len(clean) == 0 {
			continue
		}
		f := previewBaseFrame(res)
		f.Label = fmt.Sprintf("cue %d", cueNo+1)
		f.StartSec = parseClockTime(startS)
		f.EndSec = parseClockTime(endS)
		f.Text = fmt.Sprintf("%s → %s\n%s", startS, endS, strings.Join(clean, "\n"))
		frames = append(frames, f)
		cueNo++
		if len(frames) >= maxCues {
			break
		}
	}
	return frames
}

func parseTTMLPreview(res *model.SegmentResult, data []byte, maxCues int) []model.PreviewFrame {
	var frames []model.PreviewFrame
	for _, m := range ttmlCueRe.FindAllStringSubmatch(string(data), maxCues) {
		attrs, body := m[1], m[2]
		clean := xmlTagRe.ReplaceAllString(body, " ")
		clean = html.UnescapeString(clean)
		clean = strings.TrimSpace(multiSpace.ReplaceAllString(clean, " "))
		if clean == "" {
			continue
		}
		startS, endS := "", ""
		if sm := ttmlBeginRe.FindStringSubmatch(attrs); len(sm) == 2 {
			startS = sm[1]
		}
		if sm := ttmlEndRe.FindStringSubmatch(attrs); len(sm) == 2 {
			endS = sm[1]
		}
		f := previewBaseFrame(res)
		f.Label = fmt.Sprintf("cue %d", len(frames)+1)
		f.StartSec = parseClockTime(startS)
		f.EndSec = parseClockTime(endS)
		if startS != "" || endS != "" {
			f.Text = fmt.Sprintf("%s → %s\n%s", startS, endS, clean)
		} else {
			f.Text = clean
		}
		frames = append(frames, f)
	}
	if len(frames) == 0 {
		raw := strings.TrimSpace(multiSpace.ReplaceAllString(xmlTagRe.ReplaceAllString(string(data), " "), " "))
		if raw != "" {
			f := previewBaseFrame(res)
			f.Label = "text"
			if len(raw) > 2000 {
				raw = raw[:2000] + "…"
			}
			f.Text = raw
			frames = append(frames, f)
		}
	}
	return frames
}

func parseClockTime(s string) float64 {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	// TTML offset-time forms: 1.5s / 500ms / 2m.
	low := strings.ToLower(s)
	if strings.HasSuffix(low, "ms") {
		var v float64
		if _, err := fmt.Sscanf(strings.TrimSuffix(low, "ms"), "%f", &v); err == nil {
			return v / 1000
		}
	}
	if strings.HasSuffix(low, "s") && !strings.Contains(low, ":") {
		var v float64
		if _, err := fmt.Sscanf(strings.TrimSuffix(low, "s"), "%f", &v); err == nil {
			return v
		}
	}
	if strings.HasSuffix(low, "m") && !strings.Contains(low, ":") {
		var v float64
		if _, err := fmt.Sscanf(strings.TrimSuffix(low, "m"), "%f", &v); err == nil {
			return v * 60
		}
	}
	parts := strings.Split(s, ":")
	var h, m, sec float64
	switch len(parts) {
	case 3:
		_, _ = fmt.Sscanf(parts[0], "%f", &h)
		_, _ = fmt.Sscanf(parts[1], "%f", &m)
		_, _ = fmt.Sscanf(parts[2], "%f", &sec)
	case 2:
		_, _ = fmt.Sscanf(parts[0], "%f", &m)
		_, _ = fmt.Sscanf(parts[1], "%f", &sec)
	default:
		_, _ = fmt.Sscanf(s, "%f", &sec)
	}
	return h*3600 + m*60 + sec
}

func (e *Engine) addTextPreviewsLocked(t *task, res *model.SegmentResult, data []byte) {
	const maxPreviews = 64
	if len(e.previews) >= maxPreviews {
		return
	}
	frames := parseSubtitlePreviewFrames(res, data, 12)
	if len(frames) == 0 {
		return
	}
	baseID := res.ID
	if baseID == "" {
		baseID = t.id
	}
	for i := range frames {
		if len(e.previews) >= maxPreviews {
			break
		}
		f := frames[i]
		f.ID = fmt.Sprintf("%s:cue:%d", baseID, i+1)
		f.VariantID = t.variantID
		f.VariantName = t.variantName
		f.Kind = "text"
		f.URL = res.FinalURL
		if f.URL == "" {
			f.URL = res.URL
		}
		if f.Mime == "" {
			f.Mime = "text/vtt"
			if strings.EqualFold(res.Container, "TTML") {
				f.Mime = "application/ttml+xml"
			}
		}
		f.Bytes = int64(len(f.Text))
		dup := false
		for _, existing := range e.previews {
			if existing.ID == f.ID {
				dup = true
				break
			}
		}
		if dup {
			continue
		}
		e.previews = append(e.previews, f)
	}
}
