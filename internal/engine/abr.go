package engine

import (
	"fmt"
	"sort"
	"strings"

	"liveprobe/internal/model"
)

type abrUsage struct {
	bytes   int64
	dur     float64
	segs    int
	kfMax   float64
	kfFirst bool
}

// analyzeABR builds and validates the adaptive bitrate ladder from declared
// manifest metadata and measured segment data in a snapshot.
func analyzeABR(s model.Snapshot) model.ABRReport {
	var rep model.ABRReport
	if len(s.Variants) == 0 {
		rep.Label = "N/A"
		rep.Summary = "no variants yet"
		return rep
	}
	usage := map[string]*abrUsage{}
	for i := range s.Segments {
		r := &s.Segments[i]
		if r.Kind == model.KindInit || !r.Valid || r.Bytes <= 0 {
			continue
		}
		u := usage[r.VariantID]
		if u == nil {
			u = &abrUsage{}
			usage[r.VariantID] = u
		}
		d := r.MediaDuration
		if d <= 0 {
			d = r.DeclaredDuration
		}
		if d > 0 {
			u.bytes += r.Bytes
			u.dur += d
			u.segs++
		}
		if r.KFIntervalMax > u.kfMax {
			u.kfMax = r.KFIntervalMax
		}
		if r.Kind == model.KindSegment && r.VideoSamples > 0 {
			u.kfFirst = r.KeyframeFirst
		}
	}
	hasVideo := false
	for _, v := range s.Variants {
		if (v.Kind == "video" || v.Kind == "muxed") && (v.Width > 0 || v.Declared.Width > 0) {
			hasVideo = true
			break
		}
	}
	baseGroups := map[string][]model.ABRLadderEntry{}
	for _, v := range s.Variants {
		var eligible bool
		if hasVideo {
			eligible = v.Kind == "video" || v.Kind == "muxed"
		} else {
			eligible = v.Kind == "audio"
		}
		if !eligible {
			continue
		}
		key, label := abrGroupKey(v)
		w, h := v.Width, v.Height
		if w == 0 {
			w, h = v.Declared.Width, v.Declared.Height
		}
		fps := v.FPS
		if fps <= 0 {
			fps = v.Declared.FrameRate
		}
		codec := v.VideoCodec
		if codec == "" {
			codec = v.AudioCodec
		}
		if codec == "" {
			codec = v.Declared.Codecs
		}
		e := model.ABRLadderEntry{
			Group: key, GroupLabel: label, VariantID: v.ID, VariantName: v.Name, Kind: v.Kind,
			Width: w, Height: h, FPS: fps, Codec: codec, Container: v.Container, HDR: v.HDR,
			DeclaredBandwidth: v.Declared.Bandwidth, DeclaredAvgBand: v.Declared.AvgBandwidth,
			Keyframes: v.Keyframes, BFrames: v.BFrames, KeyframeFirst: v.KeyframeFirst, Encrypted: v.Encrypted,
			Bytes: v.Bytes, Failed: v.Failed, Errors: v.Errors, Warnings: v.Warnings,
		}
		if u := usage[v.ID]; u != nil {
			e.Bytes = u.bytes
			e.MediaDurationSec = u.dur
			e.Segments = u.segs
			e.KeyframeInterval = u.kfMax
			if u.kfFirst {
				e.KeyframeFirst = true
			}
			if u.dur > 0 && u.bytes > 0 {
				e.MeasuredBitrateBps = float64(u.bytes) * 8 / u.dur
			}
		} else if v.MediaDuration > 0 && v.Bytes > 0 {
			e.MeasuredBitrateBps = float64(v.Bytes) * 8 / v.MediaDuration
		}
		if e.DeclaredBandwidth > 0 && e.MeasuredBitrateBps > 0 {
			e.MeasuredRatio = e.MeasuredBitrateBps / float64(e.DeclaredBandwidth)
		}
		baseGroups[key] = append(baseGroups[key], e)
	}
	if len(baseGroups) == 0 {
		rep.Label = "N/A"
		rep.Summary = "no video/audio ladder"
		return rep
	}
	baseKeys := make([]string, 0, len(baseGroups))
	for k := range baseGroups {
		baseKeys = append(baseKeys, k)
	}
	sort.Strings(baseKeys)
	groups := map[string][]model.ABRLadderEntry{}
	for _, bk := range baseKeys {
		entries := baseGroups[bk]
		baseLabel := entries[0].GroupLabel
		families := map[string]bool{}
		hdrSet := map[string]bool{}
		var fpsMin, fpsMax float64
		for _, e := range entries {
			fam := abrCodecKey(e.Codec)
			if fam == "" {
				fam = "unknown"
			}
			families[fam] = true
			if hdr := strings.ToUpper(strings.TrimSpace(e.HDR)); hdr != "" {
				hdrSet[hdr] = true
			}
			if e.FPS > 0 {
				if fpsMin == 0 || e.FPS < fpsMin {
					fpsMin = e.FPS
				}
				if e.FPS > fpsMax {
					fpsMax = e.FPS
				}
			}
		}
		if len(families) > 1 {
			var fs []string
			for f := range families {
				fs = append(fs, f)
			}
			sort.Strings(fs)
			rep.Checks = append(rep.Checks, model.ABRCheck{
				Severity: model.SevInfo, Code: "abr-mixed-codec", Group: bk, GroupLabel: baseLabel,
				Message: fmt.Sprintf("%s: multiple codec ladders offered (%s); validated independently", baseLabel, strings.Join(fs, ", ")),
			})
		}
		if len(hdrSet) > 1 {
			var hs []string
			for h := range hdrSet {
				hs = append(hs, h)
			}
			sort.Strings(hs)
			rep.Checks = append(rep.Checks, model.ABRCheck{
				Severity: model.SevInfo, Code: "abr-mixed-hdr", Group: bk, GroupLabel: baseLabel,
				Message: fmt.Sprintf("%s: ladder mixes dynamic ranges (%s); playback may change tone mapping on switch", baseLabel, strings.Join(hs, ", ")),
			})
		}
		if fpsMax > 0 && fpsMax-fpsMin > 0.5 {
			rep.Checks = append(rep.Checks, model.ABRCheck{
				Severity: model.SevInfo, Code: "abr-variable-fps", Group: bk, GroupLabel: baseLabel,
				Message: fmt.Sprintf("%s: frame rate varies %.0f–%.0ffps across rungs; switching changes cadence", baseLabel, fpsMin, fpsMax),
			})
		}
		for i := range entries {
			e := entries[i]
			fam := abrCodecKey(e.Codec)
			if fam == "" || len(families) == 1 {
				groups[bk] = append(groups[bk], e)
				continue
			}
			e.Group = bk + "|" + fam
			e.GroupLabel = baseLabel + " · " + fam
			groups[e.Group] = append(groups[e.Group], e)
		}
	}
	keys := make([]string, 0, len(groups))
	for k := range groups {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	add := func(sev, code, group, groupLabel, vid, msg string) {
		rep.Checks = append(rep.Checks, model.ABRCheck{
			Severity: sev, Code: code, Group: group, GroupLabel: groupLabel, VariantID: vid, Message: msg,
		})
	}
	for _, key := range keys {
		l := groups[key]
		label := l[0].GroupLabel
		sort.SliceStable(l, func(i, j int) bool {
			bi, bj := abrSortBandwidth(l[i]), abrSortBandwidth(l[j])
			if bi == bj {
				if l[i].Height != l[j].Height {
					return l[i].Height < l[j].Height
				}
				return l[i].VariantName < l[j].VariantName
			}
			return bi < bj
		})
		for i := range l {
			l[i].Rank = i + 1
		}
		rep.Groups++
		rep.Ladder = append(rep.Ladder, l...)
		rep.TotalRungs += len(l)
		for i := range l {
			e := &l[i]
			if e.Failed > 0 || e.Errors > 0 {
				add(model.SevWarn, "abr-rendition-health", key, label, e.VariantID,
					fmt.Sprintf("%s: %d failed task(s) and %d validation error(s); this rung may be unavailable to players",
						e.VariantName, e.Failed, e.Errors))
			}
			if (e.Segments > 0 || e.Bytes > 0) && (e.Width == 0 || e.Height == 0) {
				add(model.SevInfo, "abr-no-resolution", key, label, e.VariantID,
					fmt.Sprintf("%s: resolution not measured despite completed segments", e.VariantName))
			}
		}
		if len(l) == 1 {
			add(model.SevInfo, "abr-single", key, label, l[0].VariantID,
				fmt.Sprintf("%s: single rung (%s) — no ABR switching possible", l[0].VariantName, abrEntryLabel(l[0])))
			continue
		}
		seenRes := map[string]*model.ABRLadderEntry{}
		var kfMin, kfMax float64
		for i := range l {
			e := &l[i]
			if e.Height > 0 {
				k := fmt.Sprintf("%dx%d@%.1f", e.Width, e.Height, e.FPS)
				if prev := seenRes[k]; prev != nil {
					bp, be := abrSortBandwidth(*prev), abrSortBandwidth(*e)
					ratio := 0.0
					if bp > 0 {
						ratio = float64(be) / float64(bp)
					}
					sameCodec := abrCodecKey(prev.Codec) == abrCodecKey(e.Codec)
					if sameCodec && ratio > 0 && ratio <= 1.15 {
						add(model.SevWarn, "abr-duplicate", key, label, e.VariantID,
							fmt.Sprintf("near-duplicate rung %s (%s) and %s (%s): %.2fx bandwidth separation",
								prev.VariantName, abrEntryLabel(*prev), e.VariantName, abrEntryLabel(*e), ratio))
					} else {
						add(model.SevInfo, "abr-duplicate", key, label, e.VariantID,
							fmt.Sprintf("multiple rungs share %s: %s and %s", k, prev.VariantName, e.VariantName))
					}
				} else {
					seenRes[k] = e
				}
			}
			if e.KeyframeInterval > 0 {
				if kfMin == 0 || e.KeyframeInterval < kfMin {
					kfMin = e.KeyframeInterval
				}
				if e.KeyframeInterval > kfMax {
					kfMax = e.KeyframeInterval
				}
			}
			if e.DeclaredBandwidth > 0 && e.MeasuredBitrateBps > 0 {
				ratio := e.MeasuredBitrateBps / float64(e.DeclaredBandwidth)
				if ratio > 1.10 {
					add(model.SevWarn, "abr-bitrate-over", key, label, e.VariantID,
						fmt.Sprintf("%s: measured %s exceeds declared %s (%.0f%%)",
							e.VariantName, abrRate(e.MeasuredBitrateBps), abrRate(float64(e.DeclaredBandwidth)), ratio*100))
				} else if ratio < 0.30 {
					add(model.SevInfo, "abr-bitrate-under", key, label, e.VariantID,
						fmt.Sprintf("%s: measured %s is only %.0f%% of declared %s",
							e.VariantName, abrRate(e.MeasuredBitrateBps), ratio*100, abrRate(float64(e.DeclaredBandwidth))))
				}
			}
		}
		if kfMin > 0 && kfMax/kfMin > 1.6 {
			add(model.SevInfo, "abr-keyframe", key, label, "",
				fmt.Sprintf("%s: keyframe interval varies %.2fs–%.2fs across rungs (GOP alignment affects switching)", label, kfMin, kfMax))
		}
		for i := 1; i < len(l); i++ {
			prev, cur := l[i-1], l[i]
			bp, bc := abrSortBandwidth(prev), abrSortBandwidth(cur)
			if bp > 0 && bc > 0 {
				ratio := float64(bc) / float64(bp)
				switch {
				case ratio > 3.5:
					add(model.SevWarn, "abr-spacing", key, label, cur.VariantID,
						fmt.Sprintf("%s → %s bandwidth gap is %.2fx (%s → %s); consider an intermediate rung",
							prev.VariantName, cur.VariantName, ratio, abrRate(float64(bp)), abrRate(float64(bc))))
				case ratio < 1.10:
					add(model.SevWarn, "abr-spacing", key, label, cur.VariantID,
						fmt.Sprintf("%s → %s bandwidth separation is only %.2fx (%s → %s)",
							prev.VariantName, cur.VariantName, ratio, abrRate(float64(bp)), abrRate(float64(bc))))
				}
			}
			if prev.Height > 0 && cur.Height > 0 {
				fpsTolerance := 0.5
				if prev.FPS*0.05 > fpsTolerance {
					fpsTolerance = prev.FPS * 0.05
				}
				if cur.Height < prev.Height || (cur.Height == prev.Height && prev.FPS > 0 && cur.FPS > 0 && cur.FPS < prev.FPS-fpsTolerance) {
					add(model.SevWarn, "abr-order", key, label, cur.VariantID,
						fmt.Sprintf("%s (%dx%d@%.1f) follows %s (%dx%d@%.1f) at higher bandwidth",
							cur.VariantName, cur.Width, cur.Height, cur.FPS, prev.VariantName, prev.Width, prev.Height, prev.FPS))
				} else if cur.Height >= int(float64(prev.Height)*2.2) && cur.Height > prev.Height {
					add(model.SevInfo, "abr-resolution-step", key, label, cur.VariantID,
						fmt.Sprintf("large resolution step %dp → %dp between %s and %s", prev.Height, cur.Height, prev.VariantName, cur.VariantName))
				}
			}
		}
	}
	for _, c := range rep.Checks {
		switch c.Severity {
		case model.SevWarn:
			rep.Warnings++
		case model.SevInfo:
			rep.Infos++
		}
	}
	infoPenalty := rep.Infos
	if infoPenalty > 8 {
		infoPenalty = 8
	}
	rep.Score = 100 - rep.Warnings*10 - infoPenalty
	if rep.Score < 0 {
		rep.Score = 0
	}
	switch {
	case rep.Score >= 90:
		rep.Label = "Excellent"
	case rep.Score >= 75:
		rep.Label = "Good"
	case rep.Score >= 55:
		rep.Label = "Fair"
	default:
		rep.Label = "Poor"
	}
	rep.Summary = fmt.Sprintf("%d rungs · %d group(s) · %d warning(s) · %d info · score %d",
		rep.TotalRungs, rep.Groups, rep.Warnings, rep.Infos, rep.Score)
	return rep
}

func abrSortBandwidth(e model.ABRLadderEntry) int {
	if e.DeclaredBandwidth > 0 {
		return e.DeclaredBandwidth
	}
	if e.DeclaredAvgBand > 0 {
		return e.DeclaredAvgBand
	}
	return int(e.MeasuredBitrateBps)
}

func abrGroupKey(v model.VariantSnapshot) (string, string) {
	period := strings.TrimSpace(v.Declared.PeriodID)
	as := strings.TrimSpace(v.Declared.AdaptationSetID)
	if period == "" && as == "" {
		if v.Kind == "audio" {
			return "audio", "audio"
		}
		return "main", "ABR"
	}
	key := period + "|" + as
	var parts []string
	if period != "" {
		parts = append(parts, period)
	}
	if as != "" {
		parts = append(parts, "AS "+as)
	}
	return key, strings.Join(parts, " / ")
}

func abrEntryLabel(e model.ABRLadderEntry) string {
	var parts []string
	if e.Width > 0 && e.Height > 0 {
		parts = append(parts, fmt.Sprintf("%dx%d", e.Width, e.Height))
	}
	if e.FPS > 0 {
		parts = append(parts, fmt.Sprintf("%.0ffps", e.FPS))
	}
	if e.Codec != "" {
		parts = append(parts, e.Codec)
	}
	if e.DeclaredBandwidth > 0 {
		parts = append(parts, abrRate(float64(e.DeclaredBandwidth)))
	}
	return strings.Join(parts, " ")
}

func abrRate(bps float64) string {
	if bps >= 1e6 {
		return fmt.Sprintf("%.2f Mbps", bps/1e6)
	}
	return fmt.Sprintf("%.0f kbps", bps/1e3)
}

func abrCodecKey(codec string) string {
	s := strings.ToLower(strings.TrimSpace(codec))
	if s == "" {
		return ""
	}
	if i := strings.IndexAny(s, ", "); i > 0 {
		s = s[:i]
	}
	switch {
	case strings.HasPrefix(s, "avc"), s == "h264":
		return "h264"
	case strings.HasPrefix(s, "hvc"), strings.HasPrefix(s, "hev"), s == "hevc":
		return "hevc"
	case strings.HasPrefix(s, "av01"), s == "av1":
		return "av1"
	case strings.HasPrefix(s, "vp09"), strings.HasPrefix(s, "vp08"), s == "vp9":
		return "vp9"
	case strings.HasPrefix(s, "mp4a"):
		return "aac"
	case strings.HasPrefix(s, "ac-3"):
		return "ac3"
	case strings.HasPrefix(s, "ec-3"):
		return "eac3"
	case strings.HasPrefix(s, "opus"):
		return "opus"
	}
	return s
}

func abrFeature(features []model.Feature, rep model.ABRReport) []model.Feature {
	status := "yes"
	if rep.TotalRungs == 0 {
		status = "no"
	} else if rep.Warnings > 0 || rep.Score < 90 {
		status = "warn"
	} else if rep.TotalRungs == 1 {
		status = "info"
	}
	detail := rep.Summary
	if rep.TotalRungs == 0 {
		detail = "no ladder discovered"
	}
	feat := model.Feature{Name: "ABR ladder", Status: status, Detail: detail}
	for i := range features {
		if features[i].Name == "ABR ladder" {
			features[i] = feat
			return features
		}
	}
	return append(features, feat)
}
