package engine

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"liveprobe/internal/dash"
	"liveprobe/internal/hls"
	"liveprobe/internal/model"
	"liveprobe/internal/netx"
)

// hlsSteeringState tracks the HLS Content Steering manifest lifecycle for a
// multivariant playlist. It is owned by the master refresh goroutine after
// setup (initial fetch runs synchronously during setupHLS).
type hlsSteeringState struct {
	masterServerURI string
	initialPathway  string
	fetchURI        string
	currentPathway  string
	available       []string
	priority        []string
	ttl             float64
	reloadURI       string
	clones          int
	response        *dash.ContentSteeringResponse
	lastError       string
	fetched         bool
	gone            bool
	nextFetch       time.Time
	fetchCount      int
	lastFetchAt     time.Time
	lastRequestURI  string
	notedErr        string
	switchFrom      string
	switchTo        string
	switched        bool
	penalized       map[string]time.Time
}

func newHLSContentSteering(cs *hls.ContentSteering) *hlsSteeringState {
	if cs == nil {
		return nil
	}
	return &hlsSteeringState{
		masterServerURI: cs.ServerURI,
		initialPathway:  cs.PathwayID,
		fetchURI:        cs.ServerURI,
	}
}

func hlsSteeringTTLDuration(sec float64) time.Duration {
	if sec <= 0 {
		sec = 300
	}
	return time.Duration(sec * float64(time.Second))
}

func (st *hlsSteeringState) featureDetail() string {
	if st == nil {
		return ""
	}
	var parts []string
	if st.currentPathway != "" {
		parts = append(parts, "pathway="+st.currentPathway)
	}
	if len(st.priority) > 0 {
		parts = append(parts, "priority="+strings.Join(st.priority, ","))
	}
	if st.ttl > 0 {
		parts = append(parts, fmt.Sprintf("ttl=%gs", st.ttl))
	}
	if st.clones > 0 {
		parts = append(parts, fmt.Sprintf("clones=%d", st.clones))
	}
	if len(st.available) > 1 {
		parts = append(parts, "available="+strings.Join(st.available, ","))
	}
	if st.fetchCount > 0 {
		parts = append(parts, fmt.Sprintf("fetches=%d", st.fetchCount))
	}
	if st.gone {
		parts = append(parts, "disabled=410")
	}
	if len(st.penalized) > 0 {
		var ps []string
		for id, until := range st.penalized {
			if until.After(time.Now()) {
				ps = append(ps, id)
			}
		}
		sort.Strings(ps)
		if len(ps) > 0 {
			parts = append(parts, "penalized="+strings.Join(ps, ","))
		}
	}
	if st.lastError != "" {
		parts = append(parts, "error="+st.lastError)
	}
	if len(parts) == 0 {
		return "configured"
	}
	return strings.Join(parts, " · ")
}

func validHLSPathwayID(id string) bool {
	if id == "" {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '-' || c == '_' {
			continue
		}
		return false
	}
	return true
}

func isAbsoluteHTTPOrData(ref string) bool {
	l := strings.ToLower(strings.TrimSpace(ref))
	return strings.HasPrefix(l, "http://") || strings.HasPrefix(l, "https://") || strings.HasPrefix(l, "data:")
}

func decodeHLSDataURI(raw string) ([]byte, error) {
	if len(raw) < 5 || !strings.EqualFold(raw[:5], "data:") {
		return nil, fmt.Errorf("not a data: URI")
	}
	rest := raw[5:]
	comma := strings.IndexByte(rest, ',')
	if comma < 0 {
		return nil, fmt.Errorf("data: URI missing comma")
	}
	meta, payload := rest[:comma], rest[comma+1:]
	if strings.Contains(strings.ToLower(meta), ";base64") {
		// Accept both padded and unpadded standard base64; URL-safe fallback.
		d, err := base64.StdEncoding.DecodeString(payload)
		if err == nil {
			return d, nil
		}
		d, err = base64.RawStdEncoding.DecodeString(strings.TrimRight(payload, "="))
		if err == nil {
			return d, nil
		}
		return base64.RawURLEncoding.DecodeString(strings.TrimRight(payload, "="))
	}
	s, err := url.PathUnescape(payload)
	if err != nil {
		return nil, err
	}
	return []byte(s), nil
}

func addHLSContentSteeringQuery(raw, pathway string, throughputBps float64) string {
	if raw == "" || strings.HasPrefix(strings.ToLower(raw), "data:") {
		return raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	q := u.Query()
	if pathway != "" {
		q.Set("_HLS_pathway", pathway)
	}
	if throughputBps > 0 {
		q.Set("_HLS_throughput", strconv.FormatInt(int64(throughputBps), 10))
	}
	u.RawQuery = q.Encode()
	return u.String()
}

func parseRetryAfterHeader(v string, now time.Time) time.Duration {
	v = strings.TrimSpace(v)
	if v == "" {
		return 30 * time.Second
	}
	if secs, err := strconv.Atoi(v); err == nil {
		d := time.Duration(secs) * time.Second
		if d < 0 {
			d = 0
		}
		return d
	}
	if t, err := http.ParseTime(v); err == nil {
		d := t.Sub(now)
		if d < 0 {
			d = 0
		}
		return d
	}
	return 30 * time.Second
}

// hlsPathway is one Content Steering pathway: the variant streams and the
// renditions referenced by them.
type hlsPathway struct {
	id       string
	variants []hls.Variant
	iframes  []hls.IFrameVariant
	media    []hls.Media
}

func variantMediaGroups(v hls.Variant) []string {
	var g []string
	for _, s := range []string{v.Audio, v.Video, v.Subtitles, v.ClosedCaptions} {
		if s = strings.TrimSpace(s); s != "" {
			g = append(g, s)
		}
	}
	return g
}

func applyHLSCloneURI(raw string, rep dash.URIReplacement, stableVariant, stableRendition string) string {
	if stableVariant != "" {
		if v := strings.TrimSpace(rep.PerVariantURIs[stableVariant]); v != "" {
			if isAbsoluteHTTPOrData(v) {
				return v
			}
			return resolveURLRef(raw, v)
		}
	}
	if stableRendition != "" {
		if v := strings.TrimSpace(rep.PerRenditionURIs[stableRendition]); v != "" {
			if isAbsoluteHTTPOrData(v) {
				return v
			}
			return resolveURLRef(raw, v)
		}
	}
	if strings.TrimSpace(raw) == "" {
		return raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	if host := strings.TrimSpace(rep.Host); host != "" {
		if strings.Contains(host, "://") {
			if hu, err := url.Parse(host); err == nil && hu.Host != "" {
				u.Host = hu.Host
			}
		} else {
			u.Host = host
		}
	}
	if len(rep.Params) > 0 {
		q := u.Query()
		keys := make([]string, 0, len(rep.Params))
		for k := range rep.Params {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if strings.TrimSpace(k) == "" {
				continue
			}
			q.Set(k, rep.Params[k])
		}
		u.RawQuery = q.Encode()
	}
	return u.String()
}

func hlsMediaKey(md hls.Media) string {
	return md.Type + "|" + md.GroupID + "|" + md.Name + "|" + md.StableRenditionID + "|" + md.URI
}

func mergeHLSMedia(lists ...[]hls.Media) []hls.Media {
	var out []hls.Media
	seen := map[string]bool{}
	for _, l := range lists {
		for _, md := range l {
			k := hlsMediaKey(md)
			if seen[k] {
				continue
			}
			seen[k] = true
			out = append(out, md)
		}
	}
	return out
}

// buildHLSMasterView synthetizes Content Steering pathways (including
// PATHWAY-CLONES with HOST/PARAMS/PER-VARIANT-URIS/PER-RENDITION-URIS) and
// returns the master view filtered to the selected pathway.
func buildHLSMasterView(m *hls.Master, resp *dash.ContentSteeringResponse, current, initial string) (hls.Master, string, []string) {
	if m == nil {
		return hls.Master{}, "", nil
	}
	if resp == nil && current == "" && initial == "" {
		return *m, "", nil
	}
	pathways := map[string]*hlsPathway{}
	baseOrder := []string{}
	ensure := func(id string) *hlsPathway {
		p := pathways[id]
		if p == nil {
			p = &hlsPathway{id: id}
			pathways[id] = p
			baseOrder = append(baseOrder, id)
		}
		return p
	}
	for _, v := range m.Variants {
		pid := v.Pathway()
		cp := v
		cp.PathwayID = pid
		p := ensure(pid)
		p.variants = append(p.variants, cp)
	}
	for _, iv := range m.IFrameVariants {
		pid := iv.Pathway()
		cp := iv
		cp.PathwayID = pid
		p := ensure(pid)
		p.iframes = append(p.iframes, cp)
	}
	if len(pathways) == 0 {
		return *m, "", nil
	}
	// Media renditions belong to the pathways whose variant streams reference
	// their GROUP-ID; renditions never referenced become a shared fallback.
	allGroups := map[string]bool{}
	for _, p := range pathways {
		for _, v := range p.variants {
			for _, g := range variantMediaGroups(v) {
				allGroups[g] = true
			}
		}
		for _, iv := range p.iframes {
			if g := strings.TrimSpace(iv.Video); g != "" {
				allGroups[g] = true
			}
		}
	}
	mediaByGroup := map[string][]hls.Media{}
	var unreferenced []hls.Media
	for _, md := range m.Media {
		g := strings.TrimSpace(md.GroupID)
		if g == "" || !allGroups[g] {
			unreferenced = append(unreferenced, md)
			continue
		}
		mediaByGroup[g] = append(mediaByGroup[g], md)
	}
	for _, p := range pathways {
		groups := map[string]bool{}
		for _, v := range p.variants {
			for _, g := range variantMediaGroups(v) {
				groups[g] = true
			}
		}
		for _, iv := range p.iframes {
			if g := strings.TrimSpace(iv.Video); g != "" {
				groups[g] = true
			}
		}
		seen := map[string]bool{}
		for _, md := range m.Media {
			g := strings.TrimSpace(md.GroupID)
			if !groups[g] {
				continue
			}
			k := hlsMediaKey(md)
			if seen[k] {
				continue
			}
			seen[k] = true
			p.media = append(p.media, md)
		}
	}
	available := append([]string(nil), baseOrder...)
	// Pathways created by clones are available for selection; clones may use
	// another clone defined earlier as their base.
	if resp != nil {
		for _, cl := range resp.PathwayClones {
			if !validHLSPathwayID(cl.ID) {
				continue
			}
			if _, exists := pathways[cl.ID]; exists {
				continue
			}
			base := pathways[cl.BaseID]
			if base == nil || (len(base.variants) == 0 && len(base.iframes) == 0) {
				continue
			}
			np := &hlsPathway{id: cl.ID}
			for _, v := range base.variants {
				nv := v
				nv.PathwayID = cl.ID
				nv.URI = applyHLSCloneURI(v.URI, cl.URIReplacement, v.StableVariantID, "")
				np.variants = append(np.variants, nv)
			}
			for _, iv := range base.iframes {
				niv := iv
				niv.PathwayID = cl.ID
				niv.URI = applyHLSCloneURI(iv.URI, cl.URIReplacement, iv.StableVariantID, "")
				np.iframes = append(np.iframes, niv)
			}
			for _, md := range base.media {
				nm := md
				nm.URI = applyHLSCloneURI(md.URI, cl.URIReplacement, "", md.StableRenditionID)
				np.media = append(np.media, nm)
			}
			pathways[cl.ID] = np
			available = append(available, cl.ID)
		}
	}
	try := func(id string) bool {
		p := pathways[id]
		return id != "" && p != nil && (len(p.variants) > 0 || len(p.iframes) > 0)
	}
	selected := ""
	if resp != nil {
		for _, id := range resp.PathwayPriority {
			if try(id) {
				selected = id
				break
			}
		}
	}
	if selected == "" && try(current) {
		selected = current
	}
	if selected == "" && try(initial) {
		selected = initial
	}
	if selected == "" && try(hls.DefaultPathwayID) {
		selected = hls.DefaultPathwayID
	}
	if selected == "" {
		ids := append([]string(nil), available...)
		sort.Strings(ids)
		for _, id := range ids {
			if try(id) {
				selected = id
				break
			}
		}
	}
	if selected == "" {
		return *m, "", nil
	}
	sort.Strings(available)
	sp := pathways[selected]
	view := *m
	view.Variants = append([]hls.Variant(nil), sp.variants...)
	view.IFrameVariants = append([]hls.IFrameVariant(nil), sp.iframes...)
	view.Media = mergeHLSMedia(sp.media, unreferenced)
	view.ImageVariants = append([]hls.ImageVariant(nil), m.ImageVariants...)
	return view, selected, available
}

func (st *hlsSteeringState) prunePenalties(now time.Time) {
	for id, until := range st.penalized {
		if !until.After(now) {
			delete(st.penalized, id)
		}
	}
}

func (st *hlsSteeringState) effectiveResponse(now time.Time) *dash.ContentSteeringResponse {
	if st == nil || st.response == nil {
		return nil
	}
	st.prunePenalties(now)
	if len(st.penalized) == 0 {
		return st.response
	}
	cp := *st.response
	cp.PathwayPriority = nil
	for _, id := range st.response.PathwayPriority {
		if _, bad := st.penalized[id]; bad {
			continue
		}
		cp.PathwayPriority = append(cp.PathwayPriority, id)
	}
	return &cp
}

func (st *hlsSteeringState) penalize(id string, now time.Time) {
	if id == "" {
		return
	}
	if st.penalized == nil {
		st.penalized = map[string]time.Time{}
	}
	st.penalized[id] = now.Add(120 * time.Second)
}

func (e *Engine) hlsMasterView(master *hls.Master, st *hlsSteeringState) hls.Master {
	if master == nil {
		return hls.Master{}
	}
	if st == nil {
		return *master
	}
	now := time.Now()
	st.prunePenalties(now)
	view, sel, avail := buildHLSMasterView(master, st.effectiveResponse(now), st.currentPathway, st.initialPathway)
	if sel != "" {
		st.currentPathway = sel
	}
	if len(avail) > 0 {
		st.available = avail
	}
	return view
}

// refreshHLSSteering fetches/parses the steering manifest and re-evaluates the
// pathway selection. It keeps the previous response and pathway on errors and
// honors HTTP 410/429 semantics.
func (e *Engine) refreshHLSSteering(ctx context.Context, ms *hlsMasterState, master *hls.Master, initial bool) (fetched, changed bool) {
	st := ms.steering
	if st == nil || master == nil {
		return false, false
	}
	now := time.Now()
	if !initial && st.gone {
		return false, false
	}
	if strings.TrimSpace(st.fetchURI) == "" {
		st.fetchURI = st.masterServerURI
	}
	if strings.TrimSpace(st.fetchURI) == "" {
		st.lastError = "EXT-X-CONTENT-STEERING has no SERVER-URI"
		return false, false
	}
	requestURI := st.fetchURI
	st.lastRequestURI = requestURI
	st.switchFrom, st.switchTo, st.switched = "", "", false

	var (
		body      []byte
		finalURI  string
		resp      *netx.ManifestResponse
		fetchErr  error
		retryHint time.Duration
		dataURI   = strings.HasPrefix(strings.ToLower(requestURI), "data:")
	)
	if dataURI {
		body, fetchErr = decodeHLSDataURI(requestURI)
		finalURI = requestURI
	} else {
		pathway := st.currentPathway
		if pathway == "" {
			pathway = st.initialPathway
		}
		if pathway == "" {
			pathway = hls.DefaultPathwayID
		}
		var throughput float64
		e.mu.RLock()
		throughput = e.st.Stats.SpeedBps
		e.mu.RUnlock()
		reqURL := addHLSContentSteeringQuery(requestURI, pathway, throughput)
		hdrs := http.Header{}
		hdrs.Set("Accept", "application/json, application/steering+json, */*;q=0.1")
		cctx, cancel := context.WithTimeout(ctx, e.cfg.PlaylistTimeout)
		resp, fetchErr = e.fetcher.FetchManifest(cctx, reqURL, "", hdrs)
		cancel()
		if resp != nil {
			body = resp.Body
			if resp.Meta != nil {
				finalURI = resp.Meta.FinalURL
			}
		}
		if finalURI == "" {
			finalURI = reqURL
		}
	}
	if fetchErr != nil {
		status := 0
		var he *netx.HTTPError
		if errors.As(fetchErr, &he) {
			status = he.Status
		} else if resp != nil && resp.Meta != nil {
			status = resp.Meta.Status
		}
		switch status {
		case http.StatusGone:
			st.gone = true
			st.lastError = "HTTP 410 Gone (Content Steering disabled)"
			st.nextFetch = time.Time{}
			return false, false
		case http.StatusTooManyRequests:
			if resp != nil && resp.Meta != nil {
				retryHint = parseRetryAfterHeader(resp.Meta.Header.Get("Retry-After"), now)
			} else {
				retryHint = 30 * time.Second
			}
			st.lastError = fmt.Sprintf("HTTP 429 Too Many Requests (retry after %s)", retryHint.Round(time.Millisecond))
			st.nextFetch = now.Add(retryHint)
			return false, false
		}
		st.lastError = "steering fetch failed: " + cleanNetErr(fetchErr)
		st.nextFetch = now.Add(hlsSteeringTTLDuration(st.ttl))
		return false, false
	}
	cr, perr := dash.ParseContentSteeringResponse(body)
	if perr != nil {
		st.lastError = perr.Error()
		st.nextFetch = now.Add(hlsSteeringTTLDuration(st.ttl))
		return false, false
	}
	st.response = cr
	st.fetched = true
	st.fetchCount++
	st.lastFetchAt = now
	st.lastError = ""
	st.priority = append([]string(nil), cr.PathwayPriority...)
	st.clones = len(cr.PathwayClones)
	ttl := cr.TTL
	if ttl <= 0 {
		ttl = 300
	}
	st.ttl = ttl
	if strings.TrimSpace(cr.ReloadURI) != "" {
		reload := strings.TrimSpace(cr.ReloadURI)
		if strings.HasPrefix(strings.ToLower(requestURI), "data:") && !isAbsoluteHTTPOrData(reload) {
			st.lastError = "invalid RELOAD-URI relative to data: SERVER-URI"
			st.fetchURI = requestURI
			st.reloadURI = ""
		} else {
			st.fetchURI = resolveURLRef(finalURI, reload)
			st.reloadURI = st.fetchURI
		}
	} else {
		st.fetchURI = requestURI
		st.reloadURI = ""
	}
	st.nextFetch = now.Add(hlsSteeringTTLDuration(ttl))
	prev := st.currentPathway
	if prev == "" && initial {
		prev = st.initialPathway
	}
	st.prunePenalties(now)
	_, sel, avail := buildHLSMasterView(master, st.effectiveResponse(now), st.currentPathway, st.initialPathway)
	if sel != "" {
		if prev != "" && prev != sel {
			changed = true
			st.switchFrom, st.switchTo, st.switched = prev, sel, true
		}
		st.currentPathway = sel
	}
	if len(avail) > 0 {
		st.available = avail
	}
	return true, changed
}

func (e *Engine) noteHLSSteeringIssue(ms *hlsMasterState, severity, code, message string) {
	if ms == nil {
		return
	}
	key := "hls-steering|" + ms.url + "|" + code
	e.mu.Lock()
	e.addIssueLocked(severity, code, "", key, message)
	e.version++
	e.mu.Unlock()
}

func (e *Engine) syncHLSSteeringAggregate(ms *hlsMasterState, master *hls.Master) {
	st := ms.steering
	e.mu.Lock()
	defer e.mu.Unlock()
	if st == nil {
		if master != nil && master.Steering != nil {
			e.hls.steering = true
			e.hls.steeringErr = "not initialized"
			e.hls.steeringDetail = ""
		} else {
			e.hls.steering = false
			e.hls.steeringErr = ""
			e.hls.steeringDetail = ""
		}
	} else {
		e.hls.steering = true
		e.hls.steeringErr = st.lastError
		e.hls.steeringDetail = st.featureDetail()
	}
	e.applyHLSFeaturesLocked()
	e.version++
}

// hlsSteeringTick checks the steering TTL during master refresh loops.
// dropFailedRunnersForView removes identity entries whose runner already
// exited in error so registerHLSMasterVariants starts a fresh runner for the
// failover pathway instead of only updating the URI of a dead runner.
func (e *Engine) dropFailedRunnersForView(ms *hlsMasterState, view *hls.Master) {
	if view == nil {
		return
	}
	ids := make([]string, 0, len(view.Variants)+len(view.Media))
	for _, v := range view.Variants {
		ids = append(ids, hlsStreamIdentity(v))
	}
	for _, iv := range view.IFrameVariants {
		ids = append(ids, hlsIFrameIdentity(iv))
	}
	for _, md := range view.Media {
		if strings.TrimSpace(md.URI) != "" {
			ids = append(ids, hlsMediaIdentity(md))
		}
	}
	for _, id := range ids {
		r := ms.runners[id]
		if r == nil {
			continue
		}
		e.mu.RLock()
		vs := e.variants[r.vid]
		failed := vs != nil && vs.snap.Status == "error"
		e.mu.RUnlock()
		if !failed {
			continue
		}
		delete(ms.runners, id)
		for u, rr := range ms.uriRunner {
			if rr == r {
				delete(ms.uriRunner, u)
			}
		}
	}
}

func (e *Engine) hlsCheckPathwayPenalty(ms *hlsMasterState, now time.Time) bool {
	st := ms.steering
	if st == nil || st.response == nil || ms.lastMaster == nil || st.currentPathway == "" {
		return false
	}
	st.prunePenalties(now)
	if until, ok := st.penalized[st.currentPathway]; ok && until.After(now) {
		return false
	}
	// Build the current pathway view regardless of the steering priority list
	// to discover its registered runner identities.
	respCur := *st.response
	respCur.PathwayPriority = nil
	curView, selCur, _ := buildHLSMasterView(ms.lastMaster, &respCur, st.currentPathway, st.initialPathway)
	if selCur == "" || selCur != st.currentPathway {
		return false
	}
	var ids []string
	for _, v := range curView.Variants {
		ids = append(ids, hlsStreamIdentity(v))
	}
	for _, iv := range curView.IFrameVariants {
		ids = append(ids, hlsIFrameIdentity(iv))
	}
	for _, md := range curView.Media {
		if strings.TrimSpace(md.URI) != "" {
			ids = append(ids, hlsMediaIdentity(md))
		}
	}
	if len(ids) == 0 {
		return false
	}
	allErr := true
	seen := 0
	e.mu.RLock()
	for _, id := range ids {
		r := ms.runners[id]
		if r == nil {
			continue
		}
		seen++
		vs := e.variants[r.vid]
		if vs == nil || vs.snap.Status != "error" {
			allErr = false
			break
		}
	}
	e.mu.RUnlock()
	if !allErr || seen == 0 {
		return false
	}
	old := st.currentPathway
	st.penalize(old, now)
	newView := e.hlsMasterView(ms.lastMaster, st)
	newSel := st.currentPathway
	e.syncHLSSteeringAggregate(ms, ms.lastMaster)
	if newSel == "" || newSel == old {
		return true
	}
	e.dropFailedRunnersForView(ms, &newView)
	e.registerHLSMasterVariants(&newView)
	if info := buildHLSMasterInfo(ms.lastMaster, ms.lastMeta, ms.url, ms.lastRaw, st); info != nil {
		info.RefreshNum = ms.refresh
		info.FetchedAt = time.Now()
		e.updateManifest("root", info, true)
	}
	e.syncHLSSteeringAggregate(ms, ms.lastMaster)
	e.noteHLSSteeringIssue(ms, model.SevWarn, "steering-switch",
		fmt.Sprintf("HLS Content Steering penalized pathway %s after all variants failed; switched to %s", old, newSel))
	return true
}

func (e *Engine) hlsSteeringTick(ms *hlsMasterState) {
	st := ms.steering
	if st == nil || ms.lastMaster == nil {
		return
	}
	now := time.Now()
	st.prunePenalties(now)
	if e.hlsCheckPathwayPenalty(ms, now) {
		return
	}
	if st.gone {
		return
	}
	if st.nextFetch.IsZero() || now.Before(st.nextFetch) {
		return
	}
	fetched, changed := e.refreshHLSSteering(e.ctx, ms, ms.lastMaster, false)
	if st.lastError != "" && st.lastError != st.notedErr {
		st.notedErr = st.lastError
		e.noteHLSSteeringIssue(ms, model.SevWarn, "steering-failed",
			fmt.Sprintf("HLS Content Steering %s: %s", shortStr(ms.steering.masterServerURI, 80), st.lastError))
	} else if st.lastError == "" {
		st.notedErr = ""
	}
	if !fetched {
		// Keep the UI/summary aware of the error or retry schedule.
		e.syncHLSSteeringAggregate(ms, ms.lastMaster)
		if info := buildHLSMasterInfo(ms.lastMaster, ms.lastMeta, ms.url, ms.lastRaw, st); info != nil {
			info.RefreshNum = ms.refresh
			info.FetchedAt = time.Now()
			e.updateManifest("root", info, true)
		}
		return
	}
	view := e.hlsMasterView(ms.lastMaster, st)
	e.registerHLSMasterVariants(&view)
	if info := buildHLSMasterInfo(ms.lastMaster, ms.lastMeta, ms.url, ms.lastRaw, st); info != nil {
		info.RefreshNum = ms.refresh
		info.FetchedAt = time.Now()
		e.updateManifest("root", info, true)
	}
	e.syncHLSSteeringAggregate(ms, ms.lastMaster)
	if changed {
		e.noteHLSSteeringIssue(ms, model.SevInfo, "steering-switch",
			fmt.Sprintf("HLS Content Steering switched pathway %s → %s", st.switchFrom, st.switchTo))
	}
}
