package engine

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"liveprobe/internal/dash"
	"liveprobe/internal/media"
	"liveprobe/internal/model"
)

// sidxResult is the parsed SegmentBase index information.
type sidxResult struct {
	refs      []dashRef
	info      *media.SidxInfo
	mediaURL  string
	timescale uint32
}

// fetchSidx fetches and parses the sidx referenced by SegmentBase (indexRange)
// or SegmentBase/RepresentationIndex (sourceURL + range). Byte ranges of the
// returned refs are relative to the end of the sidx box / first_offset.
func (ds *dashState) fetchSidx(ctx context.Context, e *Engine, rep dash.Representation, initData *media.InitData) (*sidxResult, error) {
	b := rep.Base
	if b == nil {
		return nil, errors.New("SegmentBase missing")
	}
	idxURL := rep.BaseURL
	rng := ""
	if b.RepIndexRange != "" {
		rng = b.RepIndexRange
		if b.RepIndexURL != "" {
			idxURL = rep.ResolveSegmentURL(b.RepIndexURL)
		}
	} else if b.IndexRange != "" {
		rng = b.IndexRange
	} else {
		return nil, errors.New("SegmentBase has no indexRange or RepresentationIndex range")
	}
	hasRange := false
	var rs, re int64
	if rng != "" {
		var ok bool
		rs, re, ok = parseRangePair(rng)
		if !ok {
			return nil, fmt.Errorf("invalid index range %q", rng)
		}
		hasRange = true
	}
	cctx, cancel := context.WithTimeout(ctx, e.cfg.RequestTimeout)
	defer cancel()
	rangeHdr := ""
	if hasRange {
		rangeHdr = fmt.Sprintf("bytes=%d-%d", rs, re)
	}
	resp, err := e.fetcher.FetchManifest(cctx, idxURL, rangeHdr, nil)
	if err != nil {
		return nil, fmt.Errorf("index fetch failed: %w", err)
	}
	data := resp.Body
	startAbs := int64(0)
	if hasRange {
		startAbs = rs
		if resp.Meta != nil && resp.Meta.Status == 200 {
			// Server ignored Range and sent the whole resource.
			startAbs = 0
		}
	}
	// WebM/Matroska index: indexRange points at the Cues element; subsegment
	// byte ranges are derived from CuePoint/CueClusterPosition values relative
	// to the Segment payload start (read from the parsed init section).
	if len(data) >= 4 && binary.BigEndian.Uint32(data[:4]) == 0x1C53BB6B {
		var wm *media.WebMInit
		if initData != nil {
			wm = initData.WebM
		}
		if wm == nil {
			return nil, errors.New("WebM Cues index requires a parsed WebM init section")
		}
		cues, cerr := media.ParseWebMCues(data)
		if cerr != nil {
			return nil, cerr
		}
		total := int64(0)
		if resp.Meta != nil {
			cr := resp.Meta.Header.Get("Content-Range")
			if i := strings.LastIndex(cr, "/"); i >= 0 {
				if v, perr := strconv.ParseInt(cr[i+1:], 10, 64); perr == nil && v > 0 {
					total = v
				}
			}
		}
		ts := uint32(rep.Base.Timescale)
		if ts == 0 {
			// SegmentBase@timescale is optional in DASH; milliseconds is a
			// sane fallback for WebM Cues timeline arithmetic.
			ts = 1000
		}
		scale := float64(wm.TimecodeScale)
		if scale <= 0 {
			scale = 1e6
		}
		sort.SliceStable(cues, func(i, j int) bool {
			if cues[i].ClusterPosition == cues[j].ClusterPosition {
				return cues[i].Time < cues[j].Time
			}
			return cues[i].ClusterPosition < cues[j].ClusterPosition
		})
		firstSec := float64(cues[0].Time) * scale / 1e9
		earliest := uint64(math.Round(firstSec * float64(ts)))
		res := &sidxResult{
			info:      &media.SidxInfo{Timescale: ts, EarliestPTS: earliest},
			mediaURL:  rep.BaseURL,
			timescale: ts,
		}
		for i, c := range cues {
			start := uint64(wm.SegmentDataStart) + c.ClusterPosition
			end := uint64(0)
			hasEnd := false
			if i+1 < len(cues) {
				next := uint64(wm.SegmentDataStart) + cues[i+1].ClusterPosition
				if next > start {
					end, hasEnd = next-1, true
				}
			} else if total > 0 && uint64(total) > start {
				end, hasEnd = uint64(total-1), true
			}
			rh := fmt.Sprintf("bytes=%d-", start)
			if hasEnd {
				rh = fmt.Sprintf("bytes=%d-%d", start, end)
			}
			sec := float64(c.Time) * scale / 1e9
			dur := 0.0
			if i+1 < len(cues) {
				dur = float64(cues[i+1].Time-c.Time) * scale / 1e9
			} else if wm.DurationSec > sec {
				dur = wm.DurationSec - sec
			} else if i > 0 {
				dur = float64(c.Time-cues[i-1].Time) * scale / 1e9
			}
			if dur <= 0 {
				dur = 2
			}
			tTicks := int64(math.Round((sec-firstSec)*float64(ts))) + int64(earliest)
			res.refs = append(res.refs, dashRef{
				Number: int64(i + 1), Time: tTicks, Order: float64(i + 1),
				DeclaredDur: dur, URL: rep.BaseURL, Range: rh,
			})
		}
		if len(res.refs) == 0 {
			return nil, errors.New("WebM Cues contains no cluster references")
		}
		return res, nil
	}
	top, err := scanFirstSidx(data)
	if err != nil {
		return nil, err
	}
	if top.info.Timescale == 0 {
		return nil, errors.New("sidx timescale is zero")
	}
	res := &sidxResult{info: top.info, mediaURL: rep.BaseURL, timescale: top.info.Timescale}
	topTS := float64(res.info.Timescale)
	topBoxStartAbs := startAbs + int64(top.boxStart)
	fetchNested := func(a, b int64) ([]byte, error) {
		rcctx, cancel := context.WithTimeout(ctx, e.cfg.RequestTimeout)
		defer cancel()
		resp, rerr := e.fetcher.FetchManifest(rcctx, idxURL, fmt.Sprintf("bytes=%d-%d", a, b), nil)
		if rerr != nil {
			return nil, rerr
		}
		if resp.Meta != nil && resp.Meta.Status == 200 {
			return nil, errors.New("server ignored Range for nested sidx request")
		}
		return resp.Body, nil
	}
	var cum int64
	budget := int64(8 << 20) // nested index bytes fetched across the hierarchy
	var expand func(info *media.SidxInfo, boxStartAbs, boxSize int64, depth int) error
	expand = func(info *media.SidxInfo, boxStartAbs, boxSize int64, depth int) error {
		if depth > 4 {
			return errors.New("sidx hierarchy depth exceeds 4")
		}
		cur := boxStartAbs + boxSize + int64(info.FirstOffset)
		ts := float64(info.Timescale)
		if ts <= 0 {
			ts = topTS
		}
		for _, r := range info.References {
			size := int64(r.Size)
			if r.Type == 0 {
				if r.Size > 0 {
					if len(res.refs) >= 20000 {
						return errors.New("sidx hierarchy produces too many references")
					}
					durTopTicks := float64(r.Duration) * topTS / ts
					res.refs = append(res.refs, dashRef{
						Number:      int64(len(res.refs) + 1),
						Time:        int64(res.info.EarliestPTS) + cum,
						Order:       float64(len(res.refs) + 1),
						DeclaredDur: durTopTicks / topTS,
						URL:         res.mediaURL,
						Range:       fmt.Sprintf("bytes=%d-%d", cur, cur+size-1),
					})
					cum += int64(math.Round(durTopTicks))
				}
				cur += size
				continue
			}
			// Hierarchical sidx (reference_type=1): the referenced range contains
			// a nested sidx box followed by the media it indexes. Fetch it, parse
			// its sidx and expand its references into leaf byte ranges.
			if size <= 0 {
				continue
			}
			if size > budget {
				return errors.New("nested sidx byte budget exceeded")
			}
			budget -= size
			nestedData, nerr := fetchNested(cur, cur+size-1)
			if nerr != nil {
				return fmt.Errorf("nested sidx fetch: %w", nerr)
			}
			nested, nerr := scanFirstSidx(nestedData)
			if nerr != nil {
				return fmt.Errorf("nested sidx parse: %w", nerr)
			}
			if nested.info.Timescale == 0 {
				return errors.New("nested sidx timescale is zero")
			}
			nestedBoxStartAbs := cur + int64(nested.boxStart)
			if eerr := expand(nested.info, nestedBoxStartAbs, nested.boxSize, depth+1); eerr != nil {
				return eerr
			}
			cur += size
		}
		return nil
	}
	if eerr := expand(res.info, topBoxStartAbs, top.boxSize, 0); eerr != nil {
		return nil, eerr
	}
	if len(res.refs) == 0 {
		return nil, errors.New("sidx contains no media references")
	}
	return res, nil
}

type sidxScan struct {
	info     *media.SidxInfo
	boxStart int // offset of the sidx box within the scanned buffer
	boxSize  int64
}

// scanFirstSidx walks top-level ISO BMFF boxes in data and parses the first
// sidx box found.
func scanFirstSidx(data []byte) (*sidxScan, error) {
	pos := 0
	for pos+8 <= len(data) {
		size32 := binary.BigEndian.Uint32(data[pos : pos+4])
		typ := string(data[pos+4 : pos+8])
		hdr := 8
		size := uint64(size32)
		if size32 == 1 {
			if pos+16 > len(data) {
				break
			}
			size = binary.BigEndian.Uint64(data[pos+8 : pos+16])
			hdr = 16
		} else if size32 == 0 {
			size = uint64(len(data) - pos)
		}
		if size < uint64(hdr) || pos+int(size) > len(data) {
			break
		}
		if typ == "sidx" {
			info, ok := media.ParseSidxBox(data[pos+hdr : pos+int(size)])
			if !ok {
				return nil, errors.New("invalid sidx box")
			}
			return &sidxScan{info: info, boxStart: pos, boxSize: int64(size)}, nil
		}
		pos += int(size)
	}
	return nil, errors.New("no sidx box found in index data")
}

// dynamicListRefs builds refs for a dynamic SegmentList from the current MPD.
func dynamicListRefs(rep dash.Representation) []dashRef {
	l := rep.List
	if l == nil || len(l.URLs) == 0 {
		return nil
	}
	ts := float64(l.Timescale)
	if ts <= 0 {
		ts = 1
	}
	// SegmentList durations may come from @duration or a SegmentTimeline.
	var durs []float64
	if l.HasTimeline {
		for _, s := range l.Timeline {
			n := s.R + 1
			if n < 1 {
				n = 1
			}
			for k := int64(0); k < n; k++ {
				durs = append(durs, float64(s.D)/ts)
			}
		}
	}
	out := make([]dashRef, 0, len(l.URLs))
	for i, u := range l.URLs {
		if u.Media == "" {
			continue
		}
		dur := 0.0
		if l.HasDuration && l.Duration > 0 {
			dur = float64(l.Duration) / ts
		} else if i < len(durs) {
			dur = durs[i]
		}
		rh := ""
		if u.MediaRange != "" {
			rh = dashRangeHeader(u.MediaRange)
		}
		num := l.StartNumber + int64(i)
		out = append(out, dashRef{
			Number: num, Order: float64(num), DeclaredDur: dur, URL: u.Media, Range: rh,
		})
	}
	return out
}

// dynamicBaseRefs builds currently available refs for a dynamic SegmentBase
// representation by fetching/refreshing its sidx and applying PTO + ATO against
// availabilityStartTime. The returned slice is trimmed to the latest limit refs.
// Cached refs are retained if an index refresh fails.
func (ds *dashState) dynamicBaseRefs(ctx context.Context, e *Engine, dv *dashVariant, doc *dash.MPD, now time.Time, limit int) []dashRef {
	rep := dv.rep
	if rep.Base == nil || !doc.HasAST {
		return nil
	}
	ttl := time.Second
	if e.cfg.Poll > 0 && e.cfg.Poll < ttl {
		ttl = e.cfg.Poll
	}
	if ttl < 200*time.Millisecond {
		ttl = 200 * time.Millisecond
	}
	if dv.baseRefs == nil || time.Since(dv.baseRefsAt) >= ttl {
		dv.baseRefsAt = time.Now()
		res, err := ds.fetchSidx(ctx, e, rep, dv.initData)
		if err != nil {
			if ctx.Err() == nil {
				e.mu.Lock()
				e.addIssueLocked(model.SevWarn, "sidx-index", dv.vs.snap.ID, "latest",
					fmt.Sprintf("%s: dynamic SegmentBase index fetch failed: %v", dv.vs.snap.Name, err))
				e.version++
				e.mu.Unlock()
			}
		} else {
			ts := float64(res.info.Timescale)
			// PTO is expressed in SegmentBase@timescale; convert to sidx units.
			ptoTicks := float64(rep.Base.PTO)
			if rep.Base.Timescale > 0 && int64(rep.Base.Timescale) != int64(res.info.Timescale) {
				ptoTicks = float64(rep.Base.PTO) * ts / float64(rep.Base.Timescale)
			}
			out := make([]dashRef, 0, len(res.refs))
			for _, r := range res.refs {
				ato := rep.Base.ATO
				if rep.Base.ATOInf || ato > r.DeclaredDur {
					ato = r.DeclaredDur
				}
				rawRel := (float64(r.Time)-ptoTicks)/ts + r.DeclaredDur - ato
				rr := r
				rr.Order = (float64(r.Time) - ptoTicks) / ts
				rr.DeclaredDur = float64(r.DeclaredDur)
				rr.AvailWall = doc.AST.Add(time.Duration((rep.PeriodStart + rawRel) * float64(time.Second)))
				out = append(out, rr)
			}
			dv.baseRefs = out
		}
	}
	if len(dv.baseRefs) == 0 {
		return nil
	}
	// Available with the same small edge grace used by SegmentTemplate.
	graceNow := now.Add(-time.Duration(edgeGraceSec * float64(time.Second)))
	maxRel := graceNow.Sub(doc.AST).Seconds() - rep.PeriodStart
	var avail []dashRef
	for _, r := range dv.baseRefs {
		if r.AvailWall.Sub(doc.AST).Seconds()-rep.PeriodStart <= maxRel+1e-6 {
			avail = append(avail, r)
		}
	}
	if rep.PeriodHasDur && rep.PeriodDuration > 0 {
		endRel := rep.PeriodStart + rep.PeriodDuration
		filtered := avail[:0]
		for _, r := range avail {
			if r.AvailWall.Sub(doc.AST).Seconds() < endRel+1e-6 {
				filtered = append(filtered, r)
			}
		}
		avail = filtered
	}
	if limit > 0 && len(avail) > limit {
		avail = avail[len(avail)-limit:]
	}
	return avail
}
