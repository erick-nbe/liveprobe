package main

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"liveprobe/internal/engine"
	"liveprobe/internal/model"
	"liveprobe/internal/ui"
)

const version = "1.0.0"

type multiFlag []string

func (m *multiFlag) String() string { return strings.Join(*m, ",") }
func (m *multiFlag) Set(v string) error {
	*m = append(*m, v)
	return nil
}

func parseDurationLoose(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, nil
	}
	if d, err := time.ParseDuration(s); err == nil {
		return d, nil
	}
	var secs float64
	if _, err := fmt.Sscanf(s, "%f", &secs); err == nil {
		return time.Duration(secs * float64(time.Second)), nil
	}
	return 0, fmt.Errorf("invalid duration %q", s)
}

func main() {
	fs := flag.NewFlagSet("liveprobe", flag.ExitOnError)
	fs.Usage = func() {
		fmt.Fprintf(fs.Output(), "LiveProbe %s — HLS / LL-HLS / LHLS / DASH / LL-DASH stream probe TUI\n\n", version)
		fmt.Fprintf(fs.Output(), "Usage: liveprobe [flags] <manifest-url>\n\nFlags:\n")
		fs.PrintDefaults()
		fmt.Fprintf(fs.Output(), "\nKeys (TUI): 1-7 tabs · ↑↓/jk select · Enter details · mouse click/wheel · i glossary · p pause · e export JSON · ? help · q quit\n")
	}
	var (
		segmentsFlag    = fs.Int("segments", 3, "segments per variant (0 = all for VOD; live backfills N then follows)")
		allFlag         = fs.Bool("all", false, "probe all segments of every VOD variant (shorthand for --segments 0)")
		concurrency     = fs.Int("concurrency", 16, "parallel download workers")
		durationStr     = fs.String("duration", "", "stop after duration (e.g. 30s, 2m); default: VOD until done, live until quit")
		timeoutStr      = fs.String("timeout", "45s", "per-request timeout")
		playlistTimeout = fs.String("playlist-timeout", "15s", "playlist/manifest request timeout")
		pollStr         = fs.String("poll", "", "playlist refresh interval override (e.g. 250ms); default automatic / blocking reload")
		maxMB           = fs.Int64("max-mb", 128, "maximum segment size in MiB")
		insecure        = fs.Bool("insecure", false, "skip TLS certificate verification")
		headless        = fs.Bool("headless", false, "run without TUI, print a summary, then exit")
		jsonPath        = fs.String("json", "", "write full JSON report to file ('-' for stdout)")
		noPrefetch      = fs.Bool("no-prefetch", false, "do not fetch EXT-X-PREFETCH / PRELOAD-HINT items")
		userAgent       = fs.String("user-agent", "", "override User-Agent")
		noColor         = fs.Bool("no-color", false, "disable colors (TUI)")
		showVersion     = fs.Bool("version", false, "print version and exit")
		headers         multiFlag
		keysFlag        multiFlag
	)
	fs.Var(&headers, "H", "extra request header 'Name: Value' (repeatable)")
	fs.Var(&headers, "header", "alias for -H")
	fs.Var(&keysFlag, "key", "CENC/ClearKey override KID_HEX:KEY_HEX (repeatable)")
	_ = fs.Parse(os.Args[1:])
	if *showVersion {
		fmt.Printf("liveprobe %s\n", version)
		return
	}
	urlArg := fs.Arg(0)
	if urlArg == "" && *headless {
		fs.Usage()
		os.Exit(2)
	}
	// With no URL and no --headless, the TUI opens on its landing/input screen.
	cfg := engine.DefaultConfig()
	cfg.URL = urlArg
	cfg.Segments = *segmentsFlag
	if *allFlag {
		cfg.Segments = 0
	}
	cfg.Concurrency = *concurrency
	cfg.MaxSegmentBytes = *maxMB << 20
	cfg.Insecure = *insecure
	cfg.Headers = append([]string(nil), headers...)
	cfg.UserAgent = *userAgent
	cfg.NoPrefetch = *noPrefetch
	cfg.PrefetchHints = !*noPrefetch
	if len(keysFlag) > 0 {
		cfg.Keys = map[string][]byte{}
		for _, spec := range keysFlag {
			sep := strings.IndexAny(spec, ":=")
			if sep <= 0 {
				fmt.Fprintf(os.Stderr, "invalid --key %q (want KID_HEX:KEY_HEX)\n", spec)
				os.Exit(2)
			}
			kid, err1 := hex.DecodeString(strings.ReplaceAll(strings.TrimSpace(spec[:sep]), "-", ""))
			key, err2 := hex.DecodeString(strings.TrimSpace(spec[sep+1:]))
			if err1 != nil || err2 != nil || len(kid) != 16 || (len(key) != 16 && len(key) != 24 && len(key) != 32) {
				fmt.Fprintf(os.Stderr, "invalid --key %q (KID must be 16 bytes hex, key 16/24/32 bytes hex)\n", spec)
				os.Exit(2)
			}
			cfg.Keys[hex.EncodeToString(kid)] = key
		}
	}
	if *durationStr != "" {
		d, err := parseDurationLoose(*durationStr)
		if err != nil {
			fatal(err)
		}
		cfg.Duration = d
	}
	if d, err := parseDurationLoose(*timeoutStr); err == nil {
		cfg.RequestTimeout = d
	}
	if d, err := parseDurationLoose(*playlistTimeout); err == nil {
		cfg.PlaylistTimeout = d
	}
	if *pollStr != "" {
		d, err := parseDurationLoose(*pollStr)
		if err != nil {
			fatal(err)
		}
		cfg.Poll = d
	}
	sigCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if !*headless {
		if err := ui.Run(sigCtx, cfg, *noColor, *jsonPath); err != nil {
			fatal(err)
		}
		return
	}
	eng := engine.New(cfg)
	eng.Start(sigCtx)
	eng.Wait()
	snap := eng.Snapshot()
	if snap.Status == "error" {
		fmt.Fprintf(os.Stderr, "liveprobe: %s\n", snap.Error)
		writeReport(snap, *jsonPath)
		os.Exit(1)
	}
	if *jsonPath != "-" {
		printSummary(snap)
	}
	writeReport(snap, *jsonPath)
}

func fatal(err error) {
	fmt.Fprintf(os.Stderr, "liveprobe: %v\n", err)
	os.Exit(1)
}

func writeReport(snap model.Snapshot, path string) {
	if path == "" {
		return
	}
	rep := model.Report{GeneratedAt: time.Now(), Snapshot: snap}
	b, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		fmt.Fprintf(os.Stderr, "json: %v\n", err)
		return
	}
	if path == "-" {
		fmt.Println(string(b))
		return
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		fmt.Fprintf(os.Stderr, "json: %v\n", err)
	}
}

func printSummary(s model.Snapshot) {
	fmt.Printf("LiveProbe %s — %s\n", version, s.Head.Protocol)
	fmt.Printf("URL: %s\n", s.Head.URL)
	fmt.Printf("Mode: %s   Live: %v   LowLatency: %v   Chunked: %v   Elapsed: %.1fs   Status: %s\n", s.Head.Mode, s.Head.Live, s.Head.LowLatency, s.Head.Chunked, s.ElapsedMs/1000, s.Status)
	if s.Head.LatencyMs > 0 {
		fmt.Printf("Estimated live latency: %.0f ms\n", s.Head.LatencyMs)
	}
	if s.Head.DRM != "" {
		fmt.Printf("DRM/Protection: %s\n", s.Head.DRM)
	}
	fmt.Printf("Health: %d/100 %s   Checks passed: %d   Warnings: %d   Errors: %d\n", s.Health.Score, s.Health.Label, s.Health.Passed, s.Health.Warnings, s.Health.Errors)
	st := s.Stats
	fmt.Printf("Tasks: scheduled=%d completed=%d valid=%d failed=%d (segments=%d parts=%d prefetch=%d inits=%d) active=%d\n", st.Scheduled, st.Completed, st.Valid, st.Failed, st.Segments, st.Parts, st.Prefetches, st.Inits, st.ActiveTasks)
	fmt.Printf("Transfer: %s total, avg %s, peak %s, %d streaming tasks, %d encrypted\n", engine.FormatBytes(st.Bytes), engine.FormatBps(st.AvgSpeedBps), engine.FormatBps(st.PeakSpeedBps), st.StreamingTasks, st.EncryptedTasks)
	fmt.Printf("TTFB p50=%.1fms p95=%.1fms avg=%.1fms   Frames=%d Keyframes=%d B-frames=%d\n", st.TTFBP50Ms, st.TTFBP95Ms, st.TTFBAvgMs, st.Frames, st.Keyframes, st.BFrames)
	fmt.Printf("Features:\n")
	for _, f := range s.Features {
		fmt.Printf("  [%-4s] %-26s %s\n", f.Status, f.Name, f.Detail)
	}
	if s.ABR.TotalRungs > 0 {
		fmt.Printf("ABR ladder: %s\n", s.ABR.Summary)
		for _, e := range s.ABR.Ladder {
			meas := "—"
			if e.MeasuredBitrateBps > 0 {
				meas = fmt.Sprintf("%.0fkbps", e.MeasuredBitrateBps/1000)
				if e.DeclaredBandwidth > 0 {
					meas += fmt.Sprintf(" (%.0f%%)", e.MeasuredRatio*100)
				}
			}
			decl := "—"
			if e.DeclaredBandwidth > 0 {
				decl = fmt.Sprintf("%.0fkbps", float64(e.DeclaredBandwidth)/1000)
			}
			res := "—"
			if e.Width > 0 && e.Height > 0 {
				res = fmt.Sprintf("%dx%d", e.Width, e.Height)
			}
			if e.FPS > 0 {
				res += fmt.Sprintf("@%.0f", e.FPS)
			}
			fmt.Printf("  #%d %-20s %-12s %-22s decl=%-9s meas=%-16s kf=%.2fs\n",
				e.Rank, short(e.VariantName, 20), res, short(e.Codec, 22), decl, meas, e.KeyframeInterval)
		}
		for _, c := range s.ABR.Checks {
			fmt.Printf("  [%-4s] %-20s %s\n", c.Severity, c.Code, c.Message)
		}
	}
	if len(s.Conformance.Checks) > 0 {
		fmt.Printf("Conformance checklist: %s\n", s.Conformance.Summary)
		for _, c := range s.Conformance.Checks {
			if c.Status == "n/a" {
				continue
			}
			fmt.Printf("  [%-7s] %-7s %-30s %s\n", c.Status, c.Spec, c.ID, c.Detail)
		}
	}
	fmt.Printf("Variants (%d):\n", len(s.Variants))
	for _, v := range s.Variants {
		fmt.Printf("  %-22s %-8s declared=%s  measured=%s %s\n", v.Name, v.Kind, codecBrief(v.Declared.Codecs, v.Declared.Width, v.Declared.Height, v.Declared.FrameRate), measuredBrief(v), statusBrief(v))
		if v.Message != "" {
			fmt.Printf("      message: %s\n", v.Message)
		}
	}
	fmt.Printf("Segments (showing up to 40 newest of %d):\n", len(s.Segments))
	limit := len(s.Segments)
	if limit > 40 {
		limit = 40
	}
	for i := 0; i < limit; i++ {
		r := s.Segments[i]
		fmt.Printf("  %-22s %-8s #%-7d p%-3d %-7s %-5s valid=%-5v %s %s dur=%.3fs/%.3fs k=%d b=%d fps=%.2f ttfb=%.0fms buf=%s %s\n",
			short(variantNameByID(s, r.VariantID), 22), r.Kind, r.Sequence, r.PartIndex, r.Container, presentOrDash(r.Error), r.Valid, r.Encryption, codecSetBrief(r), r.DeclaredDuration, r.MediaDuration, r.Keyframes, r.BFrames, r.FPS, r.TTFBMs, engine.FormatBytes(r.Bytes), warningBrief(r))
	}
	// Active downloads snapshot at end (normally empty).
	for _, a := range s.Active {
		fmt.Printf("  ACTIVE %-16s %-8s #%d bytes=%s samples=%d\n", short(a.VariantName, 16), a.Kind, a.Sequence, engine.FormatBytes(a.Bytes), a.Samples)
	}
	if len(s.Issues) > 0 {
		fmt.Printf("Issues (%d):\n", len(s.Issues))
		maxI := len(s.Issues)
		if maxI > 25 {
			maxI = 25
		}
		for _, is := range s.Issues {
			if maxI == 0 {
				break
			}
			maxI--
			fmt.Printf("  [%-5s] %-18s %s\n", is.Severity, is.Code, is.Message)
		}
	}
}

func variantNameByID(s model.Snapshot, id string) string {
	for _, v := range s.Variants {
		if v.ID == id {
			return v.Name
		}
	}
	return id
}

func short(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	if n <= 1 {
		return string(r[:n])
	}
	return string(r[:n-1]) + "…"
}

func presentOrDash(s string) string {
	if s == "" {
		return "ok"
	}
	if len(s) > 36 {
		s = s[:36]
	}
	return s
}

func codecBrief(codecs string, w, h int, fps float64) string {
	s := codecs
	if w > 0 && h > 0 {
		s += fmt.Sprintf(" %dx%d", w, h)
	}
	if fps > 0 {
		s += fmt.Sprintf("@%.2f", fps)
	}
	return strings.TrimSpace(s)
}

func measuredBrief(v model.VariantSnapshot) string {
	var parts []string
	vc, ac := v.VideoCodec, v.AudioCodec
	if vc != "" {
		parts = append(parts, vc)
	}
	if ac != "" {
		parts = append(parts, ac)
	}
	if v.Width > 0 {
		parts = append(parts, fmt.Sprintf("%dx%d", v.Width, v.Height))
	}
	if v.FPS > 0 {
		parts = append(parts, fmt.Sprintf("%.2ffps", v.FPS))
	}
	if v.Channels > 0 {
		parts = append(parts, fmt.Sprintf("%dch/%dHz", v.Channels, v.SampleRate))
	}
	if v.Container != "" {
		parts = append(parts, v.Container)
	}
	if v.HasBFrames {
		parts = append(parts, fmt.Sprintf("B=%d", v.BFrames))
	}
	if v.LatencyMs > 0 {
		parts = append(parts, fmt.Sprintf("lat~%.0fms", v.LatencyMs))
	}
	return strings.Join(parts, " | ")
}

func statusBrief(v model.VariantSnapshot) string {
	parts := []string{fmt.Sprintf("done=%d/%d", v.Completed, v.Scheduled), fmt.Sprintf("valid=%d fail=%d", v.Valid, v.Failed), fmt.Sprintf("bytes=%s", engine.FormatBytes(v.Bytes))}
	if v.AvgTTFBMs > 0 {
		parts = append(parts, fmt.Sprintf("ttfb=%.0fms", v.AvgTTFBMs))
	}
	parts = append(parts, v.Status)
	return "[" + strings.Join(parts, " ") + "]"
}

func codecSetBrief(r model.SegmentResult) string {
	var parts []string
	for _, t := range r.Tracks {
		if t.Kind == "video" {
			parts = append(parts, fmt.Sprintf("v:%s %dx%d %.2ffps %s", t.Codec, t.Width, t.Height, r.FPS, t.Profile))
		}
		if t.Kind == "audio" {
			parts = append(parts, fmt.Sprintf("a:%s %dch/%dHz", t.Codec, t.Channels, t.SampleRate))
		}
	}
	if len(parts) == 0 {
		return r.Container
	}
	return strings.Join(parts, " ")
}

func warningBrief(r model.SegmentResult) string {
	if len(r.Warnings) > 0 {
		w := strings.Join(r.Warnings, "; ")
		if len(w) > 60 {
			w = w[:60] + "…"
		}
		return "warn=" + w
	}
	if len(r.Notes) > 0 {
		w := strings.Join(r.Notes, "; ")
		if len(w) > 60 {
			w = w[:60] + "…"
		}
		return "notes=" + w
	}
	return ""
}
