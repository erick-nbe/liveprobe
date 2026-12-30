// Package engine orchestrates manifest discovery, scheduling, parallel
// downloading and analysis for HLS/LL-HLS/LHLS/DASH/LL-DASH streams.
package engine

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"liveprobe/internal/media"
	"liveprobe/internal/model"
	"liveprobe/internal/netx"
)

// Config configures a probe run.
type Config struct {
	URL             string
	Segments        int
	Concurrency     int
	Duration        time.Duration
	PlaylistTimeout time.Duration
	RequestTimeout  time.Duration
	MaxSegmentBytes int64
	Insecure        bool
	Headers         []string
	UserAgent       string
	Poll            time.Duration // 0 = automatic
	NoPrefetch      bool
	PrefetchHints   bool              // download PRELOAD-HINT / EXT-X-PREFETCH items
	Keys            map[string][]byte // explicit CENC/ClearKey KID(hex) -> key bytes
}

// DefaultConfig returns sensible defaults.
func DefaultConfig() Config {
	return Config{
		Segments:        3,
		Concurrency:     16,
		PlaylistTimeout: 15 * time.Second,
		RequestTimeout:  45 * time.Second,
		MaxSegmentBytes: 128 << 20,
		PrefetchHints:   true,
	}
}

type variantState struct {
	snap            model.VariantSnapshot
	ps              *model.ManifestInfo
	timeline        []tlPoint
	scheduledOrders map[float64]struct{}
	ttfbSum         float64
	ttfbN           int64
	speedSum        float64
	speedN          int64
	fpsW            float64
	fpsWF           float64
	bytesTotal      int64
	firstTime       time.Time
	lastBytes       int64
	lastBytesAt     time.Time
	latencyPDT      time.Time
	bpsSmooth       float64
	// protocol specific runner state
	declaredCodecs string
	cmafProfile    bool
}

type tlPoint struct {
	order float64
	start float64
	end   float64
	seq   int64
	live  bool
	valid bool
}

type activeState struct {
	dl         model.ActiveDownload
	lastUpdate time.Time
	lastEvt    time.Time
	abort      context.CancelFunc
}

type statsState struct {
	Stats         model.Stats
	ttfbRing      []float64
	ttfbPos       int
	ttfbFilled    int
	lastCompleted int64
	lastFailed    int64
	bytesDone     int64
	completedAt   time.Time
}

// Engine is the probe orchestrator.
type Engine struct {
	cfg     Config
	fetcher *netx.Fetcher

	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{}

	mu            sync.RWMutex
	version       uint64
	status        string
	errStr        string
	startedAt     time.Time
	head          model.StreamHead
	variants      map[string]*variantState
	variantOrder  []string
	results       []*model.SegmentResult
	active        map[string]*activeState
	issues        []model.Issue
	issueIdx      map[string]int
	issueKeys     []string
	manifests     map[string]*model.ManifestInfo
	manifestOrder []string
	features      []model.Feature
	series        []model.TimePoint
	health        model.Health
	st            statsState
	rootManifest  *model.ManifestInfo

	wireBytes atomic.Int64
	chunkNow  atomic.Int64 // bytes since last tick
	tasksNow  atomic.Int64 // completed tasks since last tick

	tasks     chan *task
	dedupe    map[string]struct{}
	initCache map[string]*media.InitData

	workerWG sync.WaitGroup
	runnerWG sync.WaitGroup
	stopTick chan struct{}
	tickWG   sync.WaitGroup

	protocol       string
	hlsMode        string
	dashMode       string
	hls            hlsAggregate
	hlsMaster      *hlsMasterState
	dash           *dashState
	retries        map[string]int
	decryptedTotal int64
	startLock      sync.Mutex
	started        bool
	previews       []model.PreviewFrame
	previewBytes   int64
}

// New creates an Engine.
func New(cfg Config) *Engine {
	def := DefaultConfig()
	if cfg.Concurrency <= 0 {
		cfg.Concurrency = def.Concurrency
	}
	if cfg.Segments < 0 {
		cfg.Segments = def.Segments
	}
	if cfg.PlaylistTimeout <= 0 {
		cfg.PlaylistTimeout = def.PlaylistTimeout
	}
	if cfg.RequestTimeout <= 0 {
		cfg.RequestTimeout = def.RequestTimeout
	}
	if cfg.MaxSegmentBytes <= 0 {
		cfg.MaxSegmentBytes = def.MaxSegmentBytes
	}
	f := netx.New(netx.Config{Concurrency: cfg.Concurrency, Insecure: cfg.Insecure, Headers: cfg.Headers, UserAgent: cfg.UserAgent})
	e := &Engine{
		cfg: cfg, fetcher: f, done: make(chan struct{}),
		variants: map[string]*variantState{}, active: map[string]*activeState{},
		issueIdx: map[string]int{}, manifests: map[string]*model.ManifestInfo{}, dedupe: map[string]struct{}{},
		retries: map[string]int{}, initCache: map[string]*media.InitData{},
		status: "starting", startedAt: time.Now(),
		tasks:    make(chan *task, maxInt(1024, cfg.Concurrency*64)),
		stopTick: make(chan struct{}),
	}
	e.st.ttfbRing = make([]float64, 4096)
	e.st.completedAt = e.startedAt
	return e
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// Start begins probing. It returns immediately; Wait blocks until completion.
func (e *Engine) Start(parent context.Context) {
	e.startLock.Lock()
	if e.started {
		e.startLock.Unlock()
		return
	}
	e.started = true
	e.startLock.Unlock()
	ctx, cancel := context.WithCancel(parent)
	if e.cfg.Duration > 0 {
		var tcancel context.CancelFunc
		ctx, tcancel = context.WithTimeout(ctx, e.cfg.Duration)
		prev := cancel
		cancel = func() { tcancel(); prev() }
	}
	e.ctx, e.cancel = ctx, cancel
	e.startedAt = time.Now()
	e.mu.Lock()
	e.st.completedAt = e.startedAt
	e.mu.Unlock()
	// Workers.
	for i := 0; i < e.cfg.Concurrency; i++ {
		e.workerWG.Add(1)
		go e.worker()
	}
	// Metrics ticker.
	e.tickWG.Add(1)
	go e.metricsLoop()
	// Discovery + runners lifecycle.
	go e.lifecycle()
}

// Stop cancels the probe.
func (e *Engine) Stop() {
	if e.cancel != nil {
		e.cancel()
	}
}

// Done returns a channel closed when the probe lifecycle has finished.
func (e *Engine) Done() <-chan struct{} { return e.done }

// Wait blocks until the probe lifecycle has finished.
func (e *Engine) Wait() { <-e.done }

func (e *Engine) lifecycle() {
	defer close(e.done)
	e.runnerWG.Add(1)
	var setupErr error
	func() {
		defer e.runnerWG.Done()
		setupErr = e.discover()
	}()
	if setupErr != nil {
		e.mu.Lock()
		e.status = "error"
		e.errStr = setupErr.Error()
		e.head.URL = e.cfg.URL
		e.version++
		e.mu.Unlock()
	} else {
		e.mu.Lock()
		if e.status == "starting" {
			e.status = "running"
		}
		e.mu.Unlock()
	}
	e.runnerWG.Wait()
	close(e.tasks)
	e.workerWG.Wait()
	close(e.stopTick)
	e.tickWG.Wait()
	e.finalMetrics()
	e.mu.Lock()
	if e.status != "error" {
		if e.ctx.Err() != nil {
			e.status = "complete"
		} else {
			e.status = "complete"
		}
	}
	e.version++
	e.mu.Unlock()
}

func (e *Engine) discover() error {
	urlStr := strings.TrimSpace(e.cfg.URL)
	if urlStr == "" {
		return errors.New("no URL provided")
	}
	e.mu.Lock()
	e.head.URL = urlStr
	e.head.FinalURL = urlStr
	e.version++
	e.mu.Unlock()
	_ = media.NewIncremental
	ctx, cancel := context.WithTimeout(e.ctx, e.cfg.PlaylistTimeout)
	defer cancel()
	resp, err := e.fetcher.FetchManifest(ctx, urlStr, "", nil)
	if err != nil {
		e.mu.Lock()
		e.stats().PlaylistErrors++
		e.version++
		e.mu.Unlock()
		return err
	}
	e.notePlaylistFetch(true)
	body := resp.Body
	trimmed := strings.TrimSpace(string(body))
	// Strip UTF-8 BOM.
	trimmed = strings.TrimPrefix(trimmed, "\ufeff")
	base := resp.Meta.FinalURL
	if base == "" {
		base = urlStr
	}
	switch {
	case strings.HasPrefix(trimmed, "#EXTM3U"):
		e.protocol = "hls"
		e.head.Protocol = "HLS"
		return e.setupHLS(body, resp.Meta, base)
	case strings.Contains(firstN(trimmed, 4096), "<MPD") || strings.Contains(firstN(trimmed, 4096), ":MPD"):
		e.protocol = "dash"
		e.head.Protocol = "DASH"
		return e.setupDASH(body, resp.Meta, base)
	default:
		return fmt.Errorf("unsupported manifest format (expected HLS #EXTM3U or DASH MPD): %.80q", firstN(trimmed, 80))
	}
}

func firstN(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

func (e *Engine) stats() *model.Stats { return &e.st.Stats }

func (e *Engine) metricsLoop() {
	defer e.tickWG.Done()
	t := time.NewTicker(1 * time.Second)
	defer t.Stop()
	lastBytes := int64(0)
	lastTasks := int64(0)
	for {
		select {
		case <-e.stopTick:
			return
		case <-t.C:
			now := time.Now()
			curBytes := e.wireBytes.Load()
			deltaB := curBytes - lastBytes
			lastBytes = curBytes
			e.chunkNow.Store(0)
			comp := e.tasksNow.Load()
			deltaT := comp - lastTasks
			lastTasks = comp
			e.mu.Lock()
			s := &e.st.Stats
			s.Bytes = curBytes
			s.SpeedBps = float64(deltaB)
			if s.SpeedBps > s.PeakSpeedBps {
				s.PeakSpeedBps = s.SpeedBps
			}
			e.st.completedAt = now
			e.st.lastCompleted = comp
			e.recomputePercentilesLocked()
			pt := model.TimePoint{
				At: now, Bps: float64(deltaB), TTFBMs: s.TTFBP50Ms, Tasks: int(deltaT),
				Active: len(e.active), Completed: s.Completed, Failed: s.Failed,
			}
			e.series = append(e.series, pt)
			if len(e.series) > 150 {
				e.series = e.series[len(e.series)-150:]
			}
			e.updateVariantRatesLocked(now, 1.0)
			e.updateHealthLocked()
			e.version++
			e.mu.Unlock()
		}
	}
}

func (e *Engine) finalMetrics() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.recomputePercentilesLocked()
	s := e.stats()
	s.Bytes = e.wireBytes.Load()
	s.SpeedBps = 0
	el := time.Since(e.startedAt).Seconds()
	if el > 0.001 {
		s.AvgSpeedBps = float64(s.Bytes) / el
		if s.AvgSpeedBps > s.PeakSpeedBps {
			s.PeakSpeedBps = s.AvgSpeedBps
		}
	}
	if e.st.Stats.Completed > 0 && s.TTFBAvgMs == 0 {
		e.recomputePercentilesLocked()
	}
	e.updateHealthLocked()
	e.version++
}

func (e *Engine) recomputePercentilesLocked() {
	s := &e.st.Stats
	n := e.st.ttfbFilled
	if n == 0 {
		s.TTFBP50Ms, s.TTFBP95Ms, s.TTFBAvgMs = 0, 0, 0
		return
	}
	ring := e.st.ttfbRing
	cp := make([]float64, 0, n)
	var sum float64
	for i := 0; i < n && i < len(ring); i++ {
		v := ring[i]
		if v > 0 {
			cp = append(cp, v)
			sum += v
		}
	}
	if len(cp) == 0 {
		return
	}
	sort.Float64s(cp)
	pct := func(p float64) float64 {
		idx := int(math.Ceil(p*float64(len(cp)))) - 1
		if idx < 0 {
			idx = 0
		}
		if idx >= len(cp) {
			idx = len(cp) - 1
		}
		return round1(cp[idx])
	}
	s.TTFBP50Ms = pct(0.50)
	s.TTFBP95Ms = pct(0.95)
	s.TTFBAvgMs = round1(sum / float64(len(cp)))
}

func (e *Engine) addTTFBLocked(v float64) {
	if v <= 0 {
		return
	}
	e.st.ttfbRing[e.st.ttfbPos] = v
	e.st.ttfbPos = (e.st.ttfbPos + 1) % len(e.st.ttfbRing)
	if e.st.ttfbFilled < len(e.st.ttfbRing) {
		e.st.ttfbFilled++
	}
}

func (e *Engine) updateVariantRatesLocked(now time.Time, dt float64) {
	for _, vs := range e.variants {
		// Variant live rate from byte delta over the last tick (EWMA smoothed).
		delta := vs.bytesTotal - vs.lastBytes
		if vs.lastBytesAt.IsZero() {
			vs.lastBytesAt = now
			vs.lastBytes = vs.bytesTotal
		}
		inst := 0.0
		if dt > 0 {
			inst = float64(delta) / dt
		}
		vs.bpsSmooth = vs.bpsSmooth*0.6 + inst*0.4
		vs.lastBytes = vs.bytesTotal
		vs.lastBytesAt = now
		vs.snap.SpeedBps = vs.bpsSmooth
		vs.snap.Bps15s = vs.bpsSmooth
	}
}

func (e *Engine) updateHealthLocked() {
	if e.status == "error" {
		e.health = model.Health{Score: 0, Label: "Error"}
		return
	}
	warns, errs := 0, 0
	for _, is := range e.issues {
		switch is.Severity {
		case model.SevError:
			errs++
		case model.SevWarn:
			warns++
		}
	}
	st := &e.st.Stats
	score := 100.0
	score -= float64(errs) * 9
	score -= float64(warns) * 3
	if st.Completed > 0 {
		bad := float64(st.Failed) / float64(st.Completed)
		score -= bad * 35
	}
	score -= float64(st.PlaylistErrors) * 4
	if score < 0 {
		score = 0
	}
	// Don't penalise before any data has arrived.
	if st.Completed == 0 && st.PlaylistErrors == 0 {
		if score < 100 {
			score = 100
		}
	}
	h := model.Health{Score: int(math.Round(score))}
	switch {
	case h.Score >= 90:
		h.Label = "Excellent"
	case h.Score >= 75:
		h.Label = "Stable"
	case h.Score >= 55:
		h.Label = "Degraded"
	default:
		h.Label = "Unstable"
	}
	h.Warnings, h.Errors = warns, errs
	for _, f := range e.features {
		if f.Status != "info" {
			h.Checks++
			if f.Status == "yes" || f.Status == "ok" {
				h.Passed++
			}
		}
	}
	e.health = h
}

func (e *Engine) addIssueLocked(sev, code, variantID, dedupeExtra, msg string) {
	key := code + "|" + variantID + "|" + dedupeExtra
	now := time.Now()
	if idx, ok := e.issueIdx[key]; ok {
		e.issues[idx].Time = now
		e.issues[idx].Message = msg
		e.issues[idx].Severity = sev
		return
	}
	is := model.Issue{Time: now, Severity: sev, Code: code, VariantID: variantID, Message: msg}
	e.issues = append(e.issues, is)
	e.issueKeys = append(e.issueKeys, key)
	e.issueIdx[key] = len(e.issues) - 1
	if len(e.issues) > 800 {
		// Keep memory bounded; rebuild index.
		drop := 200
		e.issues = append([]model.Issue(nil), e.issues[drop:]...)
		e.issueKeys = append([]string(nil), e.issueKeys[drop:]...)
		e.issueIdx = make(map[string]int, len(e.issues))
		for i, k := range e.issueKeys {
			e.issueIdx[k] = i
		}
	}
}

func (e *Engine) issueCountsForLocked(vid string) (w, er int) {
	for _, is := range e.issues {
		if is.VariantID != vid {
			continue
		}
		if is.Severity == model.SevWarn {
			w++
		} else if is.Severity == model.SevError {
			er++
		}
	}
	return
}

func (e *Engine) setFeatureLocked(name, status, detail string) {
	for i := range e.features {
		if e.features[i].Name == name {
			if e.features[i].Status == status && e.features[i].Detail == detail {
				return
			}
			e.features[i].Status = status
			e.features[i].Detail = detail
			e.version++
			return
		}
	}
	e.features = append(e.features, model.Feature{Name: name, Status: status, Detail: detail})
	e.version++
}

func (e *Engine) clearFeaturesForPrefixLocked(keep map[string]bool) {
	// Used when re-detecting protocol features; simplest is replace wholesale
	// from runner-side flags. Currently features only accumulate.
}

func (e *Engine) notePlaylistFetch(ok bool) {
	e.mu.Lock()
	if ok {
		e.stats().PlaylistFetches++
	} else {
		e.stats().PlaylistErrors++
	}
	e.version++
	e.mu.Unlock()
}

func (e *Engine) registerVariant(vs *variantState) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if _, exists := e.variants[vs.snap.ID]; exists {
		return
	}
	e.variants[vs.snap.ID] = vs
	e.variantOrder = append(e.variantOrder, vs.snap.ID)
	e.stats().Variants = len(e.variants)
	e.version++
}

func (e *Engine) updateManifest(id string, m *model.ManifestInfo, root bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if _, ok := e.manifests[id]; !ok {
		e.manifestOrder = append(e.manifestOrder, id)
	}
	e.manifests[id] = m
	if root {
		e.rootManifest = m
	}
	e.version++
}

func (e *Engine) setVariantPlaylist(vid string, m *model.ManifestInfo) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if vs := e.variants[vid]; vs != nil {
		vs.ps = m
		vs.snap.Playlist = m
		vs.snap.LastUpdate = time.Now()
	}
	e.version++
}

// Worker pool ---------------------------------------------------------------------

func (e *Engine) worker() {
	defer e.workerWG.Done()
	for t := range e.tasks {
		if e.ctx.Err() != nil {
			// Mark skipped/canceled silently.
			tr := &taskResult{res: &model.SegmentResult{ID: t.id, VariantID: t.variantID, VariantName: t.variantName, Kind: t.kind, Status: "canceled", StartedAt: time.Now()}}
			tr.res.URL = t.url
			e.finishTask(t, tr)
			continue
		}
		tr := e.executeTask(e.ctx, t)
		e.finishTask(t, tr)
	}
}

func (e *Engine) hashID(s string) string {
	h := sha1.Sum([]byte(s))
	return hex.EncodeToString(h[:6])
}

func shortURL(u string) string {
	// Show last path segment plus a short host for readable errors.
	u = strings.TrimSpace(u)
	if i := strings.Index(u, "?"); i >= 0 {
		u = u[:i]
	}
	parts := strings.Split(u, "/")
	if len(parts) >= 3 {
		return strings.Join(parts[len(parts)-2:], "/")
	}
	return u
}

func (e *Engine) finishTask(t *task, tr *taskResult) {
	res := tr.res
	now := time.Now()
	if res.StartedAt.IsZero() {
		res.StartedAt = now
	}
	canceled := res.Status == "canceled"
	e.mu.Lock()
	if act, ok := e.active[t.id]; ok {
		delete(e.active, t.id)
		_ = act
	}
	vs := e.variants[t.variantID]
	if vs != nil {
		if vs.snap.Active > 0 {
			vs.snap.Active--
		}
		vs.snap.LastUpdate = now
	}
	e.version++
	if canceled {
		e.mu.Unlock()
		return
	}
	// Decide retry eligibility before counting final task statistics: transient
	// failures that will be retried (live-edge 4xx/5xx, prefetch not yet
	// published) must not inflate completed/failed counters or leave errors.
	retrying := false
	retryKey := t.variantID + "|" + t.url + "|" + t.rangeHdr
	if !res.Valid {
		maxRetries := 0
		eligible := false
		if t.kind == model.KindPrefetch || t.isHint {
			eligible = true
			maxRetries = 2
		} else if t.live && isRetryableStatus(res.HTTPStatus) {
			eligible = true
			maxRetries = 4
		}
		if eligible && e.retries[retryKey] < maxRetries {
			retrying = true
		}
	}
	if retrying {
		// Retries are internal attempts of the same logical task; undo the
		// schedule counters incremented when the retry attempt was enqueued.
		if e.st.Stats.Scheduled > 0 {
			e.st.Stats.Scheduled--
		}
		if vs != nil {
			if vs.snap.Scheduled > 0 {
				vs.snap.Scheduled--
			}
			if vs.snap.Discovered > 0 {
				vs.snap.Discovered--
			}
			if t.kind == model.KindSegment || t.kind == model.KindPrefetch {
				delete(vs.scheduledOrders, t.order)
			}
			e.analyzeResultLocked(vs, t, res, tr.initData)
			w, er := e.issueCountsForLocked(vs.snap.ID)
			vs.snap.Warnings, vs.snap.Errors = w, er
		}
		e.retries[retryKey]++
		delete(e.dedupe, retryKey)
		e.version++
		e.updateHealthLocked()
		e.mu.Unlock()
		return
	}
	e.tasksNow.Add(1)
	st := &e.st.Stats
	st.Completed++
	st.Bytes = e.wireBytes.Load()
	if res.Valid {
		st.Valid++
	} else {
		st.Failed++
	}
	switch res.Kind {
	case model.KindInit:
		st.Inits++
	case model.KindSegment:
		st.Segments++
	case model.KindPart:
		st.Parts++
	case model.KindPrefetch:
		st.Prefetches++
	}
	if res.Streaming {
		st.StreamingTasks++
	}
	if res.Encryption != "" || (t.enc != nil && t.enc.Method != "" && t.enc.Method != "NONE") {
		st.EncryptedTasks++
	}
	if res.Kind != model.KindInit {
		if res.VideoSamples > 0 || res.AudioSamples > 0 {
			st.Frames += int64(res.VideoSamples + res.AudioSamples)
		}
		st.Keyframes += int64(res.Keyframes)
		st.BFrames += int64(res.BFrames)
	}
	if res.TTFBMs > 0 && res.HTTPStatus > 0 {
		e.addTTFBLocked(res.TTFBMs)
	}
	e.results = append(e.results, res)
	// Bound retained history during very long live/load runs. Aggregates and
	// counters remain exact; only the oldest detailed rows are dropped.
	const maxRetainedResults = 12000
	if len(e.results) > maxRetainedResults+2000 {
		e.results = append([]*model.SegmentResult(nil), e.results[len(e.results)-maxRetainedResults:]...)
	}
	if t.kind == model.KindInit && tr.initData != nil {
		e.initCache[t.variantID+"|"+t.url+"|"+t.rangeHdr] = tr.initData
	}
	if len(tr.imageData) > 0 && res.Valid {
		e.addPreviewLocked(t, res, tr.imageData)
	}
	if len(tr.textData) > 0 && res.Valid {
		e.addTextPreviewsLocked(t, res, tr.textData)
	}
	if vs != nil {
		e.applyVariantLocked(vs, t, res, tr.initData)
		e.analyzeResultLocked(vs, t, res, tr.initData)
		w, er := e.issueCountsForLocked(vs.snap.ID)
		vs.snap.Warnings, vs.snap.Errors = w, er
	}
	e.updateHealthLocked()
	e.mu.Unlock()
}

func isRetryableStatus(code int) bool {
	switch code {
	case 0, 403, 404, 408, 425, 429, 500, 502, 503, 504:
		return true
	}
	return false
}

func trackShort(t model.Track) string {
	s := t.Codec
	if s == "" {
		s = t.Family
	}
	if s == "" {
		return ""
	}
	if t.Kind == "video" {
		if t.Profile != "" && t.Level != "" {
			s += " " + t.Profile + "@" + t.Level
		} else if t.Profile != "" {
			s += " " + t.Profile
		}
	} else if t.Kind == "audio" {
		if t.Profile != "" && t.Family == "aac" {
			s += " " + t.Profile
		}
		if t.Channels > 0 {
			s += fmt.Sprintf(" %dch", t.Channels)
		}
		if t.SampleRate > 0 {
			s += fmt.Sprintf(" %dHz", t.SampleRate)
		}
	}
	return s
}

func (e *Engine) applyVariantLocked(vs *variantState, t *task, res *model.SegmentResult, initData *media.InitData) {
	s := &vs.snap
	s.LastUpdate = time.Now()
	if res.Bytes > 0 {
		s.Bytes += res.Bytes
		vs.bytesTotal += res.Bytes
	}
	if res.TTFBMs > 0 && res.HTTPStatus > 0 {
		vs.ttfbSum += res.TTFBMs
		vs.ttfbN++
		s.AvgTTFBMs = round1(vs.ttfbSum / float64(vs.ttfbN))
	}
	if res.SpeedBps > 0 && res.Bytes > 0 {
		vs.speedSum += res.SpeedBps
		vs.speedN++
		s.AvgSpeedBps = vs.speedSum / float64(vs.speedN)
	}
	if res.Encryption != "" {
		s.Encrypted = true
		s.Encryption = res.Encryption
	}
	if res.LCEVC {
		s.LCEVC = true
		e.setFeatureLocked("LCEVC SEI", "yes", "in-band enhancement signaled in H.264/HEVC SEI")
	}
	if res.DecryptedSamples > 0 {
		e.decryptedTotal += int64(res.DecryptedSamples)
		name, kind := "CENC decryption", "ClearKey/CENC"
		if e.protocol == "hls" && t.enc != nil && strings.HasPrefix(strings.ToUpper(t.enc.Method), "SAMPLE-AES") {
			name, kind = "SAMPLE-AES decryption", "HLS SAMPLE-AES"
		}
		e.setFeatureLocked(name, "yes", fmt.Sprintf("%d sample(s) decrypted (%s)", e.decryptedTotal, kind))
	}
	if t.enc != nil && t.enc.Method != "" && t.enc.Method != "NONE" {
		s.Encrypted = true
		if s.Encryption == "" {
			s.Encryption = t.enc.Method
		}
	}
	if res.Kind == model.KindPart {
		s.Parts++
	}
	if res.Kind == model.KindPrefetch {
		s.Prefetches++
	}
	// Track info.
	var vt, at, it *model.Track
	for i := range res.Tracks {
		tr := &res.Tracks[i]
		if tr.Kind == "video" && vt == nil {
			vt = tr
		}
		if tr.Kind == "audio" && at == nil {
			at = tr
		}
		if tr.Kind == "image" && it == nil {
			it = tr
		}
	}
	if vt == nil && it != nil {
		vt = it
	}
	if vt != nil && vt.Family == "lcevc" {
		s.LCEVC = true
		det := fmt.Sprintf("%s %dx%d", vt.Codec, vt.Width, vt.Height)
		if vt.Profile != "" {
			det += " " + vt.Profile
		}
		if vt.Chroma != "" {
			det += " " + vt.Chroma
		}
		if vt.BitDepth > 0 {
			det += fmt.Sprintf(" %d-bit", vt.BitDepth)
		}
		if len(vt.BaseTrackIDs) > 0 {
			det += fmt.Sprintf(" base-ref=%v", vt.BaseTrackIDs)
		}
		if res.LCEVCPictures > 0 {
			det += fmt.Sprintf(" · %d pictures / %d IDR / %d encoded block(s) %s",
				res.LCEVCPictures, res.LCEVCKeyframes, res.LCEVCEncodedBlocks, FormatBytes(int64(res.LCEVCEncodedBytes)))
			if res.LCEVCNoEnhancement > 0 {
				det += fmt.Sprintf(" · %d skip", res.LCEVCNoEnhancement)
			}
		}
		e.setFeatureLocked("LCEVC Enhancement", "yes", det)
	}
	if res.Container != "" {
		changed := s.Container != res.Container
		s.Container = res.Container
		if changed && e.protocol == "hls" {
			if res.Container == "MPEG-TS" {
				e.hls.ts = true
			} else if strings.Contains(res.Container, "fMP4") {
				e.hls.fmp4 = true
			}
			e.applyHLSFeaturesLocked()
		}
	}
	if vt != nil {
		s.VideoCodec = trackShort(*vt)
		if vt.Width > 0 {
			s.Width, s.Height = vt.Width, vt.Height
		}
		if vt.BitDepth > 0 {
			s.BitDepth = vt.BitDepth
		}
		if vt.HDR != "" {
			s.HDR = vt.HDR
		}
	}
	if at != nil {
		s.AudioCodec = trackShort(*at)
		if at.Channels > 0 {
			s.Channels = at.Channels
		}
		if at.SampleRate > 0 {
			s.SampleRate = at.SampleRate
		}
	}
	if res.Kind == model.KindInit {
		if res.Valid {
			s.Valid++
		} else {
			s.Failed++
		}
		s.Completed++
		return
	}
	s.Completed++
	if res.Valid {
		s.Valid++
	} else {
		s.Failed++
	}
	if res.Kind == model.KindSegment || res.Kind == model.KindPrefetch {
		if res.FPS > 0 && res.VideoSamples > 0 && (res.Kind == model.KindSegment || res.VideoSamples >= 1) {
			vs.fpsW += res.FPS * float64(res.VideoSamples)
			vs.fpsWF += float64(res.VideoSamples)
			if vs.fpsWF > 0 {
				s.FPS = round2(vs.fpsW / vs.fpsWF)
			}
		}
		if res.Kind == model.KindSegment {
			s.Frames += int64(res.VideoSamples)
			s.Keyframes += int64(res.Keyframes)
			s.BFrames += int64(res.BFrames)
			if res.VideoSamples > 0 {
				s.KeyframeFirst = res.KeyframeFirst
			}
			s.HasBFrames = s.HasBFrames || res.HasBFrames
			if res.MediaDuration > 0 {
				s.MediaDuration = res.MediaDuration
			}
		}
	}
	if res.LiveLatencyMs > 0 {
		newer := vs.latencyPDT.IsZero() || (!res.ProgramDateTime.IsZero() && res.ProgramDateTime.After(vs.latencyPDT))
		if res.ProgramDateTime.IsZero() {
			newer = true // clock/target based estimate (DASH)
		}
		if newer {
			s.LatencyMs = res.LiveLatencyMs
			e.head.LatencyMs = res.LiveLatencyMs
			if !res.ProgramDateTime.IsZero() {
				vs.latencyPDT = res.ProgramDateTime
			}
		}
	}
	if res.Streaming {
		e.head.Chunked = true
	}
}

func (e *Engine) analyzeResultLocked(vs *variantState, t *task, res *model.SegmentResult, initData *media.InitData) {
	vid := vs.snap.ID
	name := vs.snap.Name
	label := fmt.Sprintf("%s %s", t.kind, taskLabel(t))
	// Download / HTTP failures.
	if res.Error != "" {
		// Prefetched/preloaded resources may legitimately not be published yet
		// (404/403/425 ...). Those are transient and retried, not errors.
		if (t.kind == model.KindPrefetch || t.isHint) && isRetryableStatus(res.HTTPStatus) {
			e.addIssueLocked(model.SevInfo, "prefetch-pending", vid, t.kind+"|"+fmt.Sprintf("%d", res.HTTPStatus),
				fmt.Sprintf("%s: %s not yet available (%s), will retry when listed", name, label, res.Error))
			return
		}
		if t.live && isRetryableStatus(res.HTTPStatus) {
			rkey := t.variantID + "|" + t.url + "|" + t.rangeHdr
			if e.retries[rkey] < 4 {
				e.addIssueLocked(model.SevInfo, "retry-pending", vid, t.kind+"|"+fmt.Sprintf("%d", res.HTTPStatus),
					fmt.Sprintf("%s: %s not yet available (%s), retrying", name, label, res.Error))
				return
			}
		}
		sev := model.SevError
		code := "fetch-failed"
		key := t.kind + "|" + fmt.Sprintf("%d", res.HTTPStatus)
		if res.HTTPStatus == 0 {
			key = t.kind + "|neterr"
		}
		e.addIssueLocked(sev, code, vid, key, fmt.Sprintf("%s: %s failed: %s", name, label, res.Error))
		return
	}
	if !res.Valid {
		key := t.kind + "|" + res.Container
		detail := res.Container
		if len(res.Warnings) > 0 {
			detail += ": " + res.Warnings[0]
		} else if res.Error != "" {
			detail += ": " + res.Error
		}
		e.addIssueLocked(model.SevError, "invalid-media", vid, key, fmt.Sprintf("%s: %s invalid (%s)", name, label, detail))
	} else {
		for _, w := range res.Warnings {
			if strings.Contains(w, "leading bytes before TS sync") || strings.Contains(w, "trailing") {
				// still useful, dedupe by variant/kind
			}
			e.addIssueLocked(model.SevWarn, "media-warning", vid, t.kind+"|"+w, fmt.Sprintf("%s: %s: %s", name, label, w))
		}
	}
	// Unsupported decryption note.
	if t.enc != nil && t.enc.Unsupported && t.enc.Method != "" {
		e.addIssueLocked(model.SevInfo, "encrypted", vid, t.enc.Method, fmt.Sprintf("%s: %s payloads are %s encrypted (not decrypted)", name, t.enc.Method, t.enc.Method))
	}
	// LCEVC enhancement layer validation.
	for i := range res.Tracks {
		tr := &res.Tracks[i]
		if tr.Family != "lcevc" {
			continue
		}
		if len(tr.BaseTrackIDs) == 0 {
			e.addIssueLocked(model.SevWarn, "lcevc-base-ref", vid, "latest",
				fmt.Sprintf("%s: LCEVC track has no sbas base-track reference", name))
		}
		if res.LCEVCSampleErrors > 0 {
			e.addIssueLocked(model.SevWarn, "lcevc-samples", vid, "latest",
				fmt.Sprintf("%s: %d malformed LCEVC enhancement sample(s)", name, res.LCEVCSampleErrors))
		}
		if res.LCEVCConfigErrors > 0 {
			e.addIssueLocked(model.SevWarn, "lcevc-params", vid, "latest",
				fmt.Sprintf("%s: %d LCEVC parameter-set mismatch(es) against lvcC", name, res.LCEVCConfigErrors))
		}
		if res.LCEVCPictures > 0 && res.LCEVCNoEnhancement == res.LCEVCPictures {
			e.addIssueLocked(model.SevWarn, "lcevc-no-enhancement", vid, "latest",
				fmt.Sprintf("%s: all %d LCEVC picture(s) signal no enhancement data", name, res.LCEVCPictures))
		}
		break
	}
	// CMAF profile media-level checks (ftyp/styp brands and sidx semantics).
	e.checkCMAFMediaLocked(vs, res, initData)
	// Segment-level checks.
	isFull := res.Kind == model.KindSegment || res.Kind == model.KindPrefetch
	if isFull {
		if res.VideoSamples > 0 && !res.KeyframeFirst && res.Container != "" {
			e.addIssueLocked(model.SevWarn, "keyframe-start", vid, "latest",
				fmt.Sprintf("%s: %s does not start with a keyframe (first frame is not IDR/IRAP)", name, label))
		}
		if t.independentPart && res.VideoSamples > 0 && !res.KeyframeFirst {
			e.addIssueLocked(model.SevWarn, "part-independent", vid, "latest",
				fmt.Sprintf("%s: PART declared INDEPENDENT=YES but does not start with a keyframe", name))
		}
		if e.protocol == "hls" && res.DeclaredDuration > 0 && res.MediaDuration > 0 {
			diff := math.Abs(res.DeclaredDuration - res.MediaDuration)
			tol := math.Max(0.35, res.DeclaredDuration*0.12)
			if diff > tol {
				e.addIssueLocked(model.SevWarn, "duration-mismatch", vid, "latest",
					fmt.Sprintf("%s: playlist duration %.3fs vs measured %.3fs (Δ%.3fs)", name, res.DeclaredDuration, res.MediaDuration, diff))
			}
		}
		// EXT-X-BITRATE must be within 90%-110% of the measured segment bitrate.
		if t.declaredBitrateKbps > 0 && res.Valid && res.Bytes > 0 {
			dur := res.MediaDuration
			if dur <= 0 {
				dur = res.DeclaredDuration
			}
			if dur > 0 {
				measured := float64(res.Bytes) * 8 / dur / 1000
				if !bitrateWithinTolerance(float64(t.declaredBitrateKbps), measured) {
					e.addIssueLocked(model.SevWarn, "hls-spec-bitrate", vid, "latest",
						fmt.Sprintf("%s: segment %s declares EXT-X-BITRATE %d kbps but measured %.1f kbps (outside 90%%-110%%)",
							name, label, t.declaredBitrateKbps, measured))
					e.setHLSValidationFeatureLocked()
				}
			}
		}
		// Declared vs measured codec/resolution/fps.
		e.checkDeclaredLocked(vs, res)
		// Timeline continuity (only for container-timed media).
		if !res.Discontinuity && res.TimelineEnd > res.TimelineStart && res.TimelineEnd > 0 && (res.VideoSamples > 0 || res.AudioSamples > 0) {
			e.checkContinuityLocked(vs, res)
		}
	}
}

func taskLabel(t *task) string {
	switch t.kind {
	case model.KindInit:
		return "(init)"
	case model.KindPart:
		idx := fmt.Sprintf(".%d", t.partIndex)
		if t.isHint {
			return fmt.Sprintf("preload hint #%d", t.seq)
		}
		return fmt.Sprintf("#%d%s", t.seq, idx)
	case model.KindPrefetch:
		return fmt.Sprintf("#%d (prefetch)", t.seq)
	default:
		return fmt.Sprintf("#%d", t.seq)
	}
}

var codecFamilyName = map[string]string{
	"avc1": "h264", "avc3": "h264", "hvc1": "hevc", "hev1": "hevc", "av01": "av1", "vp09": "vp9",
}

func normalizeCodec(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

func bitrateWithinTolerance(declared, measured float64) bool {
	if declared <= 0 || measured <= 0 {
		return true
	}
	ratio := measured / declared
	return ratio >= 0.9 && ratio <= 1.1
}

func (e *Engine) checkDeclaredLocked(vs *variantState, res *model.SegmentResult) {
	s := &vs.snap
	var vt, at, it *model.Track
	for i := range res.Tracks {
		tr := &res.Tracks[i]
		if tr.Kind == "video" && vt == nil {
			vt = tr
		}
		if tr.Kind == "audio" && at == nil {
			at = tr
		}
		if tr.Kind == "image" && it == nil {
			it = tr
		}
	}
	decl := strings.TrimSpace(s.Declared.Codecs)
	if it != nil {
		if s.Declared.Width > 0 && s.Declared.Height > 0 && it.Width > 0 && it.Height > 0 {
			expW, expH := s.Declared.Width, s.Declared.Height
			// HLS Image Media Playlist v0.4: with EXT-X-TILES the declared
			// RESOLUTION is the size of one tile, not the whole sprite grid.
			if s.Protocol == "hls" && s.Declared.ThumbnailTile != "" {
				if cols, rows, ok := parseTileLayout(s.Declared.ThumbnailTile); ok && cols > 1 && rows > 1 {
					expW, expH = expW*cols, expH*rows
				}
			}
			if it.Width != expW || it.Height != expH {
				label := ""
				if s.Declared.ThumbnailTile != "" {
					label = " tile grid " + s.Declared.ThumbnailTile
				}
				e.addIssueLocked(model.SevWarn, "resolution-mismatch", vs.snap.ID, "latest",
					fmt.Sprintf("%s: image manifest declares %dx%d%s but decoded header is %dx%d", s.Name, s.Declared.Width, s.Declared.Height, label, it.Width, it.Height))
			}
		}
	} else if decl != "" && vt != nil && vt.Codec != "" && s.Declared.Codecs != "" {
		// Find a video codec token in the declared list.
		declaredVideo := ""
		for _, tok := range strings.Split(decl, ",") {
			tok = strings.TrimSpace(tok)
			l := strings.ToLower(tok)
			if strings.HasPrefix(l, "avc") || strings.HasPrefix(l, "hvc") || strings.HasPrefix(l, "hev") || strings.HasPrefix(l, "av01") || strings.HasPrefix(l, "vp0") || strings.HasPrefix(l, "mp4v") {
				declaredVideo = tok
				break
			}
		}
		if declaredVideo != "" {
			dv := normalizeCodec(declaredVideo)
			ov := normalizeCodec(vt.Codec)
			// Compare profile+compat+level for AVC; tolerate case and trailing zeros.
			mismatch := false
			switch {
			case strings.HasPrefix(dv, "avc") && strings.HasPrefix(ov, "avc"):
				// Profile + level define compatibility; profile-compatibility
				// constraint flags are often omitted in manifests (42c00d vs
				// 42000d), so compare profile_idc and level_idc only.
				if len(dv) >= 11 && len(ov) >= 11 {
					mismatch = dv[4:6] != ov[4:6] || dv[8:10] != ov[8:10]
				} else {
					mismatch = dv != ov
				}
			case strings.HasPrefix(dv, "hvc") || strings.HasPrefix(dv, "hev"):
				if strings.HasPrefix(ov, "hvc") || strings.HasPrefix(ov, "hev") {
					// Compare after tag name; constraint suffix can differ.
					dv = strings.TrimPrefix(strings.TrimPrefix(dv, "hvc1."), "hev1.")
					ov = strings.TrimPrefix(strings.TrimPrefix(ov, "hvc1."), "hev1.")
					mismatch = dv != ov && !strings.HasPrefix(dv, ov) && !strings.HasPrefix(ov, dv)
				}
			default:
				// Prefix tolerance for family-level codec measurements (e.g.
				// WebM VP9 observed as "vp09" vs declared "vp09.00.11.08...").
				mismatch = !strings.HasPrefix(dv, ov) && !strings.HasPrefix(ov, dv)
			}
			if mismatch {
				e.addIssueLocked(model.SevWarn, "codec-mismatch", vs.snap.ID, "latest",
					fmt.Sprintf("%s: manifest declares %s but video bitstream is %s", s.Name, declaredVideo, vt.Codec))
			}
		}
	}
	if decl != "" && at != nil && at.Codec != "" && (s.Kind == "audio" || hasAudioDeclared(decl)) {
		for _, tok := range strings.Split(decl, ",") {
			tok = strings.TrimSpace(tok)
			l := strings.ToLower(tok)
			if strings.HasPrefix(l, "mp4a") || strings.HasPrefix(l, "ac-3") || strings.HasPrefix(l, "ec-3") || strings.HasPrefix(l, "opus") {
				ov := normalizeCodec(at.Codec)
				dv := normalizeCodec(tok)
				if dv != ov && !strings.HasPrefix(dv, ov) && !strings.HasPrefix(ov, dv) {
					// mp4a.40.2 vs mp4a.40.5 should warn; mp4a.40 vs mp4a.40.2 prefix tolerated.
					e.addIssueLocked(model.SevWarn, "codec-mismatch", vs.snap.ID, "audio",
						fmt.Sprintf("%s: manifest declares %s but audio bitstream is %s", s.Name, tok, at.Codec))
				}
				break
			}
		}
	}
	if vt != nil && s.Declared.Width > 0 && s.Declared.Height > 0 && vt.Width > 0 && vt.Height > 0 {
		// LCEVC SEI carries an enhancement layer that can upscale the base
		// AVC/HEVC layer; the manifest declares the enhanced output resolution.
		// An LCEVC dual-track lvc1/lvc2 sample entry reports its real output
		// dimensions from lvcC, so mismatch validation still applies to it.
		suppressMismatch := (s.LCEVC || res.LCEVC) && vt.Family != "lcevc"
		if !suppressMismatch && (vt.Width != s.Declared.Width || vt.Height != s.Declared.Height) {
			e.addIssueLocked(model.SevWarn, "resolution-mismatch", vs.snap.ID, "latest",
				fmt.Sprintf("%s: manifest declares %dx%d but bitstream is %dx%d", s.Name, s.Declared.Width, s.Declared.Height, vt.Width, vt.Height))
		}
	}
	if vt != nil && s.Declared.FrameRate > 0 && res.FPS > 0 {
		diff := math.Abs(res.FPS-s.Declared.FrameRate) / s.Declared.FrameRate
		if diff > 0.12 {
			e.addIssueLocked(model.SevWarn, "fps-mismatch", vs.snap.ID, "latest",
				fmt.Sprintf("%s: manifest declares %.3f fps but measured %.3f fps", s.Name, s.Declared.FrameRate, res.FPS))
		}
	}
}

func hasAudioDeclared(decl string) bool {
	for _, t := range strings.Split(decl, ",") {
		l := strings.ToLower(strings.TrimSpace(t))
		if strings.HasPrefix(l, "mp4a") || strings.HasPrefix(l, "ac-3") || strings.HasPrefix(l, "ec-3") || strings.HasPrefix(l, "opus") {
			return true
		}
	}
	return false
}

func (e *Engine) checkContinuityLocked(vs *variantState, res *model.SegmentResult) {
	pt := tlPoint{order: res.Order, start: res.TimelineStart, end: res.TimelineEnd, seq: res.Sequence, live: res.Live, valid: true}
	// Avoid duplicates for the same order (e.g. should not happen due to dedupe).
	for i, old := range vs.timeline {
		if old.order == pt.order {
			vs.timeline[i] = pt
			e.checkNeighborLocked(vs, i)
			return
		}
	}
	idx := sort.Search(len(vs.timeline), func(i int) bool { return vs.timeline[i].order >= pt.order })
	vs.timeline = append(vs.timeline, tlPoint{})
	copy(vs.timeline[idx+1:], vs.timeline[idx:])
	vs.timeline[idx] = pt
	if len(vs.timeline) > 400 {
		vs.timeline = append([]tlPoint(nil), vs.timeline[len(vs.timeline)-400:]...)
	}
	e.checkNeighborLocked(vs, idx)
}

func (e *Engine) checkNeighborLocked(vs *variantState, idx int) {
	if idx < 0 || idx >= len(vs.timeline) {
		return
	}
	cur := vs.timeline[idx]
	check := func(prev, next tlPoint) {
		// Only check directly consecutive segments. Sampled VOD windows leave
		// unscheduled segments in between, which are not continuity errors.
		// Live segment orders can be time-based (SegmentTimeline) or sequence-based.
		if !prev.live && !next.live && next.order-prev.order > 1.5 {
			return
		}
		gap := next.start - prev.end
		// 33-bit 90kHz wrap (26.5h) appears as a -95443.7s jump; ignore.
		if gap < -30000 && gap > -100000 {
			return
		}
		if math.Abs(gap) < 0.30 {
			return
		}
		if math.Abs(gap) > 60 {
			return // large hole likely from sampling window / skipped history
		}
		// Suppress false gaps while intermediate scheduled segments are still
		// in flight (results complete out of order under concurrency).
		for o := range vs.scheduledOrders {
			if o > prev.order+1e-6 && o < next.order-1e-6 {
				return
			}
		}
		key := fmt.Sprintf("%.3f-%.3f", prev.order, next.order)
		kind := "timeline-gap"
		word := "gap"
		if gap < 0 {
			kind = "timeline-overlap"
			word = "overlap"
			gap = -gap
		}
		e.addIssueLocked(model.SevWarn, kind, vs.snap.ID, key,
			fmt.Sprintf("%s: %.3fs %s between #%d and #%d", vs.snap.Name, gap, word, prev.seq, next.seq))
	}
	if idx > 0 {
		check(vs.timeline[idx-1], cur)
	}
	if idx+1 < len(vs.timeline) {
		check(cur, vs.timeline[idx+1])
	}
}

// Snapshot -------------------------------------------------------------------------

// Snapshot returns a consistent view of the engine state for rendering/export.
func (e *Engine) Snapshot() model.Snapshot {
	e.mu.RLock()
	defer e.mu.RUnlock()
	now := time.Now()
	snap := model.Snapshot{
		Version: e.version, Now: now, StartedAt: e.startedAt,
		ElapsedMs: float64(now.Sub(e.startedAt).Microseconds()) / 1000.0,
		Status:    e.status, Error: e.errStr, Head: e.head, Stats: e.st.Stats, Health: e.health,
		Features: append([]model.Feature(nil), e.features...),
		Options:  model.OptionsView{Segments: e.cfg.Segments, Concurrency: e.cfg.Concurrency, DurationSec: e.cfg.Duration.Seconds(), Prefetch: e.cfg.PrefetchHints, MaxBytes: e.cfg.MaxSegmentBytes, Insecure: e.cfg.Insecure},
	}
	snap.Stats.ActiveTasks = len(e.active)
	if snap.Stats.Bytes > 0 && snap.ElapsedMs > 50 {
		avg := float64(snap.Stats.Bytes) / (snap.ElapsedMs / 1000.0)
		if snap.Stats.AvgSpeedBps == 0 {
			snap.Stats.AvgSpeedBps = avg
		}
		if snap.Stats.SpeedBps == 0 && snap.Status == "complete" {
			snap.Stats.SpeedBps = 0
		}
	}
	if snap.Stats.AvgSpeedBps > snap.Stats.PeakSpeedBps {
		snap.Stats.PeakSpeedBps = snap.Stats.AvgSpeedBps
	}
	if e.protocol == "hls" {
		snap.Head.Protocol = e.head.Protocol
	}
	// Variants.
	snap.Variants = make([]model.VariantSnapshot, 0, len(e.variantOrder))
	codecs := model.CodecSummary{}
	seenV, seenA, seenC, seenR, seenF := map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]bool{}
	addU := func(m map[string]bool, dst *[]string, v string) {
		if v != "" && !m[v] {
			m[v] = true
			*dst = append(*dst, v)
		}
	}
	for _, id := range e.variantOrder {
		vs := e.variants[id]
		cp := vs.snap
		cp.Playlist = vs.ps
		cp.BpsHistory = nil
		// History for per-variant chart from series is global; per-variant rate is smoothed.
		snap.Variants = append(snap.Variants, cp)
		addU(seenV, &codecs.Video, cp.VideoCodec)
		addU(seenA, &codecs.Audio, cp.AudioCodec)
		addU(seenC, &codecs.Containers, cp.Container)
		if cp.Width > 0 && cp.Height > 0 {
			addU(seenR, &codecs.Resolutions, fmt.Sprintf("%dx%d", cp.Width, cp.Height))
		}
		if cp.FPS > 0 {
			addU(seenF, &codecs.FPS, fmt.Sprintf("%.2f", cp.FPS))
		}
	}
	if e.protocol == "hls" {
		// include protocol label in formats
		codecs.Formats = append(codecs.Formats, e.head.Protocol)
	} else {
		codecs.Formats = append(codecs.Formats, e.head.Protocol)
	}
	snap.Codecs = codecs
	// Segments newest first by start time (bounded copy).
	segs := make([]*model.SegmentResult, len(e.results))
	copy(segs, e.results)
	sort.SliceStable(segs, func(i, j int) bool {
		if segs[i].StartedAt.Equal(segs[j].StartedAt) {
			return segs[i].ID > segs[j].ID
		}
		return segs[i].StartedAt.After(segs[j].StartedAt)
	})
	snap.Segments = make([]model.SegmentResult, len(segs))
	for i, r := range segs {
		snap.Segments[i] = *r
	}
	// Active downloads, newest started first.
	for _, a := range e.active {
		dl := a.dl
		dl.ElapsedMs = float64(now.Sub(dl.StartedAt).Microseconds()) / 1000.0
		if dl.Bytes > 0 && dl.ElapsedMs > 0 {
			el := dl.ElapsedMs / 1000.0
			if dl.TTFBMs > 0 && dl.ElapsedMs > dl.TTFBMs {
				el = (dl.ElapsedMs - dl.TTFBMs) / 1000.0
			}
			if el > 0 {
				dl.SpeedBps = float64(dl.Bytes) / el
			}
		}
		dl.ChunkEvents = append([]model.ChunkEvent(nil), a.dl.ChunkEvents...)
		snap.Active = append(snap.Active, dl)
	}
	sort.Slice(snap.Active, func(i, j int) bool { return snap.Active[i].StartedAt.After(snap.Active[j].StartedAt) })
	snap.Issues = append([]model.Issue(nil), e.issues...)
	snap.Series = append([]model.TimePoint(nil), e.series...)
	// Manifests.
	snap.Manifests = make([]*model.ManifestInfo, 0, len(e.manifestOrder))
	for _, id := range e.manifestOrder {
		if m := e.manifests[id]; m != nil {
			snap.Manifests = append(snap.Manifests, m)
		}
	}
	snap.ABR = analyzeABR(snap)
	snap.Features = abrFeature(snap.Features, snap.ABR)
	snap.Conformance = analyzeConformance(snap)
	if len(e.previews) > 0 {
		snap.Previews = append([]model.PreviewFrame(nil), e.previews...)
		tiled, textFrames := 0, 0
		for _, p := range snap.Previews {
			if p.TileCols > 1 && p.TileRows > 1 {
				tiled++
			}
			if p.Kind == "text" {
				textFrames++
			}
		}
		imgFrames := len(snap.Previews) - textFrames
		det := fmt.Sprintf("%d image frame(s)", imgFrames)
		if tiled > 0 {
			det += fmt.Sprintf(" · %d tiled thumbnail sprite(s)", tiled)
		}
		if textFrames > 0 {
			det += fmt.Sprintf(" · %d subtitle cue(s)", textFrames)
		}
		snap.Features = previewFeature(snap.Features, det)
	}
	return snap
}

func previewFeature(features []model.Feature, detail string) []model.Feature {
	feat := model.Feature{Name: "Preview frames", Status: "yes", Detail: detail}
	for i := range features {
		if features[i].Name == "Preview frames" {
			features[i] = feat
			return features
		}
	}
	return append(features, feat)
}

// addPreviewLocked stores bounded image bytes captured from a completed image
// resource. Caller holds e.mu.
func (e *Engine) addPreviewLocked(t *task, res *model.SegmentResult, data []byte) {
	const maxPreviews = 64
	const maxPreviewTotalBytes = 24 << 20
	if len(e.previews) >= maxPreviews || e.previewBytes+int64(len(data)) > maxPreviewTotalBytes {
		return
	}
	id := res.ID
	if id == "" {
		id = t.id
	}
	for _, p := range e.previews {
		if p.ID == id {
			return
		}
	}
	var trk *model.Track
	for i := range res.Tracks {
		tr := &res.Tracks[i]
		if tr.Kind == "image" || strings.HasPrefix(strings.ToLower(tr.Mime), "image/") {
			trk = tr
			break
		}
	}
	frame := model.PreviewFrame{
		ID: id, VariantID: t.variantID, VariantName: t.variantName, Kind: "image",
		URL: res.FinalURL, Sequence: res.Sequence, PartIndex: res.PartIndex,
		Bytes: int64(len(data)), Data: data,
	}
	if frame.URL == "" {
		frame.URL = res.URL
	}
	if trk != nil {
		frame.Mime = trk.Mime
		frame.Width, frame.Height = trk.Width, trk.Height
	}
	if frame.Mime == "" && strings.HasPrefix(strings.ToLower(res.ContentType), "image/") {
		frame.Mime = res.ContentType
	}
	if frame.Mime == "" {
		frame.Mime = sniffPreviewMime(data)
	}
	if frame.Width == 0 || frame.Height == 0 {
		if vs := e.variants[t.variantID]; vs != nil {
			frame.Width, frame.Height = vs.snap.Declared.Width, vs.snap.Declared.Height
			if frame.Mime == "" {
				frame.Mime = vs.snap.Declared.Mime
			}
		}
	}
	if cols, rows, ok := parseTileLayout(t.tile); ok {
		frame.TileCols, frame.TileRows = cols, rows
	}
	e.previews = append(e.previews, frame)
	e.previewBytes += int64(len(data))
}

func sniffPreviewMime(d []byte) string {
	switch {
	case len(d) >= 3 && d[0] == 0xff && d[1] == 0xd8 && d[2] == 0xff:
		return "image/jpeg"
	case len(d) >= 8 && string(d[:8]) == "\x89PNG\r\n\x1a\n":
		return "image/png"
	case len(d) >= 6 && (string(d[:6]) == "GIF87a" || string(d[:6]) == "GIF89a"):
		return "image/gif"
	case len(d) >= 12 && string(d[:4]) == "RIFF" && string(d[8:12]) == "WEBP":
		return "image/webp"
	}
	return ""
}

func parseTileLayout(s string) (cols, rows int, ok bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	parts := strings.Split(s, "x")
	if len(parts) != 2 {
		return 0, 0, false
	}
	c, err1 := strconv.Atoi(strings.TrimSpace(parts[0]))
	r, err2 := strconv.Atoi(strings.TrimSpace(parts[1]))
	if err1 != nil || err2 != nil || c < 1 || r < 1 || c > 64 || r > 64 {
		return 0, 0, false
	}
	return c, r, true
}

// round helpers.
func round1(v float64) float64 { return math.Round(v*10) / 10 }
func round2(v float64) float64 { return math.Round(v*100) / 100 }

// FormatBytes formats a byte count in human units.
func FormatBytes(b int64) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := int64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(b)/float64(div), "KMGTPE"[exp])
}

// FormatBps formats bytes/sec.
func FormatBps(bps float64) string { return FormatBytes(int64(bps)) + "/s" }

// HeaderTitle is a helper for JSONL logs (unused in UI).
