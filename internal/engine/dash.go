package engine

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"liveprobe/internal/dash"
	"liveprobe/internal/media"
	"liveprobe/internal/model"
	"liveprobe/internal/netx"
)

type dashState struct {
	doc             *dash.MPD
	mpdURL          string
	clockOffset     time.Duration
	utcSource       string
	utcSynced       bool
	utcTried        time.Time
	lastMPDFetch    time.Time
	etag            string
	lastModified    string
	refreshCount    int
	variants        map[string]*dashVariant
	order           []*dashVariant
	activePeriod    int
	utcFailLogged   bool
	mpdFailLogged   bool
	nonTemplateOnce map[string]bool
	mpdBody         []byte
	patchApplied    int
	patchLastOps    int
	patchFallbacks  int
	licenseMu       sync.Mutex
	licenseCache    map[string]map[string][]byte
}

type dashVariant struct {
	key           string
	vs            *variantState
	rep           dash.Representation
	initURL       string
	initRange     string
	initData      *media.InitData
	initNextTry   time.Time
	initAttempted bool
	bootstrapped  bool
	baseLatencyMs float64
	baseRefs      []dashRef
	baseRefsAt    time.Time
	skippedOrders map[float64]bool
	keysAttempted bool
}

type dashRef struct {
	Number      int64
	Time        int64
	Order       float64
	DeclaredDur float64
	URL         string
	Range       string
	AvailWall   time.Time
}

func dashKey(rep dash.Representation) string {
	return fmt.Sprintf("p%d|%s|%s", rep.PeriodIndex, rep.ID, rep.AdaptationID)
}

func sanitizeID(s string) string {
	if s == "" {
		return "rep"
	}
	var b strings.Builder
	for _, c := range s {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '_', c == '-':
			b.WriteRune(c)
		default:
			b.WriteByte('_')
		}
	}
	out := b.String()
	if len(out) > 40 {
		out = out[:40]
	}
	return out
}

func dashVariantName(rep dash.Representation, periodCount int) string {
	var name string
	switch rep.Kind {
	case "video":
		if rep.Height > 0 {
			name = fmt.Sprintf("%dp", rep.Height)
			if rep.FrameRate >= 1 {
				name += fmt.Sprintf("%.0f", rep.FrameRate)
			}
			if rep.Width > 0 && periodCount > 1 {
				name = fmt.Sprintf("%s %dx%d", rep.PeriodID, rep.Width, rep.Height)
			}
		} else {
			name = "video " + rep.ID
		}
	case "audio":
		name = "audio"
		if rep.ID != "" && rep.ID != "audio" {
			name += " " + rep.ID
		}
		if rep.Lang != "" && rep.Lang != "und" {
			name += " [" + rep.Lang + "]"
		}
		if rep.Channels > 0 {
			name += fmt.Sprintf(" %dch", rep.Channels)
		}
	case "subtitle":
		lang := rep.Lang
		if lang == "" || lang == "und" {
			lang = rep.ID
		}
		name = "subs " + lang
	default:
		name = rep.Kind + " " + rep.ID
	}
	if periodCount > 1 && rep.Kind != "video" {
		name += " (" + rep.PeriodID + ")"
	}
	return name
}

func dashDeclaredSpec(rep dash.Representation) model.VariantSpec {
	spec := model.VariantSpec{
		Bandwidth: rep.Bandwidth, AvgBandwidth: rep.AvgBandwidth, Width: rep.Width, Height: rep.Height,
		FrameRate: rep.FrameRate, Codecs: rep.Codecs, Mime: rep.MimeType, Lang: rep.Lang,
		Group: rep.AdaptationID, Role: rep.Role, SampleRate: rep.SampleRate, Channels: rep.Channels,
		PeriodID: rep.PeriodID, AdaptationSetID: rep.AdaptationID, InitURL: rep.InitURL,
		AvailabilityCmp: rep.AvailabilityComplete(), DRM: strings.Join(rep.DRM, ", "),
		ThumbnailTile: rep.ThumbnailTile,
	}
	if rep.Template != nil {
		spec.Template = rep.Template.Media
		spec.AvailabilityOff = rep.Template.ATO
		if rep.Template.ATOInf {
			spec.AvailabilityOff = -1
		}
	} else if rep.List != nil {
		spec.AvailabilityOff = rep.List.ATO
	} else if rep.Base != nil {
		spec.AvailabilityOff = rep.Base.ATO
	}
	return spec
}

// parseDASH parses an MPD, resolving onLoad xlink:href elements and DASH-IF
// Content Steering (pathway priority -> BaseURL@serviceLocation). onRequest
// xlink elements needed for the active/all-probed periods are materialized in
// a second pass; onRequest elements for future dynamic periods stay deferred.
func (e *Engine) parseDASH(ctx context.Context, body []byte, base string) (*dash.MPD, error) {
	return e.parseDASHForPeriod(ctx, body, base, -1, false)
}

type xlinkCacheEntry struct {
	body []byte
	err  error
}

func copySteeringMeta(dst, src *dash.MPD) {
	if dst == nil || src == nil {
		return
	}
	dst.SteeringPathwayPriority = src.SteeringPathwayPriority
	dst.SteeringTTL = src.SteeringTTL
	dst.SteeringReloadURI = src.SteeringReloadURI
	dst.SteeringClones = src.SteeringClones
	dst.SteeringError = src.SteeringError
	if dst.SelectedServiceLocation == "" {
		dst.SelectedServiceLocation = src.SelectedServiceLocation
	}
}

func (e *Engine) parseDASHForPeriod(ctx context.Context, body []byte, base string, periodIdx int, forcePeriod bool) (*dash.MPD, error) {
	cache := map[string]xlinkCacheEntry{}
	parse := func(serviceLocation string, clones []dash.PathwayClone, allow map[string]bool) (*dash.MPD, error) {
		return e.parseDASHWithLocation(ctx, body, base, serviceLocation, clones, true, allow, cache)
	}
	doc, err := parse("", nil, nil)
	if err != nil {
		return nil, err
	}
	serviceLoc := doc.SelectedServiceLocation
	var clones []dash.PathwayClone
	if doc.ContentSteering != nil {
		steerURL := doc.ContentSteering.URL
		if e.dash != nil && e.dash.doc != nil && e.dash.doc.SteeringReloadURI != "" {
			if u := resolveURLRef(steerURL, e.dash.doc.SteeringReloadURI); u != "" {
				steerURL = u
			}
		}
		resp, serr := e.fetchContentSteering(ctx, steerURL)
		if serr != nil {
			doc.SteeringError = serr.Error()
		} else {
			doc.SteeringPathwayPriority = resp.PathwayPriority
			doc.SteeringTTL = resp.TTL
			doc.SteeringReloadURI = resp.ReloadURI
			doc.SteeringClones = len(resp.PathwayClones)
			clones = resp.PathwayClones
			available := dash.ServiceLocationsWithClones(doc.ServiceLocations, resp.PathwayClones)
			selected := dash.SelectServiceLocation(resp, available, doc.ContentSteering.DefaultServiceLocation)
			if selected == "" {
				doc.SteeringError = "no matching serviceLocation in steering response/MPD"
			} else {
				serviceLoc = selected
				selectedDoc, perr := parse(selected, clones, nil)
				if perr != nil {
					doc.SteeringError = perr.Error()
				} else {
					selectedDoc.SteeringPathwayPriority = doc.SteeringPathwayPriority
					selectedDoc.SteeringTTL = doc.SteeringTTL
					selectedDoc.SteeringReloadURI = doc.SteeringReloadURI
					selectedDoc.SteeringClones = doc.SteeringClones
					selectedDoc.SteeringError = ""
					selectedDoc.SelectedServiceLocation = selected
					doc = selectedDoc
				}
			}
		}
	}
	// Materialize deferred onRequest xlinks needed for the target scope.
	needed := map[int]bool{}
	if forcePeriod {
		needed[periodIdx] = true
	} else if doc.Dynamic {
		offset := time.Duration(0)
		if e.dash != nil {
			offset = e.dash.clockOffset
		}
		if idx := activePeriodIndex(doc, time.Now().Add(offset), 0); idx >= 0 {
			needed[idx] = true
		}
	} else {
		for i := range doc.Periods {
			needed[i] = true
		}
	}
	allow := map[string]bool{}
	for iter := 0; iter < 5; iter++ {
		added := false
		for _, xl := range doc.XLinks {
			if !xl.Deferred || xl.Error != "" {
				continue
			}
			if xl.PeriodIndex != -1 && !needed[xl.PeriodIndex] {
				continue
			}
			if !allow[xl.Href] {
				allow[xl.Href] = true
				added = true
			}
		}
		if !added {
			break
		}
		allowCopy := make(map[string]bool, len(allow))
		for k, v := range allow {
			allowCopy[k] = v
		}
		next, perr := parse(serviceLoc, clones, allowCopy)
		if perr != nil {
			break
		}
		copySteeringMeta(next, doc)
		doc = next
	}
	return doc, nil
}

func (e *Engine) parseDASHWithLocation(ctx context.Context, body []byte, base, serviceLocation string, clones []dash.PathwayClone, deferOnRequest bool, resolveOnRequest map[string]bool, cache map[string]xlinkCacheEntry) (*dash.MPD, error) {
	opts := dash.ParseOptions{
		ServiceLocation:       serviceLocation,
		PathwayClones:         clones,
		DeferOnRequest:        deferOnRequest,
		ResolveOnRequestHrefs: resolveOnRequest,
		ResolveXLink: func(href, actuate string) ([]byte, error) {
			if cache != nil {
				if ent, ok := cache[href]; ok {
					return ent.body, ent.err
				}
			}
			cctx, cancel := context.WithTimeout(ctx, e.cfg.PlaylistTimeout)
			defer cancel()
			resp, err := e.fetcher.FetchManifest(cctx, href, "", nil)
			var out []byte
			if err == nil {
				out = resp.Body
			}
			if cache != nil {
				cache[href] = xlinkCacheEntry{body: out, err: err}
			}
			return out, err
		},
	}
	return dash.ParseWithOptions(body, base, opts)
}

func (e *Engine) fetchContentSteering(ctx context.Context, steeringURL string) (*dash.ContentSteeringResponse, error) {
	cctx, cancel := context.WithTimeout(ctx, e.cfg.PlaylistTimeout)
	defer cancel()
	hdrs := http.Header{}
	hdrs.Set("Accept", "application/json, application/dash+json, */*;q=0.1")
	resp, err := e.fetcher.FetchManifest(cctx, steeringURL, "", hdrs)
	if err != nil {
		return nil, err
	}
	cr, perr := dash.ParseContentSteeringResponse(resp.Body)
	if perr != nil {
		return nil, perr
	}
	return cr, nil
}

func (e *Engine) noteDASHSteeringErrors(doc *dash.MPD) {
	if doc == nil || doc.ContentSteering == nil {
		return
	}
	msg := ""
	if doc.SteeringError != "" {
		msg = doc.SteeringError
	} else if doc.SelectedServiceLocation == "" {
		msg = "no serviceLocation selected"
	}
	if msg == "" {
		return
	}
	e.mu.Lock()
	e.addIssueLocked(model.SevWarn, "steering-failed", "", doc.ContentSteering.URL,
		fmt.Sprintf("Content Steering %s: %s", shortStr(doc.ContentSteering.URL, 80), msg))
	e.version++
	e.mu.Unlock()
}

// noteDASHXLinkErrors surfaces xlink resolution failures as issues.
func (e *Engine) noteDASHXLinkErrors(doc *dash.MPD) {
	if doc == nil || len(doc.XLinks) == 0 {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, xl := range doc.XLinks {
		if xl.Error != "" && !xl.Resolved {
			e.addIssueLocked(model.SevWarn, "xlink-failed", "", xl.Href, fmt.Sprintf("%s xlink %s (%s) unresolved: %s", xlinkDesc(xl), xl.Href, defaultActuate(xl.Actuate), xl.Error))
		}
	}
	e.version++
}

func defaultActuate(a string) string {
	if a == "" {
		return "onLoad"
	}
	return a
}

func xlinkDesc(xl dash.XLinkInfo) string {
	el := xl.Element
	if el == "" {
		el = "Period"
	}
	if el == "Period" {
		if xl.Context != "" {
			return fmt.Sprintf("Period #%d (%s)", xl.PeriodIndex, xl.Context)
		}
		return fmt.Sprintf("Period #%d", xl.PeriodIndex)
	}
	if xl.PeriodIndex >= 0 {
		if xl.Context != "" {
			return fmt.Sprintf("%s %s (Period #%d)", el, xl.Context, xl.PeriodIndex)
		}
		return fmt.Sprintf("%s (Period #%d)", el, xl.PeriodIndex)
	}
	if xl.Context != "" {
		return fmt.Sprintf("%s %s", el, xl.Context)
	}
	return el
}

func xlinkDetail(links []dash.XLinkInfo) string {
	bad, deferred := 0, 0
	period, as, rep, es := 0, 0, 0, 0
	for _, xl := range links {
		if xl.Deferred {
			deferred++
		} else if !xl.Resolved {
			bad++
		}
		switch xl.Element {
		case "", "Period":
			period++
		case "AdaptationSet":
			as++
		case "Representation":
			rep++
		case "EventStream":
			es++
		}
	}
	detail := fmt.Sprintf("%d resolved", len(links)-bad-deferred)
	if deferred > 0 {
		detail += fmt.Sprintf(" · %d deferred (onRequest)", deferred)
	}
	if bad > 0 {
		detail += fmt.Sprintf(" · %d failed", bad)
	}
	var parts []string
	if period > 0 {
		parts = append(parts, fmt.Sprintf("Period %d", period))
	}
	if as > 0 {
		parts = append(parts, fmt.Sprintf("AdaptationSet %d", as))
	}
	if rep > 0 {
		parts = append(parts, fmt.Sprintf("Representation %d", rep))
	}
	if es > 0 {
		parts = append(parts, fmt.Sprintf("EventStream %d", es))
	}
	if len(parts) > 0 {
		detail += " (" + strings.Join(parts, " · ") + ")"
	}
	return detail
}

func (e *Engine) setupDASH(body []byte, meta *netx.Meta, base string) error {
	doc, err := e.parseDASH(e.ctx, body, base)
	if err != nil {
		return err
	}
	if doc.Dynamic && !doc.HasAST {
		return errors.New("dynamic MPD has no availabilityStartTime")
	}
	ds := &dashState{
		doc: doc, mpdURL: base, mpdBody: append([]byte(nil), body...), lastMPDFetch: time.Now(), refreshCount: 1,
		variants: map[string]*dashVariant{}, activePeriod: -1, nonTemplateOnce: map[string]bool{},
	}
	e.dash = ds
	title := base
	if u, err := url.Parse(base); err == nil {
		title = u.Host + u.Path
	}
	e.mu.Lock()
	e.head.FinalURL = base
	e.head.Title = title
	e.head.Mode = map[bool]string{true: "live", false: "vod"}[doc.Dynamic]
	e.head.Live = doc.Dynamic
	e.mu.Unlock()
	if doc.Dynamic {
		// Register only the active period's representations at startup; new
		// periods are registered as they become active.
		idx := activePeriodIndex(doc, time.Now(), 0)
		if idx >= 0 {
			ds.activePeriod = idx
			ds.registerPeriodVariants(e, idx)
		}
	} else {
		for pi := range doc.Periods {
			ds.registerPeriodVariants(e, pi)
		}
	}
	e.mu.Lock()
	e.applyDASHHeadLocked(doc)
	e.mu.Unlock()
	bodyStr := string(body)
	info := buildDASHInfo(ds, meta, bodyStr, 0, 1)
	e.updateManifest("root", info, true)
	e.noteDASHXLinkErrors(doc)
	e.noteDASHSteeringErrors(doc)
	if doc.Dynamic {
		e.runnerWG.Add(1)
		go ds.run(e)
	} else {
		for _, dv := range ds.order {
			e.runnerWG.Add(1)
			dv := dv
			go func() {
				defer e.runnerWG.Done()
				ds.runStatic(e, dv)
			}()
		}
	}
	return nil
}

func applyDASHTaskImage(t *task, rep dash.Representation) {
	if rep.Kind == "image" || strings.HasPrefix(strings.ToLower(rep.MimeType), "image/") {
		t.preview = true
		t.tile = rep.ThumbnailTile
	}
	lm := strings.ToLower(rep.MimeType)
	lc := strings.ToLower(rep.Codecs)
	if rep.Kind == "subtitle" || strings.Contains(lm, "vtt") || strings.Contains(lm, "ttml") ||
		strings.HasPrefix(lc, "wvtt") || strings.HasPrefix(lc, "stpp") {
		t.previewText = true
	}
}

func (ds *dashState) registerPeriodVariants(e *Engine, periodIdx int) {
	doc := ds.doc
	reps := doc.PeriodReps(periodIdx)
	for _, rep := range reps {
		ds.ensureVariant(e, rep)
	}
}

func (ds *dashState) ensureVariant(e *Engine, rep dash.Representation) *dashVariant {
	key := dashKey(rep)
	if dv, ok := ds.variants[key]; ok {
		return dv
	}
	vid := fmt.Sprintf("dash-p%d-%s", rep.PeriodIndex, sanitizeID(rep.ID))
	if e.variants[vid] != nil {
		vid += "-" + hashShort(key)[:4]
	}
	name := dashVariantName(rep, len(ds.doc.Periods))
	// Make duplicate names unique.
	base := name
	for n := 2; ; n++ {
		dup := false
		for _, v := range e.variants {
			if v.snap.Name == name {
				dup = true
				break
			}
		}
		if !dup {
			break
		}
		name = fmt.Sprintf("%s (%d)", base, n)
	}
	vs := newVariantState(vid, name, "dash", rep.Kind, rep.BaseURL)
	vs.cmafProfile = strings.Contains(rep.Profiles, "urn:mpeg:dash:profile:cmaf:2019")
	vs.snap.PlaylistURL = ds.mpdURL
	vs.snap.Live = ds.doc.Dynamic
	if ds.doc.Dynamic {
		vs.snap.Status = "live"
	}
	vs.snap.Target = e.cfg.Segments
	vs.snap.Declared = dashDeclaredSpec(rep)
	vs.snap.Encrypted = rep.Encrypted
	if len(rep.DRM) > 0 {
		vs.snap.Encryption = strings.Join(rep.DRM, ", ")
	}
	vs.declaredCodecs = rep.Codecs
	dv := &dashVariant{key: key, vs: vs, rep: rep, skippedOrders: map[float64]bool{}}
	e.registerVariant(vs)
	ds.variants[key] = dv
	ds.order = append(ds.order, dv)
	return dv
}

func (ds *dashState) refreshInterval(e *Engine) time.Duration {
	if e != nil && e.cfg.Poll > 0 {
		d := e.cfg.Poll
		if d < 100*time.Millisecond {
			d = 100 * time.Millisecond
		}
		return d
	}
	sec := 10.0
	if ds.doc != nil && ds.doc.MUP > 0 {
		sec = ds.doc.MUP
	}
	if sec < 2 {
		sec = 2
	}
	if sec > 10 {
		sec = 10
	}
	return time.Duration(sec * float64(time.Second))
}

// activePeriodIndex returns the period index active at now+offset, or -1.
func activePeriodIndex(doc *dash.MPD, now time.Time, offset time.Duration) int {
	if doc == nil || len(doc.Periods) == 0 {
		return -1
	}
	if !doc.HasAST {
		return 0
	}
	elapsed := now.Add(offset).Sub(doc.AST).Seconds()
	best := -1
	lastStarted := -1
	for i, p := range doc.Periods {
		if elapsed+1e-6 < p.Start {
			continue
		}
		lastStarted = i
		if p.HasDuration && elapsed >= p.Start+p.Duration-0.001 {
			continue
		}
		best = i
	}
	if best < 0 {
		// Could be in a gap between periods or after the last one ended.
		if lastStarted >= 0 {
			p := doc.Periods[lastStarted]
			if !p.HasDuration {
				return lastStarted
			}
		}
	}
	return best
}

func (ds *dashState) run(e *Engine) {
	defer e.runnerWG.Done()
	ctx := e.ctx
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	nextRefresh := time.Now().Add(ds.refreshInterval(e))
	// UTC sync first (best effort).
	ds.trySyncClock(ctx, e)
	// Schedule immediately before sleeping.
	for {
		if ctx.Err() != nil {
			return
		}
		nowUTC := time.Now().Add(ds.clockOffset)
		if !time.Now().Before(nextRefresh) {
			ds.refreshMPD(ctx, e)
			nextRefresh = time.Now().Add(ds.refreshInterval(e))
			nowUTC = time.Now().Add(ds.clockOffset)
		}
		if time.Since(ds.utcTried) >= 60*time.Second {
			ds.trySyncClock(ctx, e)
			nowUTC = time.Now().Add(ds.clockOffset)
		}
		idx := activePeriodIndex(ds.doc, nowUTC, 0)
		if idx >= 0 {
			if idx != ds.activePeriod {
				ds.markPeriodEndedLocked(e, ds.activePeriod)
				ds.activePeriod = idx
				if ds.hasDeferredXLinkForPeriod(idx) && len(ds.mpdBody) > 0 {
					if nd, rerr := e.parseDASHForPeriod(ctx, ds.mpdBody, ds.mpdURL, idx, true); rerr == nil {
						ds.doc = nd
						ds.updateVariantReps(nd)
						info := buildDASHInfo(ds, nil, string(ds.mpdBody), 0, ds.refreshCount)
						info.FetchedAt = time.Now()
						e.updateManifest("root", info, true)
						e.noteDASHXLinkErrors(nd)
						e.noteDASHSteeringErrors(nd)
						e.mu.Lock()
						e.applyDASHHeadLocked(nd)
						e.version++
						e.mu.Unlock()
					} else if ctx.Err() == nil {
						e.mu.Lock()
						e.addIssueLocked(model.SevWarn, "xlink-lazy-failed", "", fmt.Sprintf("p%d", idx),
							fmt.Sprintf("lazy onRequest xlink resolution for period %d failed: %v", idx, rerr))
						e.version++
						e.mu.Unlock()
					}
				}
				ds.registerPeriodVariants(e, idx)
			}
			ds.scheduleActive(ctx, e, idx, nowUTC)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (ds *dashState) hasDeferredXLinkForPeriod(period int) bool {
	if ds.doc == nil {
		return false
	}
	for _, xl := range ds.doc.XLinks {
		if xl.Deferred && xl.Error == "" && xl.PeriodIndex == period {
			return true
		}
	}
	return false
}

func (ds *dashState) markPeriodEndedLocked(e *Engine, period int) {
	if period < 0 {
		return
	}
	e.mu.Lock()
	for _, dv := range ds.order {
		if dv.rep.PeriodIndex == period && dv.vs.snap.Status == "live" {
			dv.vs.snap.Status = "done"
			dv.vs.snap.Message = "period ended"
		}
	}
	e.version++
	e.mu.Unlock()
}

func (ds *dashState) refreshMPD(ctx context.Context, e *Engine) {
	if ds.tryPatchRefresh(ctx, e) {
		return
	}
	fetchURL := ds.mpdURL
	if ds.doc != nil && ds.doc.Location != "" {
		fetchURL = ds.doc.Location
	}
	extra := http.Header{}
	if ds.etag != "" {
		extra.Set("If-None-Match", ds.etag)
	}
	if ds.lastModified != "" {
		extra.Set("If-Modified-Since", ds.lastModified)
	}
	cctx, cancel := context.WithTimeout(ctx, e.cfg.PlaylistTimeout)
	defer cancel()
	resp, err := e.fetcher.FetchManifest(cctx, fetchURL, "", extra)
	if err != nil {
		e.notePlaylistFetch(false)
		if ctx.Err() == nil {
			e.mu.Lock()
			e.addIssueLocked(model.SevWarn, "mpd-refresh", "", "latest", "MPD refresh failed: "+cleanNetErr(err))
			e.version++
			e.mu.Unlock()
		}
		return
	}
	if resp.NotModified {
		e.notePlaylistFetch(true)
		return
	}
	newDoc, perr := e.parseDASH(e.ctx, resp.Body, fetchURL)
	if perr != nil {
		e.notePlaylistFetch(false)
		e.mu.Lock()
		e.addIssueLocked(model.SevWarn, "mpd-refresh", "", "latest", "MPD refresh parse failed: "+perr.Error())
		e.version++
		e.mu.Unlock()
		return
	}
	e.notePlaylistFetch(true)
	ds.doc = newDoc
	ds.mpdURL = fetchURL
	ds.mpdBody = append([]byte(nil), resp.Body...)
	ds.lastMPDFetch = time.Now()
	ds.refreshCount++
	if resp.Meta != nil {
		ds.etag = resp.Meta.ETag
		ds.lastModified = resp.Meta.LastModified
	}
	ds.updateVariantReps(newDoc)
	info := buildDASHInfo(ds, resp.Meta, string(resp.Body), float64(time.Since(ds.lastMPDFetch).Microseconds())/1000.0, ds.refreshCount)
	info.FetchedAt = time.Now()
	e.updateManifest("root", info, true)
	e.noteDASHXLinkErrors(newDoc)
	e.noteDASHSteeringErrors(newDoc)
	e.mu.Lock()
	e.applyDASHHeadLocked(newDoc)
	e.version++
	e.mu.Unlock()
}

func (ds *dashState) updateVariantReps(newDoc *dash.MPD) {
	for _, dv := range ds.order {
		for _, rep := range newDoc.Reps {
			if dashKey(rep) == dv.key {
				dv.rep = rep
				dv.vs.snap.Declared = dashDeclaredSpec(rep)
				dv.vs.declaredCodecs = rep.Codecs
				break
			}
		}
	}
}

func (ds *dashState) validPatchLocation() *dash.PatchLocation {
	if ds.doc == nil || len(ds.doc.PatchLocations) == 0 {
		return nil
	}
	now := time.Now().Add(ds.clockOffset)
	var fallback *dash.PatchLocation
	for i := range ds.doc.PatchLocations {
		pl := &ds.doc.PatchLocations[i]
		if pl.URL == "" {
			continue
		}
		if pl.HasTTL && pl.TTL > 0 && ds.doc.HasPublish {
			expires := ds.doc.PublishTime.Add(time.Duration(pl.TTL * float64(time.Second)))
			if !expires.After(now) {
				continue
			}
		}
		if pl.ServiceLocation != "" && ds.doc.SelectedServiceLocation == pl.ServiceLocation {
			return pl
		}
		if fallback == nil {
			fallback = pl
		}
	}
	return fallback
}

func looksLikePatchDocument(body []byte) bool {
	head := string(body)
	if len(head) > 1024 {
		head = head[:1024]
	}
	head = strings.TrimPrefix(head, "\xef\xbb\xbf")
	return strings.Contains(head, "<Patch") && !strings.Contains(head, "<MPD")
}

func (e *Engine) notePatchFallback(msg string) {
	e.mu.Lock()
	e.addIssueLocked(model.SevInfo, "mpd-patch-fallback", "", "latest", msg)
	e.version++
	e.mu.Unlock()
}

// tryPatchRefresh fetches and applies MPD Patch XML advertised via
// PatchLocation. It returns false so the caller falls back to a full MPD GET
// when a patch is absent, expired, invalid or fails to parse.
func (ds *dashState) tryPatchRefresh(ctx context.Context, e *Engine) bool {
	pl := ds.validPatchLocation()
	if pl == nil {
		return false
	}
	cctx, cancel := context.WithTimeout(ctx, e.cfg.PlaylistTimeout)
	defer cancel()
	hdrs := http.Header{}
	hdrs.Set("Accept", "application/dash-patch+xml, application/dash+xml;q=0.9, */*;q=0.1")
	resp, err := e.fetcher.FetchManifest(cctx, pl.URL, "", hdrs)
	if err != nil {
		ds.patchFallbacks++
		e.notePatchFallback("MPD patch fetch failed (" + shortURL(pl.URL) + "): " + cleanNetErr(err) + " — falling back to full MPD")
		return false
	}
	if resp.Meta != nil && resp.Meta.Status >= 400 {
		ds.patchFallbacks++
		e.notePatchFallback(fmt.Sprintf("MPD patch returned HTTP %d (%s) — falling back to full MPD", resp.Meta.Status, shortURL(pl.URL)))
		return false
	}
	if !looksLikePatchDocument(resp.Body) {
		ds.patchFallbacks++
		e.notePatchFallback("MPD patch response is not a Patch document — falling back to full MPD")
		return false
	}
	patched, ops, aerr := dash.ApplyMPDPatch(ds.doc, resp.Body)
	if aerr != nil {
		ds.patchFallbacks++
		e.notePatchFallback("MPD patch rejected: " + aerr.Error() + " — falling back to full MPD")
		return false
	}
	newDoc, perr := e.parseDASH(ctx, patched, ds.mpdURL)
	if perr != nil {
		ds.patchFallbacks++
		e.notePatchFallback("patched MPD parse failed: " + perr.Error() + " — falling back to full MPD")
		return false
	}
	ds.doc = newDoc
	ds.mpdBody = append([]byte(nil), patched...)
	ds.lastMPDFetch = time.Now()
	ds.refreshCount++
	ds.patchApplied++
	ds.patchLastOps = ops
	ds.etag = ""
	ds.lastModified = ""
	ds.updateVariantReps(newDoc)
	info := buildDASHInfo(ds, resp.Meta, string(patched), 0, ds.refreshCount)
	info.FetchedAt = time.Now()
	e.updateManifest("root", info, true)
	e.noteDASHXLinkErrors(newDoc)
	e.noteDASHSteeringErrors(newDoc)
	e.mu.Lock()
	e.applyDASHHeadLocked(newDoc)
	e.version++
	e.mu.Unlock()
	return true
}

func (ds *dashState) trySyncClock(ctx context.Context, e *Engine) {
	ds.utcTried = time.Now()
	if ds.doc == nil || len(ds.doc.UTCTiming) == 0 {
		return
	}
	off, src, ok := fetchUTCOffset(ctx, e, ds.doc)
	if ok {
		ds.clockOffset = off
		ds.utcSource = src
		ds.utcSynced = true
		e.mu.Lock()
		e.setFeatureLocked("UTCTiming", "yes", fmt.Sprintf("%s (offset %+.0f ms)", shortTimingScheme(src), float64(off.Microseconds())/1000.0))
		e.version++
		e.mu.Unlock()
		// Refresh manifest summary with new clock info.
	} else if ctx.Err() == nil && !ds.utcFailLogged {
		ds.utcFailLogged = true
		e.mu.Lock()
		e.setFeatureLocked("UTCTiming", "warn", "configured but sync failed; using local clock")
		e.version++
		e.mu.Unlock()
	}
}

func shortTimingScheme(s string) string {
	low := strings.ToLower(s)
	if i := strings.Index(low, ":utc:"); i >= 0 {
		rest := s[i+5:]
		if j := strings.IndexByte(rest, ':'); j >= 0 {
			return rest[:j]
		}
		return rest
	}
	return s
}

func fetchUTCOffset(ctx context.Context, e *Engine, doc *dash.MPD) (time.Duration, string, bool) {
	for _, ut := range doc.UTCTiming {
		scheme := strings.ToLower(strings.TrimSpace(ut.SchemeIDURI))
		val := strings.TrimSpace(ut.Value)
		switch {
		case strings.Contains(scheme, "direct"):
			if t, ok := parseServerTime(val); ok {
				return time.Until(t), ut.SchemeIDURI, true
			}
		case strings.Contains(scheme, "http-iso") || strings.Contains(scheme, "http-xsdate") || strings.Contains(scheme, "http-head"):
			u := resolveURLRef(doc.DocURL, val)
			if u == "" {
				continue
			}
			cctx, cancel := context.WithTimeout(ctx, 4*time.Second)
			resp, err := e.fetcher.FetchManifest(cctx, u, "", nil)
			cancel()
			if err != nil || resp == nil {
				continue
			}
			var serverTime time.Time
			if t, ok := parseServerTime(string(resp.Body)); ok {
				serverTime = t
			} else if resp.Meta != nil {
				if t, ok := parseServerTime(resp.Meta.Date); ok {
					serverTime = t
				} else if t, err := http.ParseTime(resp.Meta.Date); err == nil {
					serverTime = t
				}
			}
			if !serverTime.IsZero() {
				off := time.Until(serverTime)
				if off > 12*time.Hour || off < -12*time.Hour {
					continue // implausible clock difference
				}
				return off, ut.SchemeIDURI, true
			}
		}
	}
	return 0, "", false
}

func parseServerTime(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	s = strings.Trim(s, `"`)
	if s == "" {
		return time.Time{}, false
	}
	layouts := []string{
		time.RFC3339Nano, time.RFC3339, "2006-01-02T15:04:05.999999999Z", "2006-01-02T15:04:05Z",
		"2006-01-02T15:04:05.999999999-0700", "2006-01-02T15:04:05.999-0700",
		time.RFC1123, time.RFC1123Z, time.RFC850, time.ANSIC,
	}
	for _, l := range layouts {
		if t, err := time.Parse(l, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

func resolveURLRef(base, ref string) string {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return ""
	}
	bu, err := url.Parse(base)
	if err != nil {
		return ref
	}
	ru, err := url.Parse(ref)
	if err != nil {
		return ref
	}
	return bu.ResolveReference(ru).String()
}

// scheduleActive schedules newly available segments for all representations of
// the active period.
func (ds *dashState) scheduleActive(ctx context.Context, e *Engine, periodIdx int, now time.Time) {
	doc := ds.doc
	if ctx.Err() != nil {
		return
	}
	// Variants may be missing for a newly discovered period/rep.
	for _, rep := range doc.PeriodReps(periodIdx) {
		if _, ok := ds.variants[dashKey(rep)]; !ok {
			ds.ensureVariant(e, rep)
		}
	}
	// Iterate over variants of the active period in registration order.
	for _, dv := range ds.order {
		if dv.rep.PeriodIndex != periodIdx {
			continue
		}
		rep := dv.rep
		vs := dv.vs
		if rep.SegmentKind == "single" && rep.BaseURL != "" {
			if !ds.nonTemplateOnce[dv.key] {
				ds.nonTemplateOnce[dv.key] = true
				ds.scheduleSingleSegment(e, dv)
			}
			continue
		}
		if rep.SegmentKind == "none" || rep.SegmentKind == "" {
			if !ds.nonTemplateOnce[dv.key] {
				ds.nonTemplateOnce[dv.key] = true
				e.mu.Lock()
				e.addIssueLocked(model.SevWarn, "dash-mode", vs.snap.ID, "latest",
					fmt.Sprintf("%s: representation has no segment addressing information", vs.snap.Name))
				e.version++
				e.mu.Unlock()
			}
			continue
		}
		e.mu.Lock()
		vs.snap.Live = true
		vs.snap.Target = e.cfg.Segments
		if vs.snap.Status == "loading" || vs.snap.Status == "" {
			vs.snap.Status = "live"
		}
		e.mu.Unlock()
		target := e.cfg.Segments
		limit := target + 3
		if target <= 0 {
			limit = 200
			if rep.Template != nil && rep.Template.HasDuration && doc.TSBD > 0 && rep.Template.Duration > 0 && rep.Template.Timescale > 0 {
				n := int(math.Ceil(doc.TSBD / (float64(rep.Template.Duration) / float64(rep.Template.Timescale))))
				if n < 10 {
					n = 10
				}
				if n > 200 {
					n = 200
				}
				limit = n
			}
		}
		var refs []dashRef
		switch rep.SegmentKind {
		case "template":
			refs = ds.availableRefs(doc, rep, now, limit)
		case "list":
			refs = dynamicListRefs(rep)
			if limit > 0 && len(refs) > limit {
				refs = refs[len(refs)-limit:]
			}
		case "base":
			// The index may be a WebM Cues element that needs the parsed init
			// section (tracks/TimecodeScale/Segment payload offset).
			if ds.ensureInit(ctx, e, dv) {
				refs = ds.dynamicBaseRefs(ctx, e, dv, doc, now, limit)
			}
		default:
			refs = ds.availableRefs(doc, rep, now, limit)
		}
		if len(refs) == 0 {
			continue
		}
		// On the first tick, backfill only the configured number of latest
		// available segments; mark older ones as intentionally skipped so they
		// are not fetched later when they fall outside the sliding window.
		if !dv.bootstrapped {
			if target > 0 && len(refs) > target {
				for _, old := range refs[:len(refs)-target] {
					dv.skippedOrders[old.Order] = true
				}
				refs = refs[len(refs)-target:]
			}
		}
		dv.baseLatencyMs = ds.baseLatencyMs(doc, rep)
		for _, ref := range refs {
			if dv.skippedOrders[ref.Order] {
				continue
			}
			t := newTask(model.KindSegment, vs.snap.ID, vs.snap.Name, ref.Number, 0, ref.Order, ref.URL)
			t.rangeHdr = ref.Range
			t.declaredDur = ref.DeclaredDur
			applyDASHTaskImage(t, rep)
			t.hint = hintForContainer(ref.URL)
			if t.hint == "" {
				t.hint = "mp4"
			}
			t.live = true
			t.id = fmt.Sprintf("%s:seg:%d", vs.snap.ID, ref.Number)
			if len(rep.DRM) > 0 {
				t.headerEnc = strings.Join(rep.DRM, ", ")
			}
			if e.alreadyScheduled(t) {
				continue
			}
			if !ds.ensureInit(ctx, e, dv) {
				continue
			}
			t.init = dv.initData
			ageMs := 0.0
			if !ref.AvailWall.IsZero() {
				ageMs = now.Sub(ref.AvailWall).Seconds() * 1000
				if ageMs < 0 {
					ageMs = 0
				}
			}
			t.latencyMs = dv.baseLatencyMs + ageMs
			e.schedule(t)
		}
		dv.bootstrapped = true
	}
}

func (ds *dashState) baseLatencyMs(doc *dash.MPD, rep dash.Representation) float64 {
	if doc.LatencyTargetMs > 0 {
		return doc.LatencyTargetMs
	}
	if doc.SPD > 0 {
		return doc.SPD * 1000
	}
	segDur := 0.0
	ato := 0.0
	if rep.Template != nil {
		ts := float64(rep.Template.Timescale)
		if ts > 0 && rep.Template.Duration > 0 {
			segDur = float64(rep.Template.Duration) / ts
		} else if ts > 0 && len(rep.Template.Timeline) > 0 {
			// SegmentTimeline: use the largest declared S@d as nominal duration.
			for _, s := range rep.Template.Timeline {
				if d := float64(s.D) / ts; d > segDur {
					segDur = d
				}
			}
		}
		if rep.Template.ATOInf {
			ato = segDur
		} else {
			ato = rep.Template.ATO
		}
	} else if rep.List != nil {
		ts := float64(rep.List.Timescale)
		if ts > 0 && rep.List.HasDuration && rep.List.Duration > 0 {
			segDur = float64(rep.List.Duration) / ts
		}
		if rep.List.ATOInf {
			ato = segDur
		} else {
			ato = rep.List.ATO
		}
	} else if rep.Base != nil {
		if rep.Base.ATOInf {
			ato = 1e9 // clamped to segDur below
		} else {
			ato = rep.Base.ATO
		}
	}
	if segDur <= 0 && doc.MaxSegmentDuration > 0 {
		segDur = doc.MaxSegmentDuration
	}
	if segDur <= 0 {
		segDur = 4
	}
	if ato > segDur {
		ato = segDur
	}
	lat := (segDur - math.Min(ato, segDur) + 0.5) * 1000
	if lat < 1000 {
		lat = 1000
	}
	return lat
}

// availableRefs computes available segment references within the recent window.
func (ds *dashState) availableRefs(doc *dash.MPD, rep dash.Representation, now time.Time, limit int) []dashRef {
	if doc == nil || !doc.HasAST || rep.Template == nil {
		return nil
	}
	tmpl := rep.Template
	if limit <= 0 {
		limit = 4
	}
	if tmpl.HasTimeline {
		return dynamicTimelineRefs(doc, rep, now, limit)
	}
	if tmpl.HasDuration {
		return dynamicDurationRefs(doc, rep, now, limit)
	}
	return nil
}

const edgeGraceSec = 0.35

func dynamicDurationRefs(doc *dash.MPD, rep dash.Representation, now time.Time, limit int) []dashRef {
	tmpl := rep.Template
	ts := float64(tmpl.Timescale)
	if ts <= 0 || tmpl.Duration <= 0 {
		return nil
	}
	segDur := float64(tmpl.Duration) / ts
	elapsed := now.Sub(doc.AST).Seconds() - rep.PeriodStart - edgeGraceSec
	if elapsed < 0 {
		return nil
	}
	ato := tmpl.ATO
	if tmpl.ATOInf || ato > segDur {
		ato = segDur
	}
	if ato < 0 {
		ato = 0
	}
	// For duration-based SegmentTemplates the implicit media time of segment i
	// is PTO + i*duration, so the presentation time relative to the period start
	// is i*duration. Availability: (i*dur + dur)/ts - ato <= elapsed.
	maxI := int64(math.Floor((elapsed+ato)*ts/float64(tmpl.Duration)+1e-9)) - 1
	if maxI < 0 {
		return nil
	}
	if rep.PeriodHasDur && rep.PeriodDuration > 0 {
		n := int64(math.Ceil(rep.PeriodDuration/segDur - 1e-9))
		if maxI >= n {
			maxI = n - 1
		}
	}
	if tmpl.EndNumber > 0 {
		lastI := tmpl.EndNumber - tmpl.StartNumber
		if maxI > lastI {
			maxI = lastI
		}
	}
	if maxI < 0 {
		return nil
	}
	minI := maxI - int64(limit) + 1
	if minI < 0 {
		minI = 0
	}
	if doc.TSBD > 0 {
		tsbdSegs := int64(math.Ceil(doc.TSBD / segDur))
		if maxI-tsbdSegs+1 > minI {
			minI = maxI - tsbdSegs + 1
		}
	}
	if minI < 0 {
		minI = 0
	}
	refs := make([]dashRef, 0, maxI-minI+1)
	for i := minI; i <= maxI; i++ {
		num := tmpl.StartNumber + i
		timeTicks := tmpl.PTO + i*tmpl.Duration
		availSec := float64(i*tmpl.Duration+tmpl.Duration)/ts - ato
		u := rep.ResolveSegmentURL(dash.ExpandTemplate(tmpl.Media, &rep, num, timeTicks))
		refs = append(refs, dashRef{
			Number: num, Time: timeTicks, Order: float64(num), DeclaredDur: segDur, URL: u,
			AvailWall: doc.AST.Add(time.Duration((rep.PeriodStart + availSec) * float64(time.Second))),
		})
	}
	return refs
}

func dynamicTimelineRefs(doc *dash.MPD, rep dash.Representation, now time.Time, limit int) []dashRef {
	tmpl := rep.Template
	ts := float64(tmpl.Timescale)
	if ts <= 0 || len(tmpl.Timeline) == 0 {
		return nil
	}
	elapsed := now.Sub(doc.AST).Seconds() - rep.PeriodStart - edgeGraceSec
	if elapsed < 0 {
		return nil
	}
	periodEndTicks := int64(math.MaxInt64)
	if rep.PeriodHasDur && rep.PeriodDuration > 0 {
		periodEndTicks = tmpl.PTO + int64(math.Round(rep.PeriodDuration*ts))
	}
	var refs []dashRef
	totalIdx := int64(0)
	curT := int64(0)
	haveT := false
	// push returns false when the entry is not yet available (later entries are later).
	push := func(t, d int64) bool {
		ato := tmpl.ATO
		if tmpl.ATOInf || ato > float64(d)/ts {
			ato = float64(d) / ts
		}
		raw := (float64(t-tmpl.PTO)+float64(d))/ts - ato
		if raw > elapsed+1e-9 {
			return false
		}
		num := tmpl.StartNumber + totalIdx
		u := rep.ResolveSegmentURL(dash.ExpandTemplate(tmpl.Media, &rep, num, t))
		// SegmentTimeline numbering can shift when an MPD drops old S entries,
		// so use stable presentation time (seconds) as the continuity order.
		refs = append(refs, dashRef{
			Number: num, Time: t, Order: float64(t-tmpl.PTO) / ts, DeclaredDur: float64(d) / ts, URL: u,
			AvailWall: doc.AST.Add(time.Duration((rep.PeriodStart + raw) * float64(time.Second))),
		})
		if len(refs) > limit {
			refs = refs[len(refs)-limit:]
		}
		return true
	}
	tl := tmpl.Timeline
	for si, s := range tl {
		if s.D <= 0 {
			continue
		}
		if s.HasT {
			curT = s.T
			haveT = true
		} else if !haveT {
			curT = 0
			haveT = true
		}
		if curT >= periodEndTicks {
			break
		}
		nextT := int64(0)
		hasNext := false
		for j := si + 1; j < len(tl); j++ {
			if tl[j].HasT {
				nextT = tl[j].T
				hasNext = true
				break
			}
		}
		maxEnd := periodEndTicks
		if hasNext && nextT < maxEnd {
			maxEnd = nextT
		}
		if s.R < 0 {
			if hasNext {
				for curT < maxEnd {
					if !push(curT, s.D) {
						return refs
					}
					curT += s.D
					totalIdx++
				}
			} else {
				atoEff := tmpl.ATO
				if tmpl.ATOInf || atoEff > float64(s.D)/ts {
					atoEff = float64(s.D) / ts
				}
				limitTicks := int64(math.Floor((elapsed+atoEff)*ts+float64(tmpl.PTO)+1e-9) - float64(s.D))
				var nAvail int64
				if limitTicks >= curT {
					nAvail = (limitTicks-curT)/s.D + 1
				}
				if periodEndTicks != math.MaxInt64 && periodEndTicks > curT {
					nEnd := (periodEndTicks - curT + s.D - 1) / s.D
					if nAvail > nEnd {
						nAvail = nEnd
					}
				}
				if nAvail <= 0 {
					return refs
				}
				skip := int64(0)
				if nAvail > int64(limit)+1 {
					skip = nAvail - int64(limit) - 1
				}
				curT += skip * s.D
				totalIdx += skip
				for k := int64(0); k < nAvail-skip; k++ {
					if !push(curT, s.D) {
						return refs
					}
					curT += s.D
					totalIdx++
				}
			}
			continue
		}
		for k := int64(0); k <= s.R; k++ {
			if curT >= maxEnd {
				break
			}
			if !push(curT, s.D) {
				return refs
			}
			curT += s.D
			totalIdx++
		}
	}
	return refs
}

// Init loading ---------------------------------------------------------------------

func dashRangeHeader(r string) string {
	r = strings.TrimSpace(r)
	if r == "" {
		return ""
	}
	if strings.HasPrefix(r, "bytes=") {
		return r
	}
	parts := strings.SplitN(r, "-", 2)
	if len(parts) != 2 {
		return ""
	}
	return "bytes=" + strings.TrimSpace(parts[0]) + "-" + strings.TrimSpace(parts[1])
}

func (ds *dashState) ensureInit(ctx context.Context, e *Engine, dv *dashVariant) bool {
	rep := dv.rep
	u := rep.InitURL
	if u == "" {
		return true
	}
	rh := dashRangeHeader(rep.InitRange)
	if dv.initData != nil && dv.initURL == u && dv.initRange == rh {
		return true
	}
	if dv.initAttempted && time.Now().Before(dv.initNextTry) && dv.initURL == u && dv.initRange == rh {
		return false
	}
	vs := dv.vs
	t := newTask(model.KindInit, vs.snap.ID, vs.snap.Name, 0, 0, -1, u)
	t.rangeHdr = rh
	t.hint = "mp4"
	t.id = fmt.Sprintf("%s:init:%s", vs.snap.ID, hashShort(u+"|"+rh))
	dv.initURL, dv.initRange, dv.initAttempted = u, rh, true
	tr := e.runTaskSync(ctx, t)
	if tr != nil && tr.initData != nil {
		dv.initData = tr.initData
		ds.attachDASHKeys(ctx, e, dv)
		return true
	}
	// Maybe deduped by a concurrent/previous load: use cache.
	e.mu.RLock()
	cached := e.initCache[vs.snap.ID+"|"+u+"|"+rh]
	e.mu.RUnlock()
	if cached != nil {
		cp := *cached
		dv.initData = &cp
		ds.attachDASHKeys(ctx, e, dv)
		return true
	}
	dv.initNextTry = time.Now().Add(5 * time.Second)
	e.mu.Lock()
	e.addIssueLocked(model.SevError, "init-failed", vs.snap.ID, "latest", fmt.Sprintf("%s: failed to load/parse initialization section", vs.snap.Name))
	e.version++
	e.mu.Unlock()
	return false
}

// Static scheduling ----------------------------------------------------------------

func (ds *dashState) runStatic(e *Engine, dv *dashVariant) {
	ctx := e.ctx
	vs := dv.vs
	rep := dv.rep
	if rep.InitURL != "" {
		if !ds.ensureInit(ctx, e, dv) {
			e.mu.Lock()
			vs.snap.Status = "error"
			vs.snap.Message = "initialization section fetch failed"
			e.version++
			e.mu.Unlock()
			return
		}
	}
	refs, err := ds.staticRefs(ctx, e, dv)
	if ctx.Err() != nil {
		return
	}
	if err != nil || len(refs) == 0 {
		msg := "no playable segments"
		if err != nil {
			msg += ": " + err.Error()
		}
		e.mu.Lock()
		vs.snap.Status = "error"
		vs.snap.Message = msg
		e.addIssueLocked(model.SevError, "dash-segments", vs.snap.ID, "none", fmt.Sprintf("%s: %s", vs.snap.Name, msg))
		e.version++
		e.mu.Unlock()
		return
	}
	target := e.cfg.Segments
	idx := sampleIndices(len(refs), target)
	if target <= 0 {
		idx = make([]int, len(refs))
		for i := range idx {
			idx[i] = i
		}
	}
	for _, i := range idx {
		ref := refs[i]
		t := newTask(model.KindSegment, vs.snap.ID, vs.snap.Name, ref.Number, 0, ref.Order, ref.URL)
		t.rangeHdr = ref.Range
		t.declaredDur = ref.DeclaredDur
		applyDASHTaskImage(t, rep)
		t.hint = hintForContainer(ref.URL)
		if t.hint == "" {
			if strings.Contains(strings.ToLower(rep.MimeType), "mp4") {
				t.hint = "mp4"
			}
		}
		t.init = dv.initData
		t.id = fmt.Sprintf("%s:seg:%d", vs.snap.ID, ref.Number)
		if len(rep.DRM) > 0 {
			t.headerEnc = strings.Join(rep.DRM, ", ")
		}
		t.live = false
		e.schedule(t)
	}
	e.mu.Lock()
	vs.snap.Live = false
	vs.snap.Target = target
	vs.snap.Discovered = len(refs)
	vs.snap.Status = "done"
	e.version++
	e.mu.Unlock()
}

func (ds *dashState) staticRefs(ctx context.Context, e *Engine, dv *dashVariant) ([]dashRef, error) {
	rep := dv.rep
	switch rep.SegmentKind {
	case "template":
		return staticTemplateRefs(ds.doc, rep), nil
	case "list":
		return staticListRefs(rep), nil
	case "base":
		return ds.staticBaseRefs(ctx, e, dv)
	case "single":
		if rep.BaseURL == "" {
			return nil, errors.New("single-segment representation has no BaseURL")
		}
		return []dashRef{{Number: 1, Order: 1, URL: rep.BaseURL}}, nil
	default:
		return nil, errors.New("representation has no segment addressing (SegmentTemplate/List/Base)")
	}
}

// scheduleSingleSegment schedules the BaseURL resource of a representation
// with no segment addressing (single self-contained segment).
func (ds *dashState) scheduleSingleSegment(e *Engine, dv *dashVariant) {
	rep := dv.rep
	vs := dv.vs
	if rep.BaseURL == "" {
		return
	}
	t := newTask(model.KindSegment, vs.snap.ID, vs.snap.Name, 1, 0, 1, rep.BaseURL)
	applyDASHTaskImage(t, rep)
	t.hint = hintForContainer(rep.BaseURL)
	if t.hint == "" {
		if strings.Contains(strings.ToLower(rep.MimeType), "mp4") {
			t.hint = "mp4"
		} else if strings.Contains(strings.ToLower(rep.MimeType), "webm") {
			t.hint = "webm"
		}
	}
	if len(rep.DRM) > 0 {
		t.headerEnc = strings.Join(rep.DRM, ", ")
	}
	t.id = fmt.Sprintf("%s:seg:1", vs.snap.ID)
	e.schedule(t)
}

func staticTemplateRefs(doc *dash.MPD, rep dash.Representation) []dashRef {
	tmpl := rep.Template
	if tmpl == nil {
		return nil
	}
	ts := tmpl.Timescale
	if ts <= 0 {
		ts = 1
	}
	var out []dashRef
	if tmpl.HasTimeline {
		periodTicks := int64(math.MaxInt64)
		if rep.PeriodHasDur && rep.PeriodDuration > 0 {
			periodTicks = tmpl.PTO + int64(math.Round(rep.PeriodDuration*float64(ts)))
		}
		curT := int64(0)
		haveT := false
		idx := int64(0)
		tl := tmpl.Timeline
		for si, s := range tl {
			if s.D <= 0 {
				continue
			}
			if s.HasT {
				curT = s.T
				haveT = true
			} else if !haveT {
				curT = 0
				haveT = true
			}
			nextT := int64(0)
			hasNext := false
			for j := si + 1; j < len(tl); j++ {
				if tl[j].HasT {
					nextT = tl[j].T
					hasNext = true
					break
				}
			}
			addEntry := func(t int64) bool {
				if t >= periodTicks {
					return false
				}
				num := tmpl.StartNumber + idx
				u := rep.ResolveSegmentURL(dash.ExpandTemplate(tmpl.Media, &rep, num, t))
				out = append(out, dashRef{Number: num, Time: t, Order: float64(idx + 1), DeclaredDur: float64(s.D) / float64(ts), URL: u})
				idx++
				return true
			}
			if s.R < 0 {
				if hasNext {
					for curT < nextT && curT < periodTicks {
						if !addEntry(curT) {
							break
						}
						curT += s.D
					}
				} else if rep.PeriodHasDur && rep.PeriodDuration > 0 {
					for curT < periodTicks {
						if !addEntry(curT) {
							break
						}
						curT += s.D
					}
				} else {
					// Unbounded without duration: best effort, one entry.
					addEntry(curT)
					curT += s.D
				}
			} else {
				for k := int64(0); k <= s.R; k++ {
					if hasNext && curT >= nextT {
						break
					}
					if !addEntry(curT) {
						break
					}
					curT += s.D
				}
			}
		}
		return out
	}
	if !tmpl.HasDuration || tmpl.Duration <= 0 {
		return nil
	}
	segDur := float64(tmpl.Duration) / float64(ts)
	var count int64
	if tmpl.EndNumber > 0 {
		count = tmpl.EndNumber - tmpl.StartNumber + 1
	}
	if rep.PeriodHasDur && rep.PeriodDuration > 0 {
		n := int64(math.Ceil(rep.PeriodDuration/segDur - 1e-9))
		if count == 0 || n < count {
			count = n
		}
	}
	if count <= 0 || count > 200000 {
		return nil
	}
	for i := int64(0); i < count; i++ {
		num := tmpl.StartNumber + i
		tMedia := tmpl.PTO + i*tmpl.Duration
		u := rep.ResolveSegmentURL(dash.ExpandTemplate(tmpl.Media, &rep, num, tMedia))
		out = append(out, dashRef{Number: num, Time: tMedia, Order: float64(num), DeclaredDur: segDur, URL: u})
	}
	return out
}

func staticListRefs(rep dash.Representation) []dashRef {
	l := rep.List
	if l == nil {
		return nil
	}
	out := make([]dashRef, 0, len(l.URLs))
	for i, u := range l.URLs {
		dur := 0.0
		if l.HasDuration && l.Timescale > 0 {
			dur = float64(l.Duration) / float64(l.Timescale)
		}
		rh := ""
		if u.MediaRange != "" {
			rh = dashRangeHeader(u.MediaRange)
		}
		out = append(out, dashRef{
			Number: l.StartNumber + int64(i), Order: float64(i + 1), DeclaredDur: dur, URL: u.Media, Range: rh,
		})
	}
	return out
}

func (ds *dashState) staticBaseRefs(ctx context.Context, e *Engine, dv *dashVariant) ([]dashRef, error) {
	res, err := ds.fetchSidx(ctx, e, dv.rep, dv.initData)
	if err != nil {
		return nil, err
	}
	return res.refs, nil
}

func parseRangePair(s string) (int64, int64, bool) {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "bytes=") {
		s = strings.TrimPrefix(s, "bytes=")
	}
	parts := strings.SplitN(s, "-", 2)
	if len(parts) != 2 {
		return 0, 0, false
	}
	a, err1 := strconv.ParseInt(strings.TrimSpace(parts[0]), 10, 64)
	b, err2 := strconv.ParseInt(strings.TrimSpace(parts[1]), 10, 64)
	if err1 != nil || err2 != nil || a < 0 || b < a {
		return 0, 0, false
	}
	return a, b, true
}

// Head / features / summaries -------------------------------------------------------

func (e *Engine) applyDASHHeadLocked(doc *dash.MPD) {
	if doc == nil {
		return
	}
	e.setDashViolationsLocked(doc)
	ll := false
	atoMax := 0.0
	anyIncomplete := false
	hasTemplate, hasTimeline, hasList, hasBase, hasSingle, hasFMP4, hasWebM, hasDRM := false, false, false, false, false, false, false, false
	imageReps := 0
	imageTiles := []string{}
	for _, r := range doc.Reps {
		if r.Kind == "image" {
			imageReps++
			if r.ThumbnailTile != "" {
				imageTiles = append(imageTiles, r.ThumbnailTile)
			}
		}
		if r.Template != nil {
			hasTemplate = true
			if r.Template.HasTimeline {
				hasTimeline = true
			}
			if r.Template.ATO > 0 || r.Template.ATOInf || !r.Template.ATC {
				ll = true
			}
			if !r.Template.ATC {
				anyIncomplete = true
			}
			if r.Template.ATO > atoMax && !r.Template.ATOInf && r.Template.ATO < 1e6 {
				atoMax = r.Template.ATO
			}
		}
		if r.List != nil {
			hasList = true
		}
		if r.Base != nil {
			hasBase = true
			if r.Base.IndexRange != "" {
				hasBase = true
			}
		}
		if r.SegmentKind == "single" && r.BaseURL != "" {
			hasSingle = true
		}
		if strings.Contains(strings.ToLower(r.MimeType), "mp4") {
			hasFMP4 = true
		}
		if strings.Contains(strings.ToLower(r.MimeType), "webm") || strings.HasPrefix(strings.ToLower(r.Codecs), "vp0") || strings.HasPrefix(strings.ToLower(r.Codecs), "vp8") || strings.HasPrefix(strings.ToLower(r.Codecs), "vp9") || strings.HasPrefix(strings.ToLower(r.Codecs), "opus") {
			hasWebM = true
		}
		if r.Encrypted || len(r.DRM) > 0 {
			hasDRM = true
		}
	}
	if doc.LatencyTargetMs > 0 {
		ll = true
	}
	isLL := doc.Dynamic && ll
	proto := "DASH"
	if isLL {
		proto = "LL-DASH"
	}
	e.head.Protocol = proto
	e.head.Live = doc.Dynamic
	if doc.Dynamic {
		e.head.Mode = "live"
	} else {
		e.head.Mode = "vod"
	}
	e.head.LowLatency = isLL
	e.head.Chunked = e.head.Chunked || isLL
	e.head.Encrypted = e.head.Encrypted || hasDRM
	if len(doc.DRM) > 0 {
		e.head.DRM = strings.Join(doc.DRM, ", ")
	}
	// Features.
	if doc.Dynamic {
		e.setFeatureLocked("Dynamic MPD", "yes", fmt.Sprintf("minimumUpdatePeriod=%.1fs", doc.MUP))
	} else {
		e.setFeatureLocked("Dynamic MPD", "no", "static/VOD MPD")
	}
	if isLL {
		det := "chunked segments"
		if atoMax > 0 {
			det = fmt.Sprintf("max ATO=%.3fs", atoMax)
		}
		if anyIncomplete {
			det += " availabilityTimeComplete=false"
		}
		if doc.LatencyTargetMs > 0 {
			det += fmt.Sprintf(" latency target=%.0fms", doc.LatencyTargetMs)
		}
		e.setFeatureLocked("LL-DASH Chunked", "yes", det)
	} else if doc.Dynamic {
		e.setFeatureLocked("LL-DASH Chunked", "no", "complete segments only")
	}
	if hasTemplate {
		det := ""
		if hasTimeline {
			det = "SegmentTimeline"
		}
		e.setFeatureLocked("SegmentTemplate", "yes", det)
	}
	if hasList {
		e.setFeatureLocked("SegmentList", "yes", "")
	}
	if hasBase {
		e.setFeatureLocked("SegmentBase (sidx)", "yes", "")
	}
	if hasSingle {
		e.setFeatureLocked("Single-segment BaseURL", "yes", "")
	}
	if e.dash != nil && (e.dash.patchApplied > 0 || len(doc.PatchLocations) > 0) {
		if e.dash.patchApplied > 0 {
			e.setFeatureLocked("MPD Patching", "yes", fmt.Sprintf("%d applied · %d ops", e.dash.patchApplied, e.dash.patchLastOps))
		} else {
			e.setFeatureLocked("MPD Patching", "info", fmt.Sprintf("%d PatchLocation", len(doc.PatchLocations)))
		}
	} else {
		e.setFeatureLocked("MPD Patching", "no", "")
	}
	if len(doc.Periods) > 1 {
		e.setFeatureLocked("Multi-period", "yes", fmt.Sprintf("%d periods", len(doc.Periods)))
	}
	if len(doc.UTCTiming) > 0 {
		if !dsSyncKnown(e) {
			e.setFeatureLocked("UTCTiming", "info", doc.UTCTiming[0].SchemeIDURI)
		}
	} else {
		e.setFeatureLocked("UTCTiming", "no", "using local clock")
	}
	if hasDRM {
		e.setFeatureLocked("Content protection", "warn", strings.Join(doc.DRM, ", "))
	} else {
		e.setFeatureLocked("Content protection", "no", "")
	}
	if hasFMP4 && hasWebM {
		e.setFeatureLocked("Container", "info", "fMP4/CMAF + WebM/Matroska")
	} else if hasFMP4 {
		e.setFeatureLocked("Container", "info", "fMP4/CMAF (ISO BMFF)")
	} else if hasWebM {
		e.setFeatureLocked("Container", "info", "WebM/Matroska")
	}
	if doc.TSBD > 0 {
		e.setFeatureLocked("TimeShiftBuffer", "info", fmt.Sprintf("%.0fs", doc.TSBD))
	}
	if len(doc.EventStreams) > 0 {
		nEvents := 0
		for _, es := range doc.EventStreams {
			nEvents += len(es.Events)
		}
		e.setFeatureLocked("EventStreams", "yes", fmt.Sprintf("%d streams · %d events", len(doc.EventStreams), nEvents))
	} else {
		e.setFeatureLocked("EventStreams", "no", "")
	}
	if len(doc.InbandEventStreams) > 0 {
		schemes := make([]string, 0, len(doc.InbandEventStreams))
		for _, ib := range doc.InbandEventStreams {
			s := ib.SchemeIDURI
			if ib.Value != "" {
				s += "=" + ib.Value
			}
			schemes = append(schemes, s)
		}
		e.setFeatureLocked("Inband EventStreams", "yes", strings.Join(schemes, ", "))
	} else {
		e.setFeatureLocked("Inband EventStreams", "no", "")
	}
	if doc.ContentSteering != nil {
		if doc.SteeringError != "" {
			det := "error: " + doc.SteeringError
			if doc.SelectedServiceLocation != "" {
				det += " · selected=" + doc.SelectedServiceLocation
			}
			e.setFeatureLocked("Content Steering", "warn", det)
		} else {
			det := "selected=" + doc.SelectedServiceLocation
			if len(doc.SteeringPathwayPriority) > 0 {
				det += " · priority=" + strings.Join(doc.SteeringPathwayPriority, ",")
			}
			if doc.SteeringTTL > 0 {
				det += fmt.Sprintf(" · ttl=%.0fs", doc.SteeringTTL)
			}
			if doc.SteeringClones > 0 {
				det += fmt.Sprintf(" · clones=%d", doc.SteeringClones)
			}
			if det == "selected=" {
				det = shortStr(doc.ContentSteering.URL, 80)
			}
			e.setFeatureLocked("Content Steering", "yes", det)
		}
	}
	if imageReps > 0 {
		det := fmt.Sprintf("%d probed (thumbnails/images)", imageReps)
		if len(imageTiles) > 0 {
			det += " · tile " + strings.Join(imageTiles, ",")
		}
		e.setFeatureLocked("Images / Thumbnails", "yes", det)
	}
	var lcevcReps []string
	for _, r := range doc.Reps {
		lc := strings.ToLower(strings.TrimSpace(r.Codecs))
		if strings.HasPrefix(lc, "lvc1") || strings.HasPrefix(lc, "lvc2") {
			lcevcReps = append(lcevcReps, fmt.Sprintf("%s %dx%d", strings.ToUpper(lc[:4]), r.Width, r.Height))
		}
	}
	if len(lcevcReps) > 0 {
		e.setFeatureLocked("LCEVC Enhancement", "yes", strings.Join(lcevcReps, " · "))
	}
	// DASH annotations/descriptors parsed from AdaptationSet/Representation.
	maxLabels, maxAcc, maxViews, maxRatings, maxFP, maxSubs, maxCC := 0, 0, 0, 0, 0, 0, 0
	labelText := ""
	for _, r := range doc.Reps {
		if len(r.Labels) > maxLabels {
			maxLabels = len(r.Labels)
		}
		for _, l := range r.Labels {
			if labelText == "" && l.Text != "" {
				labelText = l.Text
			}
		}
		if len(r.Accessibility) > maxAcc {
			maxAcc = len(r.Accessibility)
		}
		if len(r.Viewpoints) > maxViews {
			maxViews = len(r.Viewpoints)
		}
		if len(r.Ratings) > maxRatings {
			maxRatings = len(r.Ratings)
		}
		if len(r.FramePacking) > maxFP {
			maxFP = len(r.FramePacking)
		}
		if len(r.SubRepresentations) > maxSubs {
			maxSubs = len(r.SubRepresentations)
		}
		if len(r.ContentComponents) > maxCC {
			maxCC = len(r.ContentComponents)
		}
	}
	var descParts []string
	if n := len(doc.ProgramInfo); n > 0 {
		descParts = append(descParts, fmt.Sprintf("ProgramInformation=%d", n))
	}
	if maxLabels > 0 {
		dt := fmt.Sprintf("labels=%d", maxLabels)
		if labelText != "" {
			dt += " (" + shortStr(labelText, 30) + ")"
		}
		descParts = append(descParts, dt)
	}
	if maxAcc > 0 {
		descParts = append(descParts, fmt.Sprintf("accessibility=%d", maxAcc))
	}
	if maxViews > 0 {
		descParts = append(descParts, fmt.Sprintf("viewpoints=%d", maxViews))
	}
	if maxRatings > 0 {
		descParts = append(descParts, fmt.Sprintf("ratings=%d", maxRatings))
	}
	if maxFP > 0 {
		descParts = append(descParts, fmt.Sprintf("framePacking=%d", maxFP))
	}
	if maxSubs > 0 {
		descParts = append(descParts, fmt.Sprintf("subRepresentations=%d", maxSubs))
	}
	if maxCC > 0 {
		descParts = append(descParts, fmt.Sprintf("contentComponents=%d", maxCC))
	}
	if len(descParts) > 0 {
		e.setFeatureLocked("DASH descriptors", "yes", strings.Join(descParts, " · "))
	}
	if len(doc.XLinks) > 0 {
		bad := 0
		for _, xl := range doc.XLinks {
			if !xl.Resolved && !xl.Deferred {
				bad++
			}
		}
		st := "yes"
		detail := xlinkDetail(doc.XLinks)
		if bad > 0 {
			st = "warn"
		}
		e.setFeatureLocked("XLink", st, detail)
	} else {
		e.setFeatureLocked("XLink", "no", "")
	}
	if doc.ResyncCount > 0 {
		e.setFeatureLocked("Resync", "yes", fmt.Sprintf("%d element(s)", doc.ResyncCount))
	} else {
		e.setFeatureLocked("Resync", "no", "")
	}
	e.setDASHValidationFeatureLocked()
	e.updateHealthLocked()
}

// setDashViolationsLocked replaces all dash-spec-* issues with the latest
// structural validation of doc.
func (e *Engine) setDashViolationsLocked(doc *dash.MPD) {
	issues := make([]model.Issue, 0, len(e.issues))
	keys := make([]string, 0, len(e.issueKeys))
	for i, is := range e.issues {
		if strings.HasPrefix(is.Code, "dash-spec-") {
			continue
		}
		issues = append(issues, is)
		keys = append(keys, e.issueKeys[i])
	}
	e.issues = issues
	e.issueKeys = keys
	e.issueIdx = make(map[string]int, len(keys))
	for i, k := range keys {
		e.issueIdx[k] = i
	}
	if doc == nil {
		return
	}
	for _, v := range dash.Validate(doc) {
		sev := model.SevWarn
		if v.Severity == "info" {
			sev = model.SevInfo
		}
		e.addIssueLocked(sev, "dash-spec-"+v.Code, "", v.Code, "MPD: "+v.Message)
	}
}

func (e *Engine) dashSpecIssueCountsLocked() (warns, infos int) {
	for _, is := range e.issues {
		if !strings.HasPrefix(is.Code, "dash-spec-") {
			continue
		}
		switch is.Severity {
		case model.SevWarn, model.SevError:
			warns++
		case model.SevInfo:
			infos++
		}
	}
	return
}

func (e *Engine) setDASHValidationFeatureLocked() {
	warns, infos := e.dashSpecIssueCountsLocked()
	switch {
	case warns > 0:
		e.setFeatureLocked("MPD validation", "warn", fmt.Sprintf("%d ISO 23009-1/DASH-IF structural violation(s)", warns))
	case infos > 0:
		e.setFeatureLocked("MPD validation", "info", fmt.Sprintf("%d ISO 23009-1/DASH-IF note(s)", infos))
	default:
		e.setFeatureLocked("MPD validation", "yes", "ISO 23009-1/DASH-IF structure verified")
	}
}

func dsSyncKnown(e *Engine) bool {
	return e.dash != nil && e.dash.utcSynced
}

func buildDASHInfo(ds *dashState, meta *netx.Meta, raw string, fetchMs float64, refresh int) *model.ManifestInfo {
	doc := ds.doc
	if doc == nil {
		return nil
	}
	if meta != nil {
		fetchMs = float64(meta.Duration.Microseconds()) / 1000.0
	}
	now := time.Now()
	info := &model.ManifestInfo{
		ID: "root", Protocol: "dash", Kind: "mpd", Title: "MPD manifest", URL: ds.mpdURL, FinalURL: ds.mpdURL,
		Live: doc.Dynamic, FetchedAt: now, FetchMs: fetchMs, Size: len(raw), HTTPStatus: 200, Raw: truncateRaw(raw), RefreshNum: refresh,
	}
	if meta != nil {
		info.HTTPStatus = meta.Status
		info.ETag = meta.ETag
	}
	title := fmt.Sprintf("%s / %s", map[bool]string{true: "Dynamic (live)", false: "Static (VOD)"}[doc.Dynamic], doc.Type)
	mRows := []model.KV{
		kv("Manifest", title),
		kv("URL", ds.mpdURL),
		kv("Profiles", doc.Profiles),
	}
	if doc.HasAST {
		mRows = append(mRows, kv("availabilityStartTime", doc.AST.Format(time.RFC3339Nano)))
	}
	if doc.HasPublish {
		mRows = append(mRows, kv("publishTime", doc.PublishTime.Format(time.RFC3339Nano)))
		age := now.Sub(doc.PublishTime)
		mRows = append(mRows, kv("publish age", fmt.Sprintf("%.0f ms", float64(age.Microseconds())/1000.0)))
	}
	if ds.clockOffset != 0 || ds.utcSynced {
		mRows = append(mRows, kv("Clock offset", fmt.Sprintf("%+.0f ms (%s)", float64(ds.clockOffset.Microseconds())/1000.0, shortTimingScheme(ds.utcSource))))
	}
	mRows = append(mRows,
		kv("minimumUpdatePeriod", fmt.Sprintf("%.3fs", doc.MUP)),
		kv("timeShiftBufferDepth", fmt.Sprintf("%.3fs", doc.TSBD)),
		kv("suggestedPresentationDelay", fmt.Sprintf("%.3fs", doc.SPD)),
		kv("minBufferTime", fmt.Sprintf("%.3fs", doc.MinBufferTime)),
		kv("maxSegmentDuration", fmt.Sprintf("%.3fs", doc.MaxSegmentDuration)),
		kv("refresh", fmt.Sprintf("#%d", refresh)),
	)
	if doc.MediaDuration > 0 {
		mRows = append(mRows, kv("mediaPresentationDuration", fmt.Sprintf("%.3fs", doc.MediaDuration)))
	}
	if doc.LatencyTargetMs > 0 {
		mRows = append(mRows, kv("ServiceDescription latency", fmt.Sprintf("%.0f ms", doc.LatencyTargetMs)))
	}
	if doc.Location != "" {
		mRows = append(mRows, kv("Location", shortStr(doc.Location, 90)))
	}
	for _, pi := range doc.ProgramInfo {
		var p []string
		if pi.Lang != "" {
			p = append(p, "lang="+pi.Lang)
		}
		if pi.Title != "" {
			p = append(p, "title="+pi.Title)
		}
		if pi.Source != "" {
			p = append(p, "source="+pi.Source)
		}
		if pi.Copyright != "" {
			p = append(p, "copyright="+pi.Copyright)
		}
		if pi.MoreInformationURL != "" {
			p = append(p, "url="+pi.MoreInformationURL)
		}
		mRows = append(mRows, kv("ProgramInformation", shortStr(strings.Join(p, " · "), 180)))
	}
	for _, ut := range doc.UTCTiming {
		mRows = append(mRows, kv("UTCTiming", ut.SchemeIDURI+" → "+shortStr(ut.Value, 70)))
	}
	if len(doc.PatchLocations) > 0 {
		for _, pl := range doc.PatchLocations {
			val := shortStr(pl.URL, 90)
			if pl.HasTTL {
				val += fmt.Sprintf(" ttl=%.0fs", pl.TTL)
			}
			if pl.ServiceLocation != "" {
				val += " serviceLocation=" + pl.ServiceLocation
			}
			mRows = append(mRows, kv("PatchLocation", val))
		}
	}
	if ds != nil && (ds.patchApplied > 0 || len(doc.PatchLocations) > 0) {
		val := fmt.Sprintf("%d patch(es) applied", ds.patchApplied)
		if ds.patchApplied > 0 {
			val += fmt.Sprintf(" · last %d ops", ds.patchLastOps)
		}
		if ds.patchFallbacks > 0 {
			val += fmt.Sprintf(" · %d fallback(s)", ds.patchFallbacks)
		}
		mRows = append(mRows, kv("MPD Patching", val))
	}
	if doc.ContentSteering != nil {
		val := shortStr(doc.ContentSteering.URL, 80)
		if doc.ContentSteering.DefaultServiceLocation != "" {
			val += " default=" + doc.ContentSteering.DefaultServiceLocation
		}
		if doc.ContentSteering.QueryBeforeStart {
			val += " queryBeforeStart=true"
		}
		if len(doc.ServiceLocations) > 0 {
			val += " locations=" + strings.Join(doc.ServiceLocations, ",")
		}
		mRows = append(mRows, kv("Content Steering", val))
		if doc.SelectedServiceLocation != "" {
			sel := doc.SelectedServiceLocation
			if len(doc.SteeringPathwayPriority) > 0 {
				sel += " · priority=" + strings.Join(doc.SteeringPathwayPriority, ",")
			}
			if doc.SteeringTTL > 0 {
				sel += fmt.Sprintf(" · ttl=%.0fs", doc.SteeringTTL)
			}
			if doc.SteeringReloadURI != "" {
				sel += " · reload=" + shortStr(doc.SteeringReloadURI, 60)
			}
			if doc.SteeringClones > 0 {
				sel += fmt.Sprintf(" · clones=%d", doc.SteeringClones)
			}
			mRows = append(mRows, kv("Steering selection", sel))
		}
		if doc.SteeringError != "" {
			mRows = append(mRows, kv("Steering error", doc.SteeringError))
		}
	}
	info.Sections = append(info.Sections, model.ManifestSection{Title: "MPD", Rows: mRows})
	if len(doc.XLinks) > 0 {
		var xRows []model.KV
		for _, xl := range doc.XLinks {
			act := xl.Actuate
			if act == "" {
				act = "onLoad"
			}
			val := act + " " + shortStr(xl.Href, 80)
			if xl.Resolved {
				val = "resolved · " + val
			} else if xl.Deferred {
				val = "deferred (onRequest) · " + val
			} else {
				val = "FAILED: " + xl.Error + " · " + val
			}
			xRows = append(xRows, kv(xlinkDesc(xl), val))
		}
		info.Sections = append(info.Sections, model.ManifestSection{Title: "XLink", Rows: xRows})
	}
	var pRows []model.KV
	for _, p := range doc.Periods {
		val := fmt.Sprintf("start=%.3fs", p.Start)
		if p.HasDuration {
			val += fmt.Sprintf(" duration=%.3fs", p.Duration)
		} else {
			val += " duration=open"
		}
		if p.Index == ds.activePeriod {
			val += "  [ACTIVE]"
		}
		if len(p.Subsets) > 0 {
			var subs []string
			for _, sub := range p.Subsets {
				subs = append(subs, fmt.Sprintf("%s(contains=%v)", sub.ID, sub.Contains))
			}
			val += " subsets=" + strings.Join(subs, ",")
		}
		pRows = append(pRows, kv("Period "+p.ID, val))
	}
	info.Sections = append(info.Sections, model.ManifestSection{Title: "Periods", Rows: pRows})

	var rRows []model.KV
	for _, r := range doc.Reps {
		key := fmt.Sprintf("p%d %s %s", r.PeriodIndex, r.Kind, r.ID)
		var parts []string
		if r.Codecs != "" {
			parts = append(parts, r.Codecs)
		}
		if r.ThumbnailTile != "" {
			parts = append(parts, "tile "+r.ThumbnailTile)
		}
		if r.Width > 0 && r.Height > 0 {
			parts = append(parts, fmt.Sprintf("%dx%d", r.Width, r.Height))
		}
		if r.FrameRate > 0 {
			parts = append(parts, fmt.Sprintf("%.3gfps", r.FrameRate))
		}
		if r.Bandwidth > 0 {
			parts = append(parts, fmt.Sprintf("%.2fMbps", float64(r.Bandwidth)/1e6))
		}
		mode := r.SegmentKind
		if r.Template != nil {
			mode += fmt.Sprintf(" ts=%d", r.Template.Timescale)
			if r.Template.HasTimeline {
				mode += " timeline"
			}
			if r.Template.ATO > 0 {
				if r.Template.ATOInf {
					mode += " ATO=INF"
				} else {
					mode += fmt.Sprintf(" ATO=%.3fs", r.Template.ATO)
				}
			}
			if !r.Template.ATC {
				mode += " ATC=false"
			}
		}
		if len(r.DRM) > 0 {
			parts = append(parts, "DRM:"+strings.Join(r.DRM, "/"))
		}
		if len(r.Resync) > 0 {
			parts = append(parts, fmt.Sprintf("resync=%d", len(r.Resync)))
		}
		if len(r.Labels) > 0 {
			var ls []string
			for _, l := range r.Labels {
				t := l.Text
				if l.Lang != "" {
					t = l.Lang + ":" + t
				}
				if l.Group {
					t = "group " + t
				}
				ls = append(ls, t)
			}
			parts = append(parts, "labels="+shortStr(strings.Join(ls, "/"), 60))
		}
		if len(r.Accessibility) > 0 {
			parts = append(parts, fmt.Sprintf("accessibility=%d", len(r.Accessibility)))
		}
		if len(r.Viewpoints) > 0 {
			parts = append(parts, fmt.Sprintf("viewpoints=%d", len(r.Viewpoints)))
		}
		if len(r.Ratings) > 0 {
			parts = append(parts, fmt.Sprintf("ratings=%d", len(r.Ratings)))
		}
		if len(r.FramePacking) > 0 {
			parts = append(parts, fmt.Sprintf("framePacking=%d", len(r.FramePacking)))
		}
		if len(r.ContentComponents) > 0 {
			parts = append(parts, fmt.Sprintf("components=%d", len(r.ContentComponents)))
		}
		if len(r.SubRepresentations) > 0 {
			parts = append(parts, fmt.Sprintf("subRepresentations=%d", len(r.SubRepresentations)))
		}
		val := shortStr(strings.Join(parts, " ")+"  ["+mode+"]", 200)
		rRows = append(rRows, kv(key, val))
	}
	if len(rRows) > 0 {
		info.Sections = append(info.Sections, model.ManifestSection{Title: "Representations", Rows: rRows})
	}
	if len(doc.EventStreams) > 0 {
		var eRows []model.KV
		for i, es := range doc.EventStreams {
			key := es.SchemeIDURI
			if key == "" {
				key = fmt.Sprintf("EventStream #%d", i+1)
			}
			var evs []string
			if es.Value != "" {
				evs = append(evs, "value="+es.Value)
			}
			if es.PeriodID != "" {
				evs = append(evs, "period="+es.PeriodID)
			}
			evs = append(evs, fmt.Sprintf("timescale=%d", es.Timescale), fmt.Sprintf("events=%d", len(es.Events)))
			if len(es.Events) > 0 {
				evs = append(evs, fmt.Sprintf("first@%d", es.Events[0].PresentationTime), fmt.Sprintf("last@%d", es.Events[len(es.Events)-1].PresentationTime))
				if md := es.Events[len(es.Events)-1].MessageData; md != "" {
					evs = append(evs, "messageData="+shortStr(md, 40))
				} else if v := es.Events[len(es.Events)-1].Value; v != "" {
					evs = append(evs, "value="+shortStr(v, 40))
				}
			}
			eRows = append(eRows, kv(key, shortStr(strings.Join(evs, " · "), 130)))
		}
		info.Sections = append(info.Sections, model.ManifestSection{Title: "EventStreams", Rows: eRows})
	}
	if len(doc.InbandEventStreams) > 0 {
		var ibRows []model.KV
		for _, ib := range doc.InbandEventStreams {
			val := "in-band events (emsg)"
			if ib.Value != "" {
				val += " value=" + ib.Value
			}
			if ib.Timescale > 0 {
				val += fmt.Sprintf(" timescale=%d", ib.Timescale)
			}
			ibRows = append(ibRows, kv(ib.SchemeIDURI, val))
		}
		info.Sections = append(info.Sections, model.ManifestSection{Title: "Inband EventStreams", Rows: ibRows})
	}
	if doc.ResyncCount > 0 {
		var rsRows []model.KV
		for _, r := range doc.Reps {
			for _, rs := range r.Resync {
				rsRows = append(rsRows, kv(fmt.Sprintf("p%d %s", r.PeriodIndex, r.ID), fmt.Sprintf("Resync type=%d dT=%d", rs.Type, rs.DT)))
			}
		}
		if len(rsRows) > 0 {
			info.Sections = append(info.Sections, model.ManifestSection{Title: "Resync", Rows: rsRows})
		}
	}
	var secRows []model.KV
	seenDRM := map[string]bool{}
	for _, r := range doc.Reps {
		for _, cp := range r.ContentProt {
			val := cp.SchemeIDURI
			if cp.System != "" {
				val = cp.System + " (" + cp.SchemeIDURI + ")"
			}
			if cp.Value != "" {
				val += " value=" + cp.Value
			}
			if cp.DefaultKID != "" {
				val += " KID=" + shortStr(cp.DefaultKID, 40)
			}
			if cp.HasPSSH {
				val += " +PSSH"
			}
			if !seenDRM[val] {
				seenDRM[val] = true
				secRows = append(secRows, kv("ContentProtection", shortStr(val, 120)))
			}
		}
	}
	if len(secRows) == 0 {
		secRows = append(secRows, kv("ContentProtection", "none (clear)"))
	}
	if doc.PsshCount > 0 {
		secRows = append(secRows, kv("PSSH boxes", fmt.Sprintf("%d", doc.PsshCount)))
	}
	info.Sections = append(info.Sections, model.ManifestSection{Title: "Protection", Rows: secRows})

	// Features summary.
	info.Features = append(info.Features, model.Feature{Name: "Type", Status: "info", Detail: title})
	if len(doc.Periods) > 1 {
		info.Features = append(info.Features, model.Feature{Name: "Periods", Status: "yes", Detail: fmt.Sprintf("%d", len(doc.Periods))})
	}
	info.Features = append(info.Features, model.Feature{Name: "UTCTiming", Status: map[bool]string{true: "yes", false: "no"}[len(doc.UTCTiming) > 0]})
	if len(doc.DRM) > 0 {
		info.Features = append(info.Features, model.Feature{Name: "DRM", Status: "warn", Detail: strings.Join(doc.DRM, ", ")})
	}
	if len(doc.EventStreams) > 0 {
		info.Features = append(info.Features, model.Feature{Name: "EventStreams", Status: "yes", Detail: fmt.Sprintf("%d streams", len(doc.EventStreams))})
	}
	if len(doc.InbandEventStreams) > 0 {
		info.Features = append(info.Features, model.Feature{Name: "Inband EventStreams", Status: "yes", Detail: fmt.Sprintf("%d streams", len(doc.InbandEventStreams))})
	}
	if ds != nil && (ds.patchApplied > 0 || len(doc.PatchLocations) > 0) {
		st := "info"
		det := fmt.Sprintf("%d PatchLocation", len(doc.PatchLocations))
		if ds.patchApplied > 0 {
			st = "yes"
			det = fmt.Sprintf("%d applied · %d ops", ds.patchApplied, ds.patchLastOps)
		}
		info.Features = append(info.Features, model.Feature{Name: "MPD Patching", Status: st, Detail: det})
	}
	if doc.ContentSteering != nil {
		st, det := "yes", "selected="+doc.SelectedServiceLocation
		if doc.SteeringError != "" {
			st, det = "warn", doc.SteeringError
		}
		info.Features = append(info.Features, model.Feature{Name: "Content Steering", Status: st, Detail: det})
	}
	if len(doc.XLinks) > 0 {
		info.Features = append(info.Features, model.Feature{Name: "XLink", Status: "yes", Detail: xlinkDetail(doc.XLinks)})
	}
	if doc.ResyncCount > 0 {
		info.Features = append(info.Features, model.Feature{Name: "Resync", Status: "yes", Detail: fmt.Sprintf("%d elements", doc.ResyncCount)})
	}
	return info
}

var (
	_ = sort.Ints
	_ = strconv.Itoa
)
