package engine

import (
	"fmt"
	"math"
	"strings"

	"liveprobe/internal/model"
)

// analyzeConformance builds the Apple HLS / DASH-IF conformance checklist from
// a completed snapshot (derived; never mutates engine state).
func analyzeConformance(s model.Snapshot) model.ConformanceReport {
	var rep model.ConformanceReport
	add := func(spec, id, req, status, detail string) {
		rep.Checks = append(rep.Checks, model.ConformanceCheck{
			Spec: spec, ID: id, Requirement: req, Status: status, Detail: detail,
		})
	}
	feat := map[string]model.Feature{}
	for _, f := range s.Features {
		feat[f.Name] = f
	}
	featExists := func(name string) (model.Feature, bool) {
		f, ok := feat[name]
		return f, ok
	}
	issues := map[string][]model.Issue{}
	for _, is := range s.Issues {
		issues[is.Code] = append(issues[is.Code], is)
	}
	issueCount := func(codes ...string) int {
		n := 0
		for _, c := range codes {
			n += len(issues[c])
		}
		return n
	}
	issueFirst := func(codes ...string) string {
		for _, c := range codes {
			if l := issues[c]; len(l) > 0 {
				return fmt.Sprintf("%s: %s", l[0].Code, l[0].Message)
			}
		}
		return ""
	}
	rootProtocol := ""
	for _, mf := range s.Manifests {
		if mf.ID == "root" {
			rootProtocol = strings.ToLower(mf.Protocol)
			break
		}
	}
	isHLS := strings.HasPrefix(strings.ToUpper(s.Head.Protocol), "HLS") ||
		strings.Contains(strings.ToUpper(s.Head.Protocol), "LHLS") || rootProtocol == "hls"
	isDASH := strings.HasPrefix(strings.ToUpper(s.Head.Protocol), "DASH") ||
		strings.Contains(strings.ToUpper(s.Head.Protocol), "DASH") || rootProtocol == "dash"
	if s.Status == "error" {
		spec := "Common"
		if isHLS {
			spec = "HLS"
		} else if isDASH {
			spec = "DASH-IF"
		}
		add(spec, "probe.availability", "Manifest/probe can be fetched and parsed", "fail", s.Error)
	} else if !isHLS && !isDASH {
		add("Common", "probe.protocol", "HLS or DASH manifest detected", "pending", "waiting for manifest classification")
	}

	// Helper checks shared by both specs.
	taskCheck := func(spec string) {
		if s.Stats.Completed == 0 {
			add(spec, "delivery.tasks", "Media resources are fetched and validated", "pending", "no completed download yet")
			return
		}
		bad := issueCount("fetch-failed", "invalid-media")
		if bad > 0 || s.Stats.Failed > 0 {
			add(spec, "delivery.tasks", "Media resources are fetched and validated", "fail",
				fmt.Sprintf("%d/%d tasks valid · %d failed · %s", s.Stats.Valid, s.Stats.Completed, s.Stats.Failed, issueFirst("fetch-failed", "invalid-media")))
			return
		}
		status := "pass"
		detail := fmt.Sprintf("%d/%d tasks valid", s.Stats.Valid, s.Stats.Completed)
		if issueCount("media-warning") > 0 {
			status = "warn"
			detail += " · " + issueFirst("media-warning")
		}
		add(spec, "delivery.tasks", "Media resources are fetched and validated", status, detail)
	}
	playlistCtx := func(spec string, hasTasks bool) {
		if issueCount("codec-mismatch", "resolution-mismatch", "fps-mismatch", "duration-mismatch") > 0 {
			add(spec, "manifest.declared-vs-measured", "Manifest codecs/resolution/FPS/duration match the media", "warn",
				issueFirst("codec-mismatch", "resolution-mismatch", "fps-mismatch", "duration-mismatch"))
		} else if hasTasks {
			add(spec, "manifest.declared-vs-measured", "Manifest codecs/resolution/FPS/duration match the media", "pass",
				"declared metadata matches measured bitstream")
		} else {
			add(spec, "manifest.declared-vs-measured", "Manifest codecs/resolution/FPS/duration match the media", "pending", "waiting for media samples")
		}
		if issueCount("timeline-gap", "timeline-overlap") > 0 {
			add(spec, "segment.timeline", "Consecutive segments have a continuous timeline", "fail",
				issueFirst("timeline-gap", "timeline-overlap"))
		} else if hasTasks {
			add(spec, "segment.timeline", "Consecutive segments have a continuous timeline", "pass",
				"no gaps or overlaps between probed segments")
		} else {
			add(spec, "segment.timeline", "Consecutive segments have a continuous timeline", "pending", "waiting for media segments")
		}
	}
	keyframeCheck := func(spec string) {
		full := 0
		for i := range s.Segments {
			r := &s.Segments[i]
			if r.Kind == model.KindSegment && r.VideoSamples > 0 {
				full++
			}
		}
		if full == 0 {
			if s.Stats.Completed == 0 {
				add(spec, "segment.random-access", "Full video segments start with a random-access picture", "pending", "no full video segment probed yet")
			} else {
				add(spec, "segment.random-access", "Full video segments start with a random-access picture", "n/a", "no full video segment with video samples")
			}
			return
		}
		if issueCount("keyframe-start", "part-independent") > 0 {
			add(spec, "segment.random-access", "Full video segments start with a random-access picture", "warn",
				issueFirst("keyframe-start", "part-independent"))
		} else {
			add(spec, "segment.random-access", "Full video segments start with a random-access picture", "pass",
				fmt.Sprintf("%d full segment(s) checked", full))
		}
	}
	encryptionCheck := func(spec string) {
		enc, hasEnc := featExists("Encryption")
		prot, hasProt := featExists("Content protection")
		clearKey, hasCK := featExists("ClearKey keys")
		cenc, hasCENC := featExists("CENC decryption")
		sampleAES, hasSAES := featExists("SAMPLE-AES decryption")
		if hasCENC && cenc.Status == "yes" {
			det := cenc.Detail
			if hasCK && clearKey.Detail != "" {
				det = clearKey.Detail + " · " + det
			}
			add(spec, "protection.decryption", "Encrypted content is handled or explicitly reported", "pass", det)
			return
		}
		if hasSAES && sampleAES.Status == "yes" {
			add(spec, "protection.decryption", "Encrypted content is handled or explicitly reported", "pass", sampleAES.Detail)
			return
		}
		if (hasEnc && enc.Status == "yes") || (hasProt && prot.Status == "yes") {
			det := enc.Detail
			if hasProt && prot.Detail != "" {
				det = prot.Detail
			}
			add(spec, "protection.decryption", "Encrypted content is handled or explicitly reported", "pass", det)
			return
		}
		if (hasEnc && enc.Status == "warn") || (hasProt && prot.Status == "warn") || s.Head.Encrypted {
			det := "encrypted content detected; DRM keys/CDM not available (detection/reporting only)"
			if hasProt && prot.Detail != "" {
				det = prot.Detail + " — " + det
			} else if hasEnc && enc.Detail != "" {
				det = enc.Detail + " — " + det
			}
			add(spec, "protection.decryption", "Encrypted content is handled or explicitly reported", "warn", det)
			return
		}
		add(spec, "protection.decryption", "Encrypted content is handled or explicitly reported", "n/a", "clear/unencrypted content")
	}
	steeringCheck := func(spec, prefix string) {
		f, ok := featExists("Content Steering")
		if !ok {
			add(spec, prefix+".steering", "Content Steering manifest/pathway selection works when offered", "n/a", "not present")
			return
		}
		if f.Status == "yes" {
			add(spec, prefix+".steering", "Content Steering manifest/pathway selection works when offered", "pass", f.Detail)
		} else {
			add(spec, prefix+".steering", "Content Steering manifest/pathway selection works when offered", "warn", f.Detail)
		}
	}
	abrCheck := func(spec string) {
		if len(s.ABR.Ladder) == 0 {
			add(spec, "abr.ladder", "ABR ladder is coherent (ordering, spacing, bitrate, GOP)", "n/a", "no ABR ladder discovered")
			return
		}
		if s.ABR.Warnings > 0 || s.ABR.Score < 90 {
			add(spec, "abr.ladder", "ABR ladder is coherent (ordering, spacing, bitrate, GOP)", "warn", s.ABR.Summary)
			return
		}
		add(spec, "abr.ladder", "ABR ladder is coherent (ordering, spacing, bitrate, GOP)", "pass", s.ABR.Summary)
	}
	lcevcCheck := func(spec string) {
		fe, hasE := featExists("LCEVC Enhancement")
		fs, hasS := featExists("LCEVC SEI")
		if !hasE && !hasS {
			add(spec, "lcevc.signalling", "LCEVC enhancement layer is validated when present", "n/a", "not present")
			return
		}
		if issueCount("lcevc-base-ref", "lcevc-samples", "lcevc-params", "lcevc-no-enhancement") > 0 {
			add(spec, "lcevc.signalling", "LCEVC enhancement layer is validated when present", "warn",
				issueFirst("lcevc-base-ref", "lcevc-samples", "lcevc-params", "lcevc-no-enhancement"))
			return
		}
		det := ""
		if hasE {
			det = fe.Detail
		} else {
			det = fs.Detail
		}
		add(spec, "lcevc.signalling", "LCEVC enhancement layer is validated when present", "pass", det)
	}

	if isHLS {
		// Apple HLS / RFC 8216bis.
		if len(s.Variants) > 0 {
			add("HLS", "hls.master", "Multivariant playlist parses with variants/renditions", "pass",
				fmt.Sprintf("%d variant(s)/rendition(s) discovered", len(s.Variants)))
		} else {
			add("HLS", "hls.master", "Multivariant playlist parses with variants/renditions", "fail", "no variants discovered")
		}
		var structIssues []model.Issue
		for _, is := range s.Issues {
			if is.Severity != model.SevWarn && is.Severity != model.SevError {
				continue
			}
			if strings.HasPrefix(is.Code, "hls-spec-") || is.Code == "llhls-partinf" || is.Code == "llhls-holdback" || is.Code == "hls-holdback" ||
				is.Code == "interstitial-asset-list" || is.Code == "interstitial-preload" {
				structIssues = append(structIssues, is)
			}
		}
		if len(structIssues) > 0 {
			add("HLS", "hls.playlist-structure", "Playlist tags and attributes follow RFC 8216bis constraints", "warn",
				fmt.Sprintf("%d structural violation(s) · %s: %s", len(structIssues), structIssues[0].Code, structIssues[0].Message))
		} else if s.Stats.PlaylistFetches > 0 || len(s.Manifests) > 0 {
			add("HLS", "hls.playlist-structure", "Playlist tags and attributes follow RFC 8216bis constraints", "pass",
				"no RFC 8216bis structural violations detected")
		} else {
			add("HLS", "hls.playlist-structure", "Playlist tags and attributes follow RFC 8216bis constraints", "pending",
				"waiting for playlist fetch")
		}
		if s.Head.Live {
			if s.Stats.PlaylistFetches > 0 {
				add("HLS", "hls.live-refresh", "Live playlists refresh (blocking reload or polling)", "pass",
					fmt.Sprintf("%d playlist fetch(es)", s.Stats.PlaylistFetches))
			} else {
				add("HLS", "hls.live-refresh", "Live playlists refresh (blocking reload or polling)", "pending", "waiting for playlist refresh")
			}
		} else {
			add("HLS", "hls.live-refresh", "Live playlists refresh (blocking reload or polling)", "n/a", "VOD/static playlist")
		}
		if f, ok := featExists("LL-HLS Parts"); ok && f.Status == "yes" {
			if issueCount("llhls-partinf", "llhls-holdback") > 0 {
				add("HLS", "hls.llhls-parts", "LL-HLS partial segments, PART-TARGET and hold-back are valid", "warn",
					issueFirst("llhls-partinf", "llhls-holdback"))
			} else {
				add("HLS", "hls.llhls-parts", "LL-HLS partial segments, PART-TARGET and hold-back are valid", "pass", f.Detail)
			}
		} else {
			add("HLS", "hls.llhls-parts", "LL-HLS partial segments, PART-TARGET and hold-back are valid", "n/a", "no LL-HLS parts")
		}
		if f, ok := featExists("Blocking Playlist Reload"); ok && f.Status == "yes" {
			add("HLS", "hls.blocking-reload", "Blocking playlist reload (CAN-BLOCK-RELOAD) supported", "pass", f.Detail)
		} else {
			add("HLS", "hls.blocking-reload", "Blocking playlist reload (CAN-BLOCK-RELOAD) supported", "n/a", "not advertised")
		}
		if f, ok := featExists("Preload Hints"); ok && f.Status == "yes" {
			add("HLS", "hls.preload-hints", "EXT-X-PRELOAD-HINT is parsed and fetched", "pass", f.Detail)
		} else {
			add("HLS", "hls.preload-hints", "EXT-X-PRELOAD-HINT is parsed and fetched", "n/a", "not advertised")
		}
		if f, ok := featExists("LHLS Prefetch"); ok && f.Status == "yes" {
			add("HLS", "hls.lhls-prefetch", "LHLS prefetch/chunked low-latency flow works when offered", "pass", f.Detail)
		} else {
			add("HLS", "hls.lhls-prefetch", "LHLS prefetch/chunked low-latency flow works when offered", "n/a", "not advertised")
		}
		if f, ok := featExists("I-frame playlists"); ok && f.Status == "yes" {
			add("HLS", "hls.iframe-playlists", "I-frame playlists are parsed/probed when offered", "pass", f.Detail)
		} else {
			add("HLS", "hls.iframe-playlists", "I-frame playlists are parsed/probed when offered", "n/a", "not present")
		}
		if f, ok := featExists("Content Steering"); ok {
			if f.Status == "yes" {
				add("HLS", "hls.steering", "EXT-X-CONTENT-STEERING pathway/clone/refresh handling works", "pass", f.Detail)
			} else {
				add("HLS", "hls.steering", "EXT-X-CONTENT-STEERING pathway/clone/refresh handling works", "warn", f.Detail)
			}
		} else {
			add("HLS", "hls.steering", "EXT-X-CONTENT-STEERING pathway/clone/refresh handling works", "n/a", "not present")
		}
		if f, ok := featExists("Images / Thumbnails"); ok && f.Status == "yes" {
			add("HLS", "hls.image-playlists", "Image media playlists/thumbnails are parsed when offered", "pass", f.Detail)
		} else {
			add("HLS", "hls.image-playlists", "Image media playlists/thumbnails are parsed when offered", "n/a", "not present")
		}
		if f, ok := featExists("Subtitles"); ok && f.Status == "yes" {
			add("HLS", "hls.subtitles", "Subtitle/closed-caption renditions are parsed when offered", "pass", f.Detail)
		} else {
			add("HLS", "hls.subtitles", "Subtitle/closed-caption renditions are parsed when offered", "n/a", "not present")
		}
		taskCheck("HLS")
		playlistCtx("HLS", s.Stats.Completed > 0)
		keyframeCheck("HLS")
		encryptionCheck("HLS")
		abrCheck("HLS")
		lcevcCheck("HLS")
	}

	if isDASH {
		// DASH-IF IOP / ISO 23009-1.
		if len(s.Variants) > 0 {
			kind := "static"
			if s.Head.Live {
				kind = "dynamic"
			}
			add("DASH-IF", "dash.mpd", "MPD parses with representations and addressing", "pass",
				fmt.Sprintf("%s MPD · %d representation(s)", kind, len(s.Variants)))
		} else {
			add("DASH-IF", "dash.mpd", "MPD parses with representations and addressing", "fail", "no representations discovered")
		}
		var dashStruct []model.Issue
		for _, is := range s.Issues {
			if is.Severity != model.SevWarn && is.Severity != model.SevError {
				continue
			}
			if strings.HasPrefix(is.Code, "dash-spec-") {
				dashStruct = append(dashStruct, is)
			}
		}
		if len(dashStruct) > 0 {
			add("DASH-IF", "dash.mpd-structure", "MPD elements and attributes follow ISO 23009-1 / DASH-IF constraints", "warn",
				fmt.Sprintf("%d structural violation(s) · %s: %s", len(dashStruct), dashStruct[0].Code, dashStruct[0].Message))
		} else if s.Stats.PlaylistFetches > 0 || len(s.Manifests) > 0 {
			add("DASH-IF", "dash.mpd-structure", "MPD elements and attributes follow ISO 23009-1 / DASH-IF constraints", "pass",
				"no ISO 23009-1 / DASH-IF structural violations detected")
		} else {
			add("DASH-IF", "dash.mpd-structure", "MPD elements and attributes follow ISO 23009-1 / DASH-IF constraints", "pending",
				"waiting for MPD fetch")
		}
		var addr []string
		for _, name := range []string{"SegmentTemplate", "SegmentList", "SegmentBase (sidx)", "Single-segment BaseURL"} {
			if f, ok := featExists(name); ok && (f.Status == "yes" || f.Status == "info") {
				addr = append(addr, name)
			}
		}
		if len(addr) > 0 {
			add("DASH-IF", "dash.segment-addressing", "Segment addressing mode is supported", "pass", strings.Join(addr, ", "))
		} else if s.Stats.Completed == 0 {
			add("DASH-IF", "dash.segment-addressing", "Segment addressing mode is supported", "pending", "waiting for segment scheduling")
		} else {
			add("DASH-IF", "dash.segment-addressing", "Segment addressing mode is supported", "fail", "no supported addressing mode detected")
		}
		if s.Head.Live {
			if f, ok := featExists("Dynamic MPD"); ok && f.Status == "yes" {
				if s.Stats.PlaylistFetches > 0 {
					add("DASH-IF", "dash.dynamic-refresh", "Dynamic MPD refreshes and respects availability windows", "pass", f.Detail)
				} else {
					add("DASH-IF", "dash.dynamic-refresh", "Dynamic MPD refreshes and respects availability windows", "pending", "waiting for MPD refresh")
				}
			} else {
				add("DASH-IF", "dash.dynamic-refresh", "Dynamic MPD refreshes and respects availability windows", "fail", "live stream without dynamic MPD handling")
			}
			if f, ok := featExists("UTCTiming"); ok && f.Status == "yes" {
				if strings.Contains(strings.ToLower(f.Detail), "local clock") {
					add("DASH-IF", "dash.utc-timing", "Clock synchronization via UTCTiming", "info", f.Detail)
				} else {
					add("DASH-IF", "dash.utc-timing", "Clock synchronization via UTCTiming", "pass", f.Detail)
				}
			} else {
				add("DASH-IF", "dash.utc-timing", "Clock synchronization via UTCTiming", "info", "UTCTiming not present (local clock)")
			}
			if f, ok := featExists("LL-DASH Chunked"); ok && f.Status == "yes" {
				add("DASH-IF", "dash.availability", "Low-latency availability (ATO/ATC, chunked CMAF) handled when offered", "pass", f.Detail)
			} else if f, ok := featExists("ServiceDescription / Latency"); ok {
				add("DASH-IF", "dash.availability", "Low-latency availability (ATO/ATC, chunked CMAF) handled when offered", "pass", f.Detail)
			} else {
				add("DASH-IF", "dash.availability", "Low-latency availability (ATO/ATC, chunked CMAF) handled when offered", "n/a", "not low-latency or ATO not present")
			}
		} else {
			add("DASH-IF", "dash.dynamic-refresh", "Dynamic MPD refreshes and respects availability windows", "n/a", "static MPD")
			add("DASH-IF", "dash.utc-timing", "Clock synchronization via UTCTiming", "n/a", "static MPD")
			add("DASH-IF", "dash.availability", "Low-latency availability (ATO/ATC, chunked CMAF) handled when offered", "n/a", "static MPD")
		}
		if f, ok := featExists("Multi-period"); ok && f.Status == "yes" {
			add("DASH-IF", "dash.multi-period", "Multi-period MPD handled when offered", "pass", f.Detail)
		} else {
			add("DASH-IF", "dash.multi-period", "Multi-period MPD handled when offered", "n/a", "single period")
		}
		if f, ok := featExists("EventStreams"); ok && f.Status == "yes" {
			add("DASH-IF", "dash.event-streams", "EventStream/Event side-loading and emsg exposure", "pass", f.Detail)
		} else {
			add("DASH-IF", "dash.event-streams", "EventStream/Event side-loading and emsg exposure", "n/a", "not present")
		}
		if f, ok := featExists("InbandEventStreams"); ok && f.Status == "yes" {
			add("DASH-IF", "dash.inband-events", "InbandEventStream/emsg events are parsed", "pass", f.Detail)
		} else {
			add("DASH-IF", "dash.inband-events", "InbandEventStream/emsg events are parsed", "n/a", "not present")
		}
		if f, ok := featExists("Resync"); ok && f.Status == "yes" {
			add("DASH-IF", "dash.resync", "Resync signalling parsed when offered", "pass", f.Detail)
		} else {
			add("DASH-IF", "dash.resync", "Resync signalling parsed when offered", "n/a", "not present")
		}
		if f, ok := featExists("XLink"); ok && (f.Status == "yes" || f.Status == "warn") {
			st := "pass"
			if f.Status == "warn" || strings.Contains(f.Detail, "failed") {
				st = "warn"
			}
			add("DASH-IF", "dash.xlink", "xlink onLoad/onRequest resolution works", st, f.Detail)
		} else {
			add("DASH-IF", "dash.xlink", "xlink onLoad/onRequest resolution works", "n/a", "not present")
		}
		steeringCheck("DASH-IF", "dash")
		if f, ok := featExists("MPD Patching"); ok && f.Status == "yes" {
			add("DASH-IF", "dash.mpd-patch", "MPD Patch location/validation/operations work", "pass", f.Detail)
		} else {
			add("DASH-IF", "dash.mpd-patch", "MPD Patch location/validation/operations work", "n/a", "PatchLocation not offered")
		}
		if f, ok := featExists("Images / Thumbnails"); ok && f.Status == "yes" {
			add("DASH-IF", "dash.thumbnails", "DASH thumbnail tiles/images are validated", "pass", f.Detail)
		} else {
			add("DASH-IF", "dash.thumbnails", "DASH thumbnail tiles/images are validated", "n/a", "no image representations")
		}
		hasSub := false
		for _, v := range s.Variants {
			if v.Kind == "subtitle" {
				hasSub = true
				break
			}
		}
		if hasSub {
			add("DASH-IF", "dash.subtitles", "WebVTT/TTML subtitle sidecars are parsed", "pass", "subtitle representation(s) probed")
		} else {
			add("DASH-IF", "dash.subtitles", "WebVTT/TTML subtitle sidecars are parsed", "n/a", "no subtitle representations")
		}
		taskCheck("DASH-IF")
		playlistCtx("DASH-IF", s.Stats.Completed > 0)
		keyframeCheck("DASH-IF")
		encryptionCheck("DASH-IF")
		abrCheck("DASH-IF")
		lcevcCheck("DASH-IF")
	}

	// Common checks.
	if s.Health.Checks > 0 || s.Stats.Completed > 0 {
		switch {
		case s.Health.Score >= 90:
			add("Common", "health.overall", "No error/warning health regressions", "pass",
				fmt.Sprintf("%d/100 %s (%d warnings, %d errors)", s.Health.Score, s.Health.Label, s.Health.Warnings, s.Health.Errors))
		case s.Health.Score >= 55:
			add("Common", "health.overall", "No error/warning health regressions", "warn",
				fmt.Sprintf("%d/100 %s (%d warnings, %d errors)", s.Health.Score, s.Health.Label, s.Health.Warnings, s.Health.Errors))
		default:
			add("Common", "health.overall", "No error/warning health regressions", "fail",
				fmt.Sprintf("%d/100 %s (%d warnings, %d errors)", s.Health.Score, s.Health.Label, s.Health.Warnings, s.Health.Errors))
		}
	}

	for _, c := range rep.Checks {
		switch c.Status {
		case "pass":
			rep.Passed++
		case "warn":
			rep.Warnings++
		case "fail":
			rep.Failed++
		case "info":
			rep.Info++
		case "n/a":
			rep.NotApplicable++
		case "pending":
			rep.Pending++
		}
	}
	applicable := rep.Passed + rep.Warnings + rep.Failed
	if applicable > 0 {
		rep.Score = int(math.Round(float64(rep.Passed) / float64(applicable) * 100))
	}
	rep.Summary = fmt.Sprintf("%d checks · %d pass · %d warn · %d fail · %d info · %d n/a · %d pending · score %d%%",
		len(rep.Checks), rep.Passed, rep.Warnings, rep.Failed, rep.Info, rep.NotApplicable, rep.Pending, rep.Score)
	return rep
}
