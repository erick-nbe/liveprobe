package dash

import (
	"fmt"
	"strings"
)

// validateISOProfileRules applies profile-addressing rules from ISO/IEC
// 23009-1 clause 8 and DASH-IF IOP profiles that depend on @profiles values
// even when the DASH-IF guideline identifier is not present.
func validateISOProfileRules(c *vcollector, mpd *valMPD) {
	if mpd == nil {
		return
	}
	profiles := mpd.Profiles
	offDemand := strings.Contains(profiles, "urn:mpeg:dash:profile:isoff-on-demand:2011")
	extVod := strings.Contains(profiles, "urn:mpeg:dash:profile:isoff-ext-on-demand:2014")
	iopVod := strings.Contains(profiles, "http://dashif.org/guidelines/dash-if-ondemand")
	live := strings.Contains(profiles, "urn:mpeg:dash:profile:isoff-live:2011")
	extLive := strings.Contains(profiles, "urn:mpeg:dash:profile:isoff-ext-live:2014")
	guideline := strings.Contains(profiles, "http://dashif.org/guidelines/dash")
	dynamic := strings.EqualFold(strings.TrimSpace(mpd.Type), "dynamic")

	if dynamic && (offDemand || extVod || iopVod) {
		c.add("dash-profile", "on-demand profile (ISO/IOP on-demand or extended) requires MPD@type=static")
	}
	for pi := range mpd.Periods {
		p := &mpd.Periods[pi]
		pc := fmt.Sprintf("Period[%d]", pi)
		if offDemand || extVod || iopVod {
			if p.SegmentList != nil {
				c.add("dash-profile", pc+": on-demand profile forbids Period.SegmentList")
			}
			if p.SegmentTemplate != nil {
				c.add("dash-profile", pc+": on-demand profile forbids Period.SegmentTemplate")
			}
		}
		if extLive && p.SegmentList != nil && !guideline {
			c.add("dash-profile", pc+": extended live profile forbids Period.SegmentList")
		}
		if (extLive || extVod) && !guideline {
			nVideo, main := 0, false
			for ai := range p.AdaptationSets {
				as := &p.AdaptationSets[ai]
				if strings.EqualFold(strings.TrimSpace(as.ContentType), "video") {
					nVideo++
				}
				for _, r := range as.Roles {
					if r.SchemeIDURI == "urn:mpeg:dash:role:2011" && strings.TrimSpace(r.Value) == "main" {
						main = true
					}
				}
			}
			if nVideo > 1 && !main {
				c.add("dash-profile", fmt.Sprintf("%s: multiple video AdaptationSets require a Role main with extended profiles", pc))
			}
		}
		if !live {
			continue
		}
		for ai := range p.AdaptationSets {
			as := &p.AdaptationSets[ai]
			ac := fmt.Sprintf("%s AdaptationSet[%d]", pc, ai)
			for ri := range as.Representations {
				rep := &as.Representations[ri]
				eff := effectiveProfileValue(rep.Profiles, as.Profiles, mpd.Profiles)
				if !strings.Contains(eff, "urn:mpeg:dash:profile:isoff-live:2011") {
					continue
				}
				if rep.SegmentTemplate == nil && as.SegmentTemplate == nil && p.SegmentTemplate == nil {
					rc := fmt.Sprintf("%s Representation[%d]", ac, ri)
					if rep.ID != "" {
						rc = fmt.Sprintf("%s Representation %q", ac, rep.ID)
					}
					c.add("dash-profile", rc+": live profile Representation requires SegmentTemplate at Period, AdaptationSet or Representation level")
				}
			}
		}
	}
}

func isoDurationHasYearMonth(s string) bool {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "-")
	if !strings.HasPrefix(s, "P") {
		return false
	}
	body := s[1:]
	if i := strings.IndexByte(body, 'T'); i >= 0 {
		body = body[:i]
	}
	return strings.ContainsAny(body, "YM")
}
