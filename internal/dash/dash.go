// Package dash implements a native MPEG-DASH MPD parser (DASH-IF / ISO 23009-1).
package dash

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"html"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// UTCTiming is a UTCTiming element.
type UTCTiming struct {
	SchemeIDURI string `json:"scheme_id_uri"`
	Value       string `json:"value"`
}

// ContentProtection describes a DASH ContentProtection descriptor.
type ContentProtection struct {
	SchemeIDURI string `json:"scheme_id_uri"`
	Value       string `json:"value,omitempty"`
	DefaultKID  string `json:"default_kid,omitempty"`
	HasPSSH     bool   `json:"has_pssh,omitempty"`
	System      string `json:"system,omitempty"`
	LicenseURL  string `json:"license_url,omitempty"`
}

// Resync holds a DASH Resync element (live edge/clock drift hint).
type Resync struct {
	Type int   `json:"type"`
	DT   int64 `json:"dt"`
}

// Event is an EventStream Event entry.
type Event struct {
	PresentationTime int64  `json:"presentation_time"`
	Duration         int64  `json:"duration,omitempty"`
	ID               string `json:"id,omitempty"`
	MessageData      string `json:"message_data,omitempty"`
	Value            string `json:"value,omitempty"`
}

// EventStream is a parsed DASH EventStream element.
type EventStream struct {
	PeriodID    string  `json:"period_id,omitempty"`
	PeriodIndex int     `json:"period_index"`
	SchemeIDURI string  `json:"scheme_id_uri"`
	Value       string  `json:"value,omitempty"`
	Timescale   int64   `json:"timescale"`
	Events      []Event `json:"events,omitempty"`
}

// ContentSteering describes the DASH-IF Content Steering element in the MPD.
type ContentSteering struct {
	URL                    string `json:"url"`
	DefaultServiceLocation string `json:"default_service_location,omitempty"`
	QueryBeforeStart       bool   `json:"query_before_start,omitempty"`
}

// InbandEventStream is an InbandEventStream descriptor (events carried in the
// media segments, e.g. emsg boxes for SCTE-35).
type InbandEventStream struct {
	SchemeIDURI string `json:"scheme_id_uri"`
	Value       string `json:"value,omitempty"`
	Timescale   int64  `json:"timescale,omitempty"`
}

// XLinkInfo records an xlink:href element substitution (Period, AdaptationSet,
// Representation or EventStream).
type XLinkInfo struct {
	Href        string `json:"href"`
	Actuate     string `json:"actuate,omitempty"`
	PeriodIndex int    `json:"period_index"`
	Element     string `json:"element,omitempty"`
	Context     string `json:"context,omitempty"`
	Resolved    bool   `json:"resolved"`
	Deferred    bool   `json:"deferred,omitempty"`
	Error       string `json:"error,omitempty"`
}

// SegmentTimeline entry (S element).
type TimelineS struct {
	T    int64 `json:"t"`
	HasT bool  `json:"has_t,omitempty"`
	D    int64 `json:"d"`
	R    int64 `json:"r"`
}

// SegmentTemplate holds resolved SegmentTemplate attributes.
type SegmentTemplate struct {
	Timescale   int64
	Duration    int64
	HasDuration bool
	StartNumber int64
	HasStart    bool
	EndNumber   int64
	PTO         int64
	ATO         float64
	ATOInf      bool
	ATC         bool
	Init        string
	Media       string
	Index       string
	Timeline    []TimelineS
	HasTimeline bool
}

// SegmentURL is a SegmentList entry.
type SegmentURL struct {
	Media      string
	MediaRange string
	Index      string
	IndexRange string
}

// SegmentList holds resolved SegmentList information.
type SegmentList struct {
	Timescale   int64
	Duration    int64
	HasDuration bool
	StartNumber int64
	HasStart    bool
	PTO         int64
	ATO         float64
	ATOInf      bool
	ATC         bool
	InitURL     string
	InitRange   string
	URLs        []SegmentURL
	Timeline    []TimelineS
	HasTimeline bool
}

// SegmentBase holds resolved SegmentBase information.
type SegmentBase struct {
	Timescale       int64
	PTO             int64
	ATO             float64
	ATOInf          bool
	ATC             bool
	IndexRange      string
	IndexRangeExact bool
	InitURL         string
	InitRange       string
	RepIndexURL     string
	RepIndexRange   string
}

// PatchLocation describes an MPD Patch endpoint advertised in the MPD.
type PatchLocation struct {
	URL             string  `json:"url"`
	ServiceLocation string  `json:"service_location,omitempty"`
	TTL             float64 `json:"ttl,omitempty"`
	HasTTL          bool    `json:"has_ttl,omitempty"`
}

type rawBaseURL struct {
	URL             string `xml:",chardata"`
	ServiceLocation string `xml:"serviceLocation,attr"`
}

type rawPatchLocation struct {
	URL             string `xml:",chardata"`
	ServiceLocation string `xml:"serviceLocation,attr"`
	TTL             string `xml:"ttl,attr"`
}

// Descriptor is a generic DASH descriptor (Accessibility, Viewpoint, Rating,
// FramePacking, EssentialProperty, SupplementalProperty, AudioChannelConfiguration).
type Descriptor struct {
	ID          string `json:"id,omitempty"`
	SchemeIDURI string `json:"scheme_id_uri"`
	Value       string `json:"value,omitempty"`
}

// Label is a DASH Label or GroupLabel text annotation.
type Label struct {
	ID    string `json:"id,omitempty"`
	Lang  string `json:"lang,omitempty"`
	Text  string `json:"text"`
	Group bool   `json:"group,omitempty"`
}

// ContentComponent describes a media content component within an AdaptationSet.
type ContentComponent struct {
	ID            string       `json:"id,omitempty"`
	Lang          string       `json:"lang,omitempty"`
	ContentType   string       `json:"content_type,omitempty"`
	Par           string       `json:"par,omitempty"`
	Tag           string       `json:"tag,omitempty"`
	Accessibility []Descriptor `json:"accessibility,omitempty"`
	Roles         []Descriptor `json:"roles,omitempty"`
	Ratings       []Descriptor `json:"ratings,omitempty"`
	Viewpoints    []Descriptor `json:"viewpoints,omitempty"`
}

// SubRepresentation describes a lower-quality sub-representation of a Representation.
type SubRepresentation struct {
	Level               int                 `json:"level,omitempty"`
	DependencyLevel     []int               `json:"dependency_level,omitempty"`
	Bandwidth           int                 `json:"bandwidth,omitempty"`
	ContentComponent    []string            `json:"content_component,omitempty"`
	Profiles            string              `json:"profiles,omitempty"`
	Codecs              string              `json:"codecs,omitempty"`
	MimeType            string              `json:"mime_type,omitempty"`
	Width               int                 `json:"width,omitempty"`
	Height              int                 `json:"height,omitempty"`
	FrameRate           float64             `json:"frame_rate,omitempty"`
	SAR                 string              `json:"sar,omitempty"`
	AudioSamplingRate   int                 `json:"audio_sampling_rate,omitempty"`
	ScanType            string              `json:"scan_type,omitempty"`
	FramePacking        []Descriptor        `json:"frame_packing,omitempty"`
	AudioChannelConfigs []Descriptor        `json:"audio_channel_configs,omitempty"`
	EssentialProperties []Descriptor        `json:"essential_properties,omitempty"`
	SupplementalProps   []Descriptor        `json:"supplemental_properties,omitempty"`
	ContentProtections  []ContentProtection `json:"content_protections,omitempty"`
}

// Subset restricts the combination of active Adaptation Sets in a Period.
type Subset struct {
	ID       string `json:"id,omitempty"`
	Contains []int  `json:"contains,omitempty"`
}

// ProgramInformation holds MPD-level descriptive program metadata.
type ProgramInformation struct {
	Lang               string `json:"lang,omitempty"`
	MoreInformationURL string `json:"more_information_url,omitempty"`
	Title              string `json:"title,omitempty"`
	Source             string `json:"source,omitempty"`
	Copyright          string `json:"copyright,omitempty"`
}

// Period is an MPD Period.
type Period struct {
	Index         int
	ID            string
	Start         float64
	HasStart      bool
	Duration      float64
	HasDuration   bool
	XLinkHref     string
	XLinkActuate  string
	XLinkResolved bool
	Subsets       []Subset
}

// Representation is a fully resolved DASH representation.
type Representation struct {
	ID                     string
	PeriodID               string
	PeriodIndex            int
	PeriodStart            float64
	PeriodDuration         float64
	PeriodHasDur           bool
	Kind                   string // video, audio, subtitle, text, image, unknown
	ContentType            string
	MimeType               string
	Codecs                 string
	Lang                   string
	Role                   string
	Roles                  []Descriptor
	Accessibility          []Descriptor
	Viewpoints             []Descriptor
	Ratings                []Descriptor
	Labels                 []Label
	FramePacking           []Descriptor
	EssentialProperties    []Descriptor
	SupplementalProperties []Descriptor
	AudioChannelConfigs    []Descriptor
	ContentComponents      []ContentComponent
	SubRepresentations     []SubRepresentation
	AdaptationID           string
	Bandwidth              int
	AvgBandwidth           int
	Width                  int
	Height                 int
	FrameRate              float64
	FrameRateStr           string
	SAR                    string
	SampleRate             int
	Channels               int
	QualityRanking         int
	ScanType               string
	BaseURL                string
	BaseURLs               []string
	QueryParams            map[string]string
	ServiceLocation        string
	SegmentKind            string // template, list, base, single, none
	Template               *SegmentTemplate
	List                   *SegmentList
	Base                   *SegmentBase
	InitURL                string
	InitRange              string
	DRM                    []string
	ContentProt            []ContentProtection
	Resync                 []Resync
	InbandEvents           []InbandEventStream
	ThumbnailTile          string
	Profiles               string
	ContainerProfiles      string
	Encrypted              bool
}

// MPD is the resolved MPD document.
type MPD struct {
	DocURL                  string
	Raw                     string
	ID                      string
	Type                    string
	Dynamic                 bool
	Profiles                string
	AST                     time.Time
	HasAST                  bool
	PublishTime             time.Time
	HasPublish              bool
	MUP                     float64
	TSBD                    float64
	SPD                     float64
	MinBufferTime           float64
	MaxSegmentDuration      float64
	MediaDuration           float64
	Location                string
	BaseURL                 string
	UTCTiming               []UTCTiming
	LatencyTargetMs         float64
	Periods                 []Period
	Reps                    []Representation
	DRM                     []string
	PsshCount               int
	EventStreams            []EventStream
	InbandEventStreams      []InbandEventStream
	ProgramInfo             []ProgramInformation
	ContentSteering         *ContentSteering
	ServiceLocations        []string
	SelectedServiceLocation string
	SteeringPathwayPriority []string
	SteeringTTL             float64
	SteeringReloadURI       string
	SteeringClones          int
	SteeringError           string
	PatchLocations          []PatchLocation
	XLinks                  []XLinkInfo
	ResyncCount             int
}

// Duration parsing -----------------------------------------------------------------

// ParseISODuration parses an xs:duration value into seconds.
func ParseISODuration(s string) (float64, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, fmt.Errorf("empty duration")
	}
	neg := false
	if strings.HasPrefix(s, "-") {
		neg = true
		s = s[1:]
	}
	if !strings.HasPrefix(s, "P") {
		return 0, fmt.Errorf("invalid duration %q", s)
	}
	s = s[1:]
	var total float64
	datePart := true
	num := ""
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == 'T':
			datePart = false
			num = ""
		case (c >= '0' && c <= '9') || c == '.':
			num += string(c)
		default:
			if num == "" {
				return 0, fmt.Errorf("invalid duration %q", s)
			}
			v, err := strconv.ParseFloat(num, 64)
			if err != nil {
				return 0, fmt.Errorf("invalid duration %q", s)
			}
			num = ""
			switch c {
			case 'Y':
				total += v * 365 * 86400
			case 'M':
				if datePart {
					total += v * 30 * 86400
				} else {
					total += v * 60
				}
			case 'W':
				total += v * 7 * 86400
			case 'D':
				total += v * 86400
			case 'H':
				total += v * 3600
			case 'S':
				total += v
			default:
				return 0, fmt.Errorf("invalid duration %q", s)
			}
		}
	}
	if neg {
		total = -total
	}
	return total, nil
}

func parseTime(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, false
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02T15:04:05.999999999Z0700"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// ParseFrameRate parses "30000/1001", "60", or "59.94".
func ParseFrameRate(s string) float64 {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	if i := strings.IndexByte(s, '/'); i > 0 {
		n, e1 := strconv.ParseFloat(s[:i], 64)
		d, e2 := strconv.ParseFloat(s[i+1:], 64)
		if e1 == nil && e2 == nil && d > 0 {
			return n / d
		}
		return 0
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0
	}
	return v
}

// Raw XML structures ---------------------------------------------------------------

type rawEvent struct {
	PresentationTime string `xml:"presentationTime,attr"`
	Duration         string `xml:"duration,attr"`
	ID               string `xml:"id,attr"`
	MessageData      string `xml:"messageData,attr"`
	Value            string `xml:",chardata"`
}

type rawEventStream struct {
	SchemeIDURI string     `xml:"schemeIdUri,attr"`
	Value       string     `xml:"value,attr"`
	Timescale   string     `xml:"timescale,attr"`
	Href        string     `xml:"http://www.w3.org/1999/xlink href,attr"`
	Actuate     string     `xml:"http://www.w3.org/1999/xlink actuate,attr"`
	XLinkType   string     `xml:"http://www.w3.org/1999/xlink type,attr"`
	Events      []rawEvent `xml:"Event"`
}

type rawResync struct {
	Type string `xml:"type,attr"`
	DT   string `xml:"dT,attr"`
}

type rawInbandEventStream struct {
	SchemeIDURI string `xml:"schemeIdUri,attr"`
	Value       string `xml:"value,attr"`
	Timescale   string `xml:"timescale,attr"`
}

type rawMPD struct {
	XMLName                    xml.Name                `xml:"MPD"`
	ID                         string                  `xml:"id,attr"`
	Type                       string                  `xml:"type,attr"`
	Profiles                   string                  `xml:"profiles,attr"`
	AvailabilityStartTime      string                  `xml:"availabilityStartTime,attr"`
	PublishTime                string                  `xml:"publishTime,attr"`
	MinimumUpdatePeriod        string                  `xml:"minimumUpdatePeriod,attr"`
	TimeShiftBufferDepth       string                  `xml:"timeShiftBufferDepth,attr"`
	SuggestedPresentationDelay string                  `xml:"suggestedPresentationDelay,attr"`
	MinBufferTime              string                  `xml:"minBufferTime,attr"`
	MaxSegmentDuration         string                  `xml:"maxSegmentDuration,attr"`
	MediaPresentationDuration  string                  `xml:"mediaPresentationDuration,attr"`
	BaseURLs                   []rawBaseURL            `xml:"BaseURL"`
	PatchLocations             []rawPatchLocation      `xml:"PatchLocation"`
	Locations                  []string                `xml:"Location"`
	Periods                    []rawPeriod             `xml:"Period"`
	ProgramInformations        []rawProgramInformation `xml:"ProgramInformation"`
	UTCTimings                 []rawUTCTiming          `xml:"UTCTiming"`
	ServiceDescriptions        []rawServiceDescription `xml:"ServiceDescription"`
	EventStreams               []rawEventStream        `xml:"EventStream"`
	ContentSteering            *rawContentSteering     `xml:"ContentSteering"`
	XLinks                     []XLinkInfo
}

type rawServiceDescription struct {
	Latency []rawLatency `xml:"Latency"`
}

type rawLatency struct {
	Target      string `xml:"target,attr"`
	ReferenceID string `xml:"referenceId,attr"`
}

type rawContentSteering struct {
	DefaultServiceLocation string `xml:"defaultServiceLocation,attr"`
	QueryBeforeStart       string `xml:"queryBeforeStart,attr"`
	URL                    string `xml:",chardata"`
}

type rawUTCTiming struct {
	SchemeIDURI string `xml:"schemeIdUri,attr"`
	Value       string `xml:"value,attr"`
}

type rawSegmentTimeline struct {
	S []rawS `xml:"S"`
}

type rawS struct {
	T *string `xml:"t,attr"`
	D *string `xml:"d,attr"`
	R *string `xml:"r,attr"`
	N *string `xml:"n,attr"`
}

type rawSegmentTemplate struct {
	Timescale                *string             `xml:"timescale,attr"`
	Duration                 *string             `xml:"duration,attr"`
	StartNumber              *string             `xml:"startNumber,attr"`
	EndNumber                *string             `xml:"endNumber,attr"`
	PresentationTimeOffset   *string             `xml:"presentationTimeOffset,attr"`
	AvailabilityTimeOffset   *string             `xml:"availabilityTimeOffset,attr"`
	AvailabilityTimeComplete *string             `xml:"availabilityTimeComplete,attr"`
	Initialization           *string             `xml:"initialization,attr"`
	Media                    *string             `xml:"media,attr"`
	Index                    *string             `xml:"index,attr"`
	SegmentTimeline          *rawSegmentTimeline `xml:"SegmentTimeline"`
}

type rawInitialization struct {
	SourceURL string `xml:"sourceURL,attr"`
	Range     string `xml:"range,attr"`
}

type rawSegmentURL struct {
	Media      string `xml:"media,attr"`
	MediaRange string `xml:"mediaRange,attr"`
	Index      string `xml:"index,attr"`
	IndexRange string `xml:"indexRange,attr"`
}

type rawSegmentList struct {
	Timescale                *string             `xml:"timescale,attr"`
	Duration                 *string             `xml:"duration,attr"`
	StartNumber              *string             `xml:"startNumber,attr"`
	PresentationTimeOffset   *string             `xml:"presentationTimeOffset,attr"`
	AvailabilityTimeOffset   *string             `xml:"availabilityTimeOffset,attr"`
	AvailabilityTimeComplete *string             `xml:"availabilityTimeComplete,attr"`
	Initialization           *rawInitialization  `xml:"Initialization"`
	SegmentURL               []rawSegmentURL     `xml:"SegmentURL"`
	SegmentTimeline          *rawSegmentTimeline `xml:"SegmentTimeline"`
}

type rawSegmentBase struct {
	Timescale                *string            `xml:"timescale,attr"`
	PresentationTimeOffset   *string            `xml:"presentationTimeOffset,attr"`
	AvailabilityTimeOffset   *string            `xml:"availabilityTimeOffset,attr"`
	AvailabilityTimeComplete *string            `xml:"availabilityTimeComplete,attr"`
	IndexRange               *string            `xml:"indexRange,attr"`
	IndexRangeExact          *string            `xml:"indexRangeExact,attr"`
	Initialization           *rawInitialization `xml:"Initialization"`
	RepresentationIndex      *rawInitialization `xml:"RepresentationIndex"`
}

type rawContentProtection struct {
	SchemeIDURI string `xml:"schemeIdUri,attr"`
	Value       string `xml:"value,attr"`
	DefaultKID  string `xml:"default_KID,attr"`
	Inner       string `xml:",innerxml"`
}

type rawAudioChannelConfiguration struct {
	SchemeIDURI string `xml:"schemeIdUri,attr"`
	Value       string `xml:"value,attr"`
}

type rawDescriptor struct {
	ID          string `xml:"id,attr"`
	SchemeIDURI string `xml:"schemeIdUri,attr"`
	Value       string `xml:"value,attr"`
}

type rawLabel struct {
	ID   string `xml:"id,attr"`
	Lang string `xml:"lang,attr"`
	Text string `xml:",chardata"`
}

type rawContentComponent struct {
	ID            string          `xml:"id,attr"`
	Lang          string          `xml:"lang,attr"`
	ContentType   string          `xml:"contentType,attr"`
	Par           string          `xml:"par,attr"`
	Tag           string          `xml:"tag,attr"`
	Accessibility []rawDescriptor `xml:"Accessibility"`
	Roles         []rawDescriptor `xml:"Role"`
	Ratings       []rawDescriptor `xml:"Rating"`
	Viewpoints    []rawDescriptor `xml:"Viewpoint"`
}

type rawSubRepresentation struct {
	Level                  string                 `xml:"level,attr"`
	DependencyLevel        string                 `xml:"dependencyLevel,attr"`
	Bandwidth              string                 `xml:"bandwidth,attr"`
	ContentComponent       string                 `xml:"contentComponent,attr"`
	Profiles               string                 `xml:"profiles,attr"`
	Codecs                 string                 `xml:"codecs,attr"`
	MimeType               string                 `xml:"mimeType,attr"`
	Width                  string                 `xml:"width,attr"`
	Height                 string                 `xml:"height,attr"`
	FrameRate              string                 `xml:"frameRate,attr"`
	SAR                    string                 `xml:"sar,attr"`
	AudioSamplingRate      string                 `xml:"audioSamplingRate,attr"`
	ScanType               string                 `xml:"scanType,attr"`
	FramePacking           []rawDescriptor        `xml:"FramePacking"`
	AudioChannelConfigs    []rawDescriptor        `xml:"AudioChannelConfiguration"`
	EssentialProperties    []rawDescriptor        `xml:"EssentialProperty"`
	SupplementalProperties []rawDescriptor        `xml:"SupplementalProperty"`
	ContentProtections     []rawContentProtection `xml:"ContentProtection"`
}

type rawSubset struct {
	ID       string `xml:"id,attr"`
	Contains string `xml:"contains,attr"`
}

type rawProgramInformation struct {
	Lang               string `xml:"lang,attr"`
	MoreInformationURL string `xml:"moreInformationURL,attr"`
	Title              string `xml:"Title"`
	Source             string `xml:"Source"`
	Copyright          string `xml:"Copyright"`
}

type rawAdaptationSet struct {
	ID                      string                         `xml:"id,attr"`
	Profiles                string                         `xml:"profiles,attr"`
	ContainerProfiles       string                         `xml:"containerProfiles,attr"`
	Par                     string                         `xml:"par,attr"`
	MinWidth                string                         `xml:"minWidth,attr"`
	MaxWidth                string                         `xml:"maxWidth,attr"`
	MinHeight               string                         `xml:"minHeight,attr"`
	MaxHeight               string                         `xml:"maxHeight,attr"`
	MinFrameRate            string                         `xml:"minFrameRate,attr"`
	MaxFrameRate            string                         `xml:"maxFrameRate,attr"`
	MinBandwidth            string                         `xml:"minBandwidth,attr"`
	MaxBandwidth            string                         `xml:"maxBandwidth,attr"`
	SubsegmentAlignment     string                         `xml:"subsegmentAlignment,attr"`
	SubsegmentStartsWithSAP string                         `xml:"subsegmentStartsWithSAP,attr"`
	Href                    string                         `xml:"http://www.w3.org/1999/xlink href,attr"`
	Actuate                 string                         `xml:"http://www.w3.org/1999/xlink actuate,attr"`
	XLinkType               string                         `xml:"http://www.w3.org/1999/xlink type,attr"`
	ContentType             string                         `xml:"contentType,attr"`
	MimeType                string                         `xml:"mimeType,attr"`
	Codecs                  string                         `xml:"codecs,attr"`
	Lang                    string                         `xml:"lang,attr"`
	Width                   string                         `xml:"width,attr"`
	Height                  string                         `xml:"height,attr"`
	FrameRate               string                         `xml:"frameRate,attr"`
	SAR                     string                         `xml:"sar,attr"`
	AudioSamplingRate       string                         `xml:"audioSamplingRate,attr"`
	SegmentAlignment        string                         `xml:"segmentAlignment,attr"`
	StartWithSAP            string                         `xml:"startWithSAP,attr"`
	BitstreamSwitching      string                         `xml:"bitstreamSwitching,attr"`
	BaseURLs                []rawBaseURL                   `xml:"BaseURL"`
	SegmentTemplate         *rawSegmentTemplate            `xml:"SegmentTemplate"`
	SegmentList             *rawSegmentList                `xml:"SegmentList"`
	SegmentBase             *rawSegmentBase                `xml:"SegmentBase"`
	Representations         []rawRepresentation            `xml:"Representation"`
	ContentProtections      []rawContentProtection         `xml:"ContentProtection"`
	AudioChannelConfigs     []rawAudioChannelConfiguration `xml:"AudioChannelConfiguration"`
	Roles                   []rawDescriptor                `xml:"Role"`
	Accessibility           []rawDescriptor                `xml:"Accessibility"`
	Viewpoints              []rawDescriptor                `xml:"Viewpoint"`
	Ratings                 []rawDescriptor                `xml:"Rating"`
	Labels                  []rawLabel                     `xml:"Label"`
	GroupLabels             []rawLabel                     `xml:"GroupLabel"`
	FramePacking            []rawDescriptor                `xml:"FramePacking"`
	ContentComponents       []rawContentComponent          `xml:"ContentComponent"`
	EssentialProperties     []rawDescriptor                `xml:"EssentialProperty"`
	SupplementalProperties  []rawDescriptor                `xml:"SupplementalProperty"`
	Resyncs                 []rawResync                    `xml:"Resync"`
	InbandEventStreams      []rawInbandEventStream         `xml:"InbandEventStream"`
}

type rawRepresentation struct {
	ID                     string                         `xml:"id,attr"`
	Profiles               string                         `xml:"profiles,attr"`
	ContainerProfiles      string                         `xml:"containerProfiles,attr"`
	Href                   string                         `xml:"http://www.w3.org/1999/xlink href,attr"`
	Actuate                string                         `xml:"http://www.w3.org/1999/xlink actuate,attr"`
	XLinkType              string                         `xml:"http://www.w3.org/1999/xlink type,attr"`
	MimeType               string                         `xml:"mimeType,attr"`
	Codecs                 string                         `xml:"codecs,attr"`
	Bandwidth              string                         `xml:"bandwidth,attr"`
	AverageBandwidth       string                         `xml:"averageBandwidth,attr"`
	Width                  string                         `xml:"width,attr"`
	Height                 string                         `xml:"height,attr"`
	FrameRate              string                         `xml:"frameRate,attr"`
	SAR                    string                         `xml:"sar,attr"`
	AudioSamplingRate      string                         `xml:"audioSamplingRate,attr"`
	Lang                   string                         `xml:"lang,attr"`
	QualityRanking         string                         `xml:"qualityRanking,attr"`
	ScanType               string                         `xml:"scanType,attr"`
	BaseURLs               []rawBaseURL                   `xml:"BaseURL"`
	SegmentTemplate        *rawSegmentTemplate            `xml:"SegmentTemplate"`
	SegmentList            *rawSegmentList                `xml:"SegmentList"`
	SegmentBase            *rawSegmentBase                `xml:"SegmentBase"`
	ContentProtections     []rawContentProtection         `xml:"ContentProtection"`
	AudioChannelConfigs    []rawAudioChannelConfiguration `xml:"AudioChannelConfiguration"`
	Roles                  []rawDescriptor                `xml:"Role"`
	Accessibility          []rawDescriptor                `xml:"Accessibility"`
	Viewpoints             []rawDescriptor                `xml:"Viewpoint"`
	Ratings                []rawDescriptor                `xml:"Rating"`
	Labels                 []rawLabel                     `xml:"Label"`
	GroupLabels            []rawLabel                     `xml:"GroupLabel"`
	FramePacking           []rawDescriptor                `xml:"FramePacking"`
	SubRepresentations     []rawSubRepresentation         `xml:"SubRepresentation"`
	EssentialProperties    []rawDescriptor                `xml:"EssentialProperty"`
	SupplementalProperties []rawDescriptor                `xml:"SupplementalProperty"`
	Resyncs                []rawResync                    `xml:"Resync"`
	InbandEventStreams     []rawInbandEventStream         `xml:"InbandEventStream"`
}

type rawPeriod struct {
	ID              string              `xml:"id,attr"`
	Start           string              `xml:"start,attr"`
	Duration        string              `xml:"duration,attr"`
	BaseURLs        []rawBaseURL        `xml:"BaseURL"`
	SegmentTemplate *rawSegmentTemplate `xml:"SegmentTemplate"`
	SegmentList     *rawSegmentList     `xml:"SegmentList"`
	SegmentBase     *rawSegmentBase     `xml:"SegmentBase"`
	AdaptationSets  []rawAdaptationSet  `xml:"AdaptationSet"`
	EventStreams    []rawEventStream    `xml:"EventStream"`
	Subsets         []rawSubset         `xml:"Subset"`
	Href            string              `xml:"http://www.w3.org/1999/xlink href,attr"`
	Actuate         string              `xml:"http://www.w3.org/1999/xlink actuate,attr"`
	XLinkType       string              `xml:"http://www.w3.org/1999/xlink type,attr"`
	xlinkResolved   bool
	xlinkErr        string
	xlinkHref       string
	xlinkActuate    string
}

func (r *rawMPD) resolveXLinks(docURL string, opts ParseOptions, depth int) {
	for i := range r.Periods {
		rp := &r.Periods[i]
		if rp.Href != "" {
			local := *rp
			body, info, ok, deferred := r.fetchXLinkBody(local.Href, local.Actuate, docURL, i, "Period", local.ID, opts, depth)
			if deferred {
				rp.xlinkHref = info.Href
				rp.xlinkActuate = info.Actuate
				continue
			}
			if !ok {
				rp.xlinkErr = info.Error
				rp.xlinkHref = info.Href
				rp.xlinkActuate = info.Actuate
				continue
			}
			remote, perr := parseXLinkPeriod(body)
			if perr != nil {
				info.Error = perr.Error()
				r.XLinks = append(r.XLinks, info)
				rp.xlinkErr = info.Error
				rp.xlinkHref = info.Href
				rp.xlinkActuate = info.Actuate
				continue
			}
			if remote.ID == "" {
				remote.ID = local.ID
			}
			if remote.Start == "" {
				remote.Start = local.Start
			}
			if remote.Duration == "" {
				remote.Duration = local.Duration
			}
			if len(local.BaseURLs) > 0 {
				remote.BaseURLs = append(append([]rawBaseURL(nil), local.BaseURLs...), remote.BaseURLs...)
			}
			if len(remote.Subsets) == 0 {
				remote.Subsets = local.Subsets
			}
			remote.xlinkResolved = true
			remote.xlinkHref = info.Href
			remote.xlinkActuate = info.Actuate
			remote.Href, remote.Actuate, remote.XLinkType = "", "", ""
			*rp = *remote
			info.Resolved = true
			r.XLinks = append(r.XLinks, info)
			r.resolvePeriodChildren(rp, i, docURL, opts, depth+1)
			continue
		}
		r.resolvePeriodChildren(rp, i, docURL, opts, depth)
	}
	// MPD-level EventStreams.
	r.resolveEventStreams(&r.EventStreams, docURL, opts, depth, -1, "")
}

func (r *rawMPD) fetchXLinkBody(href, actuate, docURL string, pi int, element, context string, opts ParseOptions, depth int) ([]byte, XLinkInfo, bool, bool) {
	info := XLinkInfo{
		Href:        resolveRef(docURL, href),
		Actuate:     strings.ToLower(actuate),
		PeriodIndex: pi,
		Element:     element,
		Context:     context,
	}
	fail := func(msg string) ([]byte, XLinkInfo, bool, bool) {
		info.Error = msg
		r.XLinks = append(r.XLinks, info)
		return nil, info, false, false
	}
	if opts.DeferOnRequest && strings.EqualFold(actuate, "onRequest") && !opts.ResolveOnRequestHrefs[info.Href] {
		info.Deferred = true
		r.XLinks = append(r.XLinks, info)
		return nil, info, false, true
	}
	if opts.ResolveXLink == nil {
		return fail("xlink resolver not configured")
	}
	if depth >= opts.MaxXLinkDepth {
		return fail("maximum xlink resolution depth exceeded")
	}
	body, err := opts.ResolveXLink(info.Href, actuate)
	if err != nil {
		return fail("xlink fetch failed: " + err.Error())
	}
	if len(bytes.TrimSpace(body)) == 0 {
		return fail("xlink returned an empty document")
	}
	return body, info, true, false
}

func (r *rawMPD) resolvePeriodChildren(rp *rawPeriod, pi int, docURL string, opts ParseOptions, depth int) {
	for ai := range rp.AdaptationSets {
		r.resolveAdaptationSet(&rp.AdaptationSets[ai], pi, ai, docURL, opts, depth)
	}
	r.resolveEventStreams(&rp.EventStreams, docURL, opts, depth, pi, rp.ID)
}

func (r *rawMPD) resolveAdaptationSet(as *rawAdaptationSet, pi, ai int, docURL string, opts ParseOptions, depth int) {
	if as.Href != "" {
		local := *as
		ctx := local.ID
		if ctx == "" {
			ctx = fmt.Sprintf("AdaptationSet #%d", ai)
		}
		body, info, ok, deferred := r.fetchXLinkBody(local.Href, local.Actuate, docURL, pi, "AdaptationSet", ctx, opts, depth)
		if deferred {
			// Leave local AdaptationSet unresolved until requested.
		} else if ok {
			remote, perr := parseXLinkAdaptationSet(body)
			if perr != nil {
				info.Error = perr.Error()
				r.XLinks = append(r.XLinks, info)
			} else {
				inheritAdaptationSet(&local, remote)
				remote.Href, remote.Actuate, remote.XLinkType = "", "", ""
				*as = *remote
				info.Resolved = true
				r.XLinks = append(r.XLinks, info)
				r.resolveAdaptationSetChildren(as, pi, ai, docURL, opts, depth+1)
				return
			}
		}
	}
	r.resolveAdaptationSetChildren(as, pi, ai, docURL, opts, depth)
}

func (r *rawMPD) resolveAdaptationSetChildren(as *rawAdaptationSet, pi, ai int, docURL string, opts ParseOptions, depth int) {
	for ri := range as.Representations {
		r.resolveRepresentation(&as.Representations[ri], pi, ai, ri, docURL, opts, depth)
	}
}

func (r *rawMPD) resolveRepresentation(rep *rawRepresentation, pi, ai, ri int, docURL string, opts ParseOptions, depth int) {
	if rep.Href == "" {
		return
	}
	local := *rep
	ctx := local.ID
	if ctx == "" {
		ctx = fmt.Sprintf("Representation #%d", ri)
	}
	body, info, ok, deferred := r.fetchXLinkBody(local.Href, local.Actuate, docURL, pi, "Representation", ctx, opts, depth)
	if deferred || !ok {
		return
	}
	remote, perr := parseXLinkRepresentation(body)
	if perr != nil {
		info.Error = perr.Error()
		r.XLinks = append(r.XLinks, info)
		return
	}
	inheritRepresentation(&local, remote)
	remote.Href, remote.Actuate, remote.XLinkType = "", "", ""
	*rep = *remote
	info.Resolved = true
	r.XLinks = append(r.XLinks, info)
}

func (r *rawMPD) resolveEventStreams(list *[]rawEventStream, docURL string, opts ParseOptions, depth int, pi int, periodID string) {
	for i := range *list {
		es := &(*list)[i]
		if es.Href == "" {
			continue
		}
		local := *es
		ctx := local.SchemeIDURI
		if ctx == "" {
			ctx = fmt.Sprintf("EventStream #%d", i)
		}
		body, info, ok, deferred := r.fetchXLinkBody(local.Href, local.Actuate, docURL, pi, "EventStream", ctx, opts, depth)
		if deferred || !ok {
			continue
		}
		remote, perr := parseXLinkEventStream(body)
		if perr != nil {
			info.Error = perr.Error()
			r.XLinks = append(r.XLinks, info)
			continue
		}
		inheritEventStream(&local, remote)
		remote.Href, remote.Actuate, remote.XLinkType = "", "", ""
		*es = *remote
		info.Resolved = true
		r.XLinks = append(r.XLinks, info)
	}
}

func trimXMLBody(body []byte) []byte {
	return bytes.TrimSpace(bytes.TrimPrefix(body, []byte{0xef, 0xbb, 0xbf}))
}

func adaptationSetNonEmpty(as *rawAdaptationSet) bool {
	return as != nil && (as.ID != "" || as.ContentType != "" || as.MimeType != "" || as.Codecs != "" ||
		as.Lang != "" || as.Width != "" || as.Height != "" || as.FrameRate != "" || as.AudioSamplingRate != "" ||
		len(as.BaseURLs) > 0 || as.SegmentTemplate != nil || as.SegmentList != nil || as.SegmentBase != nil ||
		len(as.Representations) > 0 || len(as.ContentProtections) > 0 || len(as.Roles) > 0 || len(as.Resyncs) > 0 ||
		len(as.AudioChannelConfigs) > 0 || len(as.EssentialProperties) > 0 || len(as.SupplementalProperties) > 0)
}

func representationNonEmpty(r *rawRepresentation) bool {
	return r != nil && (r.ID != "" || r.MimeType != "" || r.Codecs != "" || r.Bandwidth != "" || r.Width != "" ||
		r.Height != "" || r.FrameRate != "" || len(r.BaseURLs) > 0 || r.SegmentTemplate != nil || r.SegmentList != nil ||
		r.SegmentBase != nil || len(r.ContentProtections) > 0 || len(r.Resyncs) > 0)
}

func eventStreamNonEmpty(es *rawEventStream) bool {
	return es != nil && (es.SchemeIDURI != "" || es.Value != "" || es.Timescale != "" || len(es.Events) > 0)
}

func parseXLinkAdaptationSet(body []byte) (*rawAdaptationSet, error) {
	b := trimXMLBody(body)
	var as rawAdaptationSet
	if err := xml.Unmarshal(b, &as); err == nil && adaptationSetNonEmpty(&as) {
		return &as, nil
	}
	var wrapper struct {
		AdaptationSets []rawAdaptationSet `xml:"AdaptationSet"`
		Periods        []struct {
			AdaptationSets []rawAdaptationSet `xml:"AdaptationSet"`
		} `xml:"Period"`
	}
	if err := xml.Unmarshal(b, &wrapper); err == nil {
		if len(wrapper.AdaptationSets) > 0 {
			return &wrapper.AdaptationSets[0], nil
		}
		for i := range wrapper.Periods {
			if len(wrapper.Periods[i].AdaptationSets) > 0 {
				return &wrapper.Periods[i].AdaptationSets[0], nil
			}
		}
	}
	return nil, fmt.Errorf("xlink document does not contain an AdaptationSet element")
}

func parseXLinkRepresentation(body []byte) (*rawRepresentation, error) {
	b := trimXMLBody(body)
	var rep rawRepresentation
	if err := xml.Unmarshal(b, &rep); err == nil && representationNonEmpty(&rep) {
		return &rep, nil
	}
	var wrapper struct {
		Representations []rawRepresentation `xml:"Representation"`
		AdaptationSets  []struct {
			Representations []rawRepresentation `xml:"Representation"`
		} `xml:"AdaptationSet"`
		Periods []struct {
			AdaptationSets []struct {
				Representations []rawRepresentation `xml:"Representation"`
			} `xml:"AdaptationSet"`
		} `xml:"Period"`
	}
	if err := xml.Unmarshal(b, &wrapper); err == nil {
		if len(wrapper.Representations) > 0 {
			return &wrapper.Representations[0], nil
		}
		for i := range wrapper.AdaptationSets {
			if len(wrapper.AdaptationSets[i].Representations) > 0 {
				return &wrapper.AdaptationSets[i].Representations[0], nil
			}
		}
		for pi := range wrapper.Periods {
			for ai := range wrapper.Periods[pi].AdaptationSets {
				if reps := wrapper.Periods[pi].AdaptationSets[ai].Representations; len(reps) > 0 {
					return &reps[0], nil
				}
			}
		}
	}
	return nil, fmt.Errorf("xlink document does not contain a Representation element")
}

func parseXLinkEventStream(body []byte) (*rawEventStream, error) {
	b := trimXMLBody(body)
	var es rawEventStream
	if err := xml.Unmarshal(b, &es); err == nil && eventStreamNonEmpty(&es) {
		return &es, nil
	}
	var wrapper struct {
		EventStreams []rawEventStream `xml:"EventStream"`
		Periods      []struct {
			EventStreams []rawEventStream `xml:"EventStream"`
		} `xml:"Period"`
		Events []rawEvent `xml:"Event"`
	}
	if err := xml.Unmarshal(b, &wrapper); err == nil {
		if len(wrapper.EventStreams) > 0 {
			return &wrapper.EventStreams[0], nil
		}
		for i := range wrapper.Periods {
			if len(wrapper.Periods[i].EventStreams) > 0 {
				return &wrapper.Periods[i].EventStreams[0], nil
			}
		}
		if len(wrapper.Events) > 0 {
			return &rawEventStream{Events: wrapper.Events}, nil
		}
	}
	return nil, fmt.Errorf("xlink document does not contain an EventStream element")
}

func inheritAdaptationSet(local, remote *rawAdaptationSet) {
	if remote.ID == "" {
		remote.ID = local.ID
	}
	if remote.ContentType == "" {
		remote.ContentType = local.ContentType
	}
	if remote.MimeType == "" {
		remote.MimeType = local.MimeType
	}
	if remote.Codecs == "" {
		remote.Codecs = local.Codecs
	}
	if remote.Lang == "" {
		remote.Lang = local.Lang
	}
	if remote.Width == "" {
		remote.Width = local.Width
	}
	if remote.Height == "" {
		remote.Height = local.Height
	}
	if remote.FrameRate == "" {
		remote.FrameRate = local.FrameRate
	}
	if remote.AudioSamplingRate == "" {
		remote.AudioSamplingRate = local.AudioSamplingRate
	}
	if remote.SegmentAlignment == "" {
		remote.SegmentAlignment = local.SegmentAlignment
	}
	if remote.StartWithSAP == "" {
		remote.StartWithSAP = local.StartWithSAP
	}
	if remote.SegmentTemplate == nil {
		remote.SegmentTemplate = local.SegmentTemplate
	}
	if remote.SegmentList == nil {
		remote.SegmentList = local.SegmentList
	}
	if remote.SegmentBase == nil {
		remote.SegmentBase = local.SegmentBase
	}
	if len(local.BaseURLs) > 0 {
		remote.BaseURLs = append(append([]rawBaseURL(nil), local.BaseURLs...), remote.BaseURLs...)
	}
	if len(remote.Roles) == 0 {
		remote.Roles = local.Roles
	}
	if len(remote.Accessibility) == 0 {
		remote.Accessibility = local.Accessibility
	}
	if len(remote.Viewpoints) == 0 {
		remote.Viewpoints = local.Viewpoints
	}
	if len(remote.Ratings) == 0 {
		remote.Ratings = local.Ratings
	}
	if len(remote.Labels) == 0 {
		remote.Labels = local.Labels
	}
	if len(remote.GroupLabels) == 0 {
		remote.GroupLabels = local.GroupLabels
	}
	if len(remote.FramePacking) == 0 {
		remote.FramePacking = local.FramePacking
	}
	if len(remote.ContentComponents) == 0 {
		remote.ContentComponents = local.ContentComponents
	}
	if len(remote.EssentialProperties) == 0 {
		remote.EssentialProperties = local.EssentialProperties
	}
	if len(remote.SupplementalProperties) == 0 {
		remote.SupplementalProperties = local.SupplementalProperties
	}
	if remote.Profiles == "" {
		remote.Profiles = local.Profiles
	}
	if len(remote.ContentProtections) == 0 {
		remote.ContentProtections = local.ContentProtections
	}
	if len(remote.AudioChannelConfigs) == 0 {
		remote.AudioChannelConfigs = local.AudioChannelConfigs
	}
	if len(remote.Resyncs) == 0 {
		remote.Resyncs = local.Resyncs
	}
	if len(remote.InbandEventStreams) == 0 {
		remote.InbandEventStreams = local.InbandEventStreams
	}
}

func inheritRepresentation(local, remote *rawRepresentation) {
	if remote.ID == "" {
		remote.ID = local.ID
	}
	if remote.MimeType == "" {
		remote.MimeType = local.MimeType
	}
	if remote.Codecs == "" {
		remote.Codecs = local.Codecs
	}
	if remote.Bandwidth == "" {
		remote.Bandwidth = local.Bandwidth
	}
	if remote.Width == "" {
		remote.Width = local.Width
	}
	if remote.Height == "" {
		remote.Height = local.Height
	}
	if remote.FrameRate == "" {
		remote.FrameRate = local.FrameRate
	}
	if remote.AudioSamplingRate == "" {
		remote.AudioSamplingRate = local.AudioSamplingRate
	}
	if remote.Lang == "" {
		remote.Lang = local.Lang
	}
	if remote.SegmentTemplate == nil {
		remote.SegmentTemplate = local.SegmentTemplate
	}
	if remote.SegmentList == nil {
		remote.SegmentList = local.SegmentList
	}
	if remote.SegmentBase == nil {
		remote.SegmentBase = local.SegmentBase
	}
	if len(local.BaseURLs) > 0 {
		remote.BaseURLs = append(append([]rawBaseURL(nil), local.BaseURLs...), remote.BaseURLs...)
	}
	if len(remote.Roles) == 0 {
		remote.Roles = local.Roles
	}
	if len(remote.Accessibility) == 0 {
		remote.Accessibility = local.Accessibility
	}
	if len(remote.Viewpoints) == 0 {
		remote.Viewpoints = local.Viewpoints
	}
	if len(remote.Ratings) == 0 {
		remote.Ratings = local.Ratings
	}
	if len(remote.Labels) == 0 {
		remote.Labels = local.Labels
	}
	if len(remote.GroupLabels) == 0 {
		remote.GroupLabels = local.GroupLabels
	}
	if len(remote.FramePacking) == 0 {
		remote.FramePacking = local.FramePacking
	}
	if len(remote.SubRepresentations) == 0 {
		remote.SubRepresentations = local.SubRepresentations
	}
	if len(remote.EssentialProperties) == 0 {
		remote.EssentialProperties = local.EssentialProperties
	}
	if len(remote.SupplementalProperties) == 0 {
		remote.SupplementalProperties = local.SupplementalProperties
	}
	if remote.Profiles == "" {
		remote.Profiles = local.Profiles
	}
	if len(remote.ContentProtections) == 0 {
		remote.ContentProtections = local.ContentProtections
	}
	if len(remote.AudioChannelConfigs) == 0 {
		remote.AudioChannelConfigs = local.AudioChannelConfigs
	}
	if len(remote.Resyncs) == 0 {
		remote.Resyncs = local.Resyncs
	}
	if len(remote.InbandEventStreams) == 0 {
		remote.InbandEventStreams = local.InbandEventStreams
	}
}

func inheritEventStream(local, remote *rawEventStream) {
	if remote.SchemeIDURI == "" {
		remote.SchemeIDURI = local.SchemeIDURI
	}
	if remote.Value == "" {
		remote.Value = local.Value
	}
	if remote.Timescale == "" {
		remote.Timescale = local.Timescale
	}
}

func parseXLinkPeriod(body []byte) (*rawPeriod, error) {
	b := trimXMLBody(body)
	var rp rawPeriod
	if err := xml.Unmarshal(b, &rp); err == nil {
		if len(rp.AdaptationSets) > 0 || len(rp.EventStreams) > 0 || rp.ID != "" || rp.Start != "" || rp.Duration != "" || rp.SegmentTemplate != nil || rp.SegmentList != nil || rp.SegmentBase != nil {
			return &rp, nil
		}
	}
	// Remote documents sometimes wrap the Period in an MPD element.
	var rm rawMPD
	if err := xml.Unmarshal(b, &rm); err == nil && len(rm.Periods) > 0 {
		return &rm.Periods[0], nil
	}
	return nil, fmt.Errorf("xlink document does not contain a Period element")
}

// ParseOptions configures optional MPD resolution features.
type ParseOptions struct {
	// ResolveXLink fetches and returns the XML body for an xlink:href element.
	// href is already resolved against the MPD URL. Returning an error keeps
	// the local element and records an XLinkInfo error.
	ResolveXLink  func(href, actuate string) ([]byte, error)
	MaxXLinkDepth int
	// ServiceLocation selects matching BaseURL@serviceLocation entries at
	// every level (falling back to the first BaseURL when absent). It is used
	// with DASH-IF Content Steering.
	ServiceLocation string
	// PathwayClones synthesizes additional BaseURL candidates (via
	// BASE-ID/ID/URI-REPLACEMENT) before selecting ServiceLocation.
	PathwayClones []PathwayClone
	// DeferOnRequest leaves xlink:href elements with actuate="onRequest"
	// unresolved (recording Deferred XLinkInfo entries) unless their resolved
	// href is present in ResolveOnRequestHrefs.
	DeferOnRequest        bool
	ResolveOnRequestHrefs map[string]bool
}

// Parse parses MPD XML. docURL is used to resolve relative URLs.
func Parse(data []byte, docURL string) (*MPD, error) {
	return ParseWithOptions(data, docURL, ParseOptions{})
}

// ParseWithOptions parses MPD XML with optional xlink resolution.
func ParseWithOptions(data []byte, docURL string, opts ParseOptions) (*MPD, error) {
	var raw rawMPD
	if err := xml.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("MPD XML: %w", err)
	}
	if opts.MaxXLinkDepth <= 0 {
		opts.MaxXLinkDepth = 3
	}
	raw.resolveXLinks(docURL, opts, 0)
	serviceLocations := ServiceLocationsWithClones(collectServiceLocations(&raw), opts.PathwayClones)
	selectedLoc := strings.TrimSpace(opts.ServiceLocation)
	if selectedLoc != "" && !containsString(serviceLocations, selectedLoc) {
		selectedLoc = ""
	}
	if selectedLoc == "" && raw.ContentSteering != nil {
		for _, tok := range strings.Fields(raw.ContentSteering.DefaultServiceLocation) {
			if containsString(serviceLocations, tok) {
				selectedLoc = tok
				break
			}
		}
	}
	m := &MPD{Raw: string(data), DocURL: docURL, ID: strings.TrimSpace(raw.ID), Type: strings.ToLower(raw.Type), ServiceLocations: serviceLocations, SelectedServiceLocation: selectedLoc}
	for _, pi := range raw.ProgramInformations {
		m.ProgramInfo = append(m.ProgramInfo, ProgramInformation{
			Lang: strings.TrimSpace(pi.Lang), MoreInformationURL: strings.TrimSpace(pi.MoreInformationURL),
			Title: strings.TrimSpace(pi.Title), Source: strings.TrimSpace(pi.Source), Copyright: strings.TrimSpace(pi.Copyright),
		})
	}
	if m.Type == "" {
		m.Type = "static"
	}
	m.Dynamic = m.Type == "dynamic"
	m.Profiles = raw.Profiles
	m.AST, m.HasAST = parseTime(raw.AvailabilityStartTime)
	m.PublishTime, m.HasPublish = parseTime(raw.PublishTime)
	m.MUP = parseDurDefault(raw.MinimumUpdatePeriod, 0)
	m.TSBD = parseDurDefault(raw.TimeShiftBufferDepth, 0)
	m.SPD = parseDurDefault(raw.SuggestedPresentationDelay, 0)
	m.MinBufferTime = parseDurDefault(raw.MinBufferTime, 0)
	m.MaxSegmentDuration = parseDurDefault(raw.MaxSegmentDuration, 0)
	m.MediaDuration = parseDurDefault(raw.MediaPresentationDuration, 0)
	if raw.ContentSteering != nil {
		u := strings.TrimSpace(raw.ContentSteering.URL)
		if u != "" {
			m.ContentSteering = &ContentSteering{
				URL:                    resolveRef(docURL, u),
				DefaultServiceLocation: raw.ContentSteering.DefaultServiceLocation,
				QueryBeforeStart:       parseBoolDefault(raw.ContentSteering.QueryBeforeStart, false),
			}
		}
	}
	for _, pl := range raw.PatchLocations {
		u := strings.TrimSpace(pl.URL)
		if u == "" {
			continue
		}
		item := PatchLocation{URL: resolveRef(docURL, u), ServiceLocation: strings.TrimSpace(pl.ServiceLocation)}
		if strings.TrimSpace(pl.TTL) != "" {
			if v, err := strconv.ParseFloat(strings.TrimSpace(pl.TTL), 64); err == nil && v >= 0 {
				item.TTL, item.HasTTL = v, true
			}
		}
		m.PatchLocations = append(m.PatchLocations, item)
	}
	baseRoot := resolveBaseLevel(raw.BaseURLs, resolvedBase{url: docURL}, selectedLoc, opts.PathwayClones)
	m.BaseURL = baseRoot.url
	if len(raw.Locations) > 0 {
		m.Location = resolveRef(docURL, strings.TrimSpace(raw.Locations[0]))
	}
	for _, ut := range raw.UTCTimings {
		m.UTCTiming = append(m.UTCTiming, UTCTiming{SchemeIDURI: ut.SchemeIDURI, Value: ut.Value})
	}
	for _, sd := range raw.ServiceDescriptions {
		for _, l := range sd.Latency {
			if v, err := strconv.ParseFloat(strings.TrimSpace(l.Target), 64); err == nil && v > m.LatencyTargetMs {
				m.LatencyTargetMs = v
			}
		}
	}
	// Periods and their start/duration inference.
	if len(raw.Periods) == 0 {
		return nil, fmt.Errorf("MPD has no Period")
	}
	periods := make([]Period, len(raw.Periods))
	prevEnd := 0.0
	for i, rp := range raw.Periods {
		p := Period{Index: i, ID: rp.ID}
		if p.ID == "" {
			p.ID = fmt.Sprintf("p%d", i)
		}
		if s := strings.TrimSpace(rp.Start); s != "" {
			if v, err := ParseISODuration(s); err == nil {
				p.Start = v
				p.HasStart = true
			}
		} else if i == 0 {
			p.Start = 0
			p.HasStart = true
		} else {
			p.Start = prevEnd
			p.HasStart = true
		}
		if d := strings.TrimSpace(rp.Duration); d != "" {
			if v, err := ParseISODuration(d); err == nil {
				p.Duration = v
				p.HasDuration = true
			}
		}
		periods[i] = p
		prevEnd = p.Start + p.Duration
	}
	// Infer durations from next period starts where missing.
	for i := range periods {
		if !periods[i].HasDuration && i+1 < len(periods) {
			periods[i].Duration = periods[i+1].Start - periods[i].Start
			periods[i].HasDuration = true
		}
	}
	if !m.Dynamic && len(periods) == 1 && !periods[0].HasDuration && m.MediaDuration > 0 {
		periods[0].Duration = m.MediaDuration
		periods[0].HasDuration = true
	}
	for i := range periods {
		for _, rs := range raw.Periods[i].Subsets {
			periods[i].Subsets = append(periods[i].Subsets, Subset{ID: strings.TrimSpace(rs.ID), Contains: parseUIntVector(rs.Contains)})
		}
	}
	for i := range periods {
		periods[i].XLinkHref = raw.Periods[i].xlinkHref
		periods[i].XLinkActuate = raw.Periods[i].xlinkActuate
		periods[i].XLinkResolved = raw.Periods[i].xlinkResolved
	}
	m.Periods = periods
	m.XLinks = raw.XLinks

	// Global DRM list.
	drmSeen := map[string]bool{}
	for pi, rp := range raw.Periods {
		period := periods[pi]
		pBase := resolveBaseLevel(rp.BaseURLs, baseRoot, selectedLoc, opts.PathwayClones)
		pSeg := segState{}
		pSeg.applyTemplate(rp.SegmentTemplate)
		pSeg.applyList(rp.SegmentList)
		pSeg.applyBase(rp.SegmentBase)
		for _, ra := range rp.AdaptationSets {
			aBase := resolveBaseLevel(ra.BaseURLs, pBase, selectedLoc, opts.PathwayClones)
			aSeg := pSeg.clone()
			aSeg.applyTemplate(ra.SegmentTemplate)
			aSeg.applyList(ra.SegmentList)
			aSeg.applyBase(ra.SegmentBase)
			ct := strings.ToLower(ra.ContentType)
			aMime := ra.MimeType
			aCodecs := ra.Codecs
			aCP := convertContentProtection(ra.ContentProtections, m)
			aDRM := drmNames(aCP)
			for _, n := range aDRM {
				if !drmSeen[n] {
					drmSeen[n] = true
					m.DRM = append(m.DRM, n)
				}
			}
			ach := parseChannelConfig(ra.AudioChannelConfigs)
			aRole := parseRole(ra.Roles)
			aRoles := convertDescriptors(ra.Roles)
			aAccess := convertDescriptors(ra.Accessibility)
			aViews := convertDescriptors(ra.Viewpoints)
			aRatings := convertDescriptors(ra.Ratings)
			aFramePack := convertDescriptors(ra.FramePacking)
			aEssential := convertDescriptors(ra.EssentialProperties)
			aSupplemental := convertDescriptors(ra.SupplementalProperties)
			aAudioCfg := convertAudioChannelConfigs(ra.AudioChannelConfigs)
			aLabels := append(convertLabels(ra.Labels, false), convertLabels(ra.GroupLabels, true)...)
			aContentComponents := convertContentComponents(ra.ContentComponents)
			aFrameRate := ParseFrameRate(ra.FrameRate)
			aFPSStr := strings.TrimSpace(ra.FrameRate)
			if len(ra.Representations) == 0 {
				// AdaptationSet without Representation cannot be fetched; skip.
				continue
			}
			for _, rr := range ra.Representations {
				rep := Representation{
					ID: rr.ID, PeriodID: period.ID, PeriodIndex: pi, PeriodStart: period.Start,
					PeriodDuration: period.Duration, PeriodHasDur: period.HasDuration,
					AdaptationID: ra.ID, MimeType: firstNonEmpty(rr.MimeType, aMime),
					Codecs: firstNonEmpty(rr.Codecs, aCodecs), Lang: firstNonEmpty(rr.Lang, ra.Lang),
					Role:      firstNonEmpty(parseRole(rr.Roles), aRole),
					Bandwidth: atoi(rr.Bandwidth), AvgBandwidth: atoi(rr.AverageBandwidth),
					Width:        atoi(firstNonEmpty(rr.Width, ra.Width, ra.MaxWidth)),
					Height:       atoi(firstNonEmpty(rr.Height, ra.Height, ra.MaxHeight)),
					FrameRateStr: firstNonEmpty(strings.TrimSpace(rr.FrameRate), aFPSStr),
					SAR:          firstNonEmpty(rr.SAR, ra.SAR),
					SampleRate:   atoi(rr.AudioSamplingRate), QualityRanking: atoi(rr.QualityRanking),
					ScanType: rr.ScanType, ContentType: ct,
					Profiles:          effectiveProfileValue(rr.Profiles, ra.Profiles, m.Profiles),
					ContainerProfiles: strings.TrimSpace(firstNonEmpty(rr.ContainerProfiles, ra.ContainerProfiles)),
				}
				rep.Roles = mergeDescriptors(aRoles, convertDescriptors(rr.Roles))
				rep.Accessibility = mergeDescriptors(aAccess, convertDescriptors(rr.Accessibility))
				rep.Viewpoints = mergeDescriptors(aViews, convertDescriptors(rr.Viewpoints))
				rep.Ratings = mergeDescriptors(aRatings, convertDescriptors(rr.Ratings))
				rep.FramePacking = mergeDescriptors(aFramePack, convertDescriptors(rr.FramePacking))
				rep.EssentialProperties = mergeDescriptors(aEssential, convertDescriptors(rr.EssentialProperties))
				rep.SupplementalProperties = mergeDescriptors(aSupplemental, convertDescriptors(rr.SupplementalProperties))
				rep.AudioChannelConfigs = mergeDescriptors(aAudioCfg, convertAudioChannelConfigs(rr.AudioChannelConfigs))
				rep.Labels = append(append([]Label(nil), aLabels...), append(convertLabels(rr.Labels, false), convertLabels(rr.GroupLabels, true)...)...)
				rep.ContentComponents = append([]ContentComponent(nil), aContentComponents...)
				rep.SubRepresentations = convertSubRepresentations(rr.SubRepresentations, m)
				rep.FrameRate = ParseFrameRate(rr.FrameRate)
				if rep.FrameRate == 0 {
					rep.FrameRate = aFrameRate
				}
				if rep.SampleRate == 0 {
					rep.SampleRate = atoi(ra.AudioSamplingRate)
				}
				ch := parseChannelConfig(rr.AudioChannelConfigs)
				if ch == 0 {
					ch = ach
				}
				rep.Channels = ch
				// Effective base URL.
				repBase := resolveBaseLevel(rr.BaseURLs, aBase, selectedLoc, opts.PathwayClones)
				rep.BaseURL = repBase.url
				rep.QueryParams = repBase.queryParams
				rep.BaseURLs = collectBaseURLs(repBase.url)
				rep.ServiceLocation = selectedLoc
				// Segment info.
				rs := aSeg.clone()
				rs.applyTemplate(rr.SegmentTemplate)
				rs.applyList(rr.SegmentList)
				rs.applyBase(rr.SegmentBase)
				rs.finalize(&rep)
				// Content protection.
				cp := convertContentProtection(rr.ContentProtections, m)
				if len(cp) == 0 {
					cp = aCP
				}
				rep.ContentProt = cp
				rep.DRM = drmNames(cp)
				rep.Encrypted = len(rep.DRM) > 0 || rep.Encrypted
				for _, rs := range append(append([]rawResync(nil), ra.Resyncs...), rr.Resyncs...) {
					rep.Resync = append(rep.Resync, Resync{Type: atoi(rs.Type), DT: int64(atoi64(rs.DT))})
					m.ResyncCount++
				}
				for _, ep := range append(append([]rawDescriptor(nil), ra.EssentialProperties...), rr.EssentialProperties...) {
					scheme := strings.ToLower(strings.TrimSpace(ep.SchemeIDURI))
					if strings.Contains(scheme, "thumbnail_tile") || strings.Contains(scheme, "thumbnail") {
						rep.ThumbnailTile = strings.TrimSpace(ep.Value)
						break
					}
				}
				inbandSeen := map[string]bool{}
				for _, ib := range append(append([]rawInbandEventStream(nil), ra.InbandEventStreams...), rr.InbandEventStreams...) {
					ies := InbandEventStream{SchemeIDURI: ib.SchemeIDURI, Value: ib.Value}
					if ib.Timescale != "" {
						ies.Timescale = int64(atoi64(ib.Timescale))
					}
					rep.InbandEvents = append(rep.InbandEvents, ies)
					ik := ies.SchemeIDURI + "|" + ies.Value
					if !inbandSeen[ik] {
						inbandSeen[ik] = true
						found := false
						for _, old := range m.InbandEventStreams {
							if old.SchemeIDURI == ies.SchemeIDURI && old.Value == ies.Value {
								found = true
								break
							}
						}
						if !found {
							m.InbandEventStreams = append(m.InbandEventStreams, ies)
						}
					}
				}
				for _, n := range rep.DRM {
					if !drmSeen[n] {
						drmSeen[n] = true
						m.DRM = append(m.DRM, n)
					}
				}
				// Content kind.
				rep.Kind = inferKind(rep.ContentType, rep.MimeType, rep.Codecs)
				if rep.ContentType == "" {
					rep.ContentType = rep.Kind
				}
				resolveRepURLs(&rep)
				m.Reps = append(m.Reps, rep)
			}
		}
	}
	// EventStream elements (MPD-level and Period-level).
	parseES := func(es rawEventStream, pid string, pidx int) {
		out := EventStream{PeriodID: pid, PeriodIndex: pidx, SchemeIDURI: es.SchemeIDURI, Value: es.Value, Timescale: 1}
		if es.Timescale != "" {
			if v := int64(atoi64(es.Timescale)); v > 0 {
				out.Timescale = v
			}
		}
		for _, re := range es.Events {
			ev := Event{
				PresentationTime: int64(atoi64(re.PresentationTime)), Duration: int64(atoi64(re.Duration)),
				ID: re.ID, MessageData: re.MessageData, Value: strings.TrimSpace(re.Value),
			}
			out.Events = append(out.Events, ev)
		}
		m.EventStreams = append(m.EventStreams, out)
	}
	for _, es := range raw.EventStreams {
		parseES(es, "", -1)
	}
	for pi, rp := range raw.Periods {
		for _, es := range rp.EventStreams {
			parseES(es, periods[pi].ID, pi)
		}
	}
	return m, nil
}

func resolveRef(base, ref string) string {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return base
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

func applyURIReplacement(ref string, clone PathwayClone) string {
	host := strings.TrimSpace(clone.URIReplacement.Host)
	if host == "" {
		return ref
	}
	ru, err := url.Parse(ref)
	if err != nil {
		return ref
	}
	if !strings.Contains(host, "://") {
		scheme := ru.Scheme
		if scheme == "" {
			scheme = "https"
		}
		host = scheme + "://" + host
	}
	return strings.TrimRight(host, "/") + ru.EscapedPath()
}

func mergeQueryParams(base, override map[string]string) map[string]string {
	if len(base) == 0 && len(override) == 0 {
		return nil
	}
	out := make(map[string]string, len(base)+len(override))
	for k, v := range base {
		out[k] = v
	}
	for k, v := range override {
		out[k] = v
	}
	return out
}

func applyQueryParams(rawURL string, params map[string]string) string {
	if rawURL == "" || len(params) == 0 {
		return rawURL
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return rawURL
	}
	q := u.Query()
	for k, v := range params {
		q.Set(k, v)
	}
	u.RawQuery = q.Encode()
	return u.String()
}

type resolvedBase struct {
	url         string
	queryParams map[string]string
}

type baseCandidate struct {
	url             string
	serviceLocation string
	queryParams     map[string]string
}

func resolveBaseCandidates(entries []rawBaseURL, parent resolvedBase, clones []PathwayClone) []baseCandidate {
	var out []baseCandidate
	for _, e := range entries {
		u := strings.TrimSpace(e.URL)
		if u == "" {
			continue
		}
		out = append(out, baseCandidate{
			url:             resolveRef(parent.url, u),
			serviceLocation: strings.TrimSpace(e.ServiceLocation),
			queryParams:     parent.queryParams,
		})
	}
	// Synthesize pathway clones from BaseURLs at this level.
	baseCount := len(out)
	for _, clone := range clones {
		baseID := strings.TrimSpace(clone.BaseID)
		cloneID := strings.TrimSpace(clone.ID)
		if baseID == "" || cloneID == "" || strings.TrimSpace(clone.URIReplacement.Host) == "" {
			continue
		}
		for i := 0; i < baseCount; i++ {
			cand := out[i]
			if cand.serviceLocation != baseID {
				continue
			}
			su := applyURIReplacement(cand.url, clone)
			params := mergeQueryParams(cand.queryParams, clone.URIReplacement.Params)
			replaced := false
			for j := range out {
				if out[j].serviceLocation == cloneID {
					out[j].url = su
					out[j].queryParams = params
					replaced = true
					break
				}
			}
			if !replaced {
				out = append(out, baseCandidate{url: su, serviceLocation: cloneID, queryParams: params})
			}
		}
	}
	return out
}

func resolveBaseLevel(entries []rawBaseURL, parent resolvedBase, selected string, clones []PathwayClone) resolvedBase {
	if len(entries) == 0 {
		return parent
	}
	candidates := resolveBaseCandidates(entries, parent, clones)
	if selected != "" {
		for _, c := range candidates {
			if c.serviceLocation == selected {
				return resolvedBase{url: c.url, queryParams: c.queryParams}
			}
		}
	}
	if len(candidates) > 0 {
		return resolvedBase{url: candidates[0].url, queryParams: candidates[0].queryParams}
	}
	return parent
}

func collectServiceLocations(raw *rawMPD) []string {
	seen := map[string]bool{}
	var out []string
	add := func(list []rawBaseURL) {
		for _, b := range list {
			sl := strings.TrimSpace(b.ServiceLocation)
			if sl != "" && !seen[sl] {
				seen[sl] = true
				out = append(out, sl)
			}
		}
	}
	add(raw.BaseURLs)
	for i := range raw.Periods {
		rp := &raw.Periods[i]
		add(rp.BaseURLs)
		for j := range rp.AdaptationSets {
			ra := &rp.AdaptationSets[j]
			add(ra.BaseURLs)
			for k := range ra.Representations {
				add(ra.Representations[k].BaseURLs)
			}
		}
	}
	return out
}

func containsString(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func collectBaseURLs(effective string, levels ...interface{}) []string {
	return []string{effective}
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func atoi(s string) int {
	v, _ := strconv.Atoi(strings.TrimSpace(s))
	return v
}

func atoi64(s string) int64 {
	v, _ := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	return v
}

func parseDurDefault(s string, def float64) float64 {
	s = strings.TrimSpace(s)
	if s == "" {
		return def
	}
	v, err := ParseISODuration(s)
	if err != nil {
		return def
	}
	return v
}

func parseBoolDefault(s string, def bool) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "true", "1":
		return true
	case "false", "0":
		return false
	}
	return def
}

func parseChannelConfig(cfgs []rawAudioChannelConfiguration) int {
	for _, c := range cfgs {
		if v, err := strconv.Atoi(strings.TrimSpace(c.Value)); err == nil {
			return v
		}
	}
	return 0
}

func convertAudioChannelConfigs(list []rawAudioChannelConfiguration) []Descriptor {
	if len(list) == 0 {
		return nil
	}
	out := make([]Descriptor, 0, len(list))
	for _, d := range list {
		out = append(out, Descriptor{SchemeIDURI: strings.TrimSpace(d.SchemeIDURI), Value: d.Value})
	}
	return out
}

func convertDescriptors(list []rawDescriptor) []Descriptor {
	if len(list) == 0 {
		return nil
	}
	out := make([]Descriptor, 0, len(list))
	for _, d := range list {
		out = append(out, Descriptor{ID: strings.TrimSpace(d.ID), SchemeIDURI: strings.TrimSpace(d.SchemeIDURI), Value: d.Value})
	}
	return out
}

func mergeDescriptors(a, b []Descriptor) []Descriptor {
	if len(a) == 0 && len(b) == 0 {
		return nil
	}
	out := make([]Descriptor, 0, len(a)+len(b))
	out = append(out, a...)
	out = append(out, b...)
	return out
}

func convertLabels(list []rawLabel, group bool) []Label {
	if len(list) == 0 {
		return nil
	}
	out := make([]Label, 0, len(list))
	for _, l := range list {
		out = append(out, Label{ID: strings.TrimSpace(l.ID), Lang: strings.TrimSpace(l.Lang), Text: strings.TrimSpace(l.Text), Group: group})
	}
	return out
}

func convertContentComponents(list []rawContentComponent) []ContentComponent {
	if len(list) == 0 {
		return nil
	}
	out := make([]ContentComponent, 0, len(list))
	for _, cc := range list {
		out = append(out, ContentComponent{
			ID: strings.TrimSpace(cc.ID), Lang: strings.TrimSpace(cc.Lang),
			ContentType: strings.TrimSpace(cc.ContentType), Par: strings.TrimSpace(cc.Par), Tag: strings.TrimSpace(cc.Tag),
			Accessibility: convertDescriptors(cc.Accessibility), Roles: convertDescriptors(cc.Roles),
			Ratings: convertDescriptors(cc.Ratings), Viewpoints: convertDescriptors(cc.Viewpoints),
		})
	}
	return out
}

func parseUIntVector(s string) []int {
	fields := strings.Fields(s)
	if len(fields) == 0 {
		return nil
	}
	out := make([]int, 0, len(fields))
	for _, f := range fields {
		if n, err := strconv.ParseUint(f, 10, 64); err == nil {
			out = append(out, int(n))
		}
	}
	return out
}

func convertSubRepresentations(list []rawSubRepresentation, m *MPD) []SubRepresentation {
	if len(list) == 0 {
		return nil
	}
	out := make([]SubRepresentation, 0, len(list))
	for _, sr := range list {
		ccTokens := strings.Fields(sr.ContentComponent)
		var cc []string
		if len(ccTokens) > 0 {
			cc = append(cc, ccTokens...)
		}
		cp := convertContentProtection(sr.ContentProtections, m)
		out = append(out, SubRepresentation{
			Level: atoi(sr.Level), DependencyLevel: parseUIntVector(sr.DependencyLevel),
			Bandwidth: atoi(sr.Bandwidth), ContentComponent: cc,
			Profiles: strings.TrimSpace(sr.Profiles), Codecs: strings.TrimSpace(sr.Codecs),
			MimeType: strings.TrimSpace(sr.MimeType), Width: atoi(sr.Width), Height: atoi(sr.Height),
			FrameRate: ParseFrameRate(sr.FrameRate), SAR: strings.TrimSpace(sr.SAR),
			AudioSamplingRate: atoi(sr.AudioSamplingRate), ScanType: strings.TrimSpace(sr.ScanType),
			FramePacking: convertDescriptors(sr.FramePacking), AudioChannelConfigs: convertDescriptors(sr.AudioChannelConfigs),
			EssentialProperties: convertDescriptors(sr.EssentialProperties),
			SupplementalProps:   convertDescriptors(sr.SupplementalProperties),
			ContentProtections:  cp,
		})
	}
	return out
}

func parseRole(roles []rawDescriptor) string {
	for _, r := range roles {
		if strings.Contains(r.SchemeIDURI, "role") && r.Value != "" {
			return r.Value
		}
	}
	return ""
}

func inferKind(contentType, mime, codecs string) string {
	ct := strings.ToLower(contentType)
	switch {
	case strings.HasPrefix(ct, "video"):
		return "video"
	case strings.HasPrefix(ct, "audio"):
		return "audio"
	case strings.HasPrefix(ct, "text"), strings.Contains(ct, "subtitle"), strings.Contains(ct, "caption"):
		return "subtitle"
	case strings.HasPrefix(ct, "image"):
		return "image"
	}
	ml := strings.ToLower(mime)
	switch {
	case strings.HasPrefix(ml, "video/"):
		return "video"
	case strings.HasPrefix(ml, "audio/"):
		return "audio"
	case strings.HasPrefix(ml, "text/"), strings.Contains(ml, "ttml"), strings.Contains(ml, "vtt"), strings.Contains(ml, "mp4"):
		if strings.Contains(ml, "mp4") {
			if strings.HasPrefix(codecs, "wvtt") || strings.HasPrefix(codecs, "stpp") {
				return "subtitle"
			}
			return "unknown"
		}
		return "subtitle"
	case strings.HasPrefix(ml, "image/"):
		return "image"
	}
	switch {
	case strings.HasPrefix(codecs, "avc") || strings.HasPrefix(codecs, "hvc") || strings.HasPrefix(codecs, "hev") || strings.HasPrefix(codecs, "av01") || strings.HasPrefix(codecs, "vp0"):
		return "video"
	case strings.HasPrefix(codecs, "mp4a") || strings.HasPrefix(codecs, "ac-3") || strings.HasPrefix(codecs, "ec-3") || strings.HasPrefix(codecs, "opus"):
		return "audio"
	case strings.HasPrefix(codecs, "wvtt") || strings.HasPrefix(codecs, "stpp"):
		return "subtitle"
	}
	return "unknown"
}

var laurlRe = regexp.MustCompile(`(?is)<(?:[a-z0-9_.-]+:)?laurl[^>]*>\s*([^<]+?)\s*</(?:[a-z0-9_.-]+:)?laurl>`)

func extractLicenseURL(inner string) string {
	m := laurlRe.FindStringSubmatch(inner)
	if len(m) < 2 {
		return ""
	}
	return strings.TrimSpace(html.UnescapeString(m[1]))
}

func convertContentProtection(cps []rawContentProtection, m *MPD) []ContentProtection {
	var out []ContentProtection
	for _, cp := range cps {
		c := ContentProtection{SchemeIDURI: cp.SchemeIDURI, Value: cp.Value, DefaultKID: cp.DefaultKID}
		low := strings.ToLower(cp.SchemeIDURI)
		switch {
		case strings.Contains(low, "mp4protection"):
			// value is the protection scheme (cenc, cbcs, cens, cbc1)
		case strings.Contains(low, "edef8ba9"):
			c.System = "Widevine"
		case strings.Contains(low, "9a04f079"):
			c.System = "PlayReady"
		case strings.Contains(low, "94ce86fb"):
			c.System = "FairPlay"
		case strings.Contains(low, "e2719d58") || strings.Contains(low, "1077efec"):
			c.System = "ClearKey"
			if u := extractLicenseURL(cp.Inner); u != "" {
				c.LicenseURL = resolveRef(m.DocURL, u)
			}
		case strings.Contains(low, "marlin"):
			c.System = "Marlin"
		}
		if strings.Contains(cp.Inner, "pssh") || strings.Contains(cp.Inner, "PSSH") {
			c.HasPSSH = true
			m.PsshCount++
		}
		out = append(out, c)
	}
	return out
}

func drmNames(cps []ContentProtection) []string {
	var out []string
	seen := map[string]bool{}
	add := func(s string) {
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	for _, c := range cps {
		if c.System != "" {
			add(c.System)
		}
	}
	for _, c := range cps {
		if strings.Contains(strings.ToLower(c.SchemeIDURI), "mp4protection") && c.Value != "" {
			add(strings.ToUpper(c.Value))
		}
	}
	return out
}

// segState is the inherited segment addressing state while walking the MPD.
type segState struct {
	tmpl                      *SegmentTemplate
	list                      *SegmentList
	base                      *SegmentBase
	hasTmpl, hasList, hasBase bool
}

func (s segState) clone() segState {
	c := s
	if s.tmpl != nil {
		t := *s.tmpl
		t.Timeline = append([]TimelineS(nil), s.tmpl.Timeline...)
		c.tmpl = &t
	}
	if s.list != nil {
		l := *s.list
		l.URLs = append([]SegmentURL(nil), s.list.URLs...)
		l.Timeline = append([]TimelineS(nil), s.list.Timeline...)
		c.list = &l
	}
	if s.base != nil {
		b := *s.base
		c.base = &b
	}
	return c
}

func (s *segState) applyTemplate(rt *rawSegmentTemplate) {
	if rt == nil {
		return
	}
	if s.tmpl == nil {
		s.tmpl = &SegmentTemplate{Timescale: 1, StartNumber: 1, ATC: true}
	}
	t := s.tmpl
	if rt.Timescale != nil {
		t.Timescale = int64(atoi(*rt.Timescale))
		if t.Timescale <= 0 {
			t.Timescale = 1
		}
	}
	if rt.Duration != nil {
		t.Duration = int64(atoi64(*rt.Duration))
		t.HasDuration = true
	}
	if rt.StartNumber != nil {
		t.StartNumber = int64(atoi64(*rt.StartNumber))
		t.HasStart = true
	}
	if rt.EndNumber != nil {
		t.EndNumber = int64(atoi64(*rt.EndNumber))
	}
	if rt.PresentationTimeOffset != nil {
		t.PTO = int64(atoi64(*rt.PresentationTimeOffset))
	}
	if rt.AvailabilityTimeOffset != nil {
		t.ATO, t.ATOInf = parseATO(*rt.AvailabilityTimeOffset)
	}
	if rt.AvailabilityTimeComplete != nil {
		t.ATC = parseBoolDefault(*rt.AvailabilityTimeComplete, true)
	}
	if rt.Initialization != nil {
		t.Init = *rt.Initialization
	}
	if rt.Media != nil {
		t.Media = *rt.Media
	}
	if rt.Index != nil {
		t.Index = *rt.Index
	}
	if rt.SegmentTimeline != nil {
		t.Timeline = parseTimeline(rt.SegmentTimeline)
		t.HasTimeline = true
	}
	s.hasTmpl = true
}

func parseATO(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	if strings.EqualFold(s, "INF") {
		return 1e9, true
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, false
	}
	return v, false
}

func parseTimeline(rt *rawSegmentTimeline) []TimelineS {
	out := make([]TimelineS, 0, len(rt.S))
	for _, s := range rt.S {
		e := TimelineS{}
		if s.T != nil {
			e.T = int64(atoi64(*s.T))
			e.HasT = true
		}
		if s.D != nil {
			e.D = int64(atoi64(*s.D))
		}
		if s.R != nil {
			e.R = int64(atoi64(*s.R))
		}
		out = append(out, e)
	}
	return out
}

func (s *segState) applyList(rl *rawSegmentList) {
	if rl == nil {
		return
	}
	if s.list == nil {
		s.list = &SegmentList{Timescale: 1, StartNumber: 1, ATC: true}
	}
	l := s.list
	if rl.Timescale != nil {
		l.Timescale = int64(atoi(*rl.Timescale))
		if l.Timescale <= 0 {
			l.Timescale = 1
		}
	}
	if rl.Duration != nil {
		l.Duration = int64(atoi64(*rl.Duration))
		l.HasDuration = true
	}
	if rl.StartNumber != nil {
		l.StartNumber = int64(atoi64(*rl.StartNumber))
		l.HasStart = true
	}
	if rl.PresentationTimeOffset != nil {
		l.PTO = int64(atoi64(*rl.PresentationTimeOffset))
	}
	if rl.AvailabilityTimeOffset != nil {
		l.ATO, l.ATOInf = parseATO(*rl.AvailabilityTimeOffset)
	}
	if rl.AvailabilityTimeComplete != nil {
		l.ATC = parseBoolDefault(*rl.AvailabilityTimeComplete, true)
	}
	if rl.Initialization != nil {
		l.InitURL = rl.Initialization.SourceURL
		l.InitRange = rl.Initialization.Range
	}
	if rl.SegmentTimeline != nil {
		l.Timeline = parseTimeline(rl.SegmentTimeline)
		l.HasTimeline = true
	}
	if len(rl.SegmentURL) > 0 {
		l.URLs = l.URLs[:0]
		for _, u := range rl.SegmentURL {
			l.URLs = append(l.URLs, SegmentURL{Media: u.Media, MediaRange: u.MediaRange, Index: u.Index, IndexRange: u.IndexRange})
		}
	}
	s.hasList = true
}

func (s *segState) applyBase(rb *rawSegmentBase) {
	if rb == nil {
		return
	}
	if s.base == nil {
		s.base = &SegmentBase{Timescale: 1, ATC: true}
	}
	b := s.base
	if rb.Timescale != nil {
		b.Timescale = int64(atoi(*rb.Timescale))
		if b.Timescale <= 0 {
			b.Timescale = 1
		}
	}
	if rb.PresentationTimeOffset != nil {
		b.PTO = int64(atoi64(*rb.PresentationTimeOffset))
	}
	if rb.AvailabilityTimeOffset != nil {
		b.ATO, b.ATOInf = parseATO(*rb.AvailabilityTimeOffset)
	}
	if rb.AvailabilityTimeComplete != nil {
		b.ATC = parseBoolDefault(*rb.AvailabilityTimeComplete, true)
	}
	if rb.IndexRange != nil {
		b.IndexRange = *rb.IndexRange
	}
	if rb.IndexRangeExact != nil {
		b.IndexRangeExact = parseBoolDefault(*rb.IndexRangeExact, false)
	}
	if rb.Initialization != nil {
		b.InitURL = rb.Initialization.SourceURL
		b.InitRange = rb.Initialization.Range
	}
	if rb.RepresentationIndex != nil {
		b.RepIndexURL = rb.RepresentationIndex.SourceURL
		b.RepIndexRange = rb.RepresentationIndex.Range
	}
	s.hasBase = true
}

// finalize chooses the active segment addressing mode and resolves init URLs.
func (s *segState) finalize(rep *Representation) {
	// Deepest present mode wins; SegmentTemplate > SegmentList > SegmentBase,
	// but a SegmentTemplate without media/timeline can coexist with SegmentBase
	// for index info. Prefer whichever can address media.
	if s.hasList && s.list != nil && len(s.list.URLs) > 0 {
		rep.SegmentKind = "list"
		rep.List = s.list
		rep.Template = nil
		rep.Base = nil
		if s.list.InitURL != "" {
			rep.InitURL = rep.resolveURL(expandTemplateVars(s.list.InitURL, rep, 0, 0))
			rep.InitRange = s.list.InitRange
		}
		return
	}
	if s.hasTmpl && s.tmpl != nil && (s.tmpl.Media != "" || s.tmpl.HasTimeline || s.tmpl.HasDuration) {
		rep.SegmentKind = "template"
		rep.Template = s.tmpl
		rep.List = nil
		rep.Base = s.base
		if s.tmpl.Init != "" {
			rep.InitURL = rep.resolveURL(expandTemplateVars(s.tmpl.Init, rep, 0, 0))
			rep.InitRange = ""
		} else if s.base != nil && s.base.InitURL != "" {
			rep.InitURL = rep.resolveURL(s.base.InitURL)
			rep.InitRange = s.base.InitRange
		}
		return
	}
	if s.hasBase && s.base != nil {
		rep.SegmentKind = "base"
		rep.Base = s.base
		rep.List = nil
		rep.Template = nil
		if s.base.InitURL != "" {
			rep.InitURL = rep.resolveURL(s.base.InitURL)
			rep.InitRange = s.base.InitRange
		} else if s.base.InitRange != "" {
			rep.InitURL = rep.BaseURL
			rep.InitRange = s.base.InitRange
		}
		return
	}
	if s.hasList && s.list != nil && len(s.list.URLs) == 0 && s.list.InitURL != "" {
		// empty SegmentList: treat as base-like
		rep.SegmentKind = "list"
		rep.List = s.list
		rep.InitURL = resolveRef(rep.BaseURL, s.list.InitURL)
		rep.InitRange = s.list.InitRange
		return
	}
	if s.hasTmpl && s.tmpl != nil && s.tmpl.Init != "" && rep.InitURL == "" {
		rep.SegmentKind = "template"
		rep.Template = s.tmpl
		rep.InitURL = rep.resolveURL(expandTemplateVars(s.tmpl.Init, rep, 0, 0))
		return
	}
	// A Representation without SegmentTemplate/SegmentList/SegmentBase but
	// with a BaseURL is a single self-contained Segment (e.g. sidecar WebVTT
	// or a single-file media resource).
	if rep.BaseURL != "" {
		rep.SegmentKind = "single"
		return
	}
	rep.SegmentKind = "none"
}

func resolveRepURLs(rep *Representation) {
	if rep.InitURL != "" {
		rep.InitURL = rep.resolveURL(rep.InitURL)
	}
	if rep.List != nil {
		for i := range rep.List.URLs {
			if rep.List.URLs[i].Media != "" {
				rep.List.URLs[i].Media = rep.resolveURL(rep.List.URLs[i].Media)
			}
		}
	}
	// Keep clone query params on the final BaseURL so single-segment and
	// SegmentBase requests include them; segment/init URLs were already
	// resolved with applyQueryParams above.
	if len(rep.QueryParams) > 0 {
		rep.BaseURL = applyQueryParams(rep.BaseURL, rep.QueryParams)
	}
}

// ExpandTemplate expands DASH URL templates for a representation.
// Supports $$, $RepresentationID$, $Bandwidth$, $Number%, $Time%.
func ExpandTemplate(tmpl string, rep *Representation, number, timeVal int64) string {
	if tmpl == "" || !strings.Contains(tmpl, "$") {
		return tmpl
	}
	var b strings.Builder
	for i := 0; i < len(tmpl); {
		if tmpl[i] != '$' {
			b.WriteByte(tmpl[i])
			i++
			continue
		}
		if i+1 < len(tmpl) && tmpl[i+1] == '$' {
			b.WriteByte('$')
			i += 2
			continue
		}
		end := strings.IndexByte(tmpl[i+1:], '$')
		if end < 0 {
			b.WriteString(tmpl[i:])
			break
		}
		ident := tmpl[i+1 : i+1+end]
		i = i + 1 + end + 1
		name := ident
		fmtSpec := ""
		if p := strings.IndexByte(ident, '%'); p >= 0 {
			name = ident[:p]
			fmtSpec = ident[p:]
		}
		var val int64
		var strVal string
		switch name {
		case "RepresentationID":
			b.WriteString(rep.ID)
			continue
		case "Bandwidth":
			val = int64(rep.Bandwidth)
		case "Number":
			val = number
		case "Time":
			val = timeVal
		default:
			b.WriteString("$" + ident + "$")
			continue
		}
		if fmtSpec != "" {
			strVal = formatDASHNumber(val, fmtSpec)
		} else {
			strVal = strconv.FormatInt(val, 10)
		}
		b.WriteString(strVal)
	}
	return b.String()
}

func expandTemplateVars(tmpl string, rep *Representation, number, timeVal int64) string {
	return ExpandTemplate(tmpl, rep, number, timeVal)
}

// formatDASHNumber formats a numeric template value with a printf-like %0Nd /
// %d / %x / %X tag.
func formatDASHNumber(v int64, spec string) string {
	// spec is like "%06d", "%05d", "%d", "%x", "%X", "%05x"
	if len(spec) < 2 || spec[0] != '%' {
		return strconv.FormatInt(v, 10)
	}
	verb := spec[len(spec)-1]
	flags := spec[1 : len(spec)-1]
	width := 0
	zeroPad := false
	for _, c := range flags {
		switch {
		case c == '0':
			zeroPad = true
		case c >= '1' && c <= '9':
			width = width*10 + int(c-'0')
		}
	}
	var s string
	switch verb {
	case 'x':
		s = strconv.FormatInt(v, 16)
	case 'X':
		s = strings.ToUpper(strconv.FormatInt(v, 16))
	default:
		s = strconv.FormatInt(v, 10)
	}
	if len(s) < width {
		pad := " "
		if zeroPad {
			pad = "0"
		}
		s = strings.Repeat(pad, width-len(s)) + s
	}
	return s
}

func (r *Representation) resolveURL(u string) string {
	return applyQueryParams(resolveRef(r.BaseURL, u), r.QueryParams)
}

// ResolveSegmentURL resolves a possibly relative URL against the representation base.
func (r *Representation) ResolveSegmentURL(u string) string {
	return r.resolveURL(u)
}

// MaxATO returns the effective availabilityTimeOffset for the representation.
func (r *Representation) MaxATO() (float64, bool) {
	if r.Template != nil {
		return r.Template.ATO, r.Template.ATOInf
	}
	if r.List != nil {
		return r.List.ATO, r.List.ATOInf
	}
	if r.Base != nil {
		return r.Base.ATO, r.Base.ATOInf
	}
	return 0, false
}

// AvailabilityComplete reports availabilityTimeComplete for the representation.
func (r *Representation) AvailabilityComplete() bool {
	if r.Template != nil {
		return r.Template.ATC
	}
	if r.List != nil {
		return r.List.ATC
	}
	if r.Base != nil {
		return r.Base.ATC
	}
	return true
}

// FilterReps returns representations for the requested kind.
func (m *MPD) FilterReps(kind string) []Representation {
	var out []Representation
	for _, r := range m.Reps {
		if r.Kind == kind {
			out = append(out, r)
		}
	}
	return out
}

// PeriodReps returns all representations for a period index.
func (m *MPD) PeriodReps(periodIndex int) []Representation {
	var out []Representation
	for _, r := range m.Reps {
		if r.PeriodIndex == periodIndex {
			out = append(out, r)
		}
	}
	return out
}

// ParseLooseDuration is a tolerant helper for nonstandard durations.
func ParseLooseDuration(s string) float64 {
	if v, err := ParseISODuration(s); err == nil {
		return v
	}
	if v, err := strconv.ParseFloat(strings.TrimSpace(s), 64); err == nil {
		return v
	}
	return 0
}
