package engine

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"liveprobe/internal/media"
	"liveprobe/internal/model"
	"liveprobe/internal/netx"
)

// encSpec describes HLS segment encryption for a task.
type encSpec struct {
	Method      string
	KeyURI      string
	Key         []byte
	IV          []byte // 16 bytes for AES-CBC/CTR
	SampleLevel bool   // SAMPLE-AES: decryption happens at sample level (fMP4/CENC)
	Unsupported bool
	Err         string
}

// task is a unit of download work.
type task struct {
	id                  string
	variantID           string
	variantName         string
	kind                string // init, segment, part, prefetch, index
	seq                 int64
	partIndex           int
	order               float64
	url                 string
	rangeHdr            string
	declaredDur         float64
	declaredBitrateKbps int
	discontinuity       bool
	pdt                 time.Time
	live                bool
	isHint              bool
	independentPart     bool
	iframe              bool
	hint                string
	init                *media.InitData
	enc                 *encSpec
	latencyMs           float64
	holdBack            float64 // HLS hold-back seconds for live latency estimate
	headerEnc           string  // encryption method declared even if unsupported
	preview             bool    // resource is an image/thumbnail candidate for preview
	previewText         bool    // resource is a subtitle/text candidate for preview
	tile                string  // optional COLSxROWS thumbnail tile layout
}

type taskResult struct {
	res       *model.SegmentResult
	initData  *media.InitData
	imageData []byte
	textData  []byte
}

func (e *Engine) beginActive(t *task, now time.Time) {
	e.mu.Lock()
	vs := e.variants[t.variantID]
	if vs != nil {
		vs.snap.Active++
		vs.snap.LastUpdate = now
	}
	e.active[t.id] = &activeState{
		dl: model.ActiveDownload{
			ID: t.id, VariantID: t.variantID, VariantName: t.variantName, Kind: t.kind,
			Sequence: t.seq, PartIndex: t.partIndex, URL: t.url, Range: t.rangeHdr,
			StartedAt: now, Status: "connecting",
		},
		lastUpdate: now,
	}
	e.version++
	e.mu.Unlock()
}

func (e *Engine) updateActive(t *task, fn func(dl *model.ActiveDownload), force bool) {
	now := time.Now()
	e.mu.Lock()
	a := e.active[t.id]
	if a != nil && (force || now.Sub(a.lastUpdate) >= 80*time.Millisecond) {
		fn(&a.dl)
		a.lastUpdate = now
	}
	e.mu.Unlock()
}

func newTask(kind, vid, vname string, seq int64, partIndex int, order float64, url string) *task {
	return &task{kind: kind, variantID: vid, variantName: vname, seq: seq, partIndex: partIndex, order: order, url: url}
}

// schedule enqueues a task unless the same variant+URL+range was already scheduled.
// The kind is intentionally not part of the key so a prefetch/preload-hint item
// and the later playlist entry for the same resource dedupe to one download.
func (e *Engine) schedule(t *task) bool {
	key := t.variantID + "|" + t.url + "|" + t.rangeHdr
	e.mu.Lock()
	if _, ok := e.dedupe[key]; ok {
		e.mu.Unlock()
		return false
	}
	if e.ctx.Err() != nil {
		e.mu.Unlock()
		return false
	}
	e.dedupe[key] = struct{}{}
	vs := e.variants[t.variantID]
	if vs != nil {
		vs.snap.Scheduled++
		vs.snap.Discovered++
		if t.kind == model.KindSegment || t.kind == model.KindPrefetch {
			vs.scheduledOrders[t.order] = struct{}{}
		}
	}
	e.stats().Scheduled++
	e.version++
	e.mu.Unlock()
	select {
	case e.tasks <- t:
		return true
	case <-e.ctx.Done():
		return false
	}
}

func (e *Engine) alreadyScheduled(t *task) bool {
	key := t.variantID + "|" + t.url + "|" + t.rangeHdr
	e.mu.RLock()
	_, ok := e.dedupe[key]
	e.mu.RUnlock()
	return ok
}

// runTaskSync executes a task immediately in the calling goroutine (used for
// variant initialisation sections so media tasks can rely on them).
func (e *Engine) runTaskSync(ctx context.Context, t *task) *taskResult {
	// Register as scheduled/deduped like schedule().
	key := t.variantID + "|" + t.url + "|" + t.rangeHdr
	e.mu.Lock()
	if _, ok := e.dedupe[key]; ok {
		e.mu.Unlock()
		return nil
	}
	e.dedupe[key] = struct{}{}
	if vs := e.variants[t.variantID]; vs != nil {
		vs.snap.Scheduled++
		vs.snap.Discovered++
		if t.kind == model.KindSegment || t.kind == model.KindPrefetch {
			vs.scheduledOrders[t.order] = struct{}{}
		}
	}
	e.stats().Scheduled++
	e.version++
	e.mu.Unlock()
	tr := e.executeTask(ctx, t)
	e.finishTask(t, tr)
	return tr
}

func (e *Engine) executeTask(parent context.Context, t *task) *taskResult {
	started := time.Now()
	res := &model.SegmentResult{
		ID: t.id, VariantID: t.variantID, VariantName: t.variantName, Kind: t.kind,
		Sequence: t.seq, PartIndex: t.partIndex, Order: t.order, URL: t.url, Range: t.rangeHdr,
		DeclaredDuration: t.declaredDur, Discontinuity: t.discontinuity, ProgramDateTime: t.pdt,
		IsHint: t.isHint, Live: t.live, StartedAt: started, Status: model.StatusActive,
	}
	if t.headerEnc != "" {
		res.Encryption = t.headerEnc
	}
	if t.enc != nil {
		if res.Encryption == "" {
			res.Encryption = t.enc.Method
		}
		res.KeyURI = t.enc.KeyURI
	}
	tr := &taskResult{res: res}
	if t.enc != nil && t.enc.Err != "" {
		res.Status = model.StatusError
		res.Error = "encryption: " + t.enc.Err
		res.CompletedAt = time.Now()
		res.DurationMs = float64(time.Since(started).Microseconds()) / 1000.0
		return tr
	}
	e.beginActive(t, started)
	// Active is normally removed by finishTask; sync callers also use finishTask.
	ctx, cancel := context.WithTimeout(parent, e.cfg.RequestTimeout)
	defer cancel()
	reqCtx, abort := context.WithCancel(ctx)
	defer abort()

	hint := t.hint
	if t.iframe && (hint == "" || strings.HasPrefix(hint, "ts")) {
		hint = "ts-iframe"
	}
	initData := t.init
	if t.enc != nil && t.enc.SampleLevel && len(t.enc.Key) >= 16 && t.kind != model.KindInit {
		if initData != nil && initData.MP4 != nil {
			initData = attachHLSInitKeys(initData, t.enc.Key)
		} else if strings.EqualFold(t.enc.Method, "SAMPLE-AES") && len(t.enc.IV) >= 16 {
			cp := media.InitData{}
			if initData != nil {
				cp = *initData
			}
			cp.SampleAESKey = append([]byte(nil), t.enc.Key[:16]...)
			cp.SampleAESIV = append([]byte(nil), t.enc.IV[:16]...)
			initData = &cp
		}
	}
	inc := media.NewIncremental(initData, hint)
	isInit := t.kind == model.KindInit
	var rawInit []byte
	var dec *streamDecryptor
	var decErr error
	if !isInit && t.enc != nil && !t.enc.Unsupported && !t.enc.SampleLevel && t.enc.Method != "" && t.enc.Method != "NONE" {
		dec, decErr = newStreamDecryptor(t.enc, inc)
		if decErr != nil {
			res.Warnings = append(res.Warnings, "decrypt setup failed: "+decErr.Error())
		}
	}
	if t.enc != nil && t.enc.Unsupported {
		res.Notes = append(res.Notes, t.enc.Method+" encryption not decrypted; container/sample metadata only")
	} else if t.enc != nil && t.enc.SampleLevel && !isInit && (t.init == nil || t.init.MP4 == nil) {
		if strings.EqualFold(t.enc.Method, "SAMPLE-AES") {
			if len(t.enc.Key) < 16 || len(t.enc.IV) < 16 {
				res.Notes = append(res.Notes, t.enc.Method+" sample-level decryption skipped (key/IV unavailable for MPEG-TS)")
			}
		} else {
			res.Notes = append(res.Notes, t.enc.Method+" sample-level decryption requires fMP4/CENC init")
		}
	}

	captureImage := t.preview || isImageHint(hint)
	captureText := t.previewText || isSubtitleURL(t.url)
	const maxPreviewResourceBytes = 4 << 20
	const maxPreviewTextBytes = 256 << 10
	var rawImage []byte
	var rawText []byte
	var (
		events       []model.ChunkEvent
		lastEvtAt    time.Duration
		lastEvtCum   int64
		cumulative   int64
		lastActiveAt = started
		abortErr     error
		meta         *netx.Meta
	)
	setHeaders := func(m *netx.Meta) {
		res.HTTPStatus = m.Status
		res.ContentType = m.ContentType
		res.ContentLength = m.ContentLength
		res.TransferEncoding = m.TransferEncoding
		res.AcceptRanges = m.AcceptRanges
		res.Server = m.Server
		res.CacheStatus = m.CacheStatus
		res.ContentEncoding = m.ContentEncoding
		res.FinalURL = m.FinalURL
		res.Streaming = m.Streaming
		res.WireKnown = m.ContentLength >= 0
	}
	addEvent := func(force bool) {
		el := time.Since(started)
		if !force && len(events) > 0 && el-lastEvtAt < 40*time.Millisecond && cumulative-lastEvtCum < 256*1024 {
			return
		}
		if !force && len(events) == 0 && el < 20*time.Millisecond && cumulative < 128*1024 {
			return
		}
		p := inc.Progress()
		ev := model.ChunkEvent{
			AtMs: el.Milliseconds(), Bytes: int(cumulative - lastEvtCum), Cumulative: cumulative,
			Samples: p.Samples, Keyframes: p.Keyframes, BFrames: p.BFrames,
		}
		if len(events) >= 160 {
			compactEvents(events)
			events = events[:len(events)/2]
		}
		events = append(events, ev)
		lastEvtAt = el
		lastEvtCum = cumulative
	}
	hooks := netx.StreamHooks{
		OnHeaders: func(m *netx.Meta) {
			meta = m
			setHeaders(m)
			if isSubtitleContentType(m.ContentType) {
				captureText = true
			}
			e.updateActive(t, func(dl *model.ActiveDownload) {
				dl.Status = "downloading"
				dl.HeadersAt = true
				dl.TTFBMs = float64(m.TTFB.Microseconds()) / 1000.0
				dl.Streaming = m.Streaming
			}, true)
		},
		OnData: func(chunk []byte, offset int64) {
			n := len(chunk)
			e.wireBytes.Add(int64(n))
			cumulative += int64(n)
			if int64(n) > e.cfg.MaxSegmentBytes || cumulative > e.cfg.MaxSegmentBytes {
				if abortErr == nil {
					abortErr = fmt.Errorf("segment exceeds max size %d bytes", e.cfg.MaxSegmentBytes)
					abort()
				}
				return
			}
			if captureImage && len(rawImage) < maxPreviewResourceBytes {
				need := maxPreviewResourceBytes - len(rawImage)
				if need > len(chunk) {
					need = len(chunk)
				}
				rawImage = append(rawImage, chunk[:need]...)
			}
			if captureText && len(rawText) < maxPreviewTextBytes {
				need := maxPreviewTextBytes - len(rawText)
				if need > len(chunk) {
					need = len(chunk)
				}
				rawText = append(rawText, chunk[:need]...)
			}
			if isInit {
				if len(rawInit) < 32<<20 {
					rawInit = append(rawInit, chunk...)
				}
			} else if dec != nil {
				if decErr == nil {
					if err := dec.Write(chunk); err != nil {
						decErr = err
					}
				}
			} else if decErr == nil {
				inc.Feed(chunk)
			}
			addEvent(false)
			now := time.Now()
			if now.Sub(lastActiveAt) >= 90*time.Millisecond {
				lastActiveAt = now
				p := inc.Progress()
				evCopy := append([]model.ChunkEvent(nil), events...)
				e.updateActive(t, func(dl *model.ActiveDownload) {
					dl.Bytes = cumulative
					dl.Samples = p.Samples
					dl.Keyframes = p.Keyframes
					dl.BFrames = p.BFrames
					dl.ChunkEvents = evCopy
					dl.Streaming = meta != nil && meta.Streaming
					if meta != nil && !meta.FirstByteAt.IsZero() {
						dl.TTFBMs = float64(meta.TTFB.Microseconds()) / 1000.0
					}
				}, true)
			}
		},
	}

	var extra http.Header
	if t.rangeHdr != "" {
		// Range passed via StreamRequest field below.
	}
	if t.enc != nil && t.enc.Err == "" && !t.enc.Unsupported {
		res.Encryption = t.enc.Method
	}
	m, streamErr := e.fetcher.Stream(reqCtx, netx.StreamRequest{URL: t.url, Range: t.rangeHdr, Headers: extra}, hooks)
	if m != nil {
		meta = m
		setHeaders(m)
	}
	completed := time.Now()
	res.CompletedAt = completed
	res.DurationMs = float64(completed.Sub(started).Microseconds()) / 1000.0

	// Handle request errors.
	if abortErr != nil {
		res.Status = model.StatusError
		res.Valid = false
		res.Error = abortErr.Error()
		return tr
	}
	if streamErr != nil {
		var he *netx.HTTPError
		if errors.As(streamErr, &he) {
			res.HTTPStatus = he.Status
			res.Error = fmt.Sprintf("HTTP %d", he.Status)
			if he.Body != "" {
				res.Error += ": " + firstNBytes(he.Body, 80)
			}
		} else if parent.Err() != nil && (errors.Is(streamErr, context.Canceled) || errors.Is(streamErr, context.DeadlineExceeded)) {
			res.Status = "canceled"
			res.Error = "canceled"
			return tr
		} else if errors.Is(streamErr, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			res.Error = fmt.Sprintf("timeout after %s", e.cfg.RequestTimeout)
		} else if errors.Is(streamErr, context.Canceled) {
			res.Error = "request canceled"
		} else {
			res.Error = cleanNetErr(streamErr)
		}
		res.Status = model.StatusError
		res.Valid = false
		res.Warnings = append(res.Warnings, res.Error)
		if meta != nil {
			fillTiming(res, meta)
		}
		addEvent(true)
		res.ChunkEvents = events
		return tr
	}
	// Successful HTTP.
	if meta != nil {
		fillTiming(res, meta)
	}
	if cumulative == 0 && meta != nil {
		cumulative = meta.Bytes
	}
	addEvent(true)
	res.ChunkEvents = events

	if isInit {
		plain := rawInit
		if t.enc != nil && !t.enc.Unsupported && !t.enc.SampleLevel && t.enc.Method != "" && t.enc.Method != "NONE" {
			var derr error
			plain, derr = decryptBytes(t.enc, rawInit)
			if derr != nil {
				decErr = derr
			}
		}
		if decErr == nil {
			inc.Feed(plain)
			if id := media.ParseInitFile(plain); id != nil {
				tr.initData = id
			}
		}
		inc.Finish(res)
		if decErr != nil {
			res.Valid = false
			res.Warnings = append(res.Warnings, "decryption failed: "+decErr.Error())
		}
		if res.Valid && tr.initData == nil {
			res.Valid = false
			res.Warnings = append(res.Warnings, "init section has no moov box")
		}
		res.Warnings = append(res.Warnings, decWarnings(dec)...)
	} else {
		if dec != nil && decErr == nil {
			if cerr := dec.Close(); cerr != nil {
				decErr = cerr
			}
		}
		inc.Finish(res)
		if dec != nil {
			res.Warnings = append(res.Warnings, decWarnings(dec)...)
		}
		if decErr != nil {
			res.Valid = false
			res.Warnings = append(res.Warnings, "AES decrypt failed: "+decErr.Error())
		}
	}
	if res.Valid && res.Error == "" {
		res.Status = model.StatusDone
	} else {
		res.Status = model.StatusError
	}
	if t.live && res.Valid {
		res.LiveLatencyMs = t.latencyMs
		if t.holdBack > 0 && !t.pdt.IsZero() {
			dur := res.DeclaredDuration
			if res.MediaDuration > 0 {
				dur = res.MediaDuration
			}
			end := t.pdt.Add(time.Duration(dur * float64(time.Second)))
			ageMs := float64(time.Since(end).Microseconds()) / 1000.0
			if ageMs < 0 {
				ageMs = 0
			}
			res.LiveLatencyMs = ageMs + t.holdBack*1000
		}
	}
	if captureImage && res.Valid && len(rawImage) > 0 {
		tr.imageData = rawImage
	}
	if captureText && res.Valid && len(rawText) > 0 {
		tr.textData = rawText
	}
	return tr
}

func isSubtitleURL(u string) bool {
	l := strings.ToLower(u)
	if i := strings.IndexAny(l, "?#"); i >= 0 {
		l = l[:i]
	}
	for _, suf := range []string{".vtt", ".ttml", ".dfxp"} {
		if strings.HasSuffix(l, suf) {
			return true
		}
	}
	return false
}

func isSubtitleContentType(ct string) bool {
	l := strings.ToLower(ct)
	return strings.Contains(l, "text/vtt") || strings.Contains(l, "ttml") || strings.Contains(l, "webvtt")
}

func isImageHint(hint string) bool {
	switch strings.ToLower(hint) {
	case "jpeg", "jpg", "png", "gif", "webp":
		return true
	}
	return false
}

func firstNBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

func cleanNetErr(err error) string {
	s := err.Error()
	// Strip Go's verbose url.Error wrapper prefix while keeping cause.
	if i := strings.Index(s, ": "); i >= 0 {
		// Keep informative part if it's a TLS/DNS error.
	}
	if len(s) > 180 {
		s = s[:180] + "..."
	}
	return s
}

func fillTiming(res *model.SegmentResult, m *netx.Meta) {
	if m == nil {
		return
	}
	res.HTTPStatus = m.Status
	res.ContentType = m.ContentType
	res.ContentLength = m.ContentLength
	res.TransferEncoding = m.TransferEncoding
	res.AcceptRanges = m.AcceptRanges
	res.Server = m.Server
	res.CacheStatus = m.CacheStatus
	res.ContentEncoding = m.ContentEncoding
	res.FinalURL = m.FinalURL
	if !m.FirstByteAt.IsZero() {
		res.FirstByteAt = m.FirstByteAt
	} else if !m.HeadersAt.IsZero() {
		res.FirstByteAt = m.HeadersAt
	}
	res.TTFBMs = float64(m.TTFB.Microseconds()) / 1000.0
	if m.Bytes > 0 {
		res.Bytes = m.Bytes
	}
	res.ReadOps = m.ReadOps
	res.Streaming = m.Streaming
	res.WireKnown = m.ContentLength >= 0
	if res.DurationMs > 0 {
		res.SpeedBps = float64(res.Bytes) / (res.DurationMs / 1000.0)
	} else if m.Duration > 0 {
		res.DurationMs = float64(m.Duration.Microseconds()) / 1000.0
		res.SpeedBps = float64(res.Bytes) / m.Duration.Seconds()
	}
}

func compactEvents(ev []model.ChunkEvent) {
	if len(ev) < 4 {
		return
	}
	// Keep every second event, recompute deltas.
	w := 0
	var prevCum int64
	for i := 0; i < len(ev); i += 2 {
		e := ev[i]
		e.Bytes = int(e.Cumulative - prevCum)
		prevCum = e.Cumulative
		ev[w] = e
		w++
	}
	// merge the discarded tail's cumulative into the last kept event
	last := ev[len(ev)-1]
	if last.Cumulative > prevCum {
		if w > 0 {
			ev[w-1].Bytes += int(last.Cumulative - prevCum)
			ev[w-1].Cumulative = last.Cumulative
		}
	}
}

// Stream decryption ----------------------------------------------------------------

type streamDecryptor struct {
	mode  string // cbc or ctr
	block cipher.Block
	prev  [16]byte
	buf   []byte
	ctr   cipher.Stream
	inc   media.Incremental
}

func newStreamDecryptor(enc *encSpec, inc media.Incremental) (*streamDecryptor, error) {
	if enc == nil {
		return nil, nil
	}
	switch enc.Method {
	case "AES-128", "AES-256", "AES-128-CBC", "AES-256-CBC":
		want := 16
		if strings.Contains(enc.Method, "256") {
			want = 32
		}
		if len(enc.Key) != want {
			return nil, fmt.Errorf("key length %d, want %d", len(enc.Key), want)
		}
		if len(enc.IV) != 16 {
			return nil, fmt.Errorf("IV length %d, want 16", len(enc.IV))
		}
		blk, err := aes.NewCipher(enc.Key)
		if err != nil {
			return nil, err
		}
		d := &streamDecryptor{mode: "cbc", block: blk, inc: inc}
		copy(d.prev[:], enc.IV)
		return d, nil
	case "AES-128-CTR", "AES-256-CTR":
		want := 16
		if strings.Contains(enc.Method, "256") {
			want = 32
		}
		if len(enc.Key) != want {
			return nil, fmt.Errorf("key length %d, want %d", len(enc.Key), want)
		}
		if len(enc.IV) != 16 {
			return nil, fmt.Errorf("IV length %d, want 16", len(enc.IV))
		}
		blk, err := aes.NewCipher(enc.Key)
		if err != nil {
			return nil, err
		}
		return &streamDecryptor{mode: "ctr", block: blk, inc: inc, ctr: cipher.NewCTR(blk, enc.IV)}, nil
	}
	return nil, fmt.Errorf("unsupported method %s", enc.Method)
}

func (d *streamDecryptor) Write(p []byte) error {
	if d.mode == "ctr" {
		out := make([]byte, len(p))
		d.ctr.XORKeyStream(out, p)
		d.inc.Feed(out)
		return nil
	}
	d.buf = append(d.buf, p...)
	for {
		nBlocks := len(d.buf) / 16
		if nBlocks == 0 {
			return nil
		}
		if len(d.buf)%16 == 0 {
			if nBlocks <= 1 {
				return nil
			}
			nBlocks--
		}
		var plain []byte
		for i := 0; i < nBlocks; i++ {
			ct := d.buf[i*16 : (i+1)*16]
			var out [16]byte
			d.block.Decrypt(out[:], ct)
			for j := 0; j < 16; j++ {
				out[j] ^= d.prev[j]
			}
			copy(d.prev[:], ct)
			plain = append(plain, out[:]...)
		}
		n := nBlocks * 16
		copy(d.buf, d.buf[n:])
		d.buf = d.buf[:len(d.buf)-n]
		if len(plain) > 0 {
			d.inc.Feed(plain)
		}
	}
}

func (d *streamDecryptor) Close() error {
	if d.mode == "ctr" {
		return nil
	}
	if len(d.buf) != 16 {
		return fmt.Errorf("ciphertext length is not a multiple of 16 (%d trailing bytes)", len(d.buf))
	}
	var out [16]byte
	d.block.Decrypt(out[:], d.buf)
	for j := 0; j < 16; j++ {
		out[j] ^= d.prev[j]
	}
	pad := int(out[15])
	if pad < 1 || pad > 16 {
		return fmt.Errorf("invalid PKCS#7 padding")
	}
	for j := 16 - pad; j < 16; j++ {
		if int(out[j]) != pad {
			return fmt.Errorf("invalid PKCS#7 padding")
		}
	}
	d.inc.Feed(out[:16-pad])
	d.buf = nil
	return nil
}

func decWarnings(d *streamDecryptor) []string { return nil }

func decryptBytes(enc *encSpec, data []byte) ([]byte, error) {
	switch enc.Method {
	case "AES-128", "AES-256", "AES-128-CBC", "AES-256-CBC":
		want := 16
		if strings.Contains(enc.Method, "256") {
			want = 32
		}
		if len(enc.Key) != want || len(enc.IV) != 16 {
			return nil, fmt.Errorf("bad key/IV length")
		}
		blk, err := aes.NewCipher(enc.Key)
		if err != nil {
			return nil, err
		}
		if len(data) == 0 || len(data)%16 != 0 {
			return nil, fmt.Errorf("ciphertext length %d is not a multiple of 16", len(data))
		}
		out := make([]byte, len(data))
		cipher.NewCBCDecrypter(blk, enc.IV).CryptBlocks(out, data)
		pad := int(out[len(out)-1])
		if pad < 1 || pad > 16 {
			return nil, fmt.Errorf("invalid PKCS#7 padding")
		}
		for j := len(out) - pad; j < len(out); j++ {
			if int(out[j]) != pad {
				return nil, fmt.Errorf("invalid PKCS#7 padding")
			}
		}
		return out[:len(out)-pad], nil
	case "AES-128-CTR", "AES-256-CTR":
		want := 16
		if strings.Contains(enc.Method, "256") {
			want = 32
		}
		if len(enc.Key) != want || len(enc.IV) != 16 {
			return nil, fmt.Errorf("bad key/IV length")
		}
		blk, err := aes.NewCipher(enc.Key)
		if err != nil {
			return nil, err
		}
		out := make([]byte, len(data))
		cipher.NewCTR(blk, enc.IV).XORKeyStream(out, data)
		return out, nil
	}
	return data, nil
}
