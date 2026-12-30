package engine

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"liveprobe/internal/hls"
	"liveprobe/internal/model"
	"liveprobe/internal/netx"
)

func shortStr(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

func kv(k, v string) model.KV { return model.KV{Key: k, Value: v} }

func fmtBytesN(n int64) string { return FormatBytes(n) }

func manifestHead(dir string, meta *netx.Meta, fetchMs float64, size int, raw string) []model.ManifestSection {
	rows := []model.KV{}
	if meta != nil {
		rows = append(rows,
			kv("HTTP status", fmt.Sprintf("%d", meta.Status)),
			kv("Protocol", meta.Header.Get(":status")+meta.TransferEncoding+meta.Header.Get("Server")),
			kv("Content-Type", meta.ContentType),
			kv("Cache", meta.CacheStatus),
			kv("Transfer-Encoding", firstNonEmptyStr(meta.TransferEncoding, "not chunked")),
			kv("Content-Encoding", firstNonEmptyStr(meta.ContentEncoding, "identity")),
			kv("ETag", shortStr(meta.ETag, 60)),
			kv("Last-Modified", meta.LastModified),
		)
		rows[1].Value = strings.TrimSpace(meta.TransferEncoding + " " + meta.Header.Get("Server"))
	}
	rows = append(rows,
		kv("Size", fmt.Sprintf("%s (%d bytes)", fmtBytesN(int64(size)), size)),
		kv("Fetch time", fmt.Sprintf("%.1f ms", fetchMs)),
	)
	return []model.ManifestSection{{Title: dir, Rows: rows}}
}

func firstNonEmptyStr(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func buildHLSMasterInfo(m *hls.Master, meta *netx.Meta, base, raw string, st *hlsSteeringState) *model.ManifestInfo {
	fetchMs := 0.0
	status := 200
	if meta != nil {
		fetchMs = float64(meta.Duration.Microseconds()) / 1000.0
		status = meta.Status
	}
	info := &model.ManifestInfo{
		ID: "root", Protocol: "hls", Kind: "master", Title: "Master playlist", URL: base, FinalURL: base,
		FetchedAt: time.Now(), FetchMs: fetchMs, Size: len(raw), HTTPStatus: status, Raw: truncateRaw(raw),
	}
	if meta != nil {
		info.ETag = meta.ETag
	}
	pRows := []model.KV{
		kv("URL", base),
		kv("Version", fmt.Sprintf("%d", m.Version)),
		kv("Type", "Master / multivariant"),
		kv("Variants", fmt.Sprintf("%d", len(m.Variants))),
		kv("I-frame playlists", fmt.Sprintf("%d", len(m.IFrameVariants))),
		kv("Media renditions", fmt.Sprintf("%d", len(m.Media))),
		kv("Independent segments", yesNo(m.IndependentSegments)),
	}
	if m.Start != nil {
		pRows = append(pRows, kv("Start", fmt.Sprintf("%.3fs precise=%v", m.Start.TimeOffset, m.Start.Precise)))
	}
	if len(m.SessionData) > 0 {
		pRows = append(pRows, kv("Session data", fmt.Sprintf("%d entries", len(m.SessionData))))
	}
	if len(m.SessionKeys) > 0 {
		pRows = append(pRows, kv("Session keys", fmt.Sprintf("%d", len(m.SessionKeys))))
	}
	info.Sections = append(info.Sections, model.ManifestSection{Title: "Playlist", Rows: pRows})
	var vRows []model.KV
	for i, v := range m.Variants {
		name := fmt.Sprintf("#%d %s", i, strings.TrimSpace(v.Resolution))
		if v.Width == 0 {
			name = fmt.Sprintf("#%d", i)
		}
		val := fmt.Sprintf("BW %.2f Mbps", float64(v.Bandwidth)/1e6)
		if v.AvgBandwidth > 0 {
			val += fmt.Sprintf(" avg %.2f", float64(v.AvgBandwidth)/1e6)
		}
		if v.FrameRate > 0 {
			val += fmt.Sprintf(" %.3gfps", v.FrameRate)
		}
		if v.Codecs != "" {
			val += " " + v.Codecs
		}
		if v.Audio != "" {
			val += " AUDIO=" + v.Audio
		}
		if v.Video != "" {
			val += " VIDEO=" + v.Video
		}
		vRows = append(vRows, kv(name, val))
	}
	if len(vRows) > 0 {
		info.Sections = append(info.Sections, model.ManifestSection{Title: "Variants", Rows: vRows})
	}
	var mRows []model.KV
	for _, md := range m.Media {
		val := md.GroupID + "/" + md.Name
		if md.Language != "" {
			val += " [" + md.Language + "]"
		}
		if md.Channels != "" {
			val += " ch=" + md.Channels
		}
		if md.Default {
			val += " DEFAULT"
		}
		if md.AutoSelect {
			val += " AUTOSELECT"
		}
		if md.Forced {
			val += " FORCED"
		}
		if md.URI == "" {
			val += " (in-band, no URI)"
		} else {
			val += " → " + shortStr(md.URI, 80)
		}
		mRows = append(mRows, kv(md.Type, val))
	}
	if len(mRows) > 0 {
		info.Sections = append(info.Sections, model.ManifestSection{Title: "Renditions", Rows: mRows})
	}
	if len(m.SessionData) > 0 {
		var sRows []model.KV
		for k, v := range m.SessionData {
			sRows = append(sRows, kv(k, shortStr(v, 90)))
		}
		info.Sections = append(info.Sections, model.ManifestSection{Title: "Session data", Rows: sRows})
	}
	if m.Steering != nil {
		initPw := m.Steering.PathwayID
		if initPw == "" {
			initPw = "— (optional)"
		}
		csRows := []model.KV{
			kv("Server URI", shortStr(m.Steering.ServerURI, 100)),
			kv("Initial pathway", initPw),
		}
		if st != nil {
			if st.currentPathway != "" {
				csRows = append(csRows, kv("Applied pathway", st.currentPathway))
			}
			if len(st.priority) > 0 {
				csRows = append(csRows, kv("Pathway priority", strings.Join(st.priority, " → ")))
			}
			if len(st.available) > 0 {
				csRows = append(csRows, kv("Recognized pathways", strings.Join(st.available, ", ")))
			}
			if st.ttl > 0 {
				csRows = append(csRows, kv("TTL", fmt.Sprintf("%.3gs", st.ttl)))
			}
			if st.reloadURI != "" {
				csRows = append(csRows, kv("Reload URI", shortStr(st.reloadURI, 90)))
			} else if st.fetchURI != "" && st.fetchURI != st.masterServerURI {
				csRows = append(csRows, kv("Reload URI", shortStr(st.fetchURI, 90)))
			}
			if st.clones > 0 {
				csRows = append(csRows, kv("Pathway clones", fmt.Sprintf("%d", st.clones)))
			}
			if st.fetchCount > 0 {
				csRows = append(csRows, kv("Manifest fetches", fmt.Sprintf("%d", st.fetchCount)))
			}
			if st.gone {
				csRows = append(csRows, kv("State", "disabled after HTTP 410 Gone"))
			}
			if st.lastError != "" {
				csRows = append(csRows, kv("Error", st.lastError))
			}
		}
		info.Sections = append(info.Sections, model.ManifestSection{Title: "Content Steering", Rows: csRows})
		csStatus := "yes"
		csDetail := "configured"
		if st != nil {
			csDetail = st.featureDetail()
			if st.lastError != "" {
				csStatus = "warn"
			}
		}
		info.Features = append(info.Features, model.Feature{Name: "Content Steering", Status: csStatus, Detail: csDetail})
	}
	info.Features = append(info.Features, model.Feature{Name: "ABR", Status: map[bool]string{true: "yes", false: "no"}[len(m.Variants) > 1], Detail: fmt.Sprintf("%d variants", len(m.Variants))})
	if len(m.IFrameVariants) > 0 {
		info.Features = append(info.Features, model.Feature{Name: "I-frame playlists", Status: "yes", Detail: fmt.Sprintf("%d", len(m.IFrameVariants))})
	}
	if len(m.ImageVariants) > 0 {
		var iRows []model.KV
		for i, iv := range m.ImageVariants {
			val := fmt.Sprintf("BW %.2f Mbps %s CODECS=%s", float64(iv.Bandwidth)/1e6, iv.Resolution, iv.Codecs)
			if iv.URI != "" {
				val += " → " + shortStr(iv.URI, 70)
			}
			iRows = append(iRows, kv(fmt.Sprintf("image #%d", i+1), val))
		}
		info.Sections = append(info.Sections, model.ManifestSection{Title: "Image playlists", Rows: iRows})
		info.Features = append(info.Features, model.Feature{Name: "Images / Thumbnails", Status: "yes", Detail: fmt.Sprintf("%d EXT-X-IMAGE-STREAM-INF", len(m.ImageVariants))})
	}
	hasAudio, hasSubs, hasCC := false, false, false
	for _, md := range m.Media {
		switch md.Type {
		case "AUDIO":
			hasAudio = true
		case "SUBTITLES":
			hasSubs = true
		case "CLOSED-CAPTIONS":
			hasCC = true
		}
	}
	if hasAudio {
		info.Features = append(info.Features, model.Feature{Name: "Alternate audio", Status: "yes"})
	}
	if hasSubs || hasCC {
		info.Features = append(info.Features, model.Feature{Name: "Subtitles / CC", Status: "yes"})
	}
	if len(m.SessionKeys) > 0 {
		info.Features = append(info.Features, model.Feature{Name: "Session encryption", Status: "warn", Detail: m.SessionKeys[0].Method})
	}
	return info
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

func buildHLSMediaInfo(r *hlsRunner, pl *hls.MediaPlaylist, raw string, meta *netx.Meta, base string, fetchMs float64, refresh int) *model.ManifestInfo {
	now := time.Now()
	info := &model.ManifestInfo{
		ID: "pl:" + r.vid, Protocol: "hls", Kind: "media", Title: r.name + " playlist", URL: base, FinalURL: base,
		Live: pl.Live(), FetchedAt: now, FetchMs: fetchMs, Size: len(raw), HTTPStatus: 200, Raw: truncateRaw(raw), RefreshNum: refresh,
	}
	if meta != nil {
		info.HTTPStatus = meta.Status
		info.ETag = meta.ETag
	}
	plType := "Media"
	if pl.Live() {
		plType = "Media / LIVE"
	} else if pl.PlaylistType == "VOD" || pl.EndList {
		plType = "Media / VOD"
	}
	partsInList, independentParts, gapParts := 0, 0, 0
	for _, s := range pl.Segments {
		for _, p := range s.Parts {
			partsInList++
			if p.Independent {
				independentParts++
			}
			if p.Gap {
				gapParts++
			}
		}
	}
	for _, p := range pl.TrailingParts {
		partsInList++
		if p.Independent {
			independentParts++
		}
		if p.Gap {
			gapParts++
		}
	}
	rows := []model.KV{
		kv("Playlist", fmt.Sprintf("%s  (refresh #%d)", plType, refresh)),
		kv("Version", fmt.Sprintf("%d", pl.Version)),
		kv("Target duration", fmt.Sprintf("%.3fs", pl.TargetDuration)),
		kv("Media sequence", fmt.Sprintf("%d", pl.MediaSequence)),
		kv("Discontinuity sequence", fmt.Sprintf("%d", pl.DiscontinuitySequence)),
		kv("Playlist type", firstNonEmptyStr(pl.PlaylistType, "—")),
		kv("Endlist", yesNo(pl.EndList)),
		kv("Independent segments", yesNo(pl.IndependentSegments || r.e.hls.independent)),
		kv("I-frames only", yesNo(pl.IFramesOnly)),
		kv("Images only", yesNo(pl.ImagesOnly)),
		kv("Segments", fmt.Sprintf("%d (%d parts, %d independent parts)", len(pl.Segments), partsInList, independentParts)),
		kv("Trailing parts", fmt.Sprintf("%d", len(pl.TrailingParts))),
		kv("Prefetch items", fmt.Sprintf("%d", len(pl.Prefetch))),
		kv("Preload hints", fmt.Sprintf("%d", len(pl.PreloadHints))),
		kv("Rendition reports", fmt.Sprintf("%d", len(pl.RenditionReports))),
		kv("Date ranges", fmt.Sprintf("%d entries", len(pl.DateRanges))),
	}
	if pl.Start != nil {
		rows = append(rows, kv("Start", fmt.Sprintf("%.3fs precise=%v", pl.Start.TimeOffset, pl.Start.Precise)))
	}
	if pl.SkipSegments > 0 {
		rows = append(rows, kv("Skipped segments", fmt.Sprintf("%d (delta update)", pl.SkipSegments)))
	}
	if len(pl.RemovedDateRanges) > 0 {
		rows = append(rows, kv("Removed date ranges", fmt.Sprintf("%d (%s)", len(pl.RemovedDateRanges), strings.Join(pl.RemovedDateRanges, ", "))))
	}
	tiled := 0
	var firstTiles *hls.Tiles
	for i := range pl.Segments {
		if pl.Segments[i].Tiles != nil {
			tiled++
			if firstTiles == nil {
				firstTiles = pl.Segments[i].Tiles
			}
		}
	}
	if tiled > 0 {
		rows = append(rows, kv("Tiled image sprites", fmt.Sprintf("%d segment(s)", tiled)))
		if firstTiles != nil {
			rows = append(rows, kv("First EXT-X-TILES", fmt.Sprintf("LAYOUT=%s tile=%dx%d DURATION=%.3fs", firstTiles.Layout, firstTiles.Width, firstTiles.Height, firstTiles.Duration)))
		}
	}
	if pl.TwitchLiveSequence > 0 || pl.TwitchElapsedSecs > 0 || pl.TwitchTotalSecs > 0 {
		rows = append(rows,
			kv("Twitch live sequence", fmt.Sprintf("%d", pl.TwitchLiveSequence)),
			kv("Twitch elapsed", fmt.Sprintf("%.3fs", pl.TwitchElapsedSecs)),
			kv("Twitch total", fmt.Sprintf("%.3fs", pl.TwitchTotalSecs)),
		)
	}
	info.Sections = append(info.Sections, model.ManifestSection{Title: "Playlist", Rows: rows})

	var llRows []model.KV
	if pl.PartTarget > 0 {
		llRows = append(llRows, kv("PART-TARGET", fmt.Sprintf("%.3fs", pl.PartTarget)))
	}
	if sc := pl.ServerControl; sc != nil {
		llRows = append(llRows,
			kv("CAN-BLOCK-RELOAD", yesNo(sc.CanBlockReload)),
			kv("CAN-SKIP-UNTIL", fmt.Sprintf("%.3fs", sc.CanSkipUntil)),
			kv("CAN-SKIP-DATERANGES", yesNo(sc.CanSkipDateRanges)),
			kv("HOLD-BACK", fmt.Sprintf("%.3fs", sc.HoldBack)),
			kv("PART-HOLD-BACK", fmt.Sprintf("%.3fs", sc.PartHoldBack)),
		)
	}
	if len(pl.Prefetch) > 0 {
		tag := pl.PrefetchTag
		if tag == "" {
			tag = "#EXT-X-PREFETCH"
		}
		llRows = append(llRows, kv("LHLS PREFETCH", fmt.Sprintf("%d upcoming segments (%s)", len(pl.Prefetch), tag)))
	}
	for _, h := range pl.PreloadHints {
		desc := h.Type
		if h.HasRangeStart {
			if h.HasRangeLen {
				desc += fmt.Sprintf(" range %d+%d", h.RangeStart, h.RangeLength)
			} else {
				desc += fmt.Sprintf(" range %d- (open)", h.RangeStart)
			}
		}
		llRows = append(llRows, kv("PRELOAD-HINT", desc+" "+shortStr(h.URI, 70)))
	}
	if len(llRows) > 0 {
		info.Sections = append(info.Sections, model.ManifestSection{Title: "Low latency", Rows: llRows})
	}
	// Live edge.
	var edgeRows []model.KV
	if !pl.LastPDT.IsZero() {
		age := now.Sub(pl.LastPDTEnd)
		edgeRows = append(edgeRows,
			kv("Last PDT", pl.LastPDT.Format("2006-01-02 15:04:05.000 MST")),
			kv("Last PDT end", pl.LastPDTEnd.Format("15:04:05.000 MST")),
			kv("Edge age", fmt.Sprintf("%.0f ms since last listed media", float64(age.Microseconds())/1000.0)),
		)
	} else {
		edgeRows = append(edgeRows, kv("PDT", "not present"))
	}
	if len(pl.RenditionReports) > 0 {
		rr := pl.RenditionReports[0]
		v := "URI " + shortStr(rr.URI, 50)
		if rr.HasMSN {
			v += fmt.Sprintf(" LAST-MSN=%d", rr.LastMSN)
		}
		if rr.HasPart {
			v += fmt.Sprintf(" LAST-PART=%d", rr.LastPart)
		}
		edgeRows = append(edgeRows, kv("First rendition report", v))
	}
	info.Sections = append(info.Sections, model.ManifestSection{Title: "Live edge", Rows: edgeRows})

	// Encryption and structure.
	var secRows []model.KV
	if len(pl.Keys) == 0 {
		secRows = append(secRows, kv("Encryption", "none (clear)"))
	} else {
		for i, k := range pl.Keys {
			val := fmt.Sprintf("%s format=%s", k.Method, firstNonEmptyStr(k.KeyFormat, "identity"))
			if k.IV != "" {
				val += " IV=" + k.IV
			}
			secRows = append(secRows, kv(fmt.Sprintf("EXT-X-KEY[%d]", i), shortStr(val, 80)))
		}
	}
	if pl.Map != nil {
		mp := pl.Map.URI
		if pl.Map.ByteRange != nil {
			mp += " @" + pl.Map.ByteRange.String()
		}
		secRows = append(secRows, kv("EXT-X-MAP", shortStr(mp, 90)))
	}
	if gapParts > 0 {
		secRows = append(secRows, kv("GAP parts", fmt.Sprintf("%d", gapParts)))
	}
	if len(pl.UnknownTags) > 0 {
		seen := map[string]bool{}
		var tags []string
		for _, t := range pl.UnknownTags {
			if !seen[t] {
				seen[t] = true
				tags = append(tags, t)
			}
		}
		secRows = append(secRows, kv("Other EXT tags", shortStr(strings.Join(tags, " "), 120)))
	}
	info.Sections = append(info.Sections, model.ManifestSection{Title: "Structure & security", Rows: secRows})

	if len(pl.DateRanges) > 0 {
		var drRows []model.KV
		for i, dr := range pl.DateRanges {
			key := dr.ID
			if key == "" {
				key = fmt.Sprintf("DATERANGE #%d", i+1)
			}
			var parts []string
			if dr.Class != "" {
				parts = append(parts, "CLASS="+dr.Class)
			}
			if dr.HasStart {
				parts = append(parts, "START="+dr.StartDate.Format(time.RFC3339Nano))
			}
			if dr.HasEnd {
				parts = append(parts, "END="+dr.EndDate.Format(time.RFC3339Nano))
			}
			if dr.HasDuration {
				parts = append(parts, fmt.Sprintf("DURATION=%.3fs", dr.Duration))
			}
			if dr.HasPlanned {
				parts = append(parts, fmt.Sprintf("PLANNED=%.3fs", dr.PlannedDuration))
			}
			if dr.EndOnNext {
				parts = append(parts, "END-ON-NEXT=YES")
			}
			if dr.SCTE35Cmd != "" {
				parts = append(parts, "SCTE35-CMD="+shortStr(dr.SCTE35Cmd, 24))
			}
			if dr.SCTE35Out != "" {
				parts = append(parts, "SCTE35-OUT="+shortStr(dr.SCTE35Out, 24))
			}
			if dr.SCTE35In != "" {
				parts = append(parts, "SCTE35-IN="+shortStr(dr.SCTE35In, 24))
			}
			if in := dr.Interstitial; in != nil {
				if in.AssetURI != "" {
					parts = append(parts, "INTERSTITIAL="+shortStr(in.AssetURI, 40))
				}
				if in.AssetList != "" {
					parts = append(parts, "ASSET-LIST="+shortStr(in.AssetList, 40))
				}
				if in.HasResumeOffset {
					parts = append(parts, fmt.Sprintf("RESUME=%.2fs", in.ResumeOffset))
				}
				if in.HasPlayoutLimit {
					parts = append(parts, fmt.Sprintf("PLAYOUT-LIMIT=%.2fs", in.PlayoutLimit))
				}
				if len(in.Snap) > 0 {
					parts = append(parts, "SNAP="+strings.Join(in.Snap, ","))
				}
				if len(in.Restrict) > 0 {
					parts = append(parts, "RESTRICT="+strings.Join(in.Restrict, ","))
				}
				if in.HasSkipControlOffset {
					parts = append(parts, fmt.Sprintf("SKIP-OFFSET=%d", in.SkipControlOffset))
				}
				if in.HasSkipControlDuration {
					parts = append(parts, fmt.Sprintf("SKIP-DURATION=%d", in.SkipControlDuration))
				}
				if in.SkipControlLabelID != "" {
					parts = append(parts, "SKIP-LABEL="+in.SkipControlLabelID)
				}
				if in.ContentMayVary != "" {
					parts = append(parts, "MAY-VARY="+in.ContentMayVary)
				}
				if in.TimelineOccupies != "" {
					parts = append(parts, "TIMELINE-OCCUPIES="+in.TimelineOccupies)
				}
				if in.TimelineStyle != "" {
					parts = append(parts, "TIMELINE-STYLE="+in.TimelineStyle)
				}
			}
			if len(dr.ClientAttrs) > 0 {
				var ck []string
				for k := range dr.ClientAttrs {
					ck = append(ck, k)
				}
				sort.Strings(ck)
				for _, k := range ck {
					parts = append(parts, k+"="+shortStr(dr.ClientAttrs[k], 20))
				}
			}
			drRows = append(drRows, kv(key, shortStr(strings.Join(parts, " · "), 320)))
		}
		info.Sections = append(info.Sections, model.ManifestSection{Title: "Date ranges", Rows: drRows})
	}

	// Features local to this playlist.
	hasPrefetch := len(pl.Prefetch) > 0
	hasHints := len(pl.PreloadHints) > 0
	hasParts := pl.HasParts()
	blockReload := pl.ServerControl != nil && pl.ServerControl.CanBlockReload
	info.Features = append(info.Features,
		model.Feature{Name: "Parts", Status: map[bool]string{true: "yes", false: "no"}[hasParts], Detail: fmt.Sprintf("%d parts", partsInList)},
		model.Feature{Name: "Blocking reload", Status: map[bool]string{true: "yes", false: "no"}[blockReload]},
		model.Feature{Name: "Preload hints", Status: map[bool]string{true: "yes", false: "no"}[hasHints]},
		model.Feature{Name: "Prefetch", Status: map[bool]string{true: "yes", false: "no"}[hasPrefetch]},
	)
	if len(pl.DateRanges) > 0 {
		info.Features = append(info.Features, model.Feature{Name: "Date ranges", Status: "yes", Detail: fmt.Sprintf("%d entries", len(pl.DateRanges))})
		interstitialCount := 0
		for _, dr := range pl.DateRanges {
			if dr.Interstitial != nil {
				interstitialCount++
			}
		}
		if interstitialCount > 0 {
			info.Features = append(info.Features, model.Feature{Name: "Interstitials", Status: "yes", Detail: fmt.Sprintf("%d tag(s)", interstitialCount)})
		}
	}
	if pl.Map != nil {
		info.Features = append(info.Features, model.Feature{Name: "Container", Status: "info", Detail: "fMP4/CMAF (EXT-X-MAP)"})
	} else if len(pl.Segments) > 0 {
		if hintForContainer(pl.Segments[len(pl.Segments)-1].URI) == "ts" {
			info.Features = append(info.Features, model.Feature{Name: "Container", Status: "info", Detail: "MPEG-TS"})
		} else {
			info.Features = append(info.Features, model.Feature{Name: "Container", Status: "info", Detail: "fMP4/unknown"})
		}
	}
	if len(pl.Keys) > 0 {
		info.Features = append(info.Features, model.Feature{Name: "Encrypted", Status: "warn", Detail: pl.Keys[len(pl.Keys)-1].Method})
	}
	return info
}
