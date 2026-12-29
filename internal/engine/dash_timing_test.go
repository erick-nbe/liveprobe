package engine

import (
	"testing"
	"time"

	"liveprobe/internal/dash"
)

func TestDynamicDurationRefsPTOAndAvailability(t *testing.T) {
	// skv-like template: timescale 90000, 4.1667s segments, PTO 1s, full-duration ATO.
	ast := time.Unix(0, 0).UTC()
	rep := dash.Representation{
		ID: "source", Bandwidth: 8000000, Kind: "video", PeriodIndex: 0, PeriodStart: 100,
		BaseURL: "https://cdn.example/live/p1/source/",
		Template: &dash.SegmentTemplate{
			Timescale: 90000, Duration: 375000, HasDuration: true, StartNumber: 1,
			PTO: 90000, ATO: 375000.0 / 90000.0, ATC: false,
			Media: "seg-$Number%06d$.m4s", Init: "../init.mp4",
		},
	}
	doc := &dash.MPD{AST: ast, HasAST: true, Dynamic: true}
	now := ast.Add(time.Duration(106.6 * float64(time.Second))) // 6.6s into period
	refs := dynamicDurationRefs(doc, rep, now, 4)
	if len(refs) != 2 {
		t.Fatalf("refs=%d want 2: %+v", len(refs), refs)
	}
	if refs[0].Number != 1 || refs[1].Number != 2 {
		t.Errorf("numbers=%d,%d want 1,2", refs[0].Number, refs[1].Number)
	}
	if refs[0].Time != 90000 || refs[1].Time != 90000+375000 {
		t.Errorf("$Time$ ticks=%d,%d (must include PTO)", refs[0].Time, refs[1].Time)
	}
	if refs[1].URL != "https://cdn.example/live/p1/source/seg-000002.m4s" {
		t.Errorf("url=%s", refs[1].URL)
	}
	// Full-duration ATO: segment 2 becomes available at its start (period+4.1667s).
	segDur := 375000.0 / 90000.0
	wantAvail := ast.Add(time.Duration((100 + segDur) * float64(time.Second)))
	if d := refs[1].AvailWall.Sub(wantAvail); d > 100*time.Millisecond || d < -100*time.Millisecond {
		t.Errorf("seg2 avail=%v want ~%v (diff %v)", refs[1].AvailWall, wantAvail, d)
	}
	// Not yet inside the period.
	if got := dynamicDurationRefs(doc, rep, ast.Add(99*time.Second), 4); len(got) != 0 {
		t.Errorf("refs before period=%d", len(got))
	}
}

func TestDynamicDurationRefsLivesimStyleEpochPTO(t *testing.T) {
	// livesim2 style: PTO and PeriodStart are epoch seconds, startNumber starts at
	// epoch/duration. Availability must not add PTO a second time.
	ast := time.Unix(0, 0).UTC()
	const pstart = 1798579920
	rep := dash.Representation{
		ID: "V300", Bandwidth: 300000, Kind: "video", PeriodIndex: 1, PeriodStart: pstart,
		PeriodHasDur: true, PeriodDuration: 60,
		BaseURL: "https://livesim.example/livesim2/periods_60/testpic_2s/V300/",
		Template: &dash.SegmentTemplate{
			Timescale: 1, Duration: 2, HasDuration: true, StartNumber: 899289960,
			PTO: 1798579920, ATO: 0, ATC: true, Media: "$Number$.m4s",
		},
	}
	doc := &dash.MPD{AST: ast, HasAST: true, Dynamic: true, MaxSegmentDuration: 2.006}
	now := ast.Add(time.Duration((pstart + 7) * float64(time.Second)))
	refs := dynamicDurationRefs(doc, rep, now, 2)
	if len(refs) != 2 {
		t.Fatalf("refs=%d want 2", len(refs))
	}
	// Target: latest complete segments in a 60s period. TSBD absent, limit 2.
	if refs[1].Number != 899289962 || refs[1].Time != 1798579924 {
		t.Errorf("latest ref number=%d time=%d want 899289962/1798579924", refs[1].Number, refs[1].Time)
	}
	if refs[1].URL != "https://livesim.example/livesim2/periods_60/testpic_2s/V300/899289962.m4s" {
		t.Errorf("url=%s", refs[1].URL)
	}
	// Period duration caps segment index at 29 (60s / 2s).
	late := ast.Add(time.Duration((pstart + 1000) * float64(time.Second)))
	refs = dynamicDurationRefs(doc, rep, late, 2)
	if len(refs) == 0 || refs[len(refs)-1].Number != 899289960+29 {
		t.Errorf("period cap failed: %+v", refs)
	}
}
