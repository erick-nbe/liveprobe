package dash

import (
	"fmt"
	"math"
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
		if cc.Par != "" && !valRatioRe.MatchString(cc.Par) {
			c.add("attr-format", fmt.Sprintf("%s: @par=%q must match width:height ratio syntax", ccCtx, cc.Par))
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
	onDemandProfile := strings.Contains(profiles, "urn:mpeg:dash:profile:isoff-ondemand:2011")
	iopOnDemand := strings.Contains(profiles, "http://dashif.org/guidelines/dash-if-ondemand")
	ac4 := strings.Contains(profiles, "http://dashif.org/guidelines/dashif#ac-4")
	mha1 := strings.Contains(profiles, "http://dashif.org/guidelines/dashif#mha1")
	if !guideline && !ac4 && !mha1 {
		return
	}
	allowedMime := map[string]bool{
		"video/mp4": true, "audio/mp4": true, "application/mp4": true,
		"application/ttml+xml": true, "text/vtt": true, "image/jpeg": true,
	}
	if guideline {
		for _, d := range []struct{ name, value string }{
			{"mediaPresentationDuration", mpd.MediaPresentationDuration},
			{"minimumUpdatePeriod", mpd.MinimumUpdatePeriod},
			{"timeShiftBufferDepth", mpd.TimeShiftBufferDepth},
			{"suggestedPresentationDelay", mpd.SuggestedPresentationDelay},
			{"maxSegmentDuration", mpd.MaxSegmentDuration},
		} {
			if d.value != "" && isoDurationHasYearMonth(d.value) {
				c.add("dashif-profile", fmt.Sprintf("MPD: DASH-IF IOP xs:duration @%s=%q must not use years or months", d.name, d.value))
			}
		}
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
		if guideline {
			for _, d := range []struct{ name, value string }{{"start", p.Start}, {"duration", p.Duration}} {
				if d.value != "" && isoDurationHasYearMonth(d.value) {
					c.add("dashif-profile", fmt.Sprintf("%s: DASH-IF IOP xs:duration @%s=%q must not use years or months", pc, d.name, d.value))
				}
			}
		}
		if guideline && p.SegmentList != nil {
			c.add("dashif-profile", pc+": Period.SegmentList is not allowed for DASH-IF guideline profiles")
		}
		if guideline {
			for ai := range p.AdaptationSets {
				as := &p.AdaptationSets[ai]
				if !trueCond(as.SegmentAlignment) {
					continue
				}
				for _, sp := range as.SupplementalProperties {
					if strings.TrimSpace(sp.SchemeIDURI) != "urn:mpeg:dash:adaptation-set-switching:2016" {
						continue
					}
					for _, tok := range strings.Split(sp.Value, ",") {
						tok = strings.TrimSpace(tok)
						if tok == "" {
							continue
						}
						for oi := range p.AdaptationSets {
							other := &p.AdaptationSets[oi]
							if oi != ai && strings.TrimSpace(other.ID) == tok && !trueCond(other.SegmentAlignment) {
								c.add("dashif-profile", fmt.Sprintf("%s AdaptationSet[%d]: switchable with AdaptationSet %q, which lacks @segmentAlignment=true", pc, ai, tok))
							}
						}
					}
				}
			}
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
			if guideline && (onDemandProfile || iopOnDemand) {
				for _, rep := range as.Representations {
					rc := fmt.Sprintf("%s Representation %q", ac, rep.ID)
					base := rep.SegmentBase
					if base == nil {
						base = as.SegmentBase
					}
					if base == nil {
						base = p.SegmentBase
					}
					if base == nil {
						c.add("dashif-profile", rc+": IOP On-Demand Representation requires SegmentBase")
					} else if strings.TrimSpace(base.IndexRange) == "" {
						c.add("dashif-profile", rc+": IOP On-Demand SegmentBase requires @indexRange")
					}
				}
			}
			if guideline {
				if as.MimeType != "" && !allowedMime[strings.TrimSpace(as.MimeType)] {
					c.add("dashif-profile", fmt.Sprintf("%s: mimeType %q is not one of the DASH-IF IOP media types", ac, as.MimeType))
				}
				if liveProfile && !trueCond(as.SegmentAlignment) {
					c.add("dashif-profile", ac+": Live profile requires @segmentAlignment=true")
				}
				if onDemandProfile || iopOnDemand {
					if !trueCond(as.SubsegmentAlignment) {
						c.add("dashif-profile", ac+": On-Demand profile requires @subsegmentAlignment=true")
					}
					if sap := strings.TrimSpace(as.SubsegmentStartsWithSAP); sap != "1" && sap != "2" {
						c.add("dashif-profile", ac+": On-Demand profile requires @subsegmentStartsWithSAP 1 or 2")
					}
				}
				for _, cp := range as.ContentProtections {
					scheme := strings.TrimSpace(cp.SchemeIDURI)
					if scheme == "urn:mpeg:dash:mp4protection:2011" && strings.TrimSpace(cp.DefaultKID) == "" {
						c.add("dashif-profile", ac+": DASH-IF IOP mp4protection ContentProtection requires cenc:default_KID")
					}
					if strings.HasPrefix(strings.ToLower(scheme), "urn:uuid:") && strings.TrimSpace(cp.Value) == "" {
						c.add("dashif-profile", ac+": DASH-IF IOP DRM ContentProtection descriptor requires @value")
					}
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

const (
	hbbtvProfileURN = "urn:hbbtv:dash:profile:isoff-live:2012"
	dvbProfileURN   = "urn:dvb:dash:profile:dvb-dash:"
	waveProfileURN  = "urn:cta:wave:test-content-media-profile:"
	dvbExtLiveURN   = "urn:dvb:dash:profile:dvb-dash:isoff-ext-live:2014"
	dvbExtVodURN    = "urn:dvb:dash:profile:dvb-dash:isoff-ext-on-demand:2014"
	waveCMAFURN     = "urn:mpeg:dash:profile:cmaf:2019"
)

// profileEffective reports whether urn applies to an element with its own
// @profiles value, inheriting from parent and MPD when the attribute is absent.
func profileEffective(child, parent, mpd, urn string) bool {
	if strings.Contains(child, urn) {
		return true
	}
	if strings.TrimSpace(child) != "" {
		return false
	}
	if strings.Contains(parent, urn) {
		return true
	}
	if strings.TrimSpace(parent) != "" {
		return false
	}
	return strings.Contains(mpd, urn)
}

// effectiveProfileValue returns the effective comma-separated @profiles value
// for a Representation (Representation, else AdaptationSet, else MPD).
func effectiveProfileValue(child, parent, mpd string) string {
	if strings.TrimSpace(child) != "" {
		return child
	}
	if strings.TrimSpace(parent) != "" {
		return parent
	}
	return mpd
}

func hasMainRole(as *valAdaptationSet) bool {
	for _, r := range as.Roles {
		if r.SchemeIDURI == "urn:mpeg:dash:role:2011" && strings.TrimSpace(r.Value) == "main" {
			return true
		}
	}
	for _, rep := range as.Representations {
		for _, r := range rep.Roles {
			if r.SchemeIDURI == "urn:mpeg:dash:role:2011" && strings.TrimSpace(r.Value) == "main" {
				return true
			}
		}
	}
	for _, cc := range as.ContentComponents {
		for _, r := range cc.Roles {
			if r.SchemeIDURI == "urn:mpeg:dash:role:2011" && strings.TrimSpace(r.Value) == "main" {
				return true
			}
		}
	}
	return false
}

func dashTrue(v string) bool {
	s := strings.ToLower(strings.TrimSpace(v))
	return s == "true" || s == "1"
}

func dvbMimeOK(mime string) bool {
	m := strings.ToLower(strings.TrimSpace(mime))
	for _, p := range []string{"video/mp4", "audio/mp4", "application/mp4", "text/mp4"} {
		if strings.HasPrefix(m, p) {
			return true
		}
	}
	return false
}

// validateDVBATO checks ETSI TS 103 285 clause 4.2.9: a chunked low-latency
// SegmentTemplate@availabilityTimeOffset shall not exceed duration/timescale.
func validateDVBATO(c *vcollector, ctx string, t *valSegmentTemplate) {
	if t == nil || strings.TrimSpace(t.AvailabilityTimeOffset) == "" || strings.TrimSpace(t.Duration) == "" {
		return
	}
	ato, ok := parseFloatStrictDash(t.AvailabilityTimeOffset)
	if !ok || math.IsNaN(ato) || math.IsInf(ato, 0) {
		return
	}
	dur, ok := parseValUint(t.Duration)
	if !ok || dur <= 0 {
		return
	}
	ts := int64(1)
	if strings.TrimSpace(t.Timescale) != "" {
		v, okTS := parseValUint(t.Timescale)
		if !okTS || v == 0 {
			return
		}
		ts = v
	}
	segDur := float64(dur) / float64(ts)
	if ato > segDur+1e-9 {
		c.add("dvb-profile", fmt.Sprintf("%s: SegmentTemplate@availabilityTimeOffset=%s exceeds segment duration %.3f (duration/timescale)", ctx, t.AvailabilityTimeOffset, segDur))
	}
}

// validateWaveRules checks the CTA WAVE test-content media profile
// (CTA-5003-A clause 5.3.4.2) constraints that apply to test vector MPDs.
func validateWaveRules(c *vcollector, mpd *valMPD) {
	if !strings.Contains(mpd.Profiles, waveCMAFURN) {
		c.add("cta-wave-profile", "CTA WAVE test-content media profile requires "+waveCMAFURN)
	}
	if !strings.EqualFold(strings.TrimSpace(mpd.Type), "static") {
		c.add("cta-wave-profile", `CTA WAVE test-content media profile requires MPD@type="static"`)
	}
	if strings.TrimSpace(mpd.MediaPresentationDuration) == "" {
		c.add("cta-wave-profile", "CTA WAVE test-content media profile requires MPD@mediaPresentationDuration")
	}
	if len(mpd.ProgramInformations) == 0 {
		c.add("cta-wave-profile", "CTA WAVE test-content media profile requires ProgramInformation")
	} else {
		hasTitle, hasSource, hasCopyright := false, false, false
		for _, pi := range mpd.ProgramInformations {
			if strings.TrimSpace(pi.Title) != "" {
				hasTitle = true
			}
			if strings.TrimSpace(pi.Source) != "" {
				hasSource = true
			}
			if strings.TrimSpace(pi.Copyright) != "" {
				hasCopyright = true
			}
		}
		if !hasTitle {
			c.add("cta-wave-profile", "CTA WAVE ProgramInformation should include Title")
		}
		if !hasSource {
			c.add("cta-wave-profile", "CTA WAVE ProgramInformation requires Source")
		}
		if !hasCopyright {
			c.add("cta-wave-profile", "CTA WAVE ProgramInformation requires Copyright")
		}
	}
	if len(mpd.Periods) != 1 {
		c.add("cta-wave-profile", fmt.Sprintf("CTA WAVE test-content media profile requires exactly one Period (got %d)", len(mpd.Periods)))
	}
	for pi, p := range mpd.Periods {
		pc := fmt.Sprintf("Period[%d]", pi)
		if len(p.AdaptationSets) != 1 {
			c.add("cta-wave-profile", fmt.Sprintf("%s: CTA WAVE test-content media profile requires exactly one AdaptationSet (got %d)", pc, len(p.AdaptationSets)))
		}
		for ai, as := range p.AdaptationSets {
			ac := fmt.Sprintf("%s AdaptationSet[%d]", pc, ai)
			for ri, rep := range as.Representations {
				rc := fmt.Sprintf("%s Representation[%d]", ac, ri)
				if rep.ID != "" {
					rc = fmt.Sprintf("%s Representation %q", ac, rep.ID)
				}
				if strings.TrimSpace(firstNonEmpty(rep.MimeType, as.MimeType)) == "" {
					c.add("cta-wave-profile", rc+": CTA WAVE Representation requires @mimeType")
				}
				if strings.TrimSpace(firstNonEmpty(rep.Codecs, as.Codecs)) == "" {
					c.add("cta-wave-profile", rc+": CTA WAVE Representation requires @codecs")
				}
				st := rep.SegmentTemplate
				if st == nil {
					st = as.SegmentTemplate
				}
				if st == nil {
					c.add("cta-wave-profile", rc+": CTA WAVE test content requires SegmentTemplate on AdaptationSet or Representation")
					continue
				}
				if strings.TrimSpace(st.StartNumber) != "" {
					c.add("cta-wave-profile", rc+": CTA WAVE SegmentTemplate@startNumber shall be absent")
				}
				if strings.TrimSpace(st.Initialization) == "" {
					c.add("cta-wave-profile", rc+": CTA WAVE SegmentTemplate requires @initialization")
				}
				if strings.TrimSpace(st.Media) == "" {
					c.add("cta-wave-profile", rc+": CTA WAVE SegmentTemplate requires @media")
				}
				if st.SegmentTimeline == nil {
					c.add("cta-wave-profile", rc+": CTA WAVE SegmentTemplate requires SegmentTimeline")
				}
			}
		}
	}
}

// validateHbbTVDVBWaveRules applies profile-specific constraints for HbbTV
// 1.5 (DASH-IF schematron HbbTV rules), DVB-DASH (ETSI TS 103 285 V1.4.1
// clauses 4.2.2-4.2.9) and the CTA WAVE test-content media profile.
func validateHbbTVDVBWaveRules(c *vcollector, mpd *valMPD) {
	profiles := mpd.Profiles
	dvb := strings.Contains(profiles, dvbProfileURN)
	if strings.Contains(profiles, waveProfileURN) {
		validateWaveRules(c, mpd)
	}
	for pi, p := range mpd.Periods {
		pc := fmt.Sprintf("Period[%d]", pi)
		// HbbTV 1.5 profile checks (DASH-IF schematron).
		for ai, as := range p.AdaptationSets {
			ac := fmt.Sprintf("%s AdaptationSet[%d]", pc, ai)
			hbbtvAS := profileEffective(as.Profiles, mpd.Profiles, "", hbbtvProfileURN)
			if hbbtvAS {
				if strings.EqualFold(strings.TrimSpace(as.SubsegmentAlignment), "true") || strings.TrimSpace(as.SubsegmentAlignment) == "1" {
					c.add("hbbtv-profile", ac+": subsegmentAlignment=true is not part of the HbbTV profile")
				}
				switch strings.TrimSpace(as.SubsegmentStartsWithSAP) {
				case "1", "2":
					c.add("hbbtv-profile", ac+": subsegmentStartsWithSAP must not be 1 or 2 in the HbbTV profile")
				case "3":
					if len(as.Representations) <= 1 {
						c.add("hbbtv-profile", ac+": subsegmentStartsWithSAP=3 requires more than one Representation in the HbbTV profile")
					}
				}
				if strings.Contains(profiles, "http://dashif.org/guidelines/dash") && !dashTrue(as.SegmentAlignment) {
					c.add("hbbtv-profile", ac+": HbbTV with DASH-IF guideline requires @segmentAlignment=true")
				}
			}
			for ri, rep := range as.Representations {
				rc := fmt.Sprintf("%s Representation[%d]", ac, ri)
				if rep.ID != "" {
					rc = fmt.Sprintf("%s Representation %q", ac, rep.ID)
				}
				if !profileEffective(rep.Profiles, as.Profiles, mpd.Profiles, hbbtvProfileURN) {
					continue
				}
				if len(rep.BaseURLs) > 0 {
					c.add("hbbtv-profile", rc+": BaseURL element on Representation is not part of the HbbTV profile")
				}
				if strings.TrimSpace(as.SubsegmentStartsWithSAP) == "3" && rep.MediaStreamStructureID != "" {
					for rj, other := range as.Representations {
						if rj != ri && other.MediaStreamStructureID == rep.MediaStreamStructureID {
							c.add("hbbtv-profile", rc+": mediaStreamStructureId is duplicated with a sibling while subsegmentStartsWithSAP=3 in the HbbTV profile")
							break
						}
					}
				}
				if rep.SegmentTemplate == nil && as.SegmentTemplate == nil && p.SegmentTemplate == nil {
					c.add("hbbtv-profile", rc+": HbbTV profile requires SegmentTemplate on Period, AdaptationSet or Representation")
				}
			}
		}
		if !dvb {
			continue
		}
		// DVB-DASH constraints (ETSI TS 103 285 V1.4.1 clause 4.2).
		if p.SegmentList != nil {
			c.add("dvb-profile", pc+": Period.SegmentList shall not be present in the DVB-DASH profile")
		}
		if p.Href != "" && strings.TrimSpace(p.Actuate) != "" {
			c.add("dvb-profile", pc+": remote Period xlink:actuate shall not be present in the DVB-DASH profile")
		}
		validateDVBATO(c, pc, p.SegmentTemplate)
		for _, es := range mpd.EventStreams {
			if es.Href != "" && strings.TrimSpace(es.Actuate) != "onLoad" {
				c.add("dvb-profile", "MPD EventStream: remote xlink:actuate must be onLoad in the DVB-DASH profile")
			}
		}
		for _, es := range p.EventStreams {
			if es.Href != "" && strings.TrimSpace(es.Actuate) != "onLoad" {
				c.add("dvb-profile", pc+" EventStream: remote xlink:actuate must be onLoad in the DVB-DASH profile")
			}
		}
		for _, ct := range []string{"video", "audio"} {
			n, main := 0, false
			for _, as := range p.AdaptationSets {
				if strings.EqualFold(strings.TrimSpace(as.ContentType), ct) {
					n++
					if hasMainRole(&as) {
						main = true
					}
				}
			}
			if n > 1 && !main {
				c.add("dvb-profile", fmt.Sprintf("%s: multiple %s AdaptationSets require a Role main in the DVB-DASH profile", pc, ct))
			}
		}
		nLive, nVod := 0, 0
		for ai := range p.AdaptationSets {
			as := &p.AdaptationSets[ai]
			ac := fmt.Sprintf("%s AdaptationSet[%d]", pc, ai)
			if as.Href != "" && strings.TrimSpace(as.Actuate) != "onLoad" {
				c.add("dvb-profile", ac+": remote AdaptationSet xlink:actuate must be onLoad in the DVB-DASH profile")
			}
			validateDVBATO(c, ac, as.SegmentTemplate)
			asLive, asVod := 0, 0
			for ri := range as.Representations {
				rep := &as.Representations[ri]
				rc := fmt.Sprintf("%s Representation[%d]", ac, ri)
				if rep.ID != "" {
					rc = fmt.Sprintf("%s Representation %q", ac, rep.ID)
				}
				validateDVBATO(c, rc, rep.SegmentTemplate)
				eff := effectiveProfileValue(rep.Profiles, as.Profiles, mpd.Profiles)
				extLive := strings.Contains(eff, dvbExtLiveURN)
				extVod := strings.Contains(eff, dvbExtVodURN)
				switch {
				case extLive && extVod:
					c.add("dvb-profile", rc+": effective profiles declare both DVB live and on-demand extended profiles")
				case !extLive && !extVod:
					c.add("dvb-profile", rc+": effective profiles must include "+dvbExtLiveURN+" or "+dvbExtVodURN)
				case extLive:
					asLive++
					nLive++
				default:
					asVod++
					nVod++
				}
				hasTemplate := rep.SegmentTemplate != nil || as.SegmentTemplate != nil || p.SegmentTemplate != nil
				if extVod && (hasTemplate || rep.SegmentList != nil || as.SegmentList != nil) {
					c.add("dvb-profile", rc+": on-demand DVB-DASH Representation must use single-segment addressing without SegmentTemplate/SegmentList")
				}
				if extLive && rep.SegmentTemplate == nil && as.SegmentTemplate == nil {
					c.add("dvb-profile", rc+": live DVB-DASH Representation requires SegmentTemplate on AdaptationSet or Representation")
				}
				mime := firstNonEmpty(rep.MimeType, as.MimeType)
				if !dvbMimeOK(mime) {
					c.add("dvb-profile", fmt.Sprintf("%s: DVB-DASH @mimeType %q must start with video/mp4, audio/mp4, application/mp4 or text/mp4", rc, mime))
				}
			}
			if asVod > 0 {
				if as.SegmentTemplate != nil || as.SegmentList != nil {
					c.add("dvb-profile", ac+": on-demand DVB-DASH AdaptationSet must not contain SegmentTemplate or SegmentList")
				}
				for ri := range as.Representations {
					rep := &as.Representations[ri]
					rc := fmt.Sprintf("%s Representation[%d]", ac, ri)
					if rep.ID != "" {
						rc = fmt.Sprintf("%s Representation %q", ac, rep.ID)
					}
					if len(rep.BaseURLs) == 0 {
						c.add("dvb-profile", rc+": on-demand DVB-DASH Representation requires BaseURL")
					}
					if rep.SegmentTemplate != nil || rep.SegmentList != nil {
						c.add("dvb-profile", rc+": on-demand DVB-DASH Representation must not contain SegmentTemplate or SegmentList")
					}
				}
				if len(as.Representations) > 1 {
					if !dashTrue(as.SubsegmentAlignment) {
						c.add("dvb-profile", ac+": on-demand DVB-DASH AdaptationSet with multiple Representations requires @subsegmentAlignment=true")
					}
					sap := strings.TrimSpace(as.SubsegmentStartsWithSAP)
					if sap != "1" && sap != "2" {
						c.add("dvb-profile", ac+": on-demand DVB-DASH AdaptationSet with multiple Representations requires @subsegmentStartsWithSAP 1 or 2")
					}
				}
			}
			if asLive > 0 {
				if len(as.Representations) > 1 {
					if !dashTrue(as.SegmentAlignment) {
						c.add("dvb-profile", ac+": live DVB-DASH AdaptationSet with multiple Representations requires @segmentAlignment=true")
					}
					sap := strings.TrimSpace(as.StartWithSAP)
					if sap != "1" && sap != "2" {
						c.add("dvb-profile", ac+": live DVB-DASH AdaptationSet with multiple Representations requires @startWithSAP 1 or 2")
					}
					if strings.TrimSpace(mpd.MaxSegmentDuration) == "" && !strings.EqualFold(strings.TrimSpace(mpd.Type), "static") {
						c.add("dvb-profile", ac+": live DVB-DASH AdaptationSet with multiple Representations requires MPD@maxSegmentDuration or a static MPD")
					}
				}
			}
			if asLive > 0 && asVod > 0 {
				c.add("dvb-profile", ac+": AdaptationSet mixes live and on-demand DVB-DASH Representations")
			}
		}
		if nLive > 0 && nVod > 0 {
			c.add("dvb-profile", pc+": Period mixes live and on-demand DVB-DASH Representations")
		}
		if nVod > 0 && p.SegmentTemplate != nil {
			c.add("dvb-profile", pc+": Period.SegmentTemplate shall not be present in an on-demand DVB-DASH Period")
		}
	}
}
