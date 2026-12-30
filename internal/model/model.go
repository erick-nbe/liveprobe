// Package model contains the shared data structures exchanged between the
// probing engine, the media analysers and the terminal UI.
package model

import "time"

// Status values for segments and engine.
const (
	StatusPending = "pending"
	StatusActive  = "active"
	StatusDone    = "done"
	StatusError   = "error"
	StatusSkipped = "skipped"
)

// Segment kinds.
const (
	KindInit     = "init"
	KindSegment  = "segment"
	KindPart     = "part"
	KindPrefetch = "prefetch"
	KindIndex    = "index"
)

// Severity values for issues.
const (
	SevInfo  = "info"
	SevOK    = "ok"
	SevWarn  = "warn"
	SevError = "error"
)

// Feature describes a detected protocol feature.
type Feature struct {
	Name   string `json:"name"`
	Status string `json:"status"` // yes, no, info, warn
	Detail string `json:"detail,omitempty"`
}

// KV is a generic key/value row used by the manifest tab.
type KV struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// ManifestSection groups rows in a manifest summary.
type ManifestSection struct {
	Title string `json:"title"`
	Rows  []KV   `json:"rows"`
}

// ManifestInfo is a UI-friendly summary of a playlist/manifest.
type ManifestInfo struct {
	ID         string            `json:"id"`
	Protocol   string            `json:"protocol"`
	Kind       string            `json:"kind"` // master, media, mpd
	Title      string            `json:"title"`
	URL        string            `json:"url"`
	FinalURL   string            `json:"final_url,omitempty"`
	Live       bool              `json:"live"`
	FetchedAt  time.Time         `json:"fetched_at"`
	FetchMs    float64           `json:"fetch_ms"`
	Size       int               `json:"size"`
	HTTPStatus int               `json:"http_status"`
	Sections   []ManifestSection `json:"sections"`
	Features   []Feature         `json:"features"`
	Raw        string            `json:"raw,omitempty"`
	RefreshNum int               `json:"refresh_num"`
	ETag       string            `json:"etag,omitempty"`
}

// Track carries codec and format information for one elementary track.
type Track struct {
	Kind         string   `json:"kind"` // video, audio, subtitle, metadata, unknown
	Codec        string   `json:"codec,omitempty"`
	Family       string   `json:"family,omitempty"` // h264, hevc, av1, vp9, aac, mp3, ac3, ...
	Profile      string   `json:"profile,omitempty"`
	Level        string   `json:"level,omitempty"`
	Width        int      `json:"width,omitempty"`
	Height       int      `json:"height,omitempty"`
	FPS          float64  `json:"fps,omitempty"`
	BitDepth     int      `json:"bit_depth,omitempty"`
	Chroma       string   `json:"chroma,omitempty"`
	ColorPrim    string   `json:"color_primaries,omitempty"`
	Transfer     string   `json:"transfer,omitempty"`
	Matrix       string   `json:"matrix,omitempty"`
	HDR          string   `json:"hdr,omitempty"`
	SampleRate   int      `json:"sample_rate,omitempty"`
	Channels     int      `json:"channels,omitempty"`
	BitrateKbps  int      `json:"bitrate_kbps,omitempty"`
	ChannelCfg   string   `json:"channel_config,omitempty"`
	Lang         string   `json:"lang,omitempty"`
	Timescale    uint32   `json:"timescale,omitempty"`
	TrackID      uint32   `json:"track_id,omitempty"`
	Encrypted    bool     `json:"encrypted,omitempty"`
	EncScheme    string   `json:"encryption_scheme,omitempty"`
	EncOriginal  string   `json:"encryption_original,omitempty"`
	Role         string   `json:"role,omitempty"`
	Mime         string   `json:"mime,omitempty"`
	PID          int      `json:"pid,omitempty"`
	StreamType   int      `json:"stream_type,omitempty"`
	Duration     float64  `json:"duration,omitempty"`
	FrameCount   int      `json:"frame_count,omitempty"`
	RawConfig    string   `json:"raw_config,omitempty"`
	LCEVC        bool     `json:"lcevc,omitempty"`
	BaseTrackIDs []uint32 `json:"base_track_ids,omitempty"`
}

// Display returns a compact human readable track description.
func (t Track) Display() string {
	s := t.Codec
	if s == "" {
		s = t.Family
	}
	if s == "" {
		s = "unknown"
	}
	switch t.Kind {
	case "video":
		extra := ""
		if t.Width > 0 && t.Height > 0 {
			extra += " " + itoa(t.Width) + "x" + itoa(t.Height)
		}
		if t.FPS > 0 {
			extra += " " + ftoa(t.FPS, 2) + "fps"
		}
		if t.BitDepth > 8 && t.BitDepth != 0 {
			extra += " " + itoa(t.BitDepth) + "bit"
		}
		if t.HDR != "" && t.HDR != "SDR" {
			extra += " " + t.HDR
		}
		return s + extra
	case "audio":
		extra := ""
		if t.Channels > 0 {
			extra += " " + itoa(t.Channels) + "ch"
		}
		if t.SampleRate > 0 {
			extra += " " + itoa(t.SampleRate) + "Hz"
		}
		return s + extra
	default:
		return s
	}
}

// SampleInfo is a lightweight per-sample record used for diagnostics.
type SampleInfo struct {
	Index      int    `json:"index"`
	Offset     int64  `json:"offset"`
	Size       int    `json:"size"`
	Duration   uint32 `json:"duration,omitempty"`
	PTS        int64  `json:"pts,omitempty"`
	DTS        int64  `json:"dts,omitempty"`
	Keyframe   bool   `json:"keyframe,omitempty"`
	BFrames    bool   `json:"bframe,omitempty"`
	SliceType  string `json:"slice_type,omitempty"`
	NALSummary string `json:"nal_summary,omitempty"`
}

// ChunkEvent records a point of the download/analysis timeline.
type ChunkEvent struct {
	AtMs       int64 `json:"at_ms"`
	Bytes      int   `json:"bytes"`
	Cumulative int64 `json:"cumulative"`
	Samples    int   `json:"samples"`
	Keyframes  int   `json:"keyframes,omitempty"`
	BFrames    int   `json:"bframes,omitempty"`
}

// SegmentResult is the complete probe result for one downloaded resource.
type SegmentResult struct {
	ID                 string    `json:"id"`
	VariantID          string    `json:"variant_id"`
	VariantName        string    `json:"variant_name"`
	Kind               string    `json:"kind"` // init, segment, part, prefetch, index
	Sequence           int64     `json:"sequence,omitempty"`
	PartIndex          int       `json:"part_index,omitempty"`
	Order              float64   `json:"order,omitempty"`
	URL                string    `json:"url"`
	FinalURL           string    `json:"final_url,omitempty"`
	Range              string    `json:"range,omitempty"`
	DeclaredDuration   float64   `json:"declared_duration,omitempty"`
	Discontinuity      bool      `json:"discontinuity,omitempty"`
	ProgramDateTime    time.Time `json:"program_date_time,omitempty"`
	Encryption         string    `json:"encryption,omitempty"`
	KeyURI             string    `json:"key_uri,omitempty"`
	LCEVC              bool      `json:"lcevc,omitempty"`
	LCEVCNALs          int       `json:"lcevc_nals,omitempty"`
	LCEVCPictures      int       `json:"lcevc_pictures,omitempty"`
	LCEVCKeyframes     int       `json:"lcevc_keyframes,omitempty"`
	LCEVCNoEnhancement int       `json:"lcevc_no_enhancement,omitempty"`
	LCEVCEncodedBlocks int       `json:"lcevc_encoded_blocks,omitempty"`
	LCEVCEncodedBytes  int       `json:"lcevc_encoded_bytes,omitempty"`
	LCEVCParamSets     int       `json:"lcevc_parameter_sets,omitempty"`
	LCEVCConfigErrors  int       `json:"lcevc_config_errors,omitempty"`
	LCEVCSampleErrors  int       `json:"lcevc_sample_errors,omitempty"`
	DecryptedSamples   int       `json:"decrypted_samples,omitempty"`
	IsHint             bool      `json:"is_hint,omitempty"`
	Live               bool      `json:"live,omitempty"`

	Status string `json:"status"`
	Error  string `json:"error,omitempty"`

	HTTPStatus       int    `json:"http_status,omitempty"`
	ContentType      string `json:"content_type,omitempty"`
	ContentLength    int64  `json:"content_length,omitempty"`
	TransferEncoding string `json:"transfer_encoding,omitempty"`
	AcceptRanges     string `json:"accept_ranges,omitempty"`
	Server           string `json:"server,omitempty"`
	CacheStatus      string `json:"cache_status,omitempty"`
	ContentEncoding  string `json:"content_encoding,omitempty"`

	StartedAt   time.Time `json:"started_at"`
	FirstByteAt time.Time `json:"first_byte_at,omitempty"`
	CompletedAt time.Time `json:"completed_at,omitempty"`
	TTFBMs      float64   `json:"ttfb_ms"`
	DurationMs  float64   `json:"duration_ms"`
	SpeedBps    float64   `json:"speed_bps"`
	Bytes       int64     `json:"bytes"`
	ReadOps     int       `json:"read_ops"`
	Streaming   bool      `json:"streaming"` // transfer was chunked / progressive
	WireKnown   bool      `json:"wire_known"`

	Valid           bool     `json:"valid"`
	Container       string   `json:"container,omitempty"`
	Mime            string   `json:"mime,omitempty"`
	Brand           string   `json:"brand,omitempty"`
	Brands          []string `json:"brands,omitempty"`
	TopBoxes        string   `json:"top_boxes,omitempty"`
	BoxCount        int      `json:"box_count,omitempty"`
	Fragments       int      `json:"fragments,omitempty"`
	Moofs           int      `json:"moofs,omitempty"`
	Truns           int      `json:"truns,omitempty"`
	SidxCount       int      `json:"sidx_count,omitempty"`
	SidxRefs        int      `json:"sidx_refs,omitempty"`
	SidxBadRefType  int      `json:"sidx_bad_ref_type,omitempty"`
	SidxNotSAP      int      `json:"sidx_not_sap,omitempty"`
	SidxBadSAPType  int      `json:"sidx_bad_sap_type,omitempty"`
	SidxBadSAPDelta int      `json:"sidx_bad_sap_delta,omitempty"`
	SidxRefID       uint32   `json:"sidx_ref_id,omitempty"`
	SidxTimescale   uint32   `json:"sidx_timescale,omitempty"`
	PRFTCount       int      `json:"prft_count,omitempty"`
	EmsgCount       int      `json:"emsg_count,omitempty"`
	PRFTAgeMs       float64  `json:"prft_age_ms,omitempty"`
	LiveLatencyMs   float64  `json:"live_latency_ms,omitempty"`

	Tracks          []Track `json:"tracks,omitempty"`
	SampleCount     int     `json:"sample_count,omitempty"`
	VideoSamples    int     `json:"video_samples,omitempty"`
	AudioSamples    int     `json:"audio_samples,omitempty"`
	SubtitleSamples int     `json:"subtitle_samples,omitempty"`
	Keyframes       int     `json:"keyframes,omitempty"`
	IDRFrames       int     `json:"idr_frames,omitempty"`
	CRAFrames       int     `json:"cra_frames,omitempty"`
	BFrames         int     `json:"bframes,omitempty"`
	PFrames         int     `json:"pframes,omitempty"`
	IFrames         int     `json:"iframes,omitempty"`
	KeyframeFirst   bool    `json:"keyframe_first,omitempty"`
	KFIntervalMax   float64 `json:"kf_interval_max,omitempty"`
	KFIntervalAvg   float64 `json:"kf_interval_avg,omitempty"`
	FPS             float64 `json:"fps,omitempty"`
	FPSMethod       string  `json:"fps_method,omitempty"`
	MediaDuration   float64 `json:"media_duration,omitempty"`
	TimelineStart   float64 `json:"timeline_start,omitempty"`
	TimelineEnd     float64 `json:"timeline_end,omitempty"`
	PTSStart        float64 `json:"pts_start,omitempty"`
	PTSEnd          float64 `json:"pts_end,omitempty"`
	DTSStart        float64 `json:"dts_start,omitempty"`
	DTSEnd          float64 `json:"dts_end,omitempty"`
	HasBFrames      bool    `json:"has_bframes,omitempty"`
	HasIDR          bool    `json:"has_idr,omitempty"`
	HasCRA          bool    `json:"has_cra,omitempty"`
	Size            int     `json:"-"`

	TSPackets        int  `json:"ts_packets,omitempty"`
	PATSeen          bool `json:"pat_seen,omitempty"`
	PMTSeen          bool `json:"pmt_seen,omitempty"`
	ContinuityErrors int  `json:"continuity_errors,omitempty"`
	PCRCount         int  `json:"pcr_count,omitempty"`
	PESCount         int  `json:"pes_count,omitempty"`
	SyncLossBytes    int  `json:"sync_loss_bytes,omitempty"`
	ADTSFrames       int  `json:"adts_frames,omitempty"`
	ADTSErrors       int  `json:"adts_errors,omitempty"`
	SCTEEvents       int  `json:"scte_events,omitempty"`
	CCDetected       bool `json:"cc_detected,omitempty"`
	AudioFrames      int  `json:"audio_frames,omitempty"`
	AudioFrameErrors int  `json:"audio_frame_errors,omitempty"`

	Warnings    []string     `json:"warnings,omitempty"`
	Notes       []string     `json:"notes,omitempty"`
	ChunkEvents []ChunkEvent `json:"chunk_events,omitempty"`
	Frames      []SampleInfo `json:"frames,omitempty"`
}

// ActiveDownload is a live view of a download in progress.
type ActiveDownload struct {
	ID          string       `json:"id"`
	VariantID   string       `json:"variant_id"`
	VariantName string       `json:"variant_name"`
	Kind        string       `json:"kind"`
	Sequence    int64        `json:"sequence,omitempty"`
	PartIndex   int          `json:"part_index,omitempty"`
	URL         string       `json:"url"`
	Range       string       `json:"range,omitempty"`
	StartedAt   time.Time    `json:"started_at"`
	Bytes       int64        `json:"bytes"`
	SpeedBps    float64      `json:"speed_bps"`
	ElapsedMs   float64      `json:"elapsed_ms"`
	TTFBMs      float64      `json:"ttfb_ms"`
	HeadersAt   bool         `json:"headers_at"`
	Samples     int          `json:"samples"`
	Keyframes   int          `json:"keyframes"`
	BFrames     int          `json:"bframes"`
	Status      string       `json:"status"`
	Streaming   bool         `json:"streaming"`
	ChunkEvents []ChunkEvent `json:"chunk_events,omitempty"`
}

// Issue is a diagnostic finding produced by the engine rules.
type Issue struct {
	Time      time.Time `json:"time"`
	Severity  string    `json:"severity"`
	Code      string    `json:"code"`
	VariantID string    `json:"variant_id,omitempty"`
	Message   string    `json:"message"`
}

// TimePoint is one sample of the engine time series.
type TimePoint struct {
	At        time.Time `json:"at"`
	Bps       float64   `json:"bps"`
	TTFBMs    float64   `json:"ttfb_ms"`
	Tasks     int       `json:"tasks"`
	Active    int       `json:"active"`
	Completed int64     `json:"completed_total"`
	Failed    int64     `json:"failed_total"`
}

// VariantSpec is the metadata declared by the manifest for a variant.
type VariantSpec struct {
	Bandwidth       int     `json:"bandwidth,omitempty"`
	AvgBandwidth    int     `json:"avg_bandwidth,omitempty"`
	Width           int     `json:"width,omitempty"`
	Height          int     `json:"height,omitempty"`
	FrameRate       float64 `json:"frame_rate,omitempty"`
	Codecs          string  `json:"codecs,omitempty"`
	Mime            string  `json:"mime,omitempty"`
	Lang            string  `json:"lang,omitempty"`
	Group           string  `json:"group,omitempty"`
	Role            string  `json:"role,omitempty"`
	SampleRate      int     `json:"sample_rate,omitempty"`
	Channels        int     `json:"channels,omitempty"`
	PeriodID        string  `json:"period_id,omitempty"`
	AdaptationSetID string  `json:"adaptation_set_id,omitempty"`
	Template        string  `json:"template,omitempty"`
	InitURL         string  `json:"init_url,omitempty"`
	AvailabilityOff float64 `json:"availability_offset,omitempty"`
	AvailabilityCmp bool    `json:"availability_complete"`
	DRM             string  `json:"drm,omitempty"`
	TargetDuration  float64 `json:"target_duration,omitempty"`
	ThumbnailTile   string  `json:"thumbnail_tile,omitempty"`
}

// VariantSnapshot is the UI/report representation of a variant.
type VariantSnapshot struct {
	ID            string        `json:"id"`
	Name          string        `json:"name"`
	Protocol      string        `json:"protocol"`
	Kind          string        `json:"kind"` // video, audio, subtitle, muxed, iframe
	URL           string        `json:"url"`
	PlaylistURL   string        `json:"playlist_url,omitempty"`
	Declared      VariantSpec   `json:"declared"`
	Status        string        `json:"status"` // pending, active, waiting, done, error
	Message       string        `json:"message,omitempty"`
	Live          bool          `json:"live"`
	Target        int           `json:"target"`
	Discovered    int           `json:"discovered"`
	Scheduled     int           `json:"scheduled"`
	Completed     int           `json:"completed"`
	Failed        int           `json:"failed"`
	Valid         int           `json:"valid"`
	Active        int           `json:"active"`
	Bytes         int64         `json:"bytes"`
	SpeedBps      float64       `json:"speed_bps"`
	AvgTTFBMs     float64       `json:"avg_ttfb_ms"`
	AvgSpeedBps   float64       `json:"avg_speed_bps"`
	MediaDuration float64       `json:"media_duration"`
	Frames        int64         `json:"frames"`
	Keyframes     int64         `json:"keyframes"`
	BFrames       int64         `json:"bframes"`
	FPS           float64       `json:"fps"`
	VideoCodec    string        `json:"video_codec,omitempty"`
	AudioCodec    string        `json:"audio_codec,omitempty"`
	Container     string        `json:"container,omitempty"`
	Width         int           `json:"width,omitempty"`
	Height        int           `json:"height,omitempty"`
	BitDepth      int           `json:"bit_depth,omitempty"`
	HDR           string        `json:"hdr,omitempty"`
	Channels      int           `json:"channels,omitempty"`
	SampleRate    int           `json:"sample_rate,omitempty"`
	HasBFrames    bool          `json:"has_bframes"`
	KeyframeFirst bool          `json:"keyframe_first"`
	Encrypted     bool          `json:"encrypted,omitempty"`
	Encryption    string        `json:"encryption,omitempty"`
	LCEVC         bool          `json:"lcevc,omitempty"`
	Parts         int           `json:"parts"`
	Prefetches    int           `json:"prefetches"`
	LatencyMs     float64       `json:"latency_ms,omitempty"`
	Warnings      int           `json:"warnings"`
	Errors        int           `json:"errors"`
	Interrupted   bool          `json:"interrupted,omitempty"`
	Playlist      *ManifestInfo `json:"playlist,omitempty"`
	LastUpdate    time.Time     `json:"last_update"`
	BpsHistory    []float64     `json:"-"`
	TTFBHistory   []float64     `json:"-"`
	Bps15s        float64       `json:"bps_15s,omitempty"`
}

// CodecSummary aggregates observed codecs across variants.
type CodecSummary struct {
	Video       []string `json:"video,omitempty"`
	Audio       []string `json:"audio,omitempty"`
	Containers  []string `json:"containers,omitempty"`
	Resolutions []string `json:"resolutions,omitempty"`
	FPS         []string `json:"fps,omitempty"`
	Formats     []string `json:"formats,omitempty"`
}

// Stats aggregates engine counters.
type Stats struct {
	Variants        int     `json:"variants"`
	ActiveTasks     int     `json:"active_tasks"`
	Queued          int     `json:"queued"`
	Scheduled       int64   `json:"scheduled"`
	Completed       int64   `json:"completed"`
	Failed          int64   `json:"failed"`
	Valid           int64   `json:"valid"`
	Invalid         int64   `json:"invalid"`
	Inits           int64   `json:"inits"`
	Segments        int64   `json:"segments"`
	Parts           int64   `json:"parts"`
	Prefetches      int64   `json:"prefetches"`
	Bytes           int64   `json:"bytes"`
	SpeedBps        float64 `json:"speed_bps"`
	PeakSpeedBps    float64 `json:"peak_speed_bps"`
	AvgSpeedBps     float64 `json:"avg_speed_bps"`
	TTFBP50Ms       float64 `json:"ttfb_p50_ms"`
	TTFBP95Ms       float64 `json:"ttfb_p95_ms"`
	TTFBAvgMs       float64 `json:"ttfb_avg_ms"`
	TasksPerSec     float64 `json:"tasks_per_sec"`
	Frames          int64   `json:"frames"`
	Keyframes       int64   `json:"keyframes"`
	BFrames         int64   `json:"bframes"`
	PlaylistFetches int64   `json:"playlist_fetches"`
	PlaylistErrors  int64   `json:"playlist_errors"`
	StreamingTasks  int64   `json:"streaming_tasks"`
	EncryptedTasks  int64   `json:"encrypted_tasks"`
}

// Health is a compact scoring summary.
type Health struct {
	Score    int    `json:"score"`
	Label    string `json:"label"`
	Checks   int    `json:"checks"`
	Passed   int    `json:"passed"`
	Warnings int    `json:"warnings"`
	Errors   int    `json:"errors"`
}

// StreamHead summarizes the probed stream.
type StreamHead struct {
	URL        string  `json:"url"`
	FinalURL   string  `json:"final_url,omitempty"`
	Protocol   string  `json:"protocol"` // HLS, LL-HLS, LHLS, DASH, LL-DASH
	Mode       string  `json:"mode"`     // live, vod
	Title      string  `json:"title,omitempty"`
	Live       bool    `json:"live"`
	LowLatency bool    `json:"low_latency"`
	Chunked    bool    `json:"chunked"`
	Encrypted  bool    `json:"encrypted"`
	DRM        string  `json:"drm,omitempty"`
	LatencyMs  float64 `json:"latency_ms,omitempty"`
}

// ABRLadderEntry is one measured/declared rendition in an adaptive bitrate ladder.
type ABRLadderEntry struct {
	Group              string  `json:"group,omitempty"`
	GroupLabel         string  `json:"group_label,omitempty"`
	Rank               int     `json:"rank"`
	VariantID          string  `json:"variant_id"`
	VariantName        string  `json:"variant_name"`
	Kind               string  `json:"kind,omitempty"`
	Width              int     `json:"width,omitempty"`
	Height             int     `json:"height,omitempty"`
	FPS                float64 `json:"fps,omitempty"`
	Codec              string  `json:"codec,omitempty"`
	Container          string  `json:"container,omitempty"`
	HDR                string  `json:"hdr,omitempty"`
	DeclaredBandwidth  int     `json:"declared_bandwidth,omitempty"`
	DeclaredAvgBand    int     `json:"declared_avg_bandwidth,omitempty"`
	MeasuredBitrateBps float64 `json:"measured_bitrate_bps,omitempty"`
	MeasuredRatio      float64 `json:"measured_ratio,omitempty"`
	Bytes              int64   `json:"bytes,omitempty"`
	MediaDurationSec   float64 `json:"media_duration_sec,omitempty"`
	Segments           int     `json:"segments,omitempty"`
	Keyframes          int64   `json:"keyframes,omitempty"`
	BFrames            int64   `json:"bframes,omitempty"`
	KeyframeInterval   float64 `json:"keyframe_interval,omitempty"`
	KeyframeFirst      bool    `json:"keyframe_first,omitempty"`
	Encrypted          bool    `json:"encrypted,omitempty"`
	Failed             int     `json:"failed,omitempty"`
	Errors             int     `json:"errors,omitempty"`
	Warnings           int     `json:"warnings,omitempty"`
}

// ABRCheck is a ladder validation finding (warn/info).
type ABRCheck struct {
	Severity   string `json:"severity"`
	Code       string `json:"code"`
	Group      string `json:"group,omitempty"`
	GroupLabel string `json:"group_label,omitempty"`
	VariantID  string `json:"variant_id,omitempty"`
	Message    string `json:"message"`
}

// ABRReport summarizes adaptive bitrate ladder validation across variants.
type ABRReport struct {
	Ladder     []ABRLadderEntry `json:"ladder,omitempty"`
	Checks     []ABRCheck       `json:"checks,omitempty"`
	Groups     int              `json:"groups,omitempty"`
	TotalRungs int              `json:"total_rungs,omitempty"`
	Warnings   int              `json:"warnings,omitempty"`
	Infos      int              `json:"infos,omitempty"`
	Score      int              `json:"score"`
	Label      string           `json:"label,omitempty"`
	Summary    string           `json:"summary,omitempty"`
}

// PreviewFrame is a captured image/thumbnail (or subtitle/text) cartridge that
// the UI can render in the terminal. Data holds the original image bytes and is
// omitted from JSON exports; metadata remains serialisable.
type PreviewFrame struct {
	ID          string  `json:"id"`
	VariantID   string  `json:"variant_id,omitempty"`
	VariantName string  `json:"variant_name,omitempty"`
	Kind        string  `json:"kind,omitempty"` // image, text
	URL         string  `json:"url,omitempty"`
	Mime        string  `json:"mime,omitempty"`
	Sequence    int64   `json:"sequence,omitempty"`
	PartIndex   int     `json:"part_index,omitempty"`
	Width       int     `json:"width,omitempty"`
	Height      int     `json:"height,omitempty"`
	TileCols    int     `json:"tile_cols,omitempty"`
	TileRows    int     `json:"tile_rows,omitempty"`
	Bytes       int64   `json:"bytes,omitempty"`
	Label       string  `json:"label,omitempty"`
	StartSec    float64 `json:"start_sec,omitempty"`
	EndSec      float64 `json:"end_sec,omitempty"`
	Text        string  `json:"text,omitempty"`
	Data        []byte  `json:"-"`
}

// ConformanceCheck is one Apple HLS / DASH-IF compliance checklist item
// evaluated from the observed snapshot.
type ConformanceCheck struct {
	Spec        string `json:"spec"` // HLS, DASH-IF, Common
	ID          string `json:"id"`
	Requirement string `json:"requirement"`
	Status      string `json:"status"` // pass, warn, fail, info, n/a, pending
	Detail      string `json:"detail,omitempty"`
}

// ConformanceReport is the aggregated compliance checklist.
type ConformanceReport struct {
	Checks        []ConformanceCheck `json:"checks,omitempty"`
	Passed        int                `json:"passed"`
	Warnings      int                `json:"warnings"`
	Failed        int                `json:"failed"`
	Info          int                `json:"info"`
	NotApplicable int                `json:"not_applicable"`
	Pending       int                `json:"pending"`
	Score         int                `json:"score"`
	Summary       string             `json:"summary,omitempty"`
}

// Snapshot is an immutable-ish copy of the engine state for the UI.
type Snapshot struct {
	Version     uint64            `json:"version"`
	Now         time.Time         `json:"now"`
	StartedAt   time.Time         `json:"started_at"`
	ElapsedMs   float64           `json:"elapsed_ms"`
	Status      string            `json:"status"` // starting, running, complete, stopped, error
	Error       string            `json:"error,omitempty"`
	Head        StreamHead        `json:"head"`
	Stats       Stats             `json:"stats"`
	Health      Health            `json:"health"`
	Features    []Feature         `json:"features"`
	Codecs      CodecSummary      `json:"codecs"`
	Variants    []VariantSnapshot `json:"variants"`
	Segments    []SegmentResult   `json:"segments"`
	Active      []ActiveDownload  `json:"active"`
	Issues      []Issue           `json:"issues"`
	Manifests   []*ManifestInfo   `json:"manifests"`
	Series      []TimePoint       `json:"series"`
	Options     OptionsView       `json:"options"`
	ABR         ABRReport         `json:"abr"`
	Conformance ConformanceReport `json:"conformance"`
	Previews    []PreviewFrame    `json:"previews,omitempty"`
}

// OptionsView is the subset of options displayed in the UI/report.
type OptionsView struct {
	Segments    int     `json:"segments"`
	Concurrency int     `json:"concurrency"`
	DurationSec float64 `json:"duration_sec,omitempty"`
	Prefetch    bool    `json:"prefetch"`
	MaxBytes    int64   `json:"max_segment_bytes"`
	Insecure    bool    `json:"insecure,omitempty"`
}

// Report is the JSON export document.
type Report struct {
	GeneratedAt time.Time `json:"generated_at"`
	Snapshot    Snapshot  `json:"probe"`
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}

func ftoa(f float64, prec int) string {
	// small local formatter to avoid importing strconv in hot display code
	if f == 0 {
		return "0"
	}
	neg := f < 0
	if neg {
		f = -f
	}
	scale := 1.0
	for i := 0; i < prec; i++ {
		scale *= 10
	}
	rounded := int64(f*scale + 0.5)
	ip := rounded / int64(scale)
	fp := rounded % int64(scale)
	s := itoa(int(ip))
	if prec > 0 {
		frac := itoa(int(fp))
		for len(frac) < prec {
			frac = "0" + frac
		}
		s += "." + frac
	}
	if neg {
		s = "-" + s
	}
	return s
}
