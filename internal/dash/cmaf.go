package dash

import (
	"fmt"
	"strings"
)

const cmafProfileURN = "urn:mpeg:dash:profile:cmaf:2019"

// validateCMAFProfileRules applies the DASH CMAF profile constraints from
// ISO/IEC 23009-1 clause 8.12.4 (AdaptationSet/Representation level) when the
// CMAF core profile applies to the MPD, AdaptationSet or Representation.
func validateCMAFProfileRules(c *vcollector, mpd *valMPD) {
	if mpd == nil || !strings.Contains(mpd.Profiles, cmafProfileURN) {
		return
	}
	trueVal := func(v string) bool {
		s := strings.ToLower(strings.TrimSpace(v))
		return s == "true" || s == "1"
	}
	for pi := range mpd.Periods {
		p := &mpd.Periods[pi]
		pc := fmt.Sprintf("Period[%d]", pi)
		for ai := range p.AdaptationSets {
			as := &p.AdaptationSets[ai]
			ac := fmt.Sprintf("%s AdaptationSet[%d]", pc, ai)
			ct := strings.ToLower(strings.TrimSpace(as.ContentType))
			if ct == "" {
				c.add("cmaf-profile", ac+": DASH CMAF profile AdaptationSet requires @contentType")
			} else {
				allowed := []string{ct + "/mp4"}
				if ct == "text" {
					allowed = append(allowed, "application/mp4")
				}
				for ri := range as.Representations {
					rep := &as.Representations[ri]
					mime := strings.ToLower(strings.TrimSpace(firstNonEmpty(rep.MimeType, as.MimeType)))
					if mime == "" {
						c.add("cmaf-profile", fmt.Sprintf("%s Representation %q: DASH CMAF profile requires @mimeType", ac, rep.ID))
						continue
					}
					ok := false
					for _, a := range allowed {
						if mime == a || strings.HasPrefix(mime, a+",") || strings.HasPrefix(mime, a+";") {
							ok = true
							break
						}
					}
					if !ok {
						c.add("cmaf-profile", fmt.Sprintf("%s Representation %q: DASH CMAF profile @mimeType %q must match contentType %q (or application/mp4 for text)", ac, rep.ID, firstNonEmpty(rep.MimeType, as.MimeType), ct))
					}
				}
			}
			if !trueVal(as.SegmentAlignment) && !trueVal(as.SubsegmentAlignment) {
				c.add("cmaf-profile", ac+": DASH CMAF profile requires @segmentAlignment or @subsegmentAlignment true")
			}
			if sap := strings.TrimSpace(as.StartWithSAP); sap != "" && sap != "1" && sap != "2" {
				c.add("cmaf-profile", fmt.Sprintf("%s: DASH CMAF profile @startWithSAP %q must be 1 or 2", ac, as.StartWithSAP))
			}
			if cp := strings.TrimSpace(as.ContainerProfiles); cp != "" {
				found := false
				tokens := strings.FieldsFunc(cp, func(r rune) bool {
					return r == ',' || r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '\'' || r == '"'
				})
				for _, t := range tokens {
					if t == "cmfc" || t == "cmf2" {
						found = true
						break
					}
				}
				if !found {
					c.add("cmaf-profile", fmt.Sprintf("%s: @containerProfiles %q must include structural brand cmfc or cmf2", ac, cp))
				}
			}
			for ri := range as.Representations {
				rep := &as.Representations[ri]
				rc := fmt.Sprintf("%s Representation %q", ac, rep.ID)
				if sap := strings.TrimSpace(rep.StartWithSAP); sap != "" && sap != "1" && sap != "2" {
					c.add("cmaf-profile", fmt.Sprintf("%s: DASH CMAF profile @startWithSAP %q must be 1 or 2", rc, rep.StartWithSAP))
				}
				// Self-initializing media segment (SegmentBase) requires subsegmentStartsWithSAP 1 or 2.
				base := rep.SegmentBase
				if base == nil {
					base = as.SegmentBase
				}
				if base == nil {
					base = p.SegmentBase
				}
				if base != nil {
					sap := strings.TrimSpace(firstNonEmpty(rep.SubsegmentStartsWithSAP, as.SubsegmentStartsWithSAP))
					if sap != "1" && sap != "2" {
						c.add("cmaf-profile", fmt.Sprintf("%s: self-initializing DASH CMAF Representation requires @subsegmentStartsWithSAP 1 or 2", rc))
					}
				}
			}
		}
	}
}
