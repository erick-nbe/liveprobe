// Package hls implements a native parser for HLS / LL-HLS / LHLS playlists.
package hls

import (
	"fmt"
	"math"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"
)

// ByteRange represents an HTTP byte range.
type ByteRange struct {
	Offset int64 `json:"offset"`
	Length int64 `json:"length"`
}

// String renders the HTTP Range header value.
func (b *ByteRange) String() string {
	if b == nil {
		return ""
	}
	if b.Length <= 0 {
		return fmt.Sprintf("bytes=%d-", b.Offset)
	}
	return fmt.Sprintf("bytes=%d-%d", b.Offset, b.Offset+b.Length-1)
}

// Key is an EXT-X-KEY / EXT-X-SESSION-KEY state.
type Key struct {
	Method            string `json:"method"`
	URI               string `json:"uri,omitempty"`
	IV                string `json:"iv,omitempty"`
	KeyFormat         string `json:"keyformat,omitempty"`
	KeyFormatVersions string `json:"keyformat_versions,omitempty"`
}

// Map is an EXT-X-MAP initialisation section.
type Map struct {
	URI       string     `json:"uri"`
	ByteRange *ByteRange `json:"byte_range,omitempty"`
	Key       *Key       `json:"key,omitempty"`
}

// ServerControl is EXT-X-SERVER-CONTROL.
type ServerControl struct {
	CanBlockReload    bool
	CanSkipUntil      float64
	CanSkipDateRanges bool
	HoldBack          float64
	PartHoldBack      float64
}

// Start is EXT-X-START.
type Start struct {
	TimeOffset float64
	Precise    bool
}

// Part is an LL-HLS partial segment (EXT-X-PART).
type Part struct {
	URI             string     `json:"uri"`
	Duration        float64    `json:"duration"`
	Sequence        int64      `json:"sequence"`
	PartIndex       int        `json:"part_index"`
	Independent     bool       `json:"independent,omitempty"`
	ByteRange       *ByteRange `json:"byte_range,omitempty"`
	Gap             bool       `json:"gap,omitempty"`
	Map             *Map       `json:"map,omitempty"`
	Key             *Key       `json:"key,omitempty"`
	ProgramDateTime time.Time  `json:"program_date_time,omitempty"`
	Discontinuity   bool       `json:"discontinuity,omitempty"`
	IsPrefetch      bool       `json:"is_prefetch,omitempty"`
	IsHint          bool       `json:"is_hint,omitempty"`
	HintLimited     bool       `json:"hint_limited,omitempty"`
}

// Tiles describes an EXT-X-TILES image archive grid (Image Media Playlist
// specification v0.4): RESOLUTION is the single-tile pixel size, LAYOUT is
// columns x rows and DURATION is the display duration of each tile.
type Tiles struct {
	Resolution string  `json:"resolution,omitempty"`
	Width      int     `json:"width,omitempty"`
	Height     int     `json:"height,omitempty"`
	Layout     string  `json:"layout,omitempty"`
	Cols       int     `json:"cols,omitempty"`
	Rows       int     `json:"rows,omitempty"`
	Duration   float64 `json:"duration,omitempty"`
}

// Segment is a full media segment.
type Segment struct {
	URI             string     `json:"uri"`
	Duration        float64    `json:"duration"`
	Title           string     `json:"title,omitempty"`
	Sequence        int64      `json:"sequence"`
	Discontinuity   bool       `json:"discontinuity,omitempty"`
	ProgramDateTime time.Time  `json:"program_date_time,omitempty"`
	ByteRange       *ByteRange `json:"byte_range,omitempty"`
	Map             *Map       `json:"map,omitempty"`
	Key             *Key       `json:"key,omitempty"`
	Parts           []Part     `json:"parts,omitempty"`
	BitrateKbps     int        `json:"bitrate_kbps,omitempty"`
	Gap             bool       `json:"gap,omitempty"`
	IsPrefetch      bool       `json:"is_prefetch,omitempty"`
	Tiles           *Tiles     `json:"tiles,omitempty"`
}

// Prefetch is a legacy LHLS EXT-X-PREFETCH item.
type Prefetch struct {
	URI           string `json:"uri"`
	Discontinuity bool   `json:"discontinuity,omitempty"`
}

// PreloadHint is EXT-X-PRELOAD-HINT.
type PreloadHint struct {
	Type          string
	URI           string
	RangeStart    int64
	HasRangeStart bool
	RangeLength   int64
	HasRangeLen   bool
	Tag           string
}

// RenditionReport is EXT-X-RENDITION-REPORT.
type RenditionReport struct {
	URI      string
	LastMSN  int64
	HasMSN   bool
	LastPart int
	HasPart  bool
}

// DateRange is a typed EXT-X-DATERANGE entry (RFC 8216bis 4.4.5.1).
// Interstitial models the attributes of an EXT-X-DATERANGE tag with CLASS
// "com.apple.hls.interstitial" (RFC 8216bis Appendix D).
type Interstitial struct {
	AssetURI               string   `json:"asset_uri,omitempty"`
	AssetList              string   `json:"asset_list,omitempty"`
	ResumeOffset           float64  `json:"resume_offset,omitempty"`
	HasResumeOffset        bool     `json:"has_resume_offset,omitempty"`
	PlayoutLimit           float64  `json:"playout_limit,omitempty"`
	HasPlayoutLimit        bool     `json:"has_playout_limit,omitempty"`
	Snap                   []string `json:"snap,omitempty"`
	Restrict               []string `json:"restrict,omitempty"`
	ContentMayVary         string   `json:"content_may_vary,omitempty"`
	TimelineOccupies       string   `json:"timeline_occupies,omitempty"`
	TimelineStyle          string   `json:"timeline_style,omitempty"`
	SkipControlOffset      int      `json:"skip_control_offset,omitempty"`
	HasSkipControlOffset   bool     `json:"has_skip_control_offset,omitempty"`
	SkipControlDuration    int      `json:"skip_control_duration,omitempty"`
	HasSkipControlDuration bool     `json:"has_skip_control_duration,omitempty"`
	SkipControlLabelID     string   `json:"skip_control_label_id,omitempty"`
}

type DateRange struct {
	ID              string            `json:"id"`
	Class           string            `json:"class,omitempty"`
	StartDate       time.Time         `json:"start_date,omitempty"`
	HasStart        bool              `json:"has_start,omitempty"`
	EndDate         time.Time         `json:"end_date,omitempty"`
	HasEnd          bool              `json:"has_end,omitempty"`
	Duration        float64           `json:"duration,omitempty"`
	HasDuration     bool              `json:"has_duration,omitempty"`
	PlannedDuration float64           `json:"planned_duration,omitempty"`
	HasPlanned      bool              `json:"has_planned,omitempty"`
	EndOnNext       bool              `json:"end_on_next,omitempty"`
	SCTE35Cmd       string            `json:"scte35_cmd,omitempty"`
	SCTE35Out       string            `json:"scte35_out,omitempty"`
	SCTE35In        string            `json:"scte35_in,omitempty"`
	Cue             string            `json:"cue,omitempty"`
	Interstitial    *Interstitial     `json:"interstitial,omitempty"`
	ClientAttrs     map[string]string `json:"client_attrs,omitempty"`
	Raw             string            `json:"raw,omitempty"`
}

// MediaPlaylist is a parsed HLS media playlist.
type MediaPlaylist struct {
	Version               int
	TargetDuration        float64
	MediaSequence         int64
	DiscontinuitySequence int64
	PlaylistType          string
	EndList               bool
	IndependentSegments   bool
	IFramesOnly           bool
	ImagesOnly            bool
	Start                 *Start
	ServerControl         *ServerControl
	PartTarget            float64
	HasPartInfo           bool
	SkipSegments          int
	RemovedDateRanges     []string
	HoldBack              float64
	Segments              []Segment
	TrailingParts         []Part
	Prefetch              []Prefetch
	PrefetchTag           string
	TwitchLiveSequence    int64
	TwitchElapsedSecs     float64
	TwitchTotalSecs       float64
	PreloadHints          []PreloadHint
	RenditionReports      []RenditionReport
	Map                   *Map
	Keys                  []*Key
	DateRanges            []DateRange
	UnknownTags           []string
	Defines               map[string]string
	LastPDT               time.Time
	LastPDTEnd            time.Time
	BaseURL               string
	Raw                   string
}

// Live reports whether the playlist is a live (non-VOD) playlist.
func (p *MediaPlaylist) Live() bool {
	if p.PlaylistType == "VOD" {
		return false
	}
	return !p.EndList
}

// HasParts reports whether the playlist contains LL-HLS parts/hints.
func (p *MediaPlaylist) HasParts() bool {
	if p.PartTarget > 0 || p.ServerControl != nil || len(p.TrailingParts) > 0 || len(p.PreloadHints) > 0 {
		return true
	}
	for _, s := range p.Segments {
		if len(s.Parts) > 0 {
			return true
		}
	}
	return false
}

// LastSequence returns the media sequence of the newest full segment.
func (p *MediaPlaylist) LastSequence() int64 {
	msn := p.MediaSequence + int64(p.SkipSegments) + int64(len(p.Segments)) - 1
	for _, part := range p.TrailingParts {
		if part.Sequence > msn {
			msn = part.Sequence
		}
	}
	return msn
}

// Media is an EXT-X-MEDIA rendition.
type Media struct {
	Type              string
	URI               string
	GroupID           string
	Name              string
	Language          string
	AssocLanguage     string
	Default           bool
	AutoSelect        bool
	Forced            bool
	InstreamID        string
	Channels          string
	BitDepth          int
	SampleRate        int
	Characteristics   string
	StableRenditionID string
}

// Variant is an EXT-X-STREAM-INF entry.
type Variant struct {
	URI                string
	Bandwidth          int
	AvgBandwidth       int
	Width              int
	Height             int
	Resolution         string
	FrameRate          float64
	Score              float64
	Codecs             string
	SupplementalCodecs string
	Audio              string
	Video              string
	Subtitles          string
	ClosedCaptions     string
	ProgramID          int
	VideoRange         string
	HDCPLevel          string
	AllowedCPC         string
	ReqVideoLayout     string
	PathwayID          string
	StableVariantID    string
}

// IFrameVariant is EXT-X-I-FRAME-STREAM-INF.
type IFrameVariant struct {
	URI                string
	Bandwidth          int
	Width              int
	Height             int
	Codecs             string
	SupplementalCodecs string
	Video              string
	Score              float64
	HDCPLevel          string
	AllowedCPC         string
	ReqVideoLayout     string
	PathwayID          string
	StableVariantID    string
}

// ImageVariant is EXT-X-IMAGE-STREAM-INF (Image Media Playlist spec v0.4).
type ImageVariant struct {
	URI          string
	Bandwidth    int
	AvgBandwidth int
	Width        int
	Height       int
	Resolution   string
	Codecs       string
	Video        string
}

// ContentSteering is EXT-X-CONTENT-STEERING in a multivariant playlist.
type ContentSteering struct {
	ServerURI string
	PathwayID string
	Raw       string
}

// DefaultPathwayID is the pathway attributed to Variant Streams that do not
// carry a PATHWAY-ID attribute (HLS Content Steering spec: ".").
const DefaultPathwayID = "."

// Pathway returns the effective pathway ID of a Variant Stream.
func (v Variant) Pathway() string {
	if v.PathwayID == "" {
		return DefaultPathwayID
	}
	return v.PathwayID
}

// Pathway returns the effective pathway ID of an I-frame Variant Stream.
func (v IFrameVariant) Pathway() string {
	if v.PathwayID == "" {
		return DefaultPathwayID
	}
	return v.PathwayID
}

// Master is a parsed HLS master playlist.
type Master struct {
	Version             int
	IndependentSegments bool
	Start               *Start
	SessionData         map[string]string
	SessionKeys         []*Key
	Media               []Media
	Variants            []Variant
	IFrameVariants      []IFrameVariant
	ImageVariants       []ImageVariant
	Steering            *ContentSteering
	Defines             map[string]string
	ImportedVars        map[string]string
	BaseURL             string
	Raw                 string
}

// IsMasterContent quickly detects whether raw playlist text is a master
// playlist (true) or media playlist (false).
func IsMasterContent(raw string) bool {
	hasStreamInf := false
	hasMediaTag := false
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "#EXT-X-STREAM-INF:"), strings.HasPrefix(line, "#EXT-X-I-FRAME-STREAM-INF:"), strings.HasPrefix(line, "#EXT-X-IMAGE-STREAM-INF:"), strings.HasPrefix(line, "#EXT-X-CONTENT-STEERING:"):
			hasStreamInf = true
		case strings.HasPrefix(line, "#EXT-X-MEDIA:"):
			hasMediaTag = true
		case strings.HasPrefix(line, "#EXTINF:"), strings.HasPrefix(line, "#EXT-X-TARGETDURATION:"), strings.HasPrefix(line, "#EXT-X-PART:"):
			return false
		}
	}
	return hasStreamInf || hasMediaTag
}

// ParseAttrs parses an HLS attribute list with quoted values.
func ParseAttrs(s string) map[string]string {
	out := map[string]string{}
	i := 0
	n := len(s)
	for i < n {
		for i < n && (s[i] == ' ' || s[i] == ',' || s[i] == '\t') {
			i++
		}
		if i >= n {
			break
		}
		start := i
		for i < n && s[i] != '=' && s[i] != ',' {
			i++
		}
		key := strings.TrimSpace(s[start:i])
		if i >= n || s[i] != '=' {
			// skip token
			for i < n && s[i] != ',' {
				i++
			}
			continue
		}
		i++ // =
		var val string
		if i < n && s[i] == '"' {
			i++
			vs := i
			for i < n && s[i] != '"' {
				if s[i] == '\\' && i+1 < n {
					i += 2
					continue
				}
				i++
			}
			val = s[vs:i]
			if i < n && s[i] == '"' {
				i++
			}
		} else {
			vs := i
			for i < n && s[i] != ',' {
				i++
			}
			val = strings.TrimSpace(s[vs:i])
		}
		if key != "" {
			out[key] = val
		}
		for i < n && s[i] != ',' {
			i++
		}
	}
	return out
}

// substituteAttrs applies EXT-X-DEFINE variable substitution to quoted-string
// attribute values on a parsed tag line. Variable names on EXT-X-DEFINE itself
// (NAME/IMPORT/QUERYPARAM) are identifiers and are never substituted.
func substituteAttrs(tag string, attrs map[string]string, vars map[string]string) {
	if len(vars) == 0 {
		return
	}
	for k, v := range attrs {
		if tag == "#EXT-X-DEFINE" && (k == "NAME" || k == "IMPORT" || k == "QUERYPARAM") {
			continue
		}
		if strings.Contains(v, "{$") || strings.Contains(v, "${") {
			attrs[k] = Substitute(v, vars)
		}
	}
}

// Substitute applies EXT-X-DEFINE variable substitution. RFC 8216bis
// defines the Variable Reference syntax as "{$name}" (0x7B 0x24); the legacy
// "${name}" form is also accepted for compatibility with older playlists.
func Substitute(s string, vars map[string]string) string {
	if len(vars) == 0 || (!strings.Contains(s, "{$") && !strings.Contains(s, "${")) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		if i+1 < len(s) && ((s[i] == '{' && s[i+1] == '$') || (s[i] == '$' && s[i+1] == '{')) {
			end := strings.IndexByte(s[i+2:], '}')
			if end >= 0 {
				name := s[i+2 : i+2+end]
				if v, ok := vars[name]; ok {
					b.WriteString(v)
					i = i + 2 + end + 1
					continue
				}
			}
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

// Resolve resolves ref against base.
func Resolve(base, ref string) string {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return ""
	}
	if strings.HasPrefix(ref, "data:") {
		return ref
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

func atoiDefault(s string, def int) int {
	if s == "" {
		return def
	}
	v, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil {
		return def
	}
	return v
}

func atofDefault(s string, def float64) float64 {
	if s == "" {
		return def
	}
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil {
		return def
	}
	return v
}

func parseResolution(s string) (int, int) {
	parts := strings.SplitN(strings.ToLower(strings.TrimSpace(s)), "x", 2)
	if len(parts) != 2 {
		return 0, 0
	}
	return atoiDefault(parts[0], 0), atoiDefault(parts[1], 0)
}

func parseBoolAttr(s string) bool { return strings.EqualFold(s, "YES") || strings.EqualFold(s, "TRUE") }

func defineVars(attrs map[string]string, vars map[string]string, base string) {
	if n := attrs["NAME"]; n != "" {
		vars[n] = Substitute(attrs["VALUE"], vars)
	}
	if q := attrs["QUERYPARAM"]; q != "" {
		if bu, err := url.Parse(base); err == nil {
			if v := bu.Query().Get(q); v != "" {
				vars[q] = v
			}
		}
	}
}

// ParseMaster parses a master playlist.
func ParseMaster(raw, baseURL string) (*Master, error) {
	m := &Master{Version: 1, SessionData: map[string]string{}, Defines: map[string]string{}, ImportedVars: map[string]string{}, BaseURL: baseURL, Raw: raw}
	vars := m.Defines
	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	var pendingVariant *Variant
	for _, rawLine := range lines {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		if !strings.HasPrefix(line, "#") {
			if pendingVariant != nil {
				pendingVariant.URI = Resolve(baseURL, Substitute(line, vars))
				m.Variants = append(m.Variants, *pendingVariant)
				pendingVariant = nil
			}
			continue
		}
		if strings.HasPrefix(line, "#EXT") {
			tag, attrStr := splitTag(line)
			attrs := ParseAttrs(attrStr)
			substituteAttrs(tag, attrs, vars)
			switch tag {
			case "#EXT-X-VERSION":
				m.Version = atoiDefault(strings.TrimSpace(attrStr), 1)
			case "#EXT-X-INDEPENDENT-SEGMENTS":
				m.IndependentSegments = true
			case "#EXT-X-START":
				m.Start = &Start{TimeOffset: atofDefault(attrs["TIME-OFFSET"], 0), Precise: parseBoolAttr(attrs["PRECISE"])}
			case "#EXT-X-DEFINE":
				defineVars(attrs, vars, baseURL)
			case "#EXT-X-SESSION-DATA":
				id := attrs["DATA-ID"]
				if id != "" {
					v := Substitute(attrs["VALUE"], vars)
					if v == "" {
						v = attrs["URI"]
					}
					m.SessionData[id] = v
				}
			case "#EXT-X-SESSION-KEY":
				k := keyFromAttrs(attrs, baseURL, vars)
				m.SessionKeys = append(m.SessionKeys, k)
			case "#EXT-X-MEDIA":
				med := Media{
					Type: attrs["TYPE"], GroupID: attrs["GROUP-ID"], Name: attrs["NAME"],
					Language: attrs["LANGUAGE"], AssocLanguage: attrs["ASSOC-LANGUAGE"],
					Default: parseBoolAttr(attrs["DEFAULT"]), AutoSelect: parseBoolAttr(attrs["AUTOSELECT"]),
					Forced: parseBoolAttr(attrs["FORCED"]), InstreamID: attrs["INSTREAM-ID"],
					Channels: attrs["CHANNELS"], BitDepth: atoiDefault(attrs["BIT-DEPTH"], 0),
					SampleRate: atoiDefault(attrs["SAMPLE-RATE"], 0), Characteristics: attrs["CHARACTERISTICS"],
					StableRenditionID: attrs["STABLE-RENDITION-ID"],
				}
				if u := attrs["URI"]; u != "" {
					med.URI = Resolve(baseURL, Substitute(u, vars))
				}
				m.Media = append(m.Media, med)
			case "#EXT-X-STREAM-INF":
				v := Variant{
					Bandwidth: atoiDefault(attrs["BANDWIDTH"], 0), AvgBandwidth: atoiDefault(attrs["AVERAGE-BANDWIDTH"], 0),
					FrameRate: atofDefault(attrs["FRAME-RATE"], 0), Score: atofDefault(attrs["SCORE"], 0),
					Codecs: Substitute(attrs["CODECS"], vars), SupplementalCodecs: Substitute(attrs["SUPPLEMENTAL-CODECS"], vars),
					Audio: attrs["AUDIO"], Video: attrs["VIDEO"], Subtitles: attrs["SUBTITLES"],
					ClosedCaptions: attrs["CLOSED-CAPTIONS"], ProgramID: atoiDefault(attrs["PROGRAM-ID"], 0),
					Resolution: attrs["RESOLUTION"], VideoRange: attrs["VIDEO-RANGE"],
					HDCPLevel: attrs["HDCP-LEVEL"], AllowedCPC: attrs["ALLOWED-CPC"],
					ReqVideoLayout: attrs["REQ-VIDEO-LAYOUT"],
					PathwayID:      Substitute(attrs["PATHWAY-ID"], vars), StableVariantID: Substitute(attrs["STABLE-VARIANT-ID"], vars),
				}
				v.Width, v.Height = parseResolution(attrs["RESOLUTION"])
				pendingVariant = &v
			case "#EXT-X-CONTENT-STEERING":
				server := Substitute(attrs["SERVER-URI"], vars)
				if server != "" && !strings.HasPrefix(strings.ToLower(server), "data:") {
					server = Resolve(baseURL, server)
				}
				m.Steering = &ContentSteering{
					ServerURI: server, PathwayID: Substitute(attrs["PATHWAY-ID"], vars), Raw: line,
				}
			case "#EXT-X-I-FRAME-STREAM-INF":
				w, h := parseResolution(attrs["RESOLUTION"])
				iv := IFrameVariant{
					Bandwidth: atoiDefault(attrs["BANDWIDTH"], 0), Width: w, Height: h,
					Codecs: Substitute(attrs["CODECS"], vars), SupplementalCodecs: Substitute(attrs["SUPPLEMENTAL-CODECS"], vars),
					Video: attrs["VIDEO"], Score: atofDefault(attrs["SCORE"], 0),
					HDCPLevel: attrs["HDCP-LEVEL"], AllowedCPC: attrs["ALLOWED-CPC"],
					ReqVideoLayout: attrs["REQ-VIDEO-LAYOUT"],
					PathwayID:      Substitute(attrs["PATHWAY-ID"], vars), StableVariantID: Substitute(attrs["STABLE-VARIANT-ID"], vars),
				}
				if u := attrs["URI"]; u != "" {
					iv.URI = Resolve(baseURL, Substitute(u, vars))
				}
				m.IFrameVariants = append(m.IFrameVariants, iv)
			case "#EXT-X-IMAGE-STREAM-INF":
				w, h := parseResolution(attrs["RESOLUTION"])
				iv := ImageVariant{
					Bandwidth: atoiDefault(attrs["BANDWIDTH"], 0), AvgBandwidth: atoiDefault(attrs["AVERAGE-BANDWIDTH"], 0),
					Width: w, Height: h, Resolution: attrs["RESOLUTION"], Codecs: Substitute(attrs["CODECS"], vars),
					Video: attrs["VIDEO"],
				}
				if u := attrs["URI"]; u != "" {
					iv.URI = Resolve(baseURL, Substitute(u, vars))
					m.ImageVariants = append(m.ImageVariants, iv)
				}
			}
		}
	}
	// Make variables available for media playlists (EXT-X-DEFINE IMPORT).
	for k, v := range vars {
		m.ImportedVars[k] = v
	}
	return m, nil
}

func splitTag(line string) (string, string) {
	if i := strings.IndexByte(line, ':'); i >= 0 {
		return strings.ToUpper(strings.TrimSpace(line[:i])), line[i+1:]
	}
	return strings.ToUpper(strings.TrimSpace(line)), ""
}

func keyFromAttrs(attrs map[string]string, baseURL string, vars map[string]string) *Key {
	method := strings.ToUpper(attrs["METHOD"])
	if method == "" {
		method = "NONE"
	}
	k := &Key{Method: method, IV: attrs["IV"], KeyFormat: attrs["KEYFORMAT"], KeyFormatVersions: attrs["KEYFORMATVERSIONS"]}
	if u := attrs["URI"]; u != "" {
		k.URI = Resolve(baseURL, Substitute(u, vars))
	}
	if method == "NONE" {
		return nil
	}
	return k
}

func cloneKey(k *Key) *Key {
	if k == nil {
		return nil
	}
	cp := *k
	return &cp
}

func cloneMap(m *Map) *Map {
	if m == nil {
		return nil
	}
	cp := *m
	if m.ByteRange != nil {
		br := *m.ByteRange
		cp.ByteRange = &br
	}
	cp.Key = cloneKey(m.Key)
	return &cp
}

func parseByteRange(s string, lastEnd int64, hasLast bool) *ByteRange {
	s = strings.TrimSpace(strings.Trim(s, `"`))
	if s == "" {
		return nil
	}
	parts := strings.SplitN(s, "@", 2)
	length, err := strconv.ParseInt(strings.TrimSpace(parts[0]), 10, 64)
	if err != nil || length <= 0 {
		return nil
	}
	offset := int64(0)
	if len(parts) == 2 {
		off, err := strconv.ParseInt(strings.TrimSpace(parts[1]), 10, 64)
		if err != nil || off < 0 {
			return nil
		}
		offset = off
	} else if hasLast {
		offset = lastEnd
	}
	return &ByteRange{Offset: offset, Length: length}
}

var pdtLayouts = []string{
	time.RFC3339Nano,
	"2006-01-02T15:04:05.999999999-0700",
	"2006-01-02T15:04:05.999999999Z0700",
	"2006-01-02T15:04:05.999999999Z07:00",
	"2006-01-02T15:04:05Z07:00",
	"2006-01-02T15:04:05.999Z0700",
}

func parsePDT(s string) (time.Time, bool) {
	s = strings.TrimSpace(strings.Trim(s, `"`))
	for _, layout := range pdtLayouts {
		if t, err := time.Parse(layout, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// ParseMedia parses a media playlist. importedVars comes from the master's
// EXT-X-DEFINE (may be nil).
func ParseMedia(raw, baseURL string, importedVars map[string]string) (*MediaPlaylist, error) {
	p := &MediaPlaylist{Version: 1, Defines: map[string]string{}, BaseURL: baseURL, Raw: raw}
	vars := map[string]string{}
	for k, v := range importedVars {
		vars[k] = v
	}
	// Import variables are visible via EXT-X-DEFINE IMPORT in the playlist.
	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")

	// Pending state for the next segment.
	var (
		pendingDuration float64
		pendingTitle    string
		hasExtinf       bool
		pendingBR       *ByteRange
		pendingBRSet    bool
		pendingDisc     bool
		pendingGap      bool
		pendingPDT      time.Time
		pendingPDTSet   bool
		partPDTOffset   float64
		pendingParts    []Part
		currentMap      *Map
		currentKey      *Key
		currentBitrate  int
		currentPartSeq  int64 = -1
		nextMSN         int64
		lastSegEndPDT   time.Time
		pdtRunningSet   bool
		hasPendingPDT   bool
		prefetchDisc    bool
		lastRangeURI    string
		lastRangeEnd    int64
		haveLastRange   bool
		iFrameTag       bool
		pendingTiles    *Tiles
	)
	// We need MEDIA-SEQUENCE before computing MSNs; pre-scan.
	for _, l := range lines {
		l = strings.TrimSpace(l)
		if strings.HasPrefix(l, "#EXT-X-MEDIA-SEQUENCE:") {
			p.MediaSequence = int64(atoiDefault(strings.TrimSpace(strings.TrimPrefix(l, "#EXT-X-MEDIA-SEQUENCE:")), 0))
		}
		if strings.HasPrefix(l, "#EXT-X-DISCONTINUITY-SEQUENCE:") {
			p.DiscontinuitySequence = int64(atoiDefault(strings.TrimSpace(strings.TrimPrefix(l, "#EXT-X-DISCONTINUITY-SEQUENCE:")), 0))
		}
	}
	msn := p.MediaSequence

	rangeFor := func(uri string, br *ByteRange) *ByteRange {
		if br == nil {
			return nil
		}
		cp := *br
		if cp.Offset == 0 && lastRangeURI == uri && haveLastRange {
			cp.Offset = lastRangeEnd
		}
		lastRangeURI, lastRangeEnd, haveLastRange = uri, cp.Offset+cp.Length, true
		return &cp
	}

	for _, rawLine := range lines {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		if !strings.HasPrefix(line, "#") {
			// Segment URI line.
			uri := Resolve(baseURL, Substitute(line, vars))
			bitrateKbps := currentBitrate
			if pendingBR != nil {
				// EXT-X-BITRATE does not apply to segments with EXT-X-BYTERANGE.
				bitrateKbps = 0
			}
			seg := Segment{
				URI: uri, Duration: pendingDuration, Title: pendingTitle, Sequence: msn,
				Discontinuity: pendingDisc, ByteRange: rangeFor(uri, pendingBR),
				Map: cloneMap(currentMap), Key: cloneKey(currentKey), BitrateKbps: bitrateKbps,
				Gap: pendingGap, Tiles: pendingTiles,
			}
			// Attach pending parts (for this MSN).
			for i := range pendingParts {
				pendingParts[i].Sequence = msn
				pendingParts[i].PartIndex = i
				if pendingParts[i].PartIndex > 0 && pendingParts[i].ProgramDateTime.IsZero() && !seg.ProgramDateTime.IsZero() {
					// leave zero; engine can derive from segment PDT
				}
			}
			seg.Parts = append([]Part(nil), pendingParts...)
			if pendingPDTSet {
				seg.ProgramDateTime = pendingPDT
			} else if lastSegEndPDT.After(time.Time{}) && seg.Sequence == nextExpectedSequence(p, seg.Sequence) {
				seg.ProgramDateTime = lastSegEndPDT
			}
			if seg.ProgramDateTime.After(time.Time{}) {
				lastSegEndPDT = seg.ProgramDateTime.Add(time.Duration(seg.Duration * float64(time.Second)))
				pdtRunningSet = true
			}
			p.Segments = append(p.Segments, seg)
			msn++
			pendingParts = nil
			pendingDuration = 0
			pendingTitle = ""
			hasExtinf = false
			pendingBR = nil
			pendingBRSet = false
			pendingDisc = false
			pendingGap = false
			pendingPDT = time.Time{}
			pendingPDTSet = false
			pendingTiles = nil
			partPDTOffset = 0
			currentPartSeq = -1
			continue
		}
		if !strings.HasPrefix(line, "#EXT") {
			continue // comment
		}
		tag, attrStr := splitTag(line)
		attrs := ParseAttrs(attrStr)
		substituteAttrs(tag, attrs, vars)
		switch tag {
		case "#EXT-X-VERSION":
			p.Version = atoiDefault(strings.TrimSpace(attrStr), 1)
		case "#EXT-X-TARGETDURATION":
			p.TargetDuration = atofDefault(strings.TrimSpace(attrStr), 0)
		case "#EXT-X-PLAYLIST-TYPE":
			p.PlaylistType = strings.ToUpper(strings.TrimSpace(attrStr))
		case "#EXT-X-ENDLIST":
			p.EndList = true
		case "#EXT-X-INDEPENDENT-SEGMENTS":
			p.IndependentSegments = true
		case "#EXT-X-I-FRAMES-ONLY":
			p.IFramesOnly = true
		case "#EXT-X-IMAGES-ONLY":
			p.ImagesOnly = true
		case "#EXT-X-TILES":
			tl := &Tiles{
				Resolution: attrs["RESOLUTION"], Layout: strings.ToUpper(strings.TrimSpace(attrs["LAYOUT"])),
				Duration: atofDefault(attrs["DURATION"], 0),
			}
			tl.Width, tl.Height = parseResolution(attrs["RESOLUTION"])
			if parts := strings.Split(strings.ToLower(strings.TrimSpace(attrs["LAYOUT"])), "x"); len(parts) == 2 {
				tl.Cols = atoiDefault(parts[0], 0)
				tl.Rows = atoiDefault(parts[1], 0)
			}
			pendingTiles = tl
		case "#EXT-X-START":
			p.Start = &Start{TimeOffset: atofDefault(attrs["TIME-OFFSET"], 0), Precise: parseBoolAttr(attrs["PRECISE"])}
		case "#EXT-X-DEFINE":
			if imp := attrs["IMPORT"]; imp != "" {
				if v, ok := importedVars[imp]; ok {
					vars[imp] = v
					p.Defines[imp] = v
				}
			} else {
				defineVars(attrs, vars, baseURL)
				for k, v := range vars {
					p.Defines[k] = v
				}
			}
		case "#EXT-X-SERVER-CONTROL":
			sc := &ServerControl{
				CanBlockReload:    parseBoolAttr(attrs["CAN-BLOCK-RELOAD"]),
				CanSkipDateRanges: parseBoolAttr(attrs["CAN-SKIP-DATERANGES"]),
				HoldBack:          atofDefault(attrs["HOLD-BACK"], 0),
				PartHoldBack:      atofDefault(attrs["PART-HOLD-BACK"], 0),
			}
			if v, ok := attrs["CAN-SKIP-UNTIL"]; ok {
				sc.CanSkipUntil = atofDefault(v, 0)
			}
			p.ServerControl = sc
			p.HoldBack = sc.HoldBack
		case "#EXT-X-PART-INF":
			p.PartTarget = atofDefault(attrs["PART-TARGET"], 0)
			p.HasPartInfo = true
		case "#EXT-X-SKIP":
			n := atoiDefault(attrs["SKIPPED-SEGMENTS"], 0)
			if n > 0 {
				p.SkipSegments = n
				msn += int64(n)
				nextMSN += int64(n)
			}
			if v, ok := attrs["RECENTLY-REMOVED-DATERANGES"]; ok && v != "" {
				for _, id := range strings.Split(v, "\t") {
					if id != "" {
						p.RemovedDateRanges = append(p.RemovedDateRanges, id)
					}
				}
			}
		case "#EXTINF":
			// Duration may be followed by comma and title.
			dpart := attrStr
			if idx := strings.IndexByte(attrStr, ','); idx >= 0 {
				dpart = attrStr[:idx]
				pendingTitle = strings.TrimSpace(attrStr[idx+1:])
			}
			pendingDuration = atofDefault(strings.TrimSpace(dpart), 0)
			hasExtinf = true
		case "#EXT-X-BYTERANGE":
			br := parseByteRange(attrStr, 0, false)
			pendingBR = br
			pendingBRSet = br != nil
		case "#EXT-X-DISCONTINUITY":
			pendingDisc = true
		case "#EXT-X-GAP":
			pendingGap = true
		case "#EXT-X-PROGRAM-DATE-TIME":
			if t, ok := parsePDT(attrStr); ok {
				pendingPDT = t
				pendingPDTSet = true
				hasPendingPDT = true
				p.LastPDT = t
				p.LastPDTEnd = t
			}
		case "#EXT-X-BITRATE":
			currentBitrate = atoiDefault(strings.TrimSpace(attrStr), 0)
		case "#EXT-X-KEY":
			k := keyFromAttrs(attrs, baseURL, vars)
			currentKey = k
			if k != nil {
				p.Keys = append(p.Keys, k)
			}
		case "#EXT-X-MAP":
			mu := Resolve(baseURL, Substitute(attrs["URI"], vars))
			mp := &Map{URI: mu, Key: cloneKey(currentKey)}
			if brs := attrs["BYTERANGE"]; brs != "" {
				mp.ByteRange = parseByteRange(brs, 0, false)
			}
			currentMap = mp
			p.Map = cloneMap(mp)
		case "#EXT-X-PART":
			uri := Resolve(baseURL, Substitute(attrs["URI"], vars))
			part := Part{
				URI: uri, Duration: atofDefault(attrs["DURATION"], 0),
				Independent: parseBoolAttr(attrs["INDEPENDENT"]), Gap: parseBoolAttr(attrs["GAP"]),
				Map: cloneMap(currentMap), Key: cloneKey(currentKey),
				Discontinuity: pendingDisc,
			}
			if brs := attrs["BYTERANGE"]; brs != "" {
				part.ByteRange = rangeFor(uri, parseByteRange(brs, 0, false))
			}
			if pendingPDTSet {
				part.ProgramDateTime = pendingPDT.Add(time.Duration(partPDTOffset * float64(time.Second)))
				partPDTOffset += part.Duration
			}
			// Part numbering: parts for the current segment (msn) share it.
			_ = currentPartSeq
			pendingParts = append(pendingParts, part)
		case "#EXT-X-PREFETCH", "#EXT-X-TWITCH-PREFETCH":
			uri := Resolve(baseURL, Substitute(strings.TrimSpace(attrStr), vars))
			pf := Prefetch{URI: uri, Discontinuity: prefetchDisc}
			prefetchDisc = false
			if uri != "" {
				p.PrefetchTag = tag
				p.Prefetch = append(p.Prefetch, pf)
			}
		case "#EXT-X-PREFETCH-DISCONTINUITY", "#EXT-X-TWITCH-PREFETCH-DISCONTINUITY":
			prefetchDisc = true
			pendingDisc = true // also affects next regular segment if any
		case "#EXT-X-TWITCH-LIVE-SEQUENCE":
			p.TwitchLiveSequence = int64(atoiDefault(strings.TrimSpace(attrStr), 0))
		case "#EXT-X-TWITCH-ELAPSED-SECS":
			p.TwitchElapsedSecs = atofDefault(strings.TrimSpace(attrStr), 0)
		case "#EXT-X-TWITCH-TOTAL-SECS":
			p.TwitchTotalSecs = atofDefault(strings.TrimSpace(attrStr), 0)
		case "#EXT-X-PRELOAD-HINT":
			h := PreloadHint{Type: strings.ToUpper(attrs["TYPE"]), URI: Resolve(baseURL, Substitute(attrs["URI"], vars))}
			if v, ok := attrs["BYTERANGE-START"]; ok && v != "" {
				h.RangeStart = int64(atofDefault(v, 0))
				h.HasRangeStart = true
			}
			if v, ok := attrs["BYTERANGE-LENGTH"]; ok && v != "" {
				h.RangeLength = int64(atofDefault(v, 0))
				h.HasRangeLen = true
			}
			h.Tag = line
			if h.URI != "" {
				p.PreloadHints = append(p.PreloadHints, h)
			}
		case "#EXT-X-RENDITION-REPORT":
			rr := RenditionReport{URI: Resolve(baseURL, Substitute(attrs["URI"], vars))}
			if v, ok := attrs["LAST-MSN"]; ok && v != "" {
				rr.LastMSN = int64(atoiDefault(v, 0))
				rr.HasMSN = true
			}
			if v, ok := attrs["LAST-PART"]; ok && v != "" {
				rr.LastPart = atoiDefault(v, 0)
				rr.HasPart = true
			}
			p.RenditionReports = append(p.RenditionReports, rr)
		case "#EXT-X-DATERANGE":
			dr := DateRange{ID: attrs["ID"], Class: attrs["CLASS"], EndOnNext: parseBoolAttr(attrs["END-ON-NEXT"]),
				SCTE35Cmd: attrs["SCTE35-CMD"], SCTE35Out: attrs["SCTE35-OUT"], SCTE35In: attrs["SCTE35-IN"],
				Cue: attrs["CUE"], Interstitial: parseInterstitial(attrs), Raw: line}
			if t, ok := parsePDT(attrs["START-DATE"]); ok {
				dr.StartDate, dr.HasStart = t, true
			}
			if t, ok := parsePDT(attrs["END-DATE"]); ok {
				dr.EndDate, dr.HasEnd = t, true
			}
			if v, ok := attrs["DURATION"]; ok && v != "" {
				dr.Duration, dr.HasDuration = atofDefault(v, 0), true
			}
			if v, ok := attrs["PLANNED-DURATION"]; ok && v != "" {
				dr.PlannedDuration, dr.HasPlanned = atofDefault(v, 0), true
			}
			for k, v := range attrs {
				if strings.HasPrefix(k, "X-") || strings.HasPrefix(k, "x-") {
					if dr.ClientAttrs == nil {
						dr.ClientAttrs = map[string]string{}
					}
					dr.ClientAttrs[k] = v
				}
			}
			// RFC 8216bis 4.4.5.1: a later EXT-X-DATERANGE with the same ID
			// augments the existing Date Range (required attributes may be
			// omitted after the first tag; conflicting values are invalid).
			merged := false
			if dr.ID != "" {
				for i := range p.DateRanges {
					if p.DateRanges[i].ID == dr.ID {
						mergeDateRange(&p.DateRanges[i], dr)
						merged = true
						break
					}
				}
			}
			if !merged {
				p.DateRanges = append(p.DateRanges, dr)
			}
		case "#EXT-X-SESSION-DATA", "#EXT-X-SESSION-KEY", "#EXT-X-STREAM-INF", "#EXT-X-MEDIA", "#EXT-X-I-FRAME-STREAM-INF", "#EXT-X-IMAGE-STREAM-INF", "#EXT-X-CONTENT-STEERING":
			// Master-only tags inside a media playlist are ignored.
		default:
			// Track unknown EXT tags for diagnostics, ignoring well-known ones.
			if !knownIgnoredTags[tag] {
				p.UnknownTags = append(p.UnknownTags, tag)
			}
		}
	}
	// Trailing parts (in-progress segment) that never got an EXTINF/URI.
	if len(pendingParts) > 0 {
		// If we saw an EXTINF without a URI, parts belong to that pending msn;
		// otherwise they belong to the next msn (msn counter).
		partMSN := msn
		for i := range pendingParts {
			pendingParts[i].Sequence = partMSN
			pendingParts[i].PartIndex = i
		}
		p.TrailingParts = append([]Part(nil), pendingParts...)
	}
	// Compute PDT end for live edge diagnostics.
	if len(p.Segments) > 0 {
		last := p.Segments[len(p.Segments)-1]
		if last.ProgramDateTime.After(time.Time{}) {
			p.LastPDT = last.ProgramDateTime
			p.LastPDTEnd = last.ProgramDateTime.Add(time.Duration(last.Duration * float64(time.Second)))
		}
	}
	if len(p.TrailingParts) > 0 {
		tp := p.TrailingParts[0]
		if tp.ProgramDateTime.After(time.Time{}) {
			p.LastPDT = tp.ProgramDateTime
			end := tp.ProgramDateTime
			for _, part := range p.TrailingParts {
				end = end.Add(time.Duration(part.Duration * float64(time.Second)))
			}
			p.LastPDTEnd = end
		}
	}
	_ = pdtRunningSet
	_ = hasPendingPDT
	_ = hasExtinf
	_ = pendingBRSet
	_ = iFrameTag
	_ = nextMSN
	_ = path.Base
	return p, nil
}

func parseEnumList(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	var out []string
	for _, tok := range strings.Split(s, ",") {
		if t := strings.TrimSpace(tok); t != "" {
			out = append(out, t)
		}
	}
	return out
}

var interstitialAttrKeys = []string{
	"X-ASSET-URI", "X-ASSET-LIST", "X-RESUME-OFFSET", "X-PLAYOUT-LIMIT", "X-SNAP", "X-RESTRICT",
	"X-CONTENT-MAY-VARY", "X-TIMELINE-OCCUPIES", "X-TIMELINE-STYLE", "X-SKIP-CONTROL-OFFSET",
	"X-SKIP-CONTROL-DURATION", "X-SKIP-CONTROL-LABEL-ID",
}

func parseInterstitial(attrs map[string]string) *Interstitial {
	hasAny := false
	for _, k := range interstitialAttrKeys {
		if _, ok := attrs[k]; ok {
			hasAny = true
			break
		}
	}
	if strings.TrimSpace(attrs["CLASS"]) != "com.apple.hls.interstitial" && !hasAny {
		return nil
	}
	in := &Interstitial{}
	if v, ok := attrs["X-ASSET-URI"]; ok {
		in.AssetURI = strings.TrimSpace(v)
	}
	if v, ok := attrs["X-ASSET-LIST"]; ok {
		in.AssetList = strings.TrimSpace(v)
	}
	parseF := func(v string) (float64, bool) {
		f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return 0, false
		}
		return f, true
	}
	if v, ok := attrs["X-RESUME-OFFSET"]; ok {
		in.HasResumeOffset = true
		if f, okf := parseF(v); okf {
			in.ResumeOffset = f
		}
	}
	if v, ok := attrs["X-PLAYOUT-LIMIT"]; ok {
		in.HasPlayoutLimit = true
		if f, okf := parseF(v); okf {
			in.PlayoutLimit = f
		}
	}
	if v, ok := attrs["X-SNAP"]; ok {
		in.Snap = parseEnumList(v)
	}
	if v, ok := attrs["X-RESTRICT"]; ok {
		in.Restrict = parseEnumList(v)
	}
	if v, ok := attrs["X-CONTENT-MAY-VARY"]; ok {
		in.ContentMayVary = strings.TrimSpace(v)
	}
	if v, ok := attrs["X-TIMELINE-OCCUPIES"]; ok {
		in.TimelineOccupies = strings.TrimSpace(v)
	}
	if v, ok := attrs["X-TIMELINE-STYLE"]; ok {
		in.TimelineStyle = strings.TrimSpace(v)
	}
	if v, ok := attrs["X-SKIP-CONTROL-OFFSET"]; ok {
		in.HasSkipControlOffset = true
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
			in.SkipControlOffset = n
		}
	}
	if v, ok := attrs["X-SKIP-CONTROL-DURATION"]; ok {
		in.HasSkipControlDuration = true
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
			in.SkipControlDuration = n
		}
	}
	if v, ok := attrs["X-SKIP-CONTROL-LABEL-ID"]; ok {
		in.SkipControlLabelID = strings.TrimSpace(v)
	}
	return in
}

func mergeInterstitial(dst, add *Interstitial) {
	if add == nil {
		return
	}
	if dst.AssetURI == "" {
		dst.AssetURI = add.AssetURI
	}
	if dst.AssetList == "" {
		dst.AssetList = add.AssetList
	}
	if !dst.HasResumeOffset && add.HasResumeOffset {
		dst.ResumeOffset, dst.HasResumeOffset = add.ResumeOffset, true
	}
	if !dst.HasPlayoutLimit && add.HasPlayoutLimit {
		dst.PlayoutLimit, dst.HasPlayoutLimit = add.PlayoutLimit, true
	}
	if len(dst.Snap) == 0 && len(add.Snap) > 0 {
		dst.Snap = append([]string(nil), add.Snap...)
	}
	if len(dst.Restrict) == 0 && len(add.Restrict) > 0 {
		dst.Restrict = append([]string(nil), add.Restrict...)
	}
	if dst.ContentMayVary == "" {
		dst.ContentMayVary = add.ContentMayVary
	}
	if dst.TimelineOccupies == "" {
		dst.TimelineOccupies = add.TimelineOccupies
	}
	if dst.TimelineStyle == "" {
		dst.TimelineStyle = add.TimelineStyle
	}
	if !dst.HasSkipControlOffset && add.HasSkipControlOffset {
		dst.SkipControlOffset, dst.HasSkipControlOffset = add.SkipControlOffset, true
	}
	if !dst.HasSkipControlDuration && add.HasSkipControlDuration {
		dst.SkipControlDuration, dst.HasSkipControlDuration = add.SkipControlDuration, true
	}
	if dst.SkipControlLabelID == "" {
		dst.SkipControlLabelID = add.SkipControlLabelID
	}
}

// mergeDateRange folds an EXT-X-DATERANGE augmentation (same ID) into the
// existing entry. Existing non-empty values win; the validator reports
// conflicting duplicate attributes separately from the raw playlist.
func mergeDateRange(dst *DateRange, add DateRange) {
	if dst.Class == "" {
		dst.Class = add.Class
	}
	if !dst.HasStart && add.HasStart {
		dst.StartDate, dst.HasStart = add.StartDate, true
	}
	if !dst.HasEnd && add.HasEnd {
		dst.EndDate, dst.HasEnd = add.EndDate, true
	}
	if !dst.HasDuration && add.HasDuration {
		dst.Duration, dst.HasDuration = add.Duration, true
	}
	if !dst.HasPlanned && add.HasPlanned {
		dst.PlannedDuration, dst.HasPlanned = add.PlannedDuration, true
	}
	dst.EndOnNext = dst.EndOnNext || add.EndOnNext
	if dst.SCTE35Cmd == "" {
		dst.SCTE35Cmd = add.SCTE35Cmd
	}
	if dst.SCTE35Out == "" {
		dst.SCTE35Out = add.SCTE35Out
	}
	if dst.SCTE35In == "" {
		dst.SCTE35In = add.SCTE35In
	}
	if dst.Cue == "" {
		dst.Cue = add.Cue
	}
	if add.Interstitial != nil {
		if dst.Interstitial == nil {
			cp := *add.Interstitial
			if add.Interstitial.Snap != nil {
				cp.Snap = append([]string(nil), add.Interstitial.Snap...)
			}
			if add.Interstitial.Restrict != nil {
				cp.Restrict = append([]string(nil), add.Interstitial.Restrict...)
			}
			dst.Interstitial = &cp
		} else {
			mergeInterstitial(dst.Interstitial, add.Interstitial)
		}
	}
	if len(add.ClientAttrs) > 0 {
		if dst.ClientAttrs == nil {
			dst.ClientAttrs = map[string]string{}
		}
		for k, v := range add.ClientAttrs {
			if _, ok := dst.ClientAttrs[k]; !ok {
				dst.ClientAttrs[k] = v
			}
		}
	}
}

func nextExpectedSequence(p *MediaPlaylist, seq int64) int64 {
	if len(p.Segments) == 0 {
		return seq
	}
	prev := p.Segments[len(p.Segments)-1]
	if int64(prev.Sequence) == seq-1 {
		return seq
	}
	return -1
}

var knownIgnoredTags = map[string]bool{
	"#EXTM3U": true, "#EXT-X-ALLOW-CACHE": true, "#EXT-X-PROGRAM-DATE-TIME": true, "#EXT-X-DISCONTINUITY": true,
	"#EXT-X-VERSION": true, "#EXT-X-TARGETDURATION": true, "#EXT-X-MEDIA-SEQUENCE": true,
	"#EXT-X-DISCONTINUITY-SEQUENCE": true, "#EXT-X-ENDLIST": true, "#EXT-X-PLAYLIST-TYPE": true,
	"#EXT-X-BITRATE": true, "#EXT-X-PREFETCH": true, "#EXT-X-PREFETCH-DISCONTINUITY": true,
	"#EXT-X-TWITCH-PREFETCH": true, "#EXT-X-TWITCH-PREFETCH-DISCONTINUITY": true,
	"#EXT-X-TWITCH-LIVE-SEQUENCE": true, "#EXT-X-TWITCH-ELAPSED-SECS": true, "#EXT-X-TWITCH-TOTAL-SECS": true,
	"#EXT-X-PRELOAD-HINT": true, "#EXT-X-RENDITION-REPORT": true, "#EXT-X-DATERANGE": true,
	"#EXT-X-KEY": true, "#EXT-X-MAP": true, "#EXT-X-PART": true, "#EXT-X-SKIP": true,
	"#EXT-X-PART-INF": true, "#EXT-X-SERVER-CONTROL": true, "#EXT-X-DEFINE": true,
	"#EXT-X-START": true, "#EXT-X-INDEPENDENT-SEGMENTS": true, "#EXT-X-I-FRAMES-ONLY": true,
	"#EXT-X-GAP": true, "#EXT-X-BYTERANGE": true, "#EXTINF": true, "#EXT-X-INDEPENDENT-SEGMENTS:": true,
	"#EXT-X-IMAGES-ONLY": true, "#EXT-X-TILES": true, "#EXT-X-IMAGE-STREAM-INF": true, "#EXT-X-CONTENT-STEERING": true,
}
