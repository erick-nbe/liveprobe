package dash

import (
	"fmt"
	"strconv"
	"strings"
)

// profileTokens splits a comma-separated @profiles value.
func profileTokens(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if t := strings.TrimSpace(p); t != "" {
			out = append(out, t)
		}
	}
	return out
}

// profileSubset reports whether every profile listed in child is also present
// in parent. An empty parent imposes no restriction.
func profileSubset(child, parent string) bool {
	childTokens := profileTokens(child)
	if len(childTokens) == 0 || strings.TrimSpace(parent) == "" {
		return true
	}
	parentSet := map[string]bool{}
	for _, t := range profileTokens(parent) {
		parentSet[t] = true
	}
	for _, t := range childTokens {
		if !parentSet[t] {
			return false
		}
	}
	return true
}

func checkProfileSubset(c *vcollector, ctx, child, parent string) {
	if !profileSubset(child, parent) {
		c.add("profile-subset", fmt.Sprintf("%s: @profiles %q is not a subset of the enclosing profiles %q", ctx, child, parent))
	}
}

func requireDescriptorSchemes(c *vcollector, ctx, elem string, list []valDescriptor) {
	for _, d := range list {
		if strings.TrimSpace(d.SchemeIDURI) == "" {
			c.add("descriptor", fmt.Sprintf("%s %s descriptor requires schemeIdUri", ctx, elem))
		}
	}
}

func validateFramePackingList(c *vcollector, ctx string, list []valDescriptor, codecs, mime string) {
	for _, fp := range list {
		scheme := strings.TrimSpace(fp.SchemeIDURI)
		val := strings.TrimSpace(fp.Value)
		if scheme == "" {
			c.add("descriptor", ctx+" FramePacking descriptor requires schemeIdUri")
			continue
		}
		switch scheme {
		case "urn:mpeg:dash:14496:10:frame_packing_arrangement_type:2011":
			lc := strings.ToLower(codecs)
			if !strings.Contains(lc, "avc") && !strings.Contains(lc, "svc") && !strings.Contains(lc, "mvc") {
				c.add("frame-packing", fmt.Sprintf("%s: FramePacking 14496 scheme requires AVC/SVC/MVC codecs (got %q)", ctx, codecs))
			}
		case "urn:mpeg:dash:13818:1:stereo_video_format_type:2011":
			if !strings.EqualFold(strings.TrimSpace(mime), "video/mp2t") {
				c.add("frame-packing", fmt.Sprintf("%s: FramePacking 13818 scheme requires mimeType video/mp2t (got %q)", ctx, mime))
			}
		default:
			c.add("frame-packing", fmt.Sprintf("%s: FramePacking schemeIdUri %q must be the 14496 frame_packing or 13818 stereo_video URN", ctx, fp.SchemeIDURI))
		}
		switch val {
		case "0", "1", "2", "3", "4", "5", "6":
		default:
			c.add("frame-packing", fmt.Sprintf("%s: FramePacking value %q must be an integer from 0 to 6", ctx, fp.Value))
		}
	}
}

func validateProgramInformation(c *vcollector, mpd *valMPD) {
	if len(mpd.ProgramInformations) > 1 {
		for _, pi := range mpd.ProgramInformations {
			if strings.TrimSpace(pi.Lang) == "" {
				c.add("program-info", "each ProgramInformation requires @lang when more than one ProgramInformation is present")
			}
		}
	}
}

func validateSoftBool(c *vcollector, ctx, name, v string) {
	if v == "" {
		return
	}
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "true", "false", "1", "0":
	default:
		c.add("attr-bool", fmt.Sprintf("%s: @%s=%q must be true, false, 1 or 0", ctx, name, v))
	}
}

func validateSubsets(c *vcollector, pc string, p *valPeriod) {
	asRawIDs := map[string]bool{}
	asNumIDs := map[uint64]bool{}
	for _, as := range p.AdaptationSets {
		id := strings.TrimSpace(as.ID)
		if id == "" {
			continue
		}
		asRawIDs[id] = true
		if n, err := strconv.ParseUint(id, 10, 64); err == nil {
			asNumIDs[n] = true
		}
	}
	seen := map[string]bool{}
	for si, sub := range p.Subsets {
		sc := fmt.Sprintf("%s Subset[%d]", pc, si)
		if id := strings.TrimSpace(sub.ID); id != "" {
			if seen[id] {
				c.add("subset", fmt.Sprintf("%s: duplicate Subset@id %q within Period", pc, id))
			}
			seen[id] = true
		}
		tokens := strings.Fields(sub.Contains)
		if len(tokens) == 0 {
			c.add("subset", sc+" requires a non-empty @contains list of AdaptationSet ids")
			continue
		}
		for _, tok := range tokens {
			n, err := strconv.ParseUint(tok, 10, 64)
			if err != nil {
				c.add("subset", fmt.Sprintf("%s: @contains token %q must be an unsigned integer AdaptationSet id", sc, tok))
				continue
			}
			if !asRawIDs[tok] && !asNumIDs[n] {
				c.add("subset", fmt.Sprintf("%s: @contains id %q does not match any AdaptationSet@id in the Period", sc, tok))
			}
		}
	}
}

func validateContentComponents(c *vcollector, ac string, as *valAdaptationSet) {
	seenIDs := map[string]bool{}
	for ci, cc := range as.ContentComponents {
		ccCtx := fmt.Sprintf("%s ContentComponent[%d]", ac, ci)
		id := strings.TrimSpace(cc.ID)
		if id != "" {
			if _, err := strconv.ParseUint(id, 10, 64); err != nil {
				c.add("content-component", fmt.Sprintf("%s: @id=%q must be an unsigned integer", ccCtx, cc.ID))
			}
			if seenIDs[id] {
				c.add("content-component", fmt.Sprintf("%s: duplicate ContentComponent@id %q within AdaptationSet", ac, id))
			}
			seenIDs[id] = true
		}
		if as.Lang != "" && cc.Lang == as.Lang {
			c.add("content-component", fmt.Sprintf("%s: @lang repeats AdaptationSet@lang %q", ccCtx, as.Lang))
		}
		if as.ContentType != "" && cc.ContentType == as.ContentType {
			c.add("content-component", fmt.Sprintf("%s: @contentType repeats AdaptationSet@contentType %q", ccCtx, as.ContentType))
		}
		if as.Par != "" && cc.Par == as.Par {
			c.add("content-component", fmt.Sprintf("%s: @par repeats AdaptationSet@par %q", ccCtx, as.Par))
		}
		requireDescriptorSchemes(c, ccCtx, "Accessibility", cc.Accessibility)
		requireDescriptorSchemes(c, ccCtx, "Viewpoint", cc.Viewpoints)
		requireDescriptorSchemes(c, ccCtx, "Rating", cc.Ratings)
		validateRoles(c, ccCtx, cc.Roles)
	}
}

func validateLabels(c *vcollector, ctx string, labels, groupLabels []valLabel, level string, labelLevels map[string]string, groupIDs map[string]bool) {
	process := func(l valLabel, group bool) {
		id := strings.TrimSpace(l.ID)
		if id == "" {
			id = "0"
		}
		if _, err := strconv.ParseUint(id, 10, 64); err != nil {
			c.add("label", fmt.Sprintf("%s: %s @id=%q must be an unsigned integer", ctx, map[bool]string{true: "GroupLabel", false: "Label"}[group], l.ID))
		}
		if group {
			if groupIDs[id] {
				c.add("label", fmt.Sprintf("GroupLabel @id %s must be unique in the MPD", id))
			}
			groupIDs[id] = true
			return
		}
		if prev, ok := labelLevels[id]; ok && prev != level {
			c.add("label", fmt.Sprintf("Label @id %s is used on both %s and %s levels in the MPD", id, prev, level))
		} else if !ok {
			labelLevels[id] = level
		}
	}
	for _, l := range labels {
		process(l, false)
	}
	for _, l := range groupLabels {
		process(l, true)
	}
}

func validateSubRepresentations(c *vcollector, rc string, rep *valRepresentation, as *valAdaptationSet, mpd *valMPD) {
	for si, sr := range rep.SubRepresentations {
		sc := fmt.Sprintf("%s SubRepresentation[%d]", rc, si)
		if strings.TrimSpace(sr.Level) != "" {
			if _, err := strconv.ParseUint(strings.TrimSpace(sr.Level), 10, 64); err != nil {
				c.add("sub-representation", fmt.Sprintf("%s: @level=%q must be an unsigned integer", sc, sr.Level))
			}
			if strings.TrimSpace(sr.Bandwidth) == "" {
				c.add("sub-representation", sc+": @level requires @bandwidth")
			}
		}
		if strings.TrimSpace(sr.Bandwidth) != "" {
			if b, err := strconv.ParseUint(strings.TrimSpace(sr.Bandwidth), 10, 64); err != nil || b == 0 {
				c.add("sub-representation", fmt.Sprintf("%s: @bandwidth=%q must be a positive integer", sc, sr.Bandwidth))
			}
		}
		if strings.TrimSpace(sr.DependencyLevel) != "" {
			for _, tok := range strings.Fields(sr.DependencyLevel) {
				if _, err := strconv.ParseUint(tok, 10, 64); err != nil {
					c.add("sub-representation", fmt.Sprintf("%s: @dependencyLevel token %q must be an unsigned integer", sc, tok))
				}
			}
		}
		for _, nv := range []struct{ name, v string }{
			{"width", sr.Width}, {"height", sr.Height}, {"audioSamplingRate", sr.AudioSamplingRate},
		} {
			if strings.TrimSpace(nv.v) != "" {
				if n, err := strconv.ParseUint(strings.TrimSpace(nv.v), 10, 64); err != nil || n == 0 {
					c.add("sub-representation", fmt.Sprintf("%s: @%s=%q must be a positive integer", sc, nv.name, nv.v))
				}
			}
		}
		if strings.TrimSpace(sr.FrameRate) != "" && ParseFrameRate(sr.FrameRate) <= 0 {
			c.add("sub-representation", fmt.Sprintf("%s: @frameRate=%q is invalid", sc, sr.FrameRate))
		}
		if st := strings.TrimSpace(sr.ScanType); st != "" && st != "progressive" && st != "interlaced" && st != "unknown" {
			c.add("sub-representation", fmt.Sprintf("%s: @scanType=%q must be progressive, interlaced or unknown", sc, sr.ScanType))
		}
		if sr.Profiles != "" {
			if rep.Profiles != "" {
				checkProfileSubset(c, sc, sr.Profiles, rep.Profiles)
			}
			if as.Profiles != "" {
				checkProfileSubset(c, sc, sr.Profiles, as.Profiles)
			}
			if mpd.Profiles != "" {
				checkProfileSubset(c, sc, sr.Profiles, mpd.Profiles)
			}
		}
		codecs := firstNonEmpty(sr.Codecs, rep.Codecs, as.Codecs)
		mime := firstNonEmpty(sr.MimeType, rep.MimeType, as.MimeType)
		validateFramePackingList(c, sc, sr.FramePacking, codecs, mime)
		requireDescriptorSchemes(c, sc, "EssentialProperty", sr.EssentialProperties)
		requireDescriptorSchemes(c, sc, "SupplementalProperty", sr.SupplementalProperties)
		requireDescriptorSchemes(c, sc, "AudioChannelConfiguration", sr.AudioChannelConfigs)
		validateContentProtections(c, sc, sr.ContentProtections, false)
	}
}

func adaptationCodecs(as *valAdaptationSet) string {
	parts := []string{as.Codecs}
	for _, rep := range as.Representations {
		parts = append(parts, rep.Codecs)
		for _, sr := range rep.SubRepresentations {
			parts = append(parts, sr.Codecs)
		}
	}
	return strings.Join(parts, " ")
}

func adaptationMime(as *valAdaptationSet) string {
	if as.MimeType != "" {
		return as.MimeType
	}
	for _, rep := range as.Representations {
		if rep.MimeType != "" {
			return rep.MimeType
		}
	}
	return ""
}

func validateExtendedDescriptors(c *vcollector, mpd *valMPD) {
	labelLevels := map[string]string{}
	groupLabelIDs := map[string]bool{}
	for pi, p := range mpd.Periods {
		pc := fmt.Sprintf("Period[%d]", pi)
		validateSubsets(c, pc, &p)
		for ai, as := range p.AdaptationSets {
			ac := fmt.Sprintf("%s AdaptationSet[%d]", pc, ai)
			if as.Profiles != "" && mpd.Profiles != "" {
				checkProfileSubset(c, ac, as.Profiles, mpd.Profiles)
			}
			if st := strings.TrimSpace(as.ScanType); st != "" && st != "progressive" && st != "interlaced" && st != "unknown" {
				c.add("attr-enum", fmt.Sprintf("%s: @scanType=%q must be progressive, interlaced or unknown", ac, as.ScanType))
			}
			requireDescriptorSchemes(c, ac, "Accessibility", as.Accessibility)
			requireDescriptorSchemes(c, ac, "Viewpoint", as.Viewpoints)
			requireDescriptorSchemes(c, ac, "Rating", as.Ratings)
			validateFramePackingList(c, ac, as.FramePacking, adaptationCodecs(&as), adaptationMime(&as))
			validateLabels(c, ac, as.Labels, as.GroupLabels, "AdaptationSet", labelLevels, groupLabelIDs)
			validateContentComponents(c, ac, &as)
			for ri, rep := range as.Representations {
				rc := fmt.Sprintf("%s Representation[%d]", ac, ri)
				if rep.ID != "" {
					rc = fmt.Sprintf("%s Representation %q", ac, rep.ID)
				}
				if as.Profiles != "" && rep.Profiles != "" {
					checkProfileSubset(c, rc, rep.Profiles, as.Profiles)
				}
				if mpd.Profiles != "" && rep.Profiles != "" {
					checkProfileSubset(c, rc, rep.Profiles, mpd.Profiles)
				}
				requireDescriptorSchemes(c, rc, "Accessibility", rep.Accessibility)
				requireDescriptorSchemes(c, rc, "Viewpoint", rep.Viewpoints)
				requireDescriptorSchemes(c, rc, "Rating", rep.Ratings)
				codecs := firstNonEmpty(rep.Codecs, as.Codecs)
				mime := firstNonEmpty(rep.MimeType, as.MimeType)
				validateFramePackingList(c, rc, rep.FramePacking, codecs, mime)
				validateLabels(c, rc, rep.Labels, rep.GroupLabels, "Representation", labelLevels, groupLabelIDs)
				validateSubRepresentations(c, rc, &rep, &as, mpd)
			}
		}
	}
}

// validateDASHIFRules applies profile-conditional DASH-IF IOP constraints.
// They only fire when the MPD declares a DASH-IF guideline profile (or the
// AC-4 / MPEG-H profile extensions), so plain ISO/MPEG-DASH MPDs are unaffected.
func validateDASHIFRules(c *vcollector, mpd *valMPD) {
	profiles := mpd.Profiles
	guideline := strings.Contains(profiles, "http://dashif.org/guidelines/dash")
	liveProfile := strings.Contains(profiles, "urn:mpeg:dash:profile:isoff-live:2011")
	ac4 := strings.Contains(profiles, "http://dashif.org/guidelines/dashif#ac-4")
	mha1 := strings.Contains(profiles, "http://dashif.org/guidelines/dashif#mha1")
	if !guideline && !ac4 && !mha1 {
		return
	}
	allowedMime := map[string]bool{
		"video/mp4": true, "audio/mp4": true, "application/mp4": true,
		"application/ttml+xml": true, "text/vtt": true, "image/jpeg": true,
	}
	trueCond := func(v string) bool {
		s := strings.ToLower(strings.TrimSpace(v))
		return s == "true" || s == "1"
	}
	hasRoleMain := func(as *valAdaptationSet) bool {
		check := func(list []valDescriptor) bool {
			for _, r := range list {
				if r.SchemeIDURI == "urn:mpeg:dash:role:2011" && strings.TrimSpace(r.Value) == "main" {
					return true
				}
			}
			return false
		}
		if check(as.Roles) {
			return true
		}
		for _, rep := range as.Representations {
			if check(rep.Roles) {
				return true
			}
		}
		for _, cc := range as.ContentComponents {
			if check(cc.Roles) {
				return true
			}
		}
		return false
	}
	checkCodecsSingle := func(ctx, codecs string) {
		if guideline && strings.Contains(codecs, ",") {
			c.add("dashif-profile", fmt.Sprintf("%s: DASH-IF IOP allows at most one codec identifier in @codecs (got %q)", ctx, codecs))
		}
	}
	checkACCScheme := func(ctx string, list []valDescriptor) {
		if !ac4 && !mha1 {
			return
		}
		for _, d := range list {
			if ac4 && d.SchemeIDURI != "tag:dolby.com,2014:dash:audio_channel_configuration:2011" {
				c.add("dashif-profile", fmt.Sprintf("%s: AC-4 profile requires AudioChannelConfiguration scheme tag:dolby.com,2014:dash:audio_channel_configuration:2011", ctx))
			}
			if mha1 && d.SchemeIDURI != "urn:mpeg:mpegB:cicp:ChannelConfiguration" {
				c.add("dashif-profile", fmt.Sprintf("%s: MPEG-H profile requires AudioChannelConfiguration scheme urn:mpeg:mpegB:cicp:ChannelConfiguration", ctx))
			}
		}
	}
	for pi, p := range mpd.Periods {
		pc := fmt.Sprintf("Period[%d]", pi)
		if guideline && p.SegmentList != nil {
			c.add("dashif-profile", pc+": Period.SegmentList is not allowed for DASH-IF guideline profiles")
		}
		videoSets := 0
		anyMain := false
		for _, as := range p.AdaptationSets {
			if strings.EqualFold(strings.TrimSpace(as.ContentType), "video") {
				videoSets++
			}
			if hasRoleMain(&as) {
				anyMain = true
			}
		}
		if guideline && videoSets > 1 && !anyMain {
			c.add("dashif-profile", pc+": multiple video AdaptationSets require at least one Role main")
		}
		for ai, as := range p.AdaptationSets {
			ac := fmt.Sprintf("%s AdaptationSet[%d]", pc, ai)
			ct := strings.ToLower(strings.TrimSpace(as.ContentType))
			if guideline {
				if as.MimeType != "" && !allowedMime[strings.TrimSpace(as.MimeType)] {
					c.add("dashif-profile", fmt.Sprintf("%s: mimeType %q is not one of the DASH-IF IOP media types", ac, as.MimeType))
				}
				if liveProfile && !trueCond(as.SegmentAlignment) {
					c.add("dashif-profile", ac+": Live profile requires @segmentAlignment=true")
				}
				if ct == "video" {
					if strings.TrimSpace(as.Par) == "" {
						c.add("dashif-profile", ac+": video AdaptationSet requires @par for DASH-IF guideline profiles")
					}
					if as.ScanType != "" && as.ScanType != "progressive" {
						c.add("dashif-profile", fmt.Sprintf("%s: DASH-IF video @scanType must be progressive (got %q)", ac, as.ScanType))
					}
					if as.Width == "" && as.MaxWidth == "" {
						c.add("dashif-profile", ac+": video AdaptationSet requires @width or @maxWidth")
					}
					if as.Height == "" && as.MaxHeight == "" {
						c.add("dashif-profile", ac+": video AdaptationSet requires @height or @maxHeight")
					}
					if as.FrameRate == "" && as.MaxFrameRate == "" {
						c.add("dashif-profile", ac+": video AdaptationSet requires @frameRate or @maxFrameRate")
					}
					widths, heights, rates := map[string]bool{}, map[string]bool{}, map[string]bool{}
					for _, rep := range as.Representations {
						rc := fmt.Sprintf("%s Representation %q", ac, rep.ID)
						effW := firstNonEmpty(rep.Width, as.Width)
						effH := firstNonEmpty(rep.Height, as.Height)
						effFR := firstNonEmpty(rep.FrameRate, as.FrameRate)
						if effW == "" {
							c.add("dashif-profile", rc+": video Representation requires @width (or AdaptationSet@width)")
						} else {
							widths[effW] = true
						}
						if effH == "" {
							c.add("dashif-profile", rc+": video Representation requires @height (or AdaptationSet@height)")
						} else {
							heights[effH] = true
						}
						if effFR == "" {
							c.add("dashif-profile", rc+": video Representation requires @frameRate (or AdaptationSet@frameRate)")
						} else if f := ParseFrameRate(effFR); f > 0 {
							rates[strconv.FormatFloat(f, 'f', 3, 64)] = true
						} else {
							rates[effFR] = true
						}
						if rep.SAR == "" && as.SAR == "" {
							c.add("dashif-profile", rc+": video Representation requires @sar for DASH-IF guideline profiles")
						}
						if rep.ScanType != "" && rep.ScanType != "progressive" {
							c.add("dashif-profile", fmt.Sprintf("%s: DASH-IF video @scanType must be progressive (got %q)", rc, rep.ScanType))
						}
						checkCodecsSingle(rc, rep.Codecs)
					}
					if len(widths) > 1 && as.MaxWidth == "" {
						c.add("dashif-profile", ac+": video Representations vary in width but @maxWidth is absent")
					}
					if len(heights) > 1 && as.MaxHeight == "" {
						c.add("dashif-profile", ac+": video Representations vary in height but @maxHeight is absent")
					}
					if len(rates) > 1 && as.MaxFrameRate == "" {
						c.add("dashif-profile", ac+": video Representations vary in frameRate but @maxFrameRate is absent")
					}
					checkCodecsSingle(ac, as.Codecs)
				}
				if ct == "audio" {
					if strings.TrimSpace(as.Lang) == "" {
						c.add("dashif-profile", ac+": audio AdaptationSet requires @lang for DASH-IF guideline profiles")
					}
					for _, rep := range as.Representations {
						rc := fmt.Sprintf("%s Representation %q", ac, rep.ID)
						if rep.AudioSamplingRate == "" && as.AudioSamplingRate == "" {
							c.add("dashif-profile", rc+": audio Representation requires @audioSamplingRate (or AdaptationSet@audioSamplingRate)")
						}
						if len(rep.AudioChannelConfigs) == 0 && len(as.AudioChannelConfigs) == 0 {
							c.add("dashif-profile", rc+": audio Representation requires AudioChannelConfiguration")
						}
						checkCodecsSingle(rc, rep.Codecs)
					}
					checkCodecsSingle(ac, as.Codecs)
				}
				if ct != "video" && ct != "audio" {
					checkCodecsSingle(ac, as.Codecs)
					for _, rep := range as.Representations {
						checkCodecsSingle(fmt.Sprintf("%s Representation %q", ac, rep.ID), rep.Codecs)
					}
				}
			}
			if ac4 || mha1 {
				checkACCScheme(ac, as.AudioChannelConfigs)
				for _, rep := range as.Representations {
					checkACCScheme(fmt.Sprintf("%s Representation %q", ac, rep.ID), rep.AudioChannelConfigs)
					for _, sr := range rep.SubRepresentations {
						checkACCScheme(fmt.Sprintf("%s Representation %q SubRepresentation", ac, rep.ID), sr.AudioChannelConfigs)
					}
				}
			}
		}
	}
}
