// Package netx contains the high-performance HTTP fetcher used by LiveProbe.
package netx

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Config configures the Fetcher.
type Config struct {
	Concurrency      int
	Insecure         bool
	Headers          []string
	UserAgent        string
	MaxManifestBytes int64
	ReadBufferSize   int
}

// Fetcher is a thin, optimised HTTP client wrapper.
type Fetcher struct {
	client           *http.Client
	headers          http.Header
	maxManifestBytes int64
	bufPool          sync.Pool
}

// New creates a Fetcher with a tuned transport.
func New(cfg Config) *Fetcher {
	conc := cfg.Concurrency
	if conc < 4 {
		conc = 4
	}
	perHost := conc
	if perHost < 16 {
		perHost = 16
	}
	if perHost > 128 {
		perHost = 128
	}
	maxIdle := conc * 2
	if maxIdle < 64 {
		maxIdle = 64
	}
	if maxIdle > 512 {
		maxIdle = 512
	}
	tr := &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   10 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          maxIdle,
		MaxIdleConnsPerHost:   perHost,
		MaxConnsPerHost:       0,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		ResponseHeaderTimeout: 0,
		ReadBufferSize:        64 * 1024,
		WriteBufferSize:       32 * 1024,
		DisableCompression:    true,
		TLSNextProto:          nil,
	}
	if cfg.Insecure {
		tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
	}
	ua := cfg.UserAgent
	if ua == "" {
		ua = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0 Safari/537.36 LiveProbe/1.0"
	}
	h := http.Header{}
	h.Set("User-Agent", ua)
	h.Set("Accept", "*/*")
	h.Set("Accept-Encoding", "identity")
	for _, kv := range cfg.Headers {
		if k, v, ok := strings.Cut(kv, ":"); ok {
			h.Add(strings.TrimSpace(k), strings.TrimSpace(v))
		}
	}
	rs := cfg.ReadBufferSize
	if rs <= 0 {
		rs = 32 * 1024
	}
	maxM := cfg.MaxManifestBytes
	if maxM <= 0 {
		maxM = 16 << 20
	}
	f := &Fetcher{
		client:           &http.Client{Transport: tr},
		headers:          h,
		maxManifestBytes: maxM,
	}
	f.bufPool.New = func() any { b := make([]byte, rs); return &b }
	return f
}

// Header returns a copy of the default request headers.
func (f *Fetcher) Header() http.Header { return f.headers.Clone() }

// Meta describes a completed or in-flight HTTP response.
type Meta struct {
	Status           int
	Header           http.Header
	ContentType      string
	ContentLength    int64
	TransferEncoding string
	ContentEncoding  string
	AcceptRanges     string
	Server           string
	CacheStatus      string
	ETag             string
	LastModified     string
	Date             string
	FinalURL         string
	HeadersAt        time.Time
	FirstByteAt      time.Time
	CompletedAt      time.Time
	Bytes            int64
	ReadOps          int
	Streaming        bool
	TTFB             time.Duration
	Duration         time.Duration
	FromCache        bool
	NotModified      bool
}

// HTTPError is returned for non-2xx responses.
type HTTPError struct {
	Status int
	URL    string
	Body   string
}

func (e *HTTPError) Error() string {
	if e.Body != "" {
		return fmt.Sprintf("HTTP %d: %s", e.Status, e.Body)
	}
	return fmt.Sprintf("HTTP %d", e.Status)
}

// IsContextErr reports whether err is a context cancellation/deadline error.
func IsContextErr(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

func headerSummary(h http.Header) (cache string, fromCache bool) {
	for _, k := range []string{"X-Cache", "X-Cache-Status", "CF-Cache-Status", "X-Proxy-Cache", "X-Akamai-Cache"} {
		if v := h.Get(k); v != "" {
			cache = v
			break
		}
	}
	if strings.Contains(strings.ToLower(h.Get("X-Cache")), "hit") || strings.EqualFold(h.Get("CF-Cache-Status"), "HIT") {
		fromCache = true
	}
	return
}

func metaFromResponse(resp *http.Response, reqRange string) *Meta {
	h := resp.Header
	cache, fromCache := headerSummary(h)
	te := strings.Join(resp.TransferEncoding, ",")
	m := &Meta{
		Status: resp.StatusCode, Header: h.Clone(), ContentType: h.Get("Content-Type"),
		ContentLength: resp.ContentLength, TransferEncoding: te, ContentEncoding: h.Get("Content-Encoding"),
		AcceptRanges: h.Get("Accept-Ranges"), Server: h.Get("Server"), CacheStatus: cache,
		ETag: h.Get("ETag"), LastModified: h.Get("Last-Modified"), Date: h.Get("Date"),
		FinalURL: resp.Request.URL.String(), HeadersAt: time.Now(), FromCache: fromCache,
	}
	if resp.Request.URL.String() != "" {
		// Detect streaming/chunked transfer.
		m.Streaming = len(resp.TransferEncoding) > 0 || resp.ContentLength < 0
		if reqRange != "" && !strings.Contains(reqRange, "-") {
			m.Streaming = true
		}
		if isOpenRange(reqRange) {
			m.Streaming = true
		}
	}
	return m
}

func isOpenRange(r string) bool {
	if !strings.HasPrefix(r, "bytes=") {
		return false
	}
	spec := strings.TrimPrefix(r, "bytes=")
	// closed ranges look like "N-M"; open-ended ranges end with '-'.
	return !strings.Contains(spec, "-") || strings.HasSuffix(spec, "-")
}

// ManifestResponse is the result of FetchManifest.
type ManifestResponse struct {
	Body        []byte
	Meta        *Meta
	NotModified bool
	ErrorBody   string
}

// FetchManifest downloads a playlist/manifest with size and time limits.
func (f *Fetcher) FetchManifest(ctx context.Context, rawURL, rangeHeader string, extra http.Header) (*ManifestResponse, error) {
	reqCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header = f.headers.Clone()
	for k, vv := range extra {
		for _, v := range vv {
			req.Header.Set(k, v)
		}
	}
	if rangeHeader != "" {
		req.Header.Set("Range", rangeHeader)
	}
	start := time.Now()
	resp, err := f.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	m := metaFromResponse(resp, rangeHeader)
	m.HeadersAt = time.Now()
	if resp.StatusCode == http.StatusNotModified {
		m.NotModified = true
		m.CompletedAt = time.Now()
		m.Duration = m.CompletedAt.Sub(start)
		m.TTFB = m.HeadersAt.Sub(start)
		return &ManifestResponse{Meta: m, NotModified: true}, nil
	}
	limited := io.LimitReader(resp.Body, f.maxManifestBytes+1)
	body, readErr := io.ReadAll(limited)
	now := time.Now()
	m.CompletedAt = now
	m.Duration = now.Sub(start)
	m.TTFB = m.HeadersAt.Sub(start)
	m.Bytes = int64(len(body))
	if len(body) > 0 && m.FirstByteAt.IsZero() {
		m.FirstByteAt = m.HeadersAt
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		he := &HTTPError{Status: resp.StatusCode, URL: m.FinalURL, Body: snippet(body, 300)}
		return &ManifestResponse{Meta: m, ErrorBody: he.Body}, he
	}
	if readErr != nil {
		return &ManifestResponse{Meta: m}, readErr
	}
	if int64(len(body)) > f.maxManifestBytes {
		return &ManifestResponse{Meta: m}, fmt.Errorf("manifest exceeds %d bytes", f.maxManifestBytes)
	}
	return &ManifestResponse{Body: body, Meta: m}, nil
}

func snippet(b []byte, n int) string {
	s := strings.TrimSpace(string(b))
	s = strings.ReplaceAll(s, "\n", " ")
	if len(s) > n {
		s = s[:n] + "..."
	}
	return s
}

// StreamRequest describes a media download.
type StreamRequest struct {
	URL     string
	Range   string
	Headers http.Header
}

// StreamHooks receives streaming callbacks. OnData's slice is only valid for
// the duration of the call.
type StreamHooks struct {
	OnHeaders func(meta *Meta)
	OnData    func(chunk []byte, offset int64)
}

// Stream downloads a resource, invoking hooks as bytes arrive. It returns the
// response metadata and any error. For non-2xx responses meta.Status is set.
// PostJSON performs a POST request with a JSON payload and returns the body
// and HTTP status, bounded by the manifest/control message size limit.
func (f *Fetcher) PostJSON(ctx context.Context, rawURL string, payload []byte, extra http.Header) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, rawURL, bytes.NewReader(payload))
	if err != nil {
		return nil, 0, err
	}
	req.Header = f.headers.Clone()
	req.Header.Set("Content-Type", "application/json")
	for k, vals := range extra {
		for _, v := range vals {
			req.Header.Add(k, v)
		}
	}
	resp, err := f.client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	limit := f.maxManifestBytes
	if limit <= 0 {
		limit = 8 << 20
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, resp.StatusCode, err
	}
	if int64(len(body)) > limit {
		return nil, resp.StatusCode, fmt.Errorf("response exceeds %d bytes", limit)
	}
	if resp.StatusCode >= 400 {
		return body, resp.StatusCode, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return body, resp.StatusCode, nil
}

func (f *Fetcher) Stream(ctx context.Context, req StreamRequest, hooks StreamHooks) (*Meta, error) {
	reqCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	hreq, err := http.NewRequestWithContext(reqCtx, http.MethodGet, req.URL, nil)
	if err != nil {
		return nil, err
	}
	hreq.Header = f.headers.Clone()
	for k, vv := range req.Headers {
		for _, v := range vv {
			hreq.Header.Set(k, v)
		}
	}
	if req.Range != "" {
		hreq.Header.Set("Range", req.Range)
	}
	start := time.Now()
	resp, err := f.client.Do(hreq)
	if err != nil {
		return &Meta{}, err
	}
	defer resp.Body.Close()
	m := metaFromResponse(resp, req.Range)
	m.HeadersAt = time.Now()
	m.TTFB = m.HeadersAt.Sub(start)
	if hooks.OnHeaders != nil {
		hooks.OnHeaders(m)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		m.CompletedAt = time.Now()
		m.Duration = m.CompletedAt.Sub(start)
		m.Bytes = int64(len(errBody))
		return m, &HTTPError{Status: resp.StatusCode, URL: m.FinalURL, Body: snippet(errBody, 200)}
	}
	bufp := f.bufPool.Get().(*[]byte)
	buf := *bufp
	defer f.bufPool.Put(bufp)
	var offset int64
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			now := time.Now()
			if m.FirstByteAt.IsZero() {
				m.FirstByteAt = now
				m.TTFB = now.Sub(start)
			}
			m.Bytes += int64(n)
			m.ReadOps++
			if hooks.OnData != nil {
				hooks.OnData(buf[:n], offset)
			}
			offset += int64(n)
		}
		if rerr != nil {
			m.CompletedAt = time.Now()
			m.Duration = m.CompletedAt.Sub(start)
			if errors.Is(rerr, io.EOF) {
				return m, nil
			}
			if m.FirstByteAt.IsZero() {
				m.FirstByteAt = m.CompletedAt
				m.TTFB = m.CompletedAt.Sub(start)
			}
			return m, rerr
		}
	}
}
