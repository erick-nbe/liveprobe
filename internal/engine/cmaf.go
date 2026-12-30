package engine

import (
	"fmt"
	"strings"

	"liveprobe/internal/media"
	"liveprobe/internal/model"
)

func brandIn(list []string, want string) bool {
	for _, b := range list {
		if strings.EqualFold(strings.TrimSpace(b), want) {
			return true
		}
	}
	return false
}

func brandList(list []string) string {
	seen := map[string]bool{}
	var out []string
	for _, b := range list {
		b = strings.TrimSpace(b)
		if b == "" || seen[b] {
			continue
		}
		seen[b] = true
		out = append(out, b)
	}
	if len(out) == 0 {
		return "(none)"
	}
	return strings.Join(out, ",")
}

// checkCMAFMediaLocked validates segment-level CMAF constraints for variants
// whose effective DASH profile includes urn:mpeg:dash:profile:cmaf:2019:
// ftyp/styp structural brands and sidx reference/SAP/timescale rules from
// ISO/IEC 23009-1 clause 8.12.4.2.
func (e *Engine) checkCMAFMediaLocked(vs *variantState, res *model.SegmentResult, initData *media.InitData) {
	if !vs.cmafProfile || res == nil || !res.Valid {
		return
	}
	vid := vs.snap.ID
	name := vs.snap.Name
	switch res.Kind {
	case model.KindInit:
		if res.Container != "fMP4" {
			e.addIssueLocked(model.SevWarn, "cmaf-brand", vid, "init",
				fmt.Sprintf("%s: CMAF init is %s, not an fMP4/CMAF header", name, res.Container))
		} else {
			brands := append([]string{res.Brand}, res.Brands...)
			if !brandIn(brands, "cmfc") && !brandIn(brands, "cmf2") {
				e.addIssueLocked(model.SevWarn, "cmaf-brand", vid, "init",
					fmt.Sprintf("%s: CMAF init ftyp brands %s lack structural brand cmfc/cmf2", name, brandList(brands)))
			}
		}
	case model.KindSegment:
		if res.Container == "fMP4" && len(res.Brands) > 0 && !brandIn(res.Brands, "msdh") && !brandIn(res.Brands, "msix") {
			e.addIssueLocked(model.SevWarn, "cmaf-brand", vid, "segment",
				fmt.Sprintf("%s: CMAF segment styp brands %s lack media segment brand msdh/msix", name, brandList(res.Brands)))
		}
	}
	if res.SidxCount > 0 {
		var parts []string
		if res.SidxRefs == 0 {
			parts = append(parts, "no subsegment references")
		}
		if res.SidxBadRefType > 0 {
			parts = append(parts, fmt.Sprintf("%d reference(s) with reference_type != 0", res.SidxBadRefType))
		}
		if res.SidxNotSAP > 0 {
			parts = append(parts, fmt.Sprintf("%d reference(s) with starts_with_SAP=0", res.SidxNotSAP))
		}
		if res.SidxBadSAPType > 0 {
			parts = append(parts, fmt.Sprintf("%d reference(s) with SAP_type not 1/2", res.SidxBadSAPType))
		}
		if res.SidxBadSAPDelta > 0 {
			parts = append(parts, fmt.Sprintf("%d reference(s) with SAP_delta_time != 0", res.SidxBadSAPDelta))
		}
		if res.SidxTimescale > 0 && initData != nil && len(initData.Tracks) > 0 {
			var match *model.Track
			for i := range initData.Tracks {
				if initData.Tracks[i].TrackID == res.SidxRefID {
					match = &initData.Tracks[i]
					break
				}
			}
			if match == nil {
				parts = append(parts, fmt.Sprintf("reference_ID %d does not match any init trackID", res.SidxRefID))
			} else if match.Timescale > 0 && match.Timescale != res.SidxTimescale {
				parts = append(parts, fmt.Sprintf("timescale %d != init track timescale %d", res.SidxTimescale, match.Timescale))
			}
		}
		if len(parts) > 0 {
			e.addIssueLocked(model.SevWarn, "cmaf-sidx", vid, res.Kind,
				fmt.Sprintf("%s: %s sidx violates CMAF rules: %s", name, res.Kind, strings.Join(parts, ", ")))
		}
	}
}
