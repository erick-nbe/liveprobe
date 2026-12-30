package engine

import (
	"strings"
	"testing"

	"liveprobe/internal/media"
	"liveprobe/internal/model"
)

func TestCheckCMAFMediaLocked(t *testing.T) {
	issuesFor := func(cmaf bool, res *model.SegmentResult, initData *media.InitData) []model.Issue {
		e := New(DefaultConfig())
		vs := newVariantState("v1", "video", "dash", "video", "https://x/v.mpd")
		vs.cmafProfile = cmaf
		e.mu.Lock()
		e.checkCMAFMediaLocked(vs, res, initData)
		e.mu.Unlock()
		return append([]model.Issue(nil), e.issues...)
	}
	find := func(list []model.Issue, code, sub string) bool {
		for _, is := range list {
			if is.Code == code && strings.Contains(is.Message, sub) {
				return true
			}
		}
		return false
	}

	badInit := &model.SegmentResult{Valid: true, Kind: model.KindInit, Container: "fMP4", Brand: "iso5", Brands: []string{"iso5", "iso6", "mp41"}}
	if is := issuesFor(false, badInit, nil); len(is) != 0 {
		t.Errorf("non-CMAF variant produced issues: %+v", is)
	}
	if is := issuesFor(true, badInit, nil); !find(is, "cmaf-brand", "cmfc/cmf2") {
		t.Errorf("missing cmaf-brand issue: %+v", is)
	}
	goodInit := &model.SegmentResult{Valid: true, Kind: model.KindInit, Container: "fMP4", Brand: "iso6", Brands: []string{"cfhd", "cmf2", "iso6", "dash"}}
	if is := issuesFor(true, goodInit, nil); len(is) != 0 {
		t.Errorf("valid CMAF init flagged: %+v", is)
	}
	if is := issuesFor(true, &model.SegmentResult{Valid: true, Kind: model.KindInit, Container: "webm"}, nil); !find(is, "cmaf-brand", "not an fMP4") {
		t.Errorf("non-fMP4 CMAF init not flagged: %+v", is)
	}

	badSeg := &model.SegmentResult{Valid: true, Kind: model.KindSegment, Container: "fMP4", Brands: []string{"iso6"}}
	if is := issuesFor(true, badSeg, nil); !find(is, "cmaf-brand", "msdh/msix") {
		t.Errorf("missing styp brand issue: %+v", is)
	}
	goodSeg := &model.SegmentResult{Valid: true, Kind: model.KindSegment, Container: "fMP4", Brands: []string{"msdh", "msix"}}
	if is := issuesFor(true, goodSeg, nil); len(is) != 0 {
		t.Errorf("valid CMAF segment flagged: %+v", is)
	}

	badSidx := &model.SegmentResult{Valid: true, Kind: model.KindSegment, Container: "fMP4", Brands: []string{"msdh"},
		SidxCount: 1, SidxRefs: 2, SidxBadRefType: 1, SidxNotSAP: 1, SidxBadSAPType: 2, SidxBadSAPDelta: 1}
	if is := issuesFor(true, badSidx, nil); !find(is, "cmaf-sidx", "reference_type != 0") || !find(is, "cmaf-sidx", "SAP_type") {
		t.Errorf("missing cmaf-sidx issues: %+v", is)
	}
	goodSidx := &model.SegmentResult{Valid: true, Kind: model.KindSegment, Container: "fMP4", Brands: []string{"msdh"},
		SidxCount: 1, SidxRefs: 1, SidxRefID: 1, SidxTimescale: 25000}
	initData := &media.InitData{Tracks: []model.Track{{Kind: "video", TrackID: 1, Timescale: 25000}}}
	if is := issuesFor(true, goodSidx, initData); len(is) != 0 {
		t.Errorf("valid CMAF sidx flagged: %+v", is)
	}
	mismatch := *goodSidx
	mismatch.SidxTimescale = 12800
	if is := issuesFor(true, &mismatch, initData); !find(is, "cmaf-sidx", "timescale 12800") {
		t.Errorf("sidx timescale mismatch not flagged: %+v", is)
	}
	badRef := *goodSidx
	badRef.SidxRefID = 9
	if is := issuesFor(true, &badRef, initData); !find(is, "cmaf-sidx", "reference_ID 9") {
		t.Errorf("sidx reference_ID mismatch not flagged: %+v", is)
	}
}
