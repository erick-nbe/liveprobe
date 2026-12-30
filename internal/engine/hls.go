package engine

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"liveprobe/internal/hls"
	"liveprobe/internal/media"
	"liveprobe/internal/model"
	"liveprobe/internal/netx"
)

// hlsAggregate gathers stream-level HLS/LL-HLS/LHLS features across variants.
type hlsAggregate struct {
	variants               int
	parts                  bool
	blockingReload         bool
	preloadHints           bool
	prefetch               bool
	prefetchTag            string
	xPrefetch              bool
	chunked                bool
	fmp4                   bool
	ts                     bool
	aes128                 bool
	drm                    bool
	sampleAES              bool
	iframe                 bool
	images                 bool
	steering               bool
	steeringErr            string
	steeringDetail         string
	altAudio               bool
	subtitles              bool
	independent            bool
	deltaUpdates           bool
	interstitials          int
	preloadDateRanges      int
	interstitialAssetLists int
	interstitialAssets     int
	interstitialPreloads   int
	interstitialErrors     int
	skipSegments           int
	removedDateRanges      int
	renditionReport        bool
	liveSet                bool
	live                   bool
	partTarget             float64
	holdBack               float64
	partHoldBack           float64
	targetDur              float64
	unknownTags            map[string]bool
	lastPDT                time.Time
	lastPDTEnd             time.Time
	sessionData            map[string]string
}

type hlsKeyEntry struct {
	data []byte
	err  error
}

// hlsMasterState is shared between the initial master setup and the live
// master refresh loop so newly appearing variants/renditions/I-frame playlists
// are added exactly once.
type hlsMasterState struct {
	url       string
	uriRunner map[string]*hlsRunner // raw playlist URI -> runner (dedupe shared URIs)
	runners   map[string]*hlsRunner // logical identity -> runner (token rotation updates)
	nextIdx   int
	usedNames map[string]int
	refresh   int
	etag      string
	lastMod   string

	steering   *hlsSteeringState
	lastMaster *hls.Master
	lastMeta   *netx.Meta
	lastRaw    string
}

func (ms *hlsMasterState) ensureMaps() {
	if ms.uriRunner == nil {
		ms.uriRunner = map[string]*hlsRunner{}
	}
	if ms.runners == nil {
		ms.runners = map[string]*hlsRunner{}
	}
	if ms.usedNames == nil {
		ms.usedNames = map[string]int{}
	}
}

type hlsMediaInitial struct {
	pl      *hls.MediaPlaylist
	raw     string
	meta    *netx.Meta
	base    string
	at      time.Time
	fetchMs float64
}

type hlsRunner struct {
	e            *Engine
	vs           *variantState
	vid          string
	name         string
	uri          atomic.Value // current playlist URL (may rotate on master refresh)
	imported     map[string]string
	initial      *hlsMediaInitial
	kind         string
	refresh      int
	live         bool
	ignored      map[string]bool
	keys         map[string]*hlsKeyEntry
	initKey      string
	initData     *media.InitData
	useBlocking  bool
	blockFails   int
	playlistFail int
	lastErrMsg   string
	initialRaw   string
	initialMeta  *netx.Meta
	seenFirst    int64
	seenLast     int64
	seenAny      bool

	assetListCache     map[string]interstitialResourceState
	preloadCache       map[string]interstitialResourceState
	assetListCount     int
	assetListAssets    int
	preloadCount       int
	interstitialErrors int
}

// interstitialResourceState caches the result of fetching an X-ASSET-LIST
// JSON document or a Preload Date Range X-URI resource.
type interstitialResourceState struct {
	ok     bool
	assets int
	err    string
}

func (r *hlsRunner) currentURI() string {
	if v := r.uri.Load(); v != nil {
		if s, ok := v.(string); ok {
			return s
		}
	}
	return ""
}

func (r *hlsRunner) setURI(u string) { r.uri.Store(u) }

// ingestHLSMaster folds master-level metadata/features into the engine.
func (e *Engine) ingestHLSMaster(m *hls.Master) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.hls.sessionData == nil {
		e.hls.sessionData = map[string]string{}
	}
	for k, v := range m.SessionData {
		e.hls.sessionData[k] = v
	}
	if len(m.IFrameVariants) > 0 {
		e.hls.iframe = true
	}
	for _, k := range m.SessionKeys {
		if k.Method == "" || k.Method == "NONE" {
			continue
		}
		if k.KeyFormat != "" && k.KeyFormat != "identity" {
			e.hls.drm = true
		} else if strings.HasPrefix(strings.ToUpper(k.Method), "SAMPLE-AES") {
			e.hls.sampleAES = true
		} else {
			e.hls.aes128 = true
		}
	}
	if m.IndependentSegments {
		e.hls.independent = true
	}
	for _, md := range m.Media {
		switch md.Type {
		case "AUDIO":
			e.hls.altAudio = true
		case "SUBTITLES", "CLOSED-CAPTIONS":
			e.hls.subtitles = true
		}
	}
	if e.hls.unknownTags == nil {
		e.hls.unknownTags = map[string]bool{}
	}
	e.setHLSViolationsLocked("", "HLS multivariant playlist: ", hls.ValidateMaster(m))
	if ms := e.hlsMaster; ms != nil && ms.steering != nil {
		e.hls.steering = true
		e.hls.steeringErr = ms.steering.lastError
		e.hls.steeringDetail = ms.steering.featureDetail()
	} else if m.Steering != nil {
		e.hls.steering = true
		e.hls.steeringErr = ""
		e.hls.steeringDetail = "configured"
	} else {
		e.hls.steering = false
		e.hls.steeringErr = ""
		e.hls.steeringDetail = ""
	}
	e.applyHLSFeaturesLocked()
	e.version++
}

// registerHLSMasterVariants creates variants/runners for every new playlist
// referenced by a master playlist: regular variants, alternate renditions and
// EXT-X-I-FRAME-STREAM-INF trick-play playlists. It returns how many runners
// were started. Safe to call again on master refresh; URI dedupe prevents
// duplicate variants.
func hlsStreamIdentity(v hls.Variant) string {
	return fmt.Sprintf("stream|%d|%d|%dx%d|%.3f|%s|%s|%s|%s|%s",
		v.Bandwidth, v.AvgBandwidth, v.Width, v.Height, v.FrameRate, strings.ToLower(v.Codecs),
		v.Audio, v.Video, v.Subtitles, v.ClosedCaptions)
}

func hlsMediaIdentity(md hls.Media) string {
	return fmt.Sprintf("media|%s|%s|%s|%s|%s|%s|%s",
		strings.ToUpper(md.Type), md.GroupID, md.Name, md.Language, md.Channels, md.InstreamID, md.StableRenditionID)
}

func hlsIFrameIdentity(iv hls.IFrameVariant) string {
	return fmt.Sprintf("iframe|%d|%dx%d|%s|%s", iv.Bandwidth, iv.Width, iv.Height, strings.ToLower(iv.Codecs), iv.Video)
}

func hlsImageIdentity(iv hls.ImageVariant) string {
	return fmt.Sprintf("image|%d|%dx%d|%s|%s|%s", iv.Bandwidth, iv.Width, iv.Height, strings.ToLower(iv.Codecs), iv.Video, iv.URI)
}

// registerHLSMasterVariants creates variants/runners for every new playlist
// referenced by a master playlist: regular variants, alternate renditions and
// EXT-X-I-FRAME-STREAM-INF trick-play playlists. Existing runners are matched
// by logical identity so token rotation in playlist URIs updates the URL in
// place instead of creating duplicate variants. Shared media URIs (e.g. one
// video rendition listed for multiple audio groups) are probed only once.
func (e *Engine) registerHLSMasterVariants(m *hls.Master) int {
	ms := e.hlsMaster
	if ms == nil {
		return 0
	}
	ms.ensureMaps()
	uniqueName := func(n string) string {
		ms.usedNames[n]++
		if ms.usedNames[n] > 1 {
			return fmt.Sprintf("%s (%d)", n, ms.usedNames[n])
		}
		return n
	}
	added := 0
	upsert := func(identity, rawURI, kind, name string, declared model.VariantSpec) {
		if rawURI == "" {
			return
		}
		// Same raw URI already registered (possibly under another logical
		// identity, e.g. one video playlist referenced by 3 audio groups).
		if _, exists := ms.uriRunner[rawURI]; exists {
			return
		}
		if r, exists := ms.runners[identity]; exists {
			old := r.currentURI()
			if old != rawURI {
				r.setURI(rawURI)
				delete(ms.uriRunner, old)
				ms.uriRunner[rawURI] = r
				e.mu.Lock()
				r.vs.snap.URL = rawURI
				r.vs.snap.PlaylistURL = rawURI
				r.vs.snap.Declared = declared
				r.vs.declaredCodecs = declared.Codecs
				e.version++
				e.mu.Unlock()
			}
			return
		}
		vs := newVariantState(fmt.Sprintf("hls-v%d", ms.nextIdx), uniqueName(name), "hls", kind, rawURI)
		vs.snap.PlaylistURL = rawURI
		vs.snap.Declared = declared
		vs.declaredCodecs = declared.Codecs
		ms.nextIdx++
		e.registerVariant(vs)
		r := &hlsRunner{
			e: e, vs: vs, vid: vs.snap.ID, name: vs.snap.Name, kind: kind,
			imported: m.ImportedVars, keys: map[string]*hlsKeyEntry{},
			ignored: map[string]bool{}, useBlocking: true,
		}
		r.setURI(rawURI)
		ms.runners[identity] = r
		ms.uriRunner[rawURI] = r
		e.startRunner(r)
		added++
	}
	for _, v := range m.Variants {
		if v.URI == "" {
			continue
		}
		kind := "video"
		hasVideo := v.Width > 0 || v.Height > 0 || codecsHaveVideo(v.Codecs)
		hasAudio := codecsHaveAudio(v.Codecs)
		if !hasVideo && hasAudio {
			kind = "audio"
		}
		name := variantNameFor(v, kind, ms.nextIdx)
		decl := model.VariantSpec{
			Bandwidth: v.Bandwidth, AvgBandwidth: v.AvgBandwidth, Width: v.Width, Height: v.Height,
			FrameRate: v.FrameRate, Codecs: v.Codecs, Mime: "application/vnd.apple.mpegurl",
			Group: v.Audio,
		}
		if v.Video != "" {
			decl.Role = "video group " + v.Video
		}
		upsert(hlsStreamIdentity(v), v.URI, kind, name, decl)
	}
	for _, md := range m.Media {
		if md.URI == "" {
			continue
		}
		kind := "audio"
		switch md.Type {
		case "AUDIO":
			kind = "audio"
		case "SUBTITLES":
			kind = "subtitle"
		case "VIDEO":
			kind = "video"
		case "CLOSED-CAPTIONS":
			continue
		}
		name := strings.Title(strings.ToLower(md.Type)) + " " + md.Name
		if md.Name == "" {
			name = strings.Title(strings.ToLower(md.Type)) + " " + md.GroupID
		}
		if md.Language != "" && md.Language != "und" {
			name += " [" + md.Language + "]"
		}
		decl := model.VariantSpec{Lang: md.Language, Group: md.GroupID, Role: md.Name, Mime: "application/vnd.apple.mpegurl"}
		if md.Channels != "" {
			decl.Channels = atoiSafe(strings.Split(md.Channels, "/")[0])
		}
		upsert(hlsMediaIdentity(md), md.URI, kind, name, decl)
	}
	for _, iv := range m.IFrameVariants {
		if iv.URI == "" {
			continue
		}
		name := "iframe"
		if iv.Height > 0 {
			name = fmt.Sprintf("iframe %dp", iv.Height)
			if iv.Width > 0 {
				name = fmt.Sprintf("iframe %dx%d", iv.Width, iv.Height)
			}
		} else if iv.Bandwidth > 0 {
			name = fmt.Sprintf("iframe %.2f Mbps", float64(iv.Bandwidth)/1e6)
		}
		decl := model.VariantSpec{
			Bandwidth: iv.Bandwidth, Width: iv.Width, Height: iv.Height, Codecs: iv.Codecs,
			Mime: "application/vnd.apple.mpegurl", Group: iv.Video, Role: "I-frame playlist",
		}
		upsert(hlsIFrameIdentity(iv), iv.URI, "iframe", name, decl)
	}
	for _, iv := range m.ImageVariants {
		if iv.URI == "" {
			continue
		}
		name := "image"
		if iv.Width > 0 && iv.Height > 0 {
			name = fmt.Sprintf("image %dx%d", iv.Width, iv.Height)
		} else if iv.Bandwidth > 0 {
			name = fmt.Sprintf("image %.2f Mbps", float64(iv.Bandwidth)/1e6)
		}
		decl := model.VariantSpec{
			Bandwidth: iv.Bandwidth, AvgBandwidth: iv.AvgBandwidth, Width: iv.Width, Height: iv.Height,
			Codecs: iv.Codecs, Mime: "application/vnd.apple.mpegurl", Group: iv.Video, Role: "Image playlist",
		}
		upsert(hlsImageIdentity(iv), iv.URI, "image", name, decl)
	}
	return added
}

// hlsMasterRefreshDone reports whether the master playlist is no longer worth
// polling: every HLS variant is VOD-finished or failed (none loading/live).
func (e *Engine) hlsMasterRefreshDone() bool {
	e.mu.RLock()
	defer e.mu.RUnlock()
	seen := false
	for _, vs := range e.variants {
		if vs.snap.Protocol != "hls" {
			continue
		}
		seen = true
		switch vs.snap.Status {
		case "live", "loading", "":
			return false
		}
	}
	return seen
}

func (e *Engine) runHLSMasterRefresh(ms *hlsMasterState) {
	ctx := e.ctx
	interval := 10 * time.Second
	if e.cfg.Poll > 0 {
		interval = e.cfg.Poll
	}
	if interval < 200*time.Millisecond {
		interval = 200 * time.Millisecond
	}
	next := time.Now().Add(interval)
	tick := 150 * time.Millisecond
	if interval < tick {
		tick = interval
	}
	ticker := time.NewTicker(tick)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			if ms.steering != nil {
				e.hlsSteeringTick(ms)
			}
			if e.hlsMasterRefreshDone() {
				return
			}
			if now.Before(next) {
				continue
			}
			next = now.Add(interval)
			e.refreshHLSMaster(ms)
		}
	}
}

func (e *Engine) refreshHLSMaster(ms *hlsMasterState) {
	ctx := e.ctx
	if ctx.Err() != nil {
		return
	}
	extra := http.Header{}
	if ms.etag != "" {
		extra.Set("If-None-Match", ms.etag)
	}
	if ms.lastMod != "" {
		extra.Set("If-Modified-Since", ms.lastMod)
	}
	cctx, cancel := context.WithTimeout(ctx, e.cfg.PlaylistTimeout)
	defer cancel()
	resp, err := e.fetcher.FetchManifest(cctx, ms.url, "", extra)
	if err != nil {
		e.notePlaylistFetch(false)
		if ctx.Err() == nil {
			e.mu.Lock()
			e.addIssueLocked(model.SevWarn, "master-refresh", "", "latest", "HLS master refresh failed: "+cleanNetErr(err))
			e.version++
			e.mu.Unlock()
		}
		return
	}
	if resp.NotModified {
		e.notePlaylistFetch(true)
		return
	}
	raw := strings.TrimPrefix(string(resp.Body), "\ufeff")
	if !hls.IsMasterContent(raw) {
		e.notePlaylistFetch(false)
		e.mu.Lock()
		e.addIssueLocked(model.SevWarn, "master-refresh", "", "latest", "HLS master refresh returned content that is not a master playlist")
		e.version++
		e.mu.Unlock()
		return
	}
	m, perr := hls.ParseMaster(raw, ms.url)
	if perr != nil {
		e.notePlaylistFetch(false)
		e.mu.Lock()
		e.addIssueLocked(model.SevWarn, "master-refresh", "", "latest", "HLS master refresh parse failed: "+perr.Error())
		e.version++
		e.mu.Unlock()
		return
	}
	e.notePlaylistFetch(true)
	ms.refresh++
	if resp.Meta != nil {
		ms.etag = resp.Meta.ETag
		ms.lastMod = resp.Meta.LastModified
		ms.lastMeta = resp.Meta
	}
	ms.lastRaw = raw
	ms.lastMaster = m
	if m.Steering == nil {
		ms.steering = nil
	} else if ms.steering == nil || ms.steering.masterServerURI != m.Steering.ServerURI || ms.steering.initialPathway != m.Steering.PathwayID {
		ms.steering = newHLSContentSteering(m.Steering)
		e.refreshHLSSteering(ctx, ms, m, true)
		if ms.steering.lastError != "" {
			e.noteHLSSteeringIssue(ms, model.SevWarn, "steering-failed",
				fmt.Sprintf("HLS Content Steering %s: %s", shortStr(ms.steering.masterServerURI, 80), ms.steering.lastError))
		}
	}
	view := e.hlsMasterView(m, ms.steering)
	e.ingestHLSMaster(m)
	info := buildHLSMasterInfo(m, resp.Meta, ms.url, raw, ms.steering)
	info.RefreshNum = ms.refresh
	info.FetchedAt = time.Now()
	e.updateManifest("root", info, true)
	if added := e.registerHLSMasterVariants(&view); added > 0 {
		e.mu.Lock()
		e.addIssueLocked(model.SevInfo, "master-update", "", "latest",
			fmt.Sprintf("HLS master refresh #%d added %d variant(s)/rendition(s)", ms.refresh, added))
		e.version++
		e.mu.Unlock()
	}
}

func (e *Engine) setupHLS(body []byte, meta *netx.Meta, base string) error {
	raw := strings.TrimPrefix(string(body), "\ufeff")
	e.mu.Lock()
	e.head.FinalURL = base
	e.head.Encrypted = false
	e.mu.Unlock()
	if hls.IsMasterContent(raw) {
		master, err := hls.ParseMaster(raw, base)
		if err != nil {
			return fmt.Errorf("master playlist: %w", err)
		}
		if len(master.Variants) == 0 && len(master.Media) == 0 && len(master.IFrameVariants) == 0 {
			return errors.New("HLS master playlist has no variants or renditions")
		}
		ms := &hlsMasterState{
			url: base, uriRunner: map[string]*hlsRunner{}, runners: map[string]*hlsRunner{},
			usedNames: map[string]int{}, refresh: 1,
		}
		if meta != nil {
			ms.etag, ms.lastMod = meta.ETag, meta.LastModified
		}
		e.hlsMaster = ms
		ms.lastMaster = master
		ms.lastMeta = meta
		ms.lastRaw = raw
		if master.Steering != nil {
			ms.steering = newHLSContentSteering(master.Steering)
			e.refreshHLSSteering(e.ctx, ms, master, true)
			if ms.steering.lastError != "" {
				e.noteHLSSteeringIssue(ms, model.SevWarn, "steering-failed",
					fmt.Sprintf("HLS Content Steering %s: %s", shortStr(ms.steering.masterServerURI, 80), ms.steering.lastError))
			}
		}
		view := e.hlsMasterView(master, ms.steering)
		e.ingestHLSMaster(master)
		e.mu.Lock()
		e.head.Title = hlsTitle(master, base)
		e.mu.Unlock()
		info := buildHLSMasterInfo(master, meta, base, raw, ms.steering)
		info.RefreshNum = 1
		e.updateManifest("root", info, true)
		added := e.registerHLSMasterVariants(&view)
		if added == 0 {
			return errors.New("HLS master playlist has no playable variant/rendition URIs")
		}
		// Master refresh keeps track of variants/renditions/I-frame playlists
		// appearing later on live streams and terminates by itself for VOD.
		e.runnerWG.Add(1)
		go func() {
			defer e.runnerWG.Done()
			e.runHLSMasterRefresh(ms)
		}()
		return nil
	}
	// Media playlist directly.
	pl, err := hls.ParseMedia(raw, base, nil)
	if err != nil {
		return fmt.Errorf("media playlist: %w", err)
	}
	name := "stream"
	if u, err := url.Parse(base); err == nil {
		baseName := u.Path
		if i := strings.LastIndex(baseName, "/"); i >= 0 && i+1 < len(baseName) {
			baseName = baseName[i+1:]
		}
		if baseName != "" && baseName != "index.m3u8" && baseName != "playlist.m3u8" {
			name = strings.TrimSuffix(baseName, ".m3u8")
		} else if u.Host != "" {
			name = u.Host
		}
	}
	kind := "video"
	if len(pl.Segments) > 0 {
		if strings.HasSuffix(strings.ToLower(pl.Segments[0].URI), ".ts") || strings.Contains(pl.Segments[0].URI, ".ts?") {
			kind = "video"
		}
	}
	vs := newVariantState("hls-v0", name, "hls", kind, base)
	vs.snap.PlaylistURL = base
	vs.snap.Declared = model.VariantSpec{Mime: "application/vnd.apple.mpegurl"}
	e.registerVariant(vs)
	e.mu.Lock()
	e.head.Title = name
	e.mu.Unlock()
	info := &model.ManifestInfo{
		ID: "root", Protocol: "hls", Kind: "media", Title: "Media playlist", URL: base, FinalURL: base,
		Live: pl.Live(), FetchedAt: time.Now(), FetchMs: float64(meta.TTFB.Microseconds()) / 1000.0,
		Size: len(raw), HTTPStatus: meta.Status, Raw: truncateRaw(raw),
	}
	e.updateManifest("root", info, true)
	r := &hlsRunner{
		e: e, vs: vs, vid: vs.snap.ID, name: name, kind: kind,
		keys: map[string]*hlsKeyEntry{}, ignored: map[string]bool{}, useBlocking: true,
		initial: &hlsMediaInitial{pl: pl, raw: raw, meta: meta, base: base, at: time.Now(), fetchMs: info.FetchMs},
	}
	r.setURI(base)
	e.startRunner(r)
	return nil
}

func atoiSafe(s string) int {
	v, _ := strconv.Atoi(strings.TrimSpace(s))
	return v
}

func codecsHaveVideo(codecs string) bool {
	for _, t := range strings.Split(strings.ToLower(codecs), ",") {
		t = strings.TrimSpace(t)
		if strings.HasPrefix(t, "avc") || strings.HasPrefix(t, "hvc") || strings.HasPrefix(t, "hev") || strings.HasPrefix(t, "av01") || strings.HasPrefix(t, "vp0") || strings.HasPrefix(t, "mp4v") || strings.HasPrefix(t, "dvh") {
			return true
		}
	}
	return false
}

func codecsHaveAudio(codecs string) bool {
	for _, t := range strings.Split(strings.ToLower(codecs), ",") {
		t = strings.TrimSpace(t)
		if strings.HasPrefix(t, "mp4a") || strings.HasPrefix(t, "ac-3") || strings.HasPrefix(t, "ec-3") || strings.HasPrefix(t, "opus") || strings.HasPrefix(t, "mp3") || strings.HasPrefix(t, "flac") {
			return true
		}
	}
	return false
}

func variantNameFor(v hls.Variant, kind string, idx int) string {
	if kind == "audio" {
		return fmt.Sprintf("audio %d", idx)
	}
	if v.Height > 0 {
		if v.FrameRate >= 1 {
			return fmt.Sprintf("%dp%.0f", v.Height, v.FrameRate)
		}
		return fmt.Sprintf("%dp", v.Height)
	}
	if v.Bandwidth > 0 {
		return fmt.Sprintf("%.1f Mbps", float64(v.Bandwidth)/1e6)
	}
	return fmt.Sprintf("variant %d", idx)
}

func hlsTitle(m *hls.Master, base string) string {
	for _, k := range []string{"TITLE", "STREAM-TITLE", "CONTENT-ID", "CHANNEL"} {
		if v := m.SessionData[k]; v != "" && len(v) < 40 {
			return v
		}
	}
	if u, err := url.Parse(base); err == nil {
		p := strings.TrimSuffix(u.Path, "/")
		if i := strings.LastIndex(p, "/"); i >= 0 {
			p = p[i+1:]
		}
		return u.Host + "/" + p
	}
	return base
}

func truncateRaw(s string) string {
	const max = 96 << 10
	if len(s) <= max {
		return s
	}
	return s[:max] + "\n... [truncated]"
}

func newVariantState(id, name, protocol, kind, uri string) *variantState {
	vs := &variantState{scheduledOrders: map[float64]struct{}{}}
	vs.snap = model.VariantSnapshot{
		ID: id, Name: name, Protocol: protocol, Kind: kind, URL: uri, Status: "loading",
	}
	return vs
}

func (e *Engine) startRunner(r *hlsRunner) {
	e.runnerWG.Add(1)
	go func() {
		defer e.runnerWG.Done()
		r.run()
	}()
}

func (r *hlsRunner) run() {
	ctx := r.e.ctx
	e := r.e
	var pl *hls.MediaPlaylist
	var raw, base string
	var meta *netx.Meta
	var fetchedAt time.Time
	var fetchMs float64
	if r.initial != nil {
		pl, raw, meta, base = r.initial.pl, r.initial.raw, r.initial.meta, r.initial.base
		fetchedAt, fetchMs = r.initial.at, r.initial.fetchMs
		r.initial = nil
	} else {
		resp, err := e.fetchPlaylist(ctx, r.currentURI(), "", e.cfg.PlaylistTimeout)
		if err != nil {
			e.notePlaylistFetch(false)
			if ctx.Err() == nil {
				r.failVariant("initial playlist fetch failed", err)
			}
			return
		}
		e.notePlaylistFetch(true)
		raw = string(resp.Body)
		base = resolveBaseURL(r.currentURI(), resp.Meta.FinalURL)
		parsed, perr := hls.ParseMedia(raw, base, r.imported)
		if perr != nil {
			r.failVariant("playlist parse failed", perr)
			return
		}
		pl = parsed
		meta = resp.Meta
		fetchedAt = time.Now()
		fetchMs = float64(resp.Meta.Duration.Microseconds()) / 1000.0
		r.initialRaw = raw
		r.initialMeta = meta
	}
	sleep := func(d time.Duration) bool {
		if d <= 0 {
			return ctx.Err() == nil
		}
		t := time.NewTimer(d)
		defer t.Stop()
		select {
		case <-ctx.Done():
			return false
		case <-t.C:
			return true
		}
	}
	for {
		if ctx.Err() != nil {
			return
		}
		e.noteHLSResponseHeaders(meta)
		r.handlePlaylist(ctx, pl, raw, meta, base, fetchedAt, fetchMs)
		if !pl.Live() {
			e.mu.Lock()
			if vs := e.variants[r.vid]; vs != nil {
				vs.snap.Status = "done"
				vs.snap.Message = ""
			}
			e.version++
			e.mu.Unlock()
			return
		}
		if ctx.Err() != nil {
			return
		}
		blocking := r.useBlocking && e.cfg.Poll <= 0 && pl.ServerControl != nil && pl.ServerControl.CanBlockReload && r.blockFails < 3
		if blocking {
			nextMsn, nextPart, hasPart := nextWanted(pl)
			reqURL := addBlockingQuery(r.currentURI(), nextMsn, nextPart, hasPart)
			if r.canRequestDelta(pl, fetchedAt) {
				reqURL = addDeltaQuery(reqURL, pl)
			}
			timeout := e.cfg.PlaylistTimeout
			if min := time.Duration(pl.TargetDuration*3.5*float64(time.Second)) + 4*time.Second; timeout < min {
				timeout = min
			}
			newPl, newRaw, newMeta, newBase, err := r.fetchPlaylistUpdate(ctx, reqURL, timeout)
			if ctx.Err() != nil {
				return
			}
			if err == nil && newPl != nil {
				e.notePlaylistFetch(true)
				pl, raw, meta, base = newPl, newRaw, newMeta, newBase
				fetchedAt = time.Now()
				fetchMs = float64(newMeta.Duration.Microseconds()) / 1000.0
				r.blockFails = 0
				r.playlistFail = 0
				continue
			}
			// Blocking reload failed (timeout / HTTP error): try a plain refresh.
			r.blockFails++
			if !sleep(200 * time.Millisecond) {
				return
			}
			newPl, newRaw, newMeta, newBase, err = r.fetchPlaylistUpdate(ctx, r.currentURI(), e.cfg.PlaylistTimeout)
			if ctx.Err() != nil {
				return
			}
			if err == nil && newPl != nil {
				e.notePlaylistFetch(true)
				pl, raw, meta, base = newPl, newRaw, newMeta, newBase
				fetchedAt = time.Now()
				fetchMs = float64(newMeta.Duration.Microseconds()) / 1000.0
				r.playlistFail = 0
				continue
			}
			e.notePlaylistFetch(false)
			r.onRefreshError(ctx, err, "blocking reload + fallback failed")
			if !r.backoff(ctx, sleep) {
				return
			}
			continue
		}
		// Standard polling.
		wait := r.pollInterval(pl)
		if !sleep(wait) {
			return
		}
		reqURL := r.currentURI()
		if r.canRequestDelta(pl, fetchedAt) {
			reqURL = addDeltaQuery(reqURL, pl)
		}
		newPl, newRaw, newMeta, newBase, err := r.fetchPlaylistUpdate(ctx, reqURL, e.cfg.PlaylistTimeout)
		if ctx.Err() != nil {
			return
		}
		if err != nil || newPl == nil {
			e.notePlaylistFetch(false)
			r.onRefreshError(ctx, err, "playlist refresh failed")
			if !r.backoff(ctx, sleep) {
				return
			}
			continue
		}
		e.notePlaylistFetch(true)
		pl, raw, meta, base = newPl, newRaw, newMeta, newBase
		fetchedAt = time.Now()
		fetchMs = float64(newMeta.Duration.Microseconds()) / 1000.0
		if r.playlistFail > 0 {
			r.playlistFail = 0
		}
	}
}

// noteHLSResponseHeaders detects prefetch hints advertised via HTTP headers
// (e.g. X-Prefetch / X-HLS-Prefetch) on playlist responses.
func (e *Engine) noteHLSResponseHeaders(meta *netx.Meta) {
	if meta == nil || meta.Header == nil {
		return
	}
	found := ""
	for k, vv := range meta.Header {
		lk := strings.ToLower(k)
		if strings.Contains(lk, "prefetch") || strings.Contains(lk, "x-hls-part") {
			val := strings.Join(vv, ",")
			if len(val) > 60 {
				val = val[:60] + "…"
			}
			found = k + ": " + val
			break
		}
	}
	if found == "" {
		return
	}
	e.mu.Lock()
	if !e.hls.xPrefetch {
		e.hls.xPrefetch = true
		e.applyHLSFeaturesLocked()
		e.version++
	}
	e.mu.Unlock()
}

func (r *hlsRunner) pollInterval(pl *hls.MediaPlaylist) time.Duration {
	if r.e.cfg.Poll > 0 {
		return r.e.cfg.Poll
	}
	var sec float64
	switch {
	case pl.PartTarget > 0:
		sec = pl.PartTarget / 2
	case len(pl.Prefetch) > 0:
		sec = pl.TargetDuration / 3
	default:
		sec = pl.TargetDuration / 2
	}
	if sec < 0.25 {
		sec = 0.25
	}
	if sec > 3 {
		sec = 3
	}
	return time.Duration(sec * float64(time.Second))
}

func (r *hlsRunner) backoff(ctx context.Context, sleep func(time.Duration) bool) bool {
	d := time.Duration(400+200*r.playlistFail) * time.Millisecond
	if d > 3*time.Second {
		d = 3 * time.Second
	}
	return sleep(d)
}

func (r *hlsRunner) onRefreshError(ctx context.Context, err error, what string) {
	r.playlistFail++
	if r.playlistFail > 8 {
		r.playlistFail = 8
	}
	msg := what
	if err != nil {
		msg += ": " + cleanNetErr(err)
	}
	e := r.e
	e.mu.Lock()
	if vs := e.variants[r.vid]; vs != nil {
		vs.snap.Message = msg
		if vs.snap.Live && r.refresh > 0 {
			vs.snap.Status = "live"
		}
	}
	e.addIssueLocked(model.SevWarn, "playlist-refresh", r.vid, "latest", fmt.Sprintf("%s: %s", r.name, msg))
	e.version++
	e.mu.Unlock()
}

func (r *hlsRunner) failVariant(what string, err error) {
	msg := what
	if err != nil {
		msg += ": " + cleanNetErr(err)
	}
	e := r.e
	e.mu.Lock()
	if vs := e.variants[r.vid]; vs != nil {
		vs.snap.Status = "error"
		vs.snap.Message = msg
	}
	e.addIssueLocked(model.SevError, "variant-failed", r.vid, "initial", fmt.Sprintf("%s: %s", r.name, msg))
	e.version++
	e.mu.Unlock()
}

func resolveBaseURL(reqURL, finalURL string) string {
	if finalURL == "" {
		return reqURL
	}
	// Blocking-reload requests append _HLS_msn/_HLS_part; strip them for base resolution.
	u, err := url.Parse(finalURL)
	if err != nil {
		return finalURL
	}
	q := u.Query()
	q.Del("_HLS_msn")
	q.Del("_HLS_part")
	q.Del("_HLS_skip")
	u.RawQuery = q.Encode()
	return u.String()
}

func (e *Engine) fetchPlaylist(ctx context.Context, rawURL, rangeHdr string, timeout time.Duration) (*netx.ManifestResponse, error) {
	if timeout <= 0 {
		timeout = e.cfg.PlaylistTimeout
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return e.fetcher.FetchManifest(cctx, rawURL, rangeHdr, nil)
}

func firstHLSViolationMessage(vs []hls.Violation) string {
	if len(vs) == 0 {
		return ""
	}
	s := vs[0].Code + ": " + vs[0].Message
	if len(vs) > 1 {
		s += fmt.Sprintf(" (+%d more)", len(vs)-1)
	}
	return s
}

func joinInterstitialIssues(issues []string) string {
	if len(issues) == 0 {
		return ""
	}
	s := issues[0]
	if len(issues) > 1 {
		s += fmt.Sprintf(" (+%d more)", len(issues)-1)
	}
	return s
}

func (r *hlsRunner) addInterstitialIssue(code, key, msg string) {
	e := r.e
	e.mu.Lock()
	e.addIssueLocked(model.SevWarn, code, "", key, msg)
	e.version++
	e.mu.Unlock()
}

func (r *hlsRunner) fetchInterstitialAssetList(ctx context.Context, uri string) interstitialResourceState {
	e := r.e
	resp, err := e.fetchPlaylist(ctx, uri, "", e.cfg.PlaylistTimeout)
	if err != nil {
		if ctx.Err() != nil {
			return interstitialResourceState{err: "cancelled"}
		}
		msg := fmt.Sprintf("interstitial asset list %s fetch failed: %s", shortStr(uri, 80), cleanNetErr(err))
		r.addInterstitialIssue("interstitial-asset-list", uri, msg)
		return interstitialResourceState{err: msg}
	}
	if resp == nil || len(resp.Body) == 0 {
		msg := fmt.Sprintf("interstitial asset list %s returned an empty body", shortStr(uri, 80))
		r.addInterstitialIssue("interstitial-asset-list", uri, msg)
		return interstitialResourceState{err: msg}
	}
	list, issues := hls.ParseInterstitialAssetList(resp.Body)
	if list == nil || len(issues) > 0 {
		detail := joinInterstitialIssues(issues)
		msg := fmt.Sprintf("interstitial asset list %s invalid: %s", shortStr(uri, 80), detail)
		r.addInterstitialIssue("interstitial-asset-list", uri, msg)
		return interstitialResourceState{err: detail}
	}
	return interstitialResourceState{ok: true, assets: len(list.Assets)}
}

func (r *hlsRunner) fetchInterstitialPreload(ctx context.Context, uri string) interstitialResourceState {
	e := r.e
	resp, err := e.fetchPlaylist(ctx, uri, "", e.cfg.PlaylistTimeout)
	if err != nil {
		if ctx.Err() != nil {
			return interstitialResourceState{err: "cancelled"}
		}
		msg := fmt.Sprintf("preload resource %s fetch failed: %s", shortStr(uri, 80), cleanNetErr(err))
		r.addInterstitialIssue("interstitial-preload", uri, msg)
		return interstitialResourceState{err: msg}
	}
	if resp == nil || len(resp.Body) == 0 {
		msg := fmt.Sprintf("preload resource %s returned an empty body", shortStr(uri, 80))
		r.addInterstitialIssue("interstitial-preload", uri, msg)
		return interstitialResourceState{err: msg}
	}
	trimmed := strings.TrimPrefix(strings.TrimSpace(string(resp.Body)), "\ufeff")
	finalBase := uri
	if resp.Meta != nil && resp.Meta.FinalURL != "" {
		finalBase = resp.Meta.FinalURL
	}
	switch {
	case strings.HasPrefix(trimmed, "#EXTM3U"):
		if hls.IsMasterContent(trimmed) {
			m, perr := hls.ParseMaster(trimmed, finalBase)
			if perr != nil {
				msg := fmt.Sprintf("preload resource %s playlist parse failed: %v", shortStr(uri, 80), perr)
				r.addInterstitialIssue("interstitial-preload", uri, msg)
				return interstitialResourceState{err: msg}
			}
			if vs := hls.ValidateMaster(m); len(vs) > 0 {
				msg := fmt.Sprintf("preload resource %s playlist invalid: %s", shortStr(uri, 80), firstHLSViolationMessage(vs))
				r.addInterstitialIssue("interstitial-preload", uri, msg)
				return interstitialResourceState{err: msg}
			}
		} else {
			pl, perr := hls.ParseMedia(trimmed, finalBase, nil)
			if perr != nil {
				msg := fmt.Sprintf("preload resource %s playlist parse failed: %v", shortStr(uri, 80), perr)
				r.addInterstitialIssue("interstitial-preload", uri, msg)
				return interstitialResourceState{err: msg}
			}
			if vs := hls.ValidateMedia(pl); len(vs) > 0 {
				msg := fmt.Sprintf("preload resource %s playlist invalid: %s", shortStr(uri, 80), firstHLSViolationMessage(vs))
				r.addInterstitialIssue("interstitial-preload", uri, msg)
				return interstitialResourceState{err: msg}
			}
		}
	case strings.HasPrefix(trimmed, "{"):
		list, issues := hls.ParseInterstitialAssetList(resp.Body)
		if list == nil || len(issues) > 0 {
			msg := fmt.Sprintf("preload resource %s asset list invalid: %s", shortStr(uri, 80), joinInterstitialIssues(issues))
			r.addInterstitialIssue("interstitial-preload", uri, msg)
			return interstitialResourceState{err: msg}
		}
		return interstitialResourceState{ok: true, assets: len(list.Assets)}
	}
	return interstitialResourceState{ok: true}
}

func (r *hlsRunner) processInterstitials(ctx context.Context, pl *hls.MediaPlaylist, base string) {
	if pl == nil || len(pl.DateRanges) == 0 {
		return
	}
	if r.assetListCache == nil {
		r.assetListCache = map[string]interstitialResourceState{}
	}
	if r.preloadCache == nil {
		r.preloadCache = map[string]interstitialResourceState{}
	}
	for _, dr := range pl.DateRanges {
		if in := dr.Interstitial; in != nil && strings.TrimSpace(in.AssetList) != "" {
			uri := hls.Resolve(base, strings.TrimSpace(in.AssetList))
			if uri == "" {
				continue
			}
			if _, seen := r.assetListCache[uri]; !seen {
				st := r.fetchInterstitialAssetList(ctx, uri)
				r.assetListCache[uri] = st
				if st.ok {
					r.assetListCount++
					r.assetListAssets += st.assets
				} else {
					r.interstitialErrors++
				}
			}
		}
		if strings.EqualFold(strings.TrimSpace(dr.Class), "com.apple.hls.preload") {
			raw := strings.TrimSpace(dr.ClientAttrs["X-URI"])
			if raw == "" {
				continue
			}
			uri := hls.Resolve(base, raw)
			if uri == "" {
				continue
			}
			if _, seen := r.preloadCache[uri]; !seen {
				st := r.fetchInterstitialPreload(ctx, uri)
				r.preloadCache[uri] = st
				if st.ok {
					r.preloadCount++
				} else {
					r.interstitialErrors++
				}
			}
		}
	}
}

// playlistCoverage returns the logical Media Sequence Number window covered
// by a parsed playlist. For delta updates the skipped prefix is part of the
// covered window (restored from the previous playlist).
func playlistCoverage(pl *hls.MediaPlaylist) (first, last int64, ok bool) {
	update := func(seq int64) {
		if !ok {
			first, last, ok = seq, seq, true
			return
		}
		if seq < first {
			first = seq
		}
		if seq > last {
			last = seq
		}
	}
	for _, seg := range pl.Segments {
		update(seg.Sequence)
	}
	for _, part := range pl.TrailingParts {
		update(part.Sequence)
	}
	if pl.SkipSegments > 0 {
		update(pl.MediaSequence)
		update(pl.MediaSequence + int64(pl.SkipSegments) - 1)
	}
	return
}

func (r *hlsRunner) notePlaylistCoverage(pl *hls.MediaPlaylist) {
	first, last, ok := playlistCoverage(pl)
	if !ok {
		r.seenAny = false
		return
	}
	r.seenFirst, r.seenLast, r.seenAny = first, last, true
}

// deltaBaseOK reports whether the skipped prefix of a delta playlist is
// already covered by the previous logical playlist window (RFC 8216bis
// 6.3.7 requires falling back to a full playlist otherwise).
func (r *hlsRunner) deltaBaseOK(pl *hls.MediaPlaylist) bool {
	if pl == nil || pl.SkipSegments <= 0 {
		return true
	}
	if !r.seenAny {
		return false
	}
	start := pl.MediaSequence
	end := start + int64(pl.SkipSegments) - 1
	return r.seenFirst <= start && r.seenLast >= end
}

// canRequestDelta decides whether a reload should ask for a Playlist Delta
// Update: server advertises CAN-SKIP-UNTIL without EXT-X-ENDLIST, we have a
// previous window, and it is no older than half the Skip Boundary.
func (r *hlsRunner) canRequestDelta(pl *hls.MediaPlaylist, fetchedAt time.Time) bool {
	if pl == nil || pl.EndList || pl.ServerControl == nil || pl.ServerControl.CanSkipUntil <= 0 || !r.seenAny {
		return false
	}
	half := time.Duration(pl.ServerControl.CanSkipUntil * float64(time.Second) / 2)
	if half > 0 && !fetchedAt.IsZero() && time.Since(fetchedAt) > half {
		return false
	}
	return true
}

func addDeltaQuery(rawURL string, pl *hls.MediaPlaylist) string {
	if pl == nil || pl.EndList || pl.ServerControl == nil || pl.ServerControl.CanSkipUntil <= 0 {
		return rawURL
	}
	mode := "YES"
	if pl.ServerControl.CanSkipDateRanges {
		mode = "v2"
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return rawURL
	}
	q := u.Query()
	q.Set("_HLS_skip", mode)
	u.RawQuery = q.Encode()
	return u.String()
}

func stripDeltaQuery(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return rawURL
	}
	q := u.Query()
	if !q.Has("_HLS_skip") {
		return rawURL
	}
	q.Del("_HLS_skip")
	u.RawQuery = q.Encode()
	return u.String()
}

// fetchPlaylistUpdate fetches and parses a playlist reload. If a delta update
// arrives whose skipped prefix is not covered by the previous playlist, it
// reissues the request without _HLS_skip as required by RFC 8216bis 6.3.7.
func (r *hlsRunner) fetchPlaylistUpdate(ctx context.Context, reqURL string, timeout time.Duration) (*hls.MediaPlaylist, string, *netx.Meta, string, error) {
	e := r.e
	resp, err := e.fetchPlaylist(ctx, reqURL, "", timeout)
	if err != nil {
		return nil, "", nil, "", err
	}
	if resp == nil || len(resp.Body) == 0 {
		return nil, "", nil, "", errors.New("empty playlist response")
	}
	raw := string(resp.Body)
	base := resolveBaseURL(reqURL, resp.Meta.FinalURL)
	pl, perr := hls.ParseMedia(raw, base, r.imported)
	if perr != nil {
		return nil, raw, resp.Meta, base, perr
	}
	if pl.SkipSegments > 0 && !r.deltaBaseOK(pl) {
		fullURL := stripDeltaQuery(reqURL)
		resp2, err2 := e.fetchPlaylist(ctx, fullURL, "", timeout)
		if err2 != nil {
			return nil, "", nil, "", err2
		}
		if resp2 == nil || len(resp2.Body) == 0 {
			return nil, "", nil, "", errors.New("empty full playlist response after delta fallback")
		}
		raw2 := string(resp2.Body)
		base2 := resolveBaseURL(fullURL, resp2.Meta.FinalURL)
		pl2, perr2 := hls.ParseMedia(raw2, base2, r.imported)
		if perr2 != nil {
			return nil, raw2, resp2.Meta, base2, perr2
		}
		e.mu.Lock()
		e.addIssueLocked(model.SevInfo, "delta-fallback", r.vid, "latest",
			fmt.Sprintf("%s: delta update skipped segments not present in previous playlist; requested full playlist", r.name))
		e.version++
		e.mu.Unlock()
		return pl2, raw2, resp2.Meta, base2, nil
	}
	return pl, raw, resp.Meta, base, nil
}

// nextWanted computes blocking-reload query parameters from a playlist.
func nextWanted(pl *hls.MediaPlaylist) (msn int64, part int, hasPart bool) {
	lastFull := pl.MediaSequence + int64(pl.SkipSegments) + int64(len(pl.Segments)) - 1
	ll := pl.HasParts() || pl.PartTarget > 0
	if len(pl.TrailingParts) > 0 {
		last := pl.TrailingParts[len(pl.TrailingParts)-1]
		return last.Sequence, last.PartIndex + 1, true
	}
	if ll {
		return lastFull + 1, 0, true
	}
	return lastFull + 1, 0, false
}

func addBlockingQuery(rawURL string, msn int64, part int, hasPart bool) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return rawURL
	}
	q := u.Query()
	q.Set("_HLS_msn", strconv.FormatInt(msn, 10))
	if hasPart {
		q.Set("_HLS_part", strconv.Itoa(part))
	} else {
		q.Del("_HLS_part")
	}
	u.RawQuery = q.Encode()
	return u.String()
}

func (r *hlsRunner) handlePlaylist(ctx context.Context, pl *hls.MediaPlaylist, raw string, meta *netx.Meta, base string, fetchedAt time.Time, fetchMs float64) {
	e := r.e
	r.notePlaylistCoverage(pl)
	r.processInterstitials(ctx, pl, base)
	r.refresh++
	first := r.refresh == 1
	live := pl.Live()
	r.live = live
	// Update manifest summaries and aggregate features.
	info := buildHLSMediaInfo(r, pl, raw, meta, base, fetchMs, r.refresh)
	e.updateManifest("pl:"+r.vid, info, false)
	e.mu.Lock()
	vs := e.variants[r.vid]
	if vs != nil {
		vs.ps = info
		vs.snap.Playlist = info
		vs.snap.LastUpdate = time.Now()
		vs.snap.Live = live
		vs.snap.Target = e.cfg.Segments
		vs.snap.Discovered = len(pl.Segments) + len(pl.TrailingParts)
		if live {
			vs.snap.Status = "live"
		} else if first {
			vs.snap.Status = "done"
		}
		vs.snap.Message = ""
	}
	e.setHLSViolationsLocked(r.vid, "HLS media playlist: ", hls.ValidateMedia(pl))
	r.updateAggregateLocked(pl, live, info)
	e.version++
	e.mu.Unlock()

	holdFull := 3 * pl.TargetDuration
	holdPart := 3 * pl.PartTarget
	if pl.ServerControl != nil {
		if pl.ServerControl.HoldBack > 0 {
			holdFull = pl.ServerControl.HoldBack
		}
		if pl.ServerControl.PartHoldBack > 0 {
			holdPart = pl.ServerControl.PartHoldBack
		}
	}
	if holdFull <= 0 {
		holdFull = 6
	}
	if holdPart <= 0 {
		holdPart = math.Max(1, holdFull/2)
	}
	target := e.cfg.Segments
	segCount := len(pl.Segments)
	// Decide selected segments at bootstrap.
	selected := map[int]bool{}
	if first {
		if live {
			if target <= 0 || target >= segCount {
				for i := 0; i < segCount; i++ {
					selected[i] = true
				}
			} else {
				for i := segCount - target; i < segCount; i++ {
					selected[i] = true
				}
			}
		} else {
			for _, i := range sampleIndices(segCount, target) {
				selected[i] = true
			}
		}
		// Mark non-selected segments (and their parts) as intentionally ignored.
		for i, seg := range pl.Segments {
			if selected[i] {
				continue
			}
			if r.ignored == nil {
				r.ignored = map[string]bool{}
			}
			r.ignored[seg.URI+"|"+rangeStr(seg.ByteRange)] = true
			for _, part := range seg.Parts {
				r.ignored[part.URI+"|"+rangeStr(part.ByteRange)] = true
			}
		}
	}
	// Schedule full segments.
	for i, seg := range pl.Segments {
		if target <= 0 || segCount == 0 {
			// all
		}
		if first && !selected[i] {
			continue
		}
		key := seg.URI + "|" + rangeStr(seg.ByteRange)
		if r.ignored[key] {
			continue
		}
		if !live && !selected[i] {
			continue
		}
		// In live mode, parts for previously ignored bootstrap segments must stay ignored.
		if live && len(seg.Parts) > 0 && first && !selected[i] {
			continue
		}
		r.scheduleSegment(ctx, pl, seg, holdFull, live, partlessVOD(!live && first))
	}
	if !live && first {
		// VOD with LL-HLS parts: mark parts ignored; full segments suffice.
		for _, seg := range pl.Segments {
			for _, part := range seg.Parts {
				r.ignored[part.URI+"|"+rangeStr(part.ByteRange)] = true
			}
		}
		for _, part := range pl.TrailingParts {
			r.ignored[part.URI+"|"+rangeStr(part.ByteRange)] = true
		}
	} else {
		// Parts belonging to selected/current segments.
		for i, seg := range pl.Segments {
			if first && !selected[i] {
				continue
			}
			for _, part := range seg.Parts {
				key := part.URI + "|" + rangeStr(part.ByteRange)
				if r.ignored[key] {
					continue
				}
				init := r.ensureInit(ctx, partMapOr(part, seg.Map), part.Sequence)
				r.schedulePart(ctx, pl, part, init, holdPart, live, false)
			}
		}
		for _, part := range pl.TrailingParts {
			key := part.URI + "|" + rangeStr(part.ByteRange)
			if r.ignored[key] {
				continue
			}
			pdt := part.ProgramDateTime
			if pdt.IsZero() {
				pdt = derivePartPDT(pl, part)
			}
			init := r.ensureInit(ctx, part.Map, part.Sequence)
			r.schedulePartWithPDT(ctx, pl, part, init, holdPart, live, false, pdt)
		}
	}
	// LHLS EXT-X-PREFETCH items.
	if e.cfg.PrefetchHints && !e.cfg.NoPrefetch && len(pl.Prefetch) > 0 {
		lastMsn := pl.MediaSequence + int64(pl.SkipSegments) + int64(len(pl.Segments)) - 1
		avgDur := pl.TargetDuration
		// Prefer the actual recent segment cadence over the conservative
		// TARGETDURATION when projecting PDTs of upcoming prefetched segments.
		if n := len(pl.Segments); n > 0 {
			sum, cnt := 0.0, 0
			for i := n - 1; i >= 0 && cnt < 3; i-- {
				if pl.Segments[i].Duration > 0 {
					sum += pl.Segments[i].Duration
					cnt++
				}
			}
			if cnt > 0 {
				avgDur = sum / float64(cnt)
			}
		}
		if avgDur <= 0 {
			avgDur = 4
		}
		for i, pf := range pl.Prefetch {
			seq := lastMsn + 1 + int64(i)
			init := r.ensureInit(ctx, pl.Map, seq)
			key := pf.URI + "|"
			t := newTask(model.KindPrefetch, r.vid, r.name, seq, 0, float64(seq), pf.URI)
			if r.e.alreadyScheduled(t) || r.ignored[key] {
				continue
			}
			t.init = init
			t.live = live
			t.discontinuity = pf.Discontinuity
			t.holdBack = holdFull
			if !pl.LastPDTEnd.IsZero() {
				t.pdt = pl.LastPDTEnd.Add(time.Duration(float64(i) * avgDur * float64(time.Second)))
			}
			t.enc = r.resolveEnc(ctx, keyForPrefetch(pl, pf), seq)
			t.headerEnc = encMethodName(t.enc)
			t.id = fmt.Sprintf("%s:prefetch:%d", r.vid, seq)
			t.hint = ""
			e.schedule(t)
		}
	}
	// LL-HLS preload hints. A server must not include more than one hint
	// with the same TYPE in a playlist; only the first of each type is used.
	if e.cfg.PrefetchHints && !e.cfg.NoPrefetch && len(pl.PreloadHints) > 0 {
		seenType := map[string]bool{}
		lastFull := pl.MediaSequence + int64(pl.SkipSegments) + int64(len(pl.Segments)) - 1
		for _, hint := range pl.PreloadHints {
			if hint.URI == "" {
				continue
			}
			typ := strings.ToUpper(strings.TrimSpace(hint.Type))
			if seenType[typ] {
				continue
			}
			seenType[typ] = true
			rh := ""
			if hint.HasRangeLen {
				rh = fmt.Sprintf("bytes=%d-%d", hint.RangeStart, hint.RangeStart+hint.RangeLength-1)
			} else if hint.HasRangeStart && hint.RangeStart > 0 {
				rh = fmt.Sprintf("bytes=%d-", hint.RangeStart)
			}
			switch typ {
			case "PART":
				t := newTask(model.KindPart, r.vid, r.name, 0, 0, 0, hint.URI)
				t.rangeHdr = rh
				if e.alreadyScheduled(t) || r.ignored[hint.URI+"|"+rh] {
					continue
				}
				seq := lastFull + 1
				partIdx := 0
				pdt := pl.LastPDTEnd
				if len(pl.TrailingParts) > 0 {
					tl := pl.TrailingParts[len(pl.TrailingParts)-1]
					seq = tl.Sequence
					partIdx = tl.PartIndex + 1
					pdt = tl.ProgramDateTime
					if pdt.IsZero() {
						pdt = derivePartPDT(pl, tl)
					}
					if !pdt.IsZero() {
						pdt = pdt.Add(time.Duration(tl.Duration * float64(time.Second)))
					}
				}
				// Some packagers encode the part index in the URL (.../MSN.PART.m4s).
				if idx, ok := partIndexFromURL(hint.URI); ok {
					if len(pl.TrailingParts) == 0 || idx >= partIdx {
						partIdx = idx
					}
				}
				t.seq = seq
				t.partIndex = partIdx
				t.order = float64(seq) + float64(partIdx+1)/1000.0
				t.isHint = true
				t.declaredDur = pl.PartTarget
				t.live = live
				t.holdBack = holdPart
				t.pdt = pdt
				t.enc = r.resolveEnc(ctx, mapKeyAt(pl.Map), seq)
				t.headerEnc = encMethodName(t.enc)
				// Preload hints apply to the segment's map.
				t.init = r.ensureInit(ctx, pl.Map, seq)
				t.hint = "ll-hls-preload"
				t.id = fmt.Sprintf("%s:hint:%s", r.vid, hashShort(hint.URI+rh))
				e.schedule(t)
			case "MAP":
				// A MAP preload hint announces a future EXT-X-MAP resource;
				// fetch and analyze it as a prefetch without replacing the
				// current initialization section.
				if pl.Map != nil && hint.URI == pl.Map.URI && rh == rangeStr(pl.Map.ByteRange) {
					continue
				}
				seq := lastFull + 1
				t := newTask(model.KindPrefetch, r.vid, r.name, seq, 0, float64(seq)+0.0005, hint.URI)
				t.rangeHdr = rh
				if e.alreadyScheduled(t) || r.ignored[hint.URI+"|"+rh] {
					continue
				}
				t.isHint = true
				t.live = live
				t.pdt = pl.LastPDTEnd
				t.enc = r.resolveEnc(ctx, mapKeyAt(pl.Map), seq)
				t.headerEnc = encMethodName(t.enc)
				t.hint = "mp4-map-preload"
				t.id = fmt.Sprintf("%s:map-hint:%s", r.vid, hashShort(hint.URI+rh))
				e.schedule(t)
			}
		}
	}
}

func partlessVOD(vod bool) bool { return vod }

// sampleIndices picks up to target evenly spaced indices (including first and last).
func sampleIndices(total, target int) []int {
	if total <= 0 {
		return nil
	}
	if target <= 0 || target >= total {
		out := make([]int, total)
		for i := range out {
			out[i] = i
		}
		return out
	}
	if target == 1 {
		return []int{total - 1}
	}
	seen := map[int]bool{}
	var out []int
	for i := 0; i < target; i++ {
		idx := int(math.Round(float64(i) * float64(total-1) / float64(target-1)))
		if idx < 0 {
			idx = 0
		}
		if idx >= total {
			idx = total - 1
		}
		if !seen[idx] {
			seen[idx] = true
			out = append(out, idx)
		}
	}
	sort.Ints(out)
	return out
}

func mapKeyAt(m *hls.Map) *hls.Key {
	if m == nil {
		return nil
	}
	return m.Key
}

func partMapOr(p hls.Part, fallback *hls.Map) *hls.Map {
	if p.Map != nil {
		return p.Map
	}
	return fallback
}

func rangeStr(br *hls.ByteRange) string {
	if br == nil {
		return ""
	}
	return br.String()
}

func (r *hlsRunner) scheduleSegment(ctx context.Context, pl *hls.MediaPlaylist, seg hls.Segment, holdBack float64, live bool, skipParts bool) {
	e := r.e
	init := r.ensureInit(ctx, seg.Map, seg.Sequence)
	t := newTask(model.KindSegment, r.vid, r.name, seg.Sequence, 0, float64(seg.Sequence), seg.URI)
	t.rangeHdr = rangeStr(seg.ByteRange)
	if e.alreadyScheduled(t) {
		return
	}
	t.declaredDur = seg.Duration
	if seg.BitrateKbps > 0 && seg.ByteRange == nil {
		t.declaredBitrateKbps = seg.BitrateKbps
	}
	t.discontinuity = seg.Discontinuity
	t.pdt = seg.ProgramDateTime
	t.live = live
	t.holdBack = holdBack
	t.init = init
	t.iframe = r.kind == "iframe"
	if r.kind == "subtitle" {
		t.previewText = true
	}
	if r.kind == "image" || pl.ImagesOnly || seg.Tiles != nil {
		t.preview = true
	}
	if seg.Tiles != nil {
		if seg.Tiles.Cols > 0 && seg.Tiles.Rows > 0 {
			t.tile = fmt.Sprintf("%dx%d", seg.Tiles.Cols, seg.Tiles.Rows)
			e.mu.Lock()
			if vs := e.variants[r.vid]; vs != nil && vs.snap.Declared.ThumbnailTile == "" {
				vs.snap.Declared.ThumbnailTile = t.tile
				e.version++
			}
			e.mu.Unlock()
		}
	}
	t.hint = hintForContainer(seg.URI)
	if seg.Gap {
		// EXT-X-GAP: do not fetch; record an issue only.
		e.mu.Lock()
		e.addIssueLocked(model.SevWarn, "hls-gap", r.vid, fmt.Sprintf("%d", seg.Sequence), fmt.Sprintf("%s: segment #%d marked EXT-X-GAP", r.name, seg.Sequence))
		e.version++
		e.mu.Unlock()
		return
	}
	t.enc = r.resolveEnc(ctx, seg.Key, seg.Sequence)
	t.headerEnc = encMethodName(t.enc)
	t.id = fmt.Sprintf("%s:seg:%d", r.vid, seg.Sequence)
	e.schedule(t)
}

func hintForContainer(uri string) string {
	l := strings.ToLower(uri)
	if i := strings.IndexAny(l, "?#"); i >= 0 {
		l = l[:i]
	}
	switch {
	case strings.HasSuffix(l, ".ts"):
		return "ts"
	case strings.HasSuffix(l, ".m4s"), strings.HasSuffix(l, ".mp4"), strings.HasSuffix(l, ".cmfa"), strings.HasSuffix(l, ".cmfv"):
		return "mp4"
	case strings.HasSuffix(l, ".webm"), strings.HasSuffix(l, ".mkv"):
		return "webm"
	case strings.HasSuffix(l, ".jpg"), strings.HasSuffix(l, ".jpeg"):
		return "jpeg"
	case strings.HasSuffix(l, ".png"):
		return "png"
	}
	return ""
}

func (r *hlsRunner) schedulePart(ctx context.Context, pl *hls.MediaPlaylist, part hls.Part, init *media.InitData, holdBack float64, live bool, isHint bool) {
	pdt := part.ProgramDateTime
	if pdt.IsZero() {
		pdt = derivePartPDT(pl, part)
	}
	r.schedulePartWithPDT(ctx, pl, part, init, holdBack, live, isHint, pdt)
}

func (r *hlsRunner) schedulePartWithPDT(ctx context.Context, pl *hls.MediaPlaylist, part hls.Part, init *media.InitData, holdBack float64, live bool, isHint bool, pdt time.Time) {
	e := r.e
	idx := part.PartIndex
	if idx < 0 {
		idx = 0
	}
	order := float64(part.Sequence) + float64(idx+1)/1000.0
	t := newTask(model.KindPart, r.vid, r.name, part.Sequence, idx, order, part.URI)
	t.rangeHdr = rangeStr(part.ByteRange)
	if e.alreadyScheduled(t) {
		return
	}
	if part.Gap {
		e.mu.Lock()
		e.addIssueLocked(model.SevWarn, "hls-gap", r.vid, fmt.Sprintf("part-%d-%d", part.Sequence, idx), fmt.Sprintf("%s: part #%d.%d marked GAP", r.name, part.Sequence, idx))
		e.version++
		e.mu.Unlock()
		return
	}
	t.declaredDur = part.Duration
	t.discontinuity = part.Discontinuity
	t.pdt = pdt
	t.live = live
	t.holdBack = holdBack
	t.isHint = isHint
	t.independentPart = part.Independent
	t.init = init
	t.iframe = r.kind == "iframe"
	if r.kind == "subtitle" {
		t.previewText = true
	}
	t.hint = hintForContainer(part.URI)
	t.enc = r.resolveEnc(ctx, part.Key, part.Sequence)
	t.headerEnc = encMethodName(t.enc)
	t.id = fmt.Sprintf("%s:part:%d.%d", r.vid, part.Sequence, idx)
	e.schedule(t)
}

func derivePartPDT(pl *hls.MediaPlaylist, part hls.Part) time.Time {
	if !part.ProgramDateTime.IsZero() {
		return part.ProgramDateTime
	}
	// If the same MSN has a full segment with PDT.
	for _, s := range pl.Segments {
		if s.Sequence == part.Sequence && !s.ProgramDateTime.IsZero() {
			off := 0.0
			for _, p := range s.Parts {
				if p.PartIndex == part.PartIndex {
					break
				}
				off += p.Duration
			}
			return s.ProgramDateTime.Add(time.Duration(off * float64(time.Second)))
		}
	}
	// If trailing parts, anchor on the first trailing part with PDT, or last full segment end.
	if len(pl.TrailingParts) > 0 {
		first := pl.TrailingParts[0]
		if !first.ProgramDateTime.IsZero() {
			off := 0.0
			for _, p := range pl.TrailingParts {
				if p.PartIndex == part.PartIndex {
					break
				}
				off += p.Duration
			}
			return first.ProgramDateTime.Add(time.Duration(off * float64(time.Second)))
		}
	}
	if len(pl.Segments) > 0 {
		last := pl.Segments[len(pl.Segments)-1]
		if !last.ProgramDateTime.IsZero() && part.Sequence > last.Sequence {
			// Anchor at next segment start; approximate missing earlier parts.
			off := 0.0
			if part.Sequence == last.Sequence+1 {
				for _, p := range pl.TrailingParts {
					if p.PartIndex >= part.PartIndex {
						break
					}
					off += p.Duration
				}
				if off == 0 {
					off = float64(part.PartIndex) * maxf(part.Duration, 1)
				}
			}
			base := last.ProgramDateTime.Add(time.Duration(last.Duration * float64(time.Second)))
			return base.Add(time.Duration(off * float64(time.Second)))
		}
	}
	return time.Time{}
}

func maxf(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}

// keyForPrefetch returns the active key for a prefetched segment. LHLS prefetch
// URLs are future segments; the playlist's latest key state applies.
func keyForPrefetch(pl *hls.MediaPlaylist, pf hls.Prefetch) *hls.Key {
	if len(pl.Keys) > 0 {
		return pl.Keys[len(pl.Keys)-1]
	}
	return nil
}

func (r *hlsRunner) ensureInit(ctx context.Context, mp *hls.Map, seq int64) *media.InitData {
	if mp == nil || mp.URI == "" {
		return nil
	}
	e := r.e
	enc := r.resolveEnc(ctx, mp.Key, seq)
	encKey := ""
	if enc != nil {
		encKey = enc.Method + "|" + enc.KeyURI + "|" + enc.Err + fmt.Sprintf("|%x|%x", enc.Key, enc.IV)
	}
	key := mp.URI + "|" + rangeStr(mp.ByteRange) + "|" + encKey
	if key == r.initKey {
		return r.initData
	}
	r.initKey = key
	r.initData = nil
	t := newTask(model.KindInit, r.vid, r.name, seq, 0, -1, mp.URI)
	t.rangeHdr = rangeStr(mp.ByteRange)
	t.enc = enc
	t.headerEnc = encMethodName(enc)
	t.hint = "mp4"
	t.id = fmt.Sprintf("%s:init:%s", r.vid, hashShort(mp.URI+"|"+rangeStr(mp.ByteRange)))
	tr := e.runTaskSync(ctx, t)
	if tr != nil && tr.initData != nil {
		r.initData = tr.initData
	}
	if r.initData != nil && enc != nil && enc.SampleLevel && len(enc.Key) > 0 {
		r.initData = attachHLSInitKeys(r.initData, enc.Key)
	}
	if r.initData == nil {
		e.mu.Lock()
		e.addIssueLocked(model.SevError, "init-failed", r.vid, "latest", fmt.Sprintf("%s: failed to load/parse initialization section", r.name))
		e.version++
		e.mu.Unlock()
	}
	return r.initData
}

func attachHLSInitKeys(id *media.InitData, key []byte) *media.InitData {
	if id == nil || id.MP4 == nil || len(key) == 0 {
		return id
	}
	kids := id.MP4.KeyIDs()
	if len(kids) == 0 {
		return id
	}
	merged := map[string][]byte{}
	for k, v := range id.Keys {
		merged[k] = v
	}
	for _, kid := range kids {
		merged[kid] = append([]byte(nil), key...)
	}
	cp := *id
	cp.Keys = merged
	return &cp
}

func encMethodName(enc *encSpec) string {
	if enc == nil {
		return ""
	}
	return enc.Method
}

func (r *hlsRunner) resolveEnc(ctx context.Context, key *hls.Key, seq int64) *encSpec {
	if key == nil || key.Method == "" || strings.EqualFold(key.Method, "NONE") {
		return nil
	}
	e := r.e
	spec := &encSpec{Method: strings.ToUpper(key.Method), KeyURI: key.URI}
	if key.KeyFormat != "" && !strings.EqualFold(key.KeyFormat, "identity") {
		spec.Unsupported = true
		return spec
	}
	if strings.HasPrefix(spec.Method, "SAMPLE-AES") {
		spec.SampleLevel = true
	} else {
		switch spec.Method {
		case "AES-128", "AES-256", "AES-256-CTR", "AES-128-CTR", "AES-128-CBC", "AES-256-CBC":
		default:
			spec.Unsupported = true
			return spec
		}
	}
	if key.URI == "" {
		spec.Err = "EXT-X-KEY has no URI"
		return spec
	}
	ke := r.keys[key.URI]
	if ke == nil {
		ke = &hlsKeyEntry{}
		r.keys[key.URI] = ke
		resp, err := e.fetchPlaylist(ctx, key.URI, "", e.cfg.PlaylistTimeout)
		if err != nil {
			ke.err = err
		} else if resp != nil {
			ke.data = resp.Body
		}
	}
	if ke.err != nil {
		spec.Err = "key fetch failed: " + cleanNetErr(ke.err)
		return spec
	}
	spec.Key = ke.data
	// IV.
	iv := make([]byte, 16)
	if key.IV != "" {
		raw := strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(key.IV), "0x"), "0X")
		if b, err := hex.DecodeString(raw); err == nil && len(b) == 16 {
			copy(iv, b)
		} else {
			spec.Err = "invalid EXT-X-KEY IV: " + key.IV
			return spec
		}
	} else {
		// Media sequence number as 128-bit big-endian.
		for i := 0; i < 8; i++ {
			iv[15-i] = byte(seq >> (8 * i))
		}
	}
	spec.IV = iv
	return spec
}

func (r *hlsRunner) updateAggregateLocked(pl *hls.MediaPlaylist, live bool, info *model.ManifestInfo) {
	e := r.e
	a := &e.hls
	a.liveSet = true
	a.live = live
	if r.kind == "image" || pl.ImagesOnly || len(pl.Segments) > 0 && pl.Segments[0].Tiles != nil {
		a.images = true
	}
	if a.unknownTags == nil {
		a.unknownTags = map[string]bool{}
	}
	if pl.PartTarget > 0 {
		a.parts = true
		a.partTarget = pl.PartTarget
	}
	if len(pl.TrailingParts) > 0 {
		a.parts = true
	}
	for _, s := range pl.Segments {
		if len(s.Parts) > 0 {
			a.parts = true
		}
	}
	if pl.ServerControl != nil {
		if pl.ServerControl.CanBlockReload {
			a.blockingReload = true
		}
		if pl.ServerControl.HoldBack > 0 {
			a.holdBack = pl.ServerControl.HoldBack
		}
		if pl.ServerControl.PartHoldBack > 0 {
			a.partHoldBack = pl.ServerControl.PartHoldBack
		}
	}
	if len(pl.PreloadHints) > 0 {
		a.preloadHints = true
	}
	if len(pl.Prefetch) > 0 {
		a.prefetch = true
		if pl.PrefetchTag != "" {
			a.prefetchTag = pl.PrefetchTag
		}
	}
	if pl.TargetDuration > 0 {
		a.targetDur = pl.TargetDuration
	}
	if pl.IndependentSegments {
		a.independent = true
	}
	if len(pl.RenditionReports) > 0 {
		a.renditionReport = true
	}
	if pl.SkipSegments > 0 {
		a.deltaUpdates = true
		a.skipSegments = pl.SkipSegments
	}
	if len(pl.RemovedDateRanges) > 0 {
		a.removedDateRanges = len(pl.RemovedDateRanges)
	}
	intCount, preloadCount := 0, 0
	for _, dr := range pl.DateRanges {
		if dr.Interstitial != nil {
			intCount++
		}
		if strings.EqualFold(strings.TrimSpace(dr.Class), "com.apple.hls.preload") {
			preloadCount++
		}
	}
	if intCount > 0 {
		a.interstitials = intCount
	}
	if preloadCount > 0 {
		a.preloadDateRanges = preloadCount
	}
	if r.assetListCount > a.interstitialAssetLists {
		a.interstitialAssetLists = r.assetListCount
	}
	if r.assetListAssets > a.interstitialAssets {
		a.interstitialAssets = r.assetListAssets
	}
	if r.preloadCount > a.interstitialPreloads {
		a.interstitialPreloads = r.preloadCount
	}
	if r.interstitialErrors > a.interstitialErrors {
		a.interstitialErrors = r.interstitialErrors
	}
	if len(pl.Keys) > 0 {
		for _, k := range pl.Keys {
			method := strings.ToUpper(k.Method)
			if k.KeyFormat != "" && k.KeyFormat != "identity" {
				a.drm = true
			} else if strings.HasPrefix(method, "AES") {
				a.aes128 = true
			} else if strings.HasPrefix(method, "SAMPLE-AES") {
				a.sampleAES = true
			} else if method != "" && method != "NONE" {
				a.drm = true
			}
		}
	}
	if pl.Map != nil {
		a.fmp4 = true
		if strings.Contains(strings.ToLower(pl.Map.URI), ".mp4") || strings.Contains(strings.ToLower(pl.Map.URI), ".m4s") {
			a.fmp4 = true
		}
	}
	for _, tag := range pl.UnknownTags {
		a.unknownTags[tag] = true
	}
	if !pl.LastPDT.IsZero() {
		a.lastPDT = pl.LastPDT
		a.lastPDTEnd = pl.LastPDTEnd
	}
	e.applyHLSFeaturesLocked()
}

func (e *Engine) applyHLSFeaturesLocked() {
	a := &e.hls
	// Container detection from playlists: map implies fMP4; .ts segments imply TS.
	hasTS := false
	if len(e.variants) > 0 {
		for _, vs := range e.variants {
			if vs.snap.Container == "MPEG-TS" || strings.Contains(strings.ToLower(vs.snap.URL), ".ts") {
				hasTS = true
			}
			if vs.snap.Container == "fMP4" {
				a.fmp4 = true
			}
		}
	}
	if hasTS {
		a.ts = true
	}
	if !a.fmp4 && !a.ts {
		// default guess from URL extensions is handled per runner; assume TS unless map seen
	}
	protocol := "HLS"
	switch {
	case a.parts || a.blockingReload || a.preloadHints || a.partHoldBack > 0:
		protocol = "LL-HLS"
	case a.prefetch || a.xPrefetch:
		protocol = "LHLS"
	}
	if a.parts && (a.prefetch || a.xPrefetch) {
		protocol = "LL-HLS+LHLS"
	}
	e.head.Protocol = protocol
	e.head.LowLatency = protocol != "HLS"
	e.head.Chunked = e.head.Chunked || e.head.LowLatency
	if a.liveSet {
		e.head.Live = a.live
		if a.live {
			e.head.Mode = "live"
		} else {
			e.head.Mode = "vod"
		}
	}
	e.head.Encrypted = a.aes128 || a.sampleAES || a.drm
	if a.drm {
		e.head.DRM = "sample encryption / DRM"
	} else if a.sampleAES {
		e.head.DRM = "SAMPLE-AES"
	}
	// Feature list.
	if a.parts {
		det := ""
		if a.partTarget > 0 {
			det = fmt.Sprintf("PART-TARGET=%.3fs", a.partTarget)
		}
		if a.partHoldBack > 0 {
			det += fmt.Sprintf(" PART-HOLD-BACK=%.3fs", a.partHoldBack)
		}
		e.setFeatureLocked("LL-HLS Parts", "yes", strings.TrimSpace(det))
	} else if a.liveSet {
		e.setFeatureLocked("LL-HLS Parts", "no", "no EXT-X-PART / PART-INF")
	}
	if a.blockingReload {
		e.setFeatureLocked("Blocking Playlist Reload", "yes", "CAN-BLOCK-RELOAD=YES")
	} else if a.liveSet {
		e.setFeatureLocked("Blocking Playlist Reload", "no", "")
	}
	if a.preloadHints {
		e.setFeatureLocked("Preload Hints", "yes", "EXT-X-PRELOAD-HINT")
	}
	if a.prefetch || a.xPrefetch {
		tag := a.prefetchTag
		if tag == "" {
			tag = "#EXT-X-PREFETCH"
		}
		e.setFeatureLocked("LHLS Prefetch", "yes", tag+map[bool]string{true: " + X-Prefetch header", false: ""}[a.xPrefetch])
	} else if a.liveSet {
		e.setFeatureLocked("LHLS Prefetch", "no", "")
	}
	if a.deltaUpdates {
		det := fmt.Sprintf("EXT-X-SKIP · last skipped %d segment(s)", a.skipSegments)
		if a.removedDateRanges > 0 {
			det += fmt.Sprintf(" · %d date range(s) removed", a.removedDateRanges)
		}
		e.setFeatureLocked("Playlist Delta Updates", "yes", det)
	}
	if a.chunked || e.head.Chunked {
		e.setFeatureLocked("Chunked Transfer", "yes", "progressive/chunked responses observed")
	} else if e.st.Stats.Completed > 0 {
		e.setFeatureLocked("Chunked Transfer", "info", "segments delivered with Content-Length")
	}
	if a.parts && !a.independent && !a.blockingReload {
		e.addIssueLocked(model.SevInfo, "llhls-independent", "", "latest", "LL-HLS playlist has parts but no INDEPENDENT-SEGMENTS declaration")
	}
	if a.iframe {
		e.setFeatureLocked("I-frame playlists", "yes", "")
	} else {
		e.setFeatureLocked("I-frame playlists", "no", "")
	}
	if a.images {
		e.setFeatureLocked("Images / Thumbnails", "yes", "HLS image playlist (EXT-X-IMAGE-STREAM-INF / EXT-X-IMAGES-ONLY / EXT-X-TILES)")
	}
	if a.steering {
		if a.steeringErr != "" {
			det := a.steeringDetail
			if det == "" || !strings.Contains(det, "error=") {
				if det == "" {
					det = "error=" + a.steeringErr
				} else {
					det += " · error=" + a.steeringErr
				}
			}
			e.setFeatureLocked("Content Steering", "warn", det)
		} else {
			e.setFeatureLocked("Content Steering", "yes", a.steeringDetail)
		}
	}
	if a.interstitials > 0 {
		det := fmt.Sprintf("%d interstitial EXT-X-DATERANGE tag(s)", a.interstitials)
		if a.preloadDateRanges > 0 {
			det += fmt.Sprintf(" · %d preload tag(s)", a.preloadDateRanges)
		}
		if a.interstitialAssetLists > 0 {
			det += fmt.Sprintf(" · %d asset list(s) · %d asset(s)", a.interstitialAssetLists, a.interstitialAssets)
		}
		if a.interstitialPreloads > 0 {
			det += fmt.Sprintf(" · %d preload(s) fetched", a.interstitialPreloads)
		}
		status := "yes"
		if a.interstitialErrors > 0 {
			status = "warn"
			det += fmt.Sprintf(" · %d fetch/validation error(s)", a.interstitialErrors)
		}
		e.setFeatureLocked("Interstitials", status, det)
	}
	if a.altAudio {
		e.setFeatureLocked("Alternate audio", "yes", "EXT-X-MEDIA AUDIO renditions")
	} else {
		e.setFeatureLocked("Alternate audio", "no", "")
	}
	e.setFeatureLocked("Subtitles", map[bool]string{true: "yes", false: "no"}[a.subtitles], "")
	if a.independent {
		e.setFeatureLocked("Independent segments", "yes", "EXT-X-INDEPENDENT-SEGMENTS")
	}
	if (a.aes128 || a.sampleAES) && !a.drm {
		det := "AES-128/256 (HLS AES, decrypted for analysis)"
		if a.sampleAES && !a.aes128 {
			det = "SAMPLE-AES (sample-level, MPEG-TS and fMP4/CENC; decrypted when keys available)"
		} else if a.sampleAES && a.aes128 {
			det = "AES-128/256 + SAMPLE-AES (decrypted when keys available)"
		}
		e.setFeatureLocked("Encryption", "yes", det)
	} else if a.drm {
		e.setFeatureLocked("Encryption", "warn", "DRM / non-identity KEYFORMAT (not decrypted)")
	} else {
		e.setFeatureLocked("Encryption", "no", "")
	}
	if a.fmp4 {
		e.setFeatureLocked("Container", "info", fmp4tsLabel(a.fmp4, hasTS))
	} else if hasTS {
		e.setFeatureLocked("Container", "info", "MPEG-TS")
	}
	if a.unknownTags != nil && len(a.unknownTags) > 0 {
		names := make([]string, 0, len(a.unknownTags))
		for t := range a.unknownTags {
			names = append(names, t)
		}
		sort.Strings(names)
		e.setFeatureLocked("Extra tags", "info", strings.Join(names, " "))
	}
	e.setHLSValidationFeatureLocked()
	e.updateHealthLocked()
}

// setHLSViolationsLocked replaces the structural RFC 8216bis issues for one
// scope (variant ID or "" for the multivariant playlist) with the latest
// validator output. Existing unrelated issues are preserved in order.
func (e *Engine) setHLSViolationsLocked(vid, prefix string, viols []hls.Violation) {
	isSpecCode := func(code string) bool {
		return strings.HasPrefix(code, "hls-spec-") || code == "llhls-partinf" || code == "llhls-holdback" || code == "hls-holdback"
	}
	issues := make([]model.Issue, 0, len(e.issues)+len(viols))
	keys := make([]string, 0, len(e.issueKeys)+len(viols))
	for i, is := range e.issues {
		if is.VariantID == vid && isSpecCode(is.Code) {
			continue
		}
		issues = append(issues, is)
		keys = append(keys, e.issueKeys[i])
	}
	e.issues = issues
	e.issueKeys = keys
	e.issueIdx = make(map[string]int, len(keys)+len(viols))
	for i, k := range keys {
		e.issueIdx[k] = i
	}
	for _, v := range viols {
		sev := model.SevWarn
		if v.Severity == "info" {
			sev = model.SevInfo
		}
		code := "hls-spec-" + v.Code
		if v.Code == "llhls-partinf" || v.Code == "llhls-holdback" || v.Code == "hls-holdback" {
			code = v.Code
		}
		e.addIssueLocked(sev, code, vid, v.Code, prefix+v.Message)
	}
}

func (e *Engine) hlsSpecIssuesLocked() (warns, infos int) {
	for _, is := range e.issues {
		code := is.Code
		if !(strings.HasPrefix(code, "hls-spec-") || code == "llhls-partinf" || code == "llhls-holdback" || code == "hls-holdback" ||
			code == "interstitial-asset-list" || code == "interstitial-preload") {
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

func (e *Engine) setHLSValidationFeatureLocked() {
	if e.protocol != "hls" {
		return
	}
	if !e.hls.liveSet && e.hlsMaster == nil {
		return
	}
	warns, infos := e.hlsSpecIssuesLocked()
	switch {
	case warns > 0:
		e.setFeatureLocked("HLS validation", "warn", fmt.Sprintf("%d RFC 8216bis structural violation(s)", warns))
	case infos > 0:
		e.setFeatureLocked("HLS validation", "info", fmt.Sprintf("%d RFC 8216bis note(s)", infos))
	default:
		e.setFeatureLocked("HLS validation", "yes", "RFC 8216bis structure verified")
	}
}

func fmp4tsLabel(fmp4, ts bool) string {
	switch {
	case fmp4 && ts:
		return "fMP4/CMAF + MPEG-TS"
	case fmp4:
		return "fMP4/CMAF"
	case ts:
		return "MPEG-TS"
	}
	return "unknown"
}

var partURLRe = regexp.MustCompile(`[./](\d+)\.m4s(?:$|\?)`)

func partIndexFromURL(u string) (int, bool) {
	// Strip query; look for "<digits>.<digits>.m4s".
	p := u
	if i := strings.IndexAny(p, "?#"); i >= 0 {
		p = p[:i]
	}
	i := strings.LastIndex(p, ".")
	j := strings.LastIndex(p[:i], ".")
	if j < 0 {
		return 0, false
	}
	nStr := p[j+1 : i]
	for _, c := range nStr {
		if c < '0' || c > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(nStr)
	if err != nil {
		return 0, false
	}
	return n, true
}

func hashShort(s string) string {
	// FNV-1a 64-bit, 12 hex chars.
	var h uint64 = 1469598103934665603
	for i := 0; i < len(s); i++ {
		h ^= uint64(s[i])
		h *= 1099511628211
	}
	return fmt.Sprintf("%012x", h&0xffffffffffff)
}
