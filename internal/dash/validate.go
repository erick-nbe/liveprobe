package dash

import (
	"encoding/xml"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Violation is a structural DASH / DASH-IF MPD finding detected by Validate.
// Severity is "warn" by default or "info".
type Violation struct {
	Code     string `json:"code"`
	Severity string `json:"severity,omitempty"`
	Message  string `json:"message"`
}

type vcollector struct {
	order []string
	msg   map[string]string
	sev   map[string]string
	extra map[string]int
}

func newVCollector() *vcollector {
	return &vcollector{msg: map[string]string{}, sev: map[string]string{}, extra: map[string]int{}}
}

func (c *vcollector) add(code, msg string) { c.addSev("warn", code, msg) }

func (c *vcollector) addSev(sev, code, msg string) {
	if _, ok := c.msg[code]; ok {
		c.extra[code]++
		return
	}
	c.order = append(c.order, code)
	c.msg[code] = msg
	c.sev[code] = sev
}

func (c *vcollector) violations() []Violation {
	out := make([]Violation, 0, len(c.order))
	for _, code := range c.order {
		m := c.msg[code]
		if n := c.extra[code]; n > 0 {
			m += fmt.Sprintf(" (+%d more)", n)
		}
		out = append(out, Violation{Code: code, Severity: c.sev[code], Message: m})
	}
	return out
}

type valMPD struct {
	Type                       string                  `xml:"type,attr"`
	ID                         string                  `xml:"id,attr"`
	Profiles                   string                  `xml:"profiles,attr"`
	MinBufferTime              string                  `xml:"minBufferTime,attr"`
	MediaPresentationDuration  string                  `xml:"mediaPresentationDuration,attr"`
	AvailabilityStartTime      string                  `xml:"availabilityStartTime,attr"`
	PublishTime                string                  `xml:"publishTime,attr"`
	MinimumUpdatePeriod        string                  `xml:"minimumUpdatePeriod,attr"`
	TimeShiftBufferDepth       string                  `xml:"timeShiftBufferDepth,attr"`
	SuggestedPresentationDelay string                  `xml:"suggestedPresentationDelay,attr"`
	MaxSegmentDuration         string                  `xml:"maxSegmentDuration,attr"`
	SupplementalProperties     []valDescriptor         `xml:"SupplementalProperty"`
	UTCTimings                 []valUTCTiming          `xml:"UTCTiming"`
	ContentSteering            *valContentSteering     `xml:"ContentSteering"`
	PatchLocations             []valPatchLocation      `xml:"PatchLocation"`
	EventStreams               []valEventStream        `xml:"EventStream"`
	Metrics                    []valMetrics            `xml:"Metrics"`
	ProgramInformations        []valProgramInformation `xml:"ProgramInformation"`
	Periods                    []valPeriod             `xml:"Period"`
}

type valProgramInformation struct {
	Lang               string `xml:"lang,attr"`
	MoreInformationURL string `xml:"moreInformationURL,attr"`
	Title              string `xml:"Title"`
	Source             string `xml:"Source"`
	Copyright          string `xml:"Copyright"`
}

type valLabel struct {
	ID   string `xml:"id,attr"`
	Lang string `xml:"lang,attr"`
	Text string `xml:",chardata"`
}

type valContentComponent struct {
	ID            string          `xml:"id,attr"`
	Lang          string          `xml:"lang,attr"`
	ContentType   string          `xml:"contentType,attr"`
	Par           string          `xml:"par,attr"`
	Tag           string          `xml:"tag,attr"`
	Accessibility []valDescriptor `xml:"Accessibility"`
	Roles         []valDescriptor `xml:"Role"`
	Ratings       []valDescriptor `xml:"Rating"`
	Viewpoints    []valDescriptor `xml:"Viewpoint"`
}

type valSubRepresentation struct {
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
	FramePacking           []valDescriptor        `xml:"FramePacking"`
	AudioChannelConfigs    []valDescriptor        `xml:"AudioChannelConfiguration"`
	EssentialProperties    []valDescriptor        `xml:"EssentialProperty"`
	SupplementalProperties []valDescriptor        `xml:"SupplementalProperty"`
	ContentProtections     []valContentProtection `xml:"ContentProtection"`
}

type valSubset struct {
	ID       string `xml:"id,attr"`
	Contains string `xml:"contains,attr"`
}

type valContentSteering struct {
	URL                    string `xml:",chardata"`
	DefaultServiceLocation string `xml:"defaultServiceLocation,attr"`
	QueryBeforeStart       string `xml:"queryBeforeStart,attr"`
}

type valPatchLocation struct {
	URL             string `xml:",chardata"`
	ServiceLocation string `xml:"serviceLocation,attr"`
	TTL             string `xml:"ttl,attr"`
}

type valUTCTiming struct {
	SchemeIDURI string `xml:"schemeIdUri,attr"`
	Value       string `xml:"value,attr"`
}

type valDescriptor struct {
	SchemeIDURI string `xml:"schemeIdUri,attr"`
	Value       string `xml:"value,attr"`
}

type valContentProtection struct {
	SchemeIDURI string `xml:"schemeIdUri,attr"`
	Value       string `xml:"value,attr"`
	DefaultKID  string `xml:"default_KID,attr"`
}

type valBaseURL struct {
	Value string `xml:",chardata"`
}

type valMetrics struct {
	Reporting []valReporting `xml:"Reporting"`
}

type valReporting struct {
	SchemeIDURI  string `xml:"schemeIdUri,attr"`
	Value        string `xml:"value,attr"`
	ReportingURL string `xml:"reportingUrl,attr"`
	Probability  string `xml:"probability,attr"`
}

type valPeriod struct {
	ID              string              `xml:"id,attr"`
	Start           string              `xml:"start,attr"`
	Duration        string              `xml:"duration,attr"`
	Href            string              `xml:"http://www.w3.org/1999/xlink href,attr"`
	Actuate         string              `xml:"http://www.w3.org/1999/xlink actuate,attr"`
	BaseURLs        []valBaseURL        `xml:"BaseURL"`
	AssetIdentifier []valDescriptor     `xml:"AssetIdentifier"`
	SegmentTemplate *valSegmentTemplate `xml:"SegmentTemplate"`
	SegmentList     *valSegmentList     `xml:"SegmentList"`
	SegmentBase     *valSegmentBase     `xml:"SegmentBase"`
	AdaptationSets  []valAdaptationSet  `xml:"AdaptationSet"`
	EventStreams    []valEventStream    `xml:"EventStream"`
	Supplemental    []valDescriptor     `xml:"SupplementalProperty"`
	Subsets         []valSubset         `xml:"Subset"`
}

type valAdaptationSet struct {
	ID                      string                 `xml:"id,attr"`
	Group                   string                 `xml:"group,attr"`
	Href                    string                 `xml:"http://www.w3.org/1999/xlink href,attr"`
	Actuate                 string                 `xml:"http://www.w3.org/1999/xlink actuate,attr"`
	ContentType             string                 `xml:"contentType,attr"`
	MimeType                string                 `xml:"mimeType,attr"`
	Codecs                  string                 `xml:"codecs,attr"`
	Lang                    string                 `xml:"lang,attr"`
	Profiles                string                 `xml:"profiles,attr"`
	ContainerProfiles       string                 `xml:"containerProfiles,attr"`
	Par                     string                 `xml:"par,attr"`
	ScanType                string                 `xml:"scanType,attr"`
	Width                   string                 `xml:"width,attr"`
	Height                  string                 `xml:"height,attr"`
	MinWidth                string                 `xml:"minWidth,attr"`
	MaxWidth                string                 `xml:"maxWidth,attr"`
	MinHeight               string                 `xml:"minHeight,attr"`
	MaxHeight               string                 `xml:"maxHeight,attr"`
	FrameRate               string                 `xml:"frameRate,attr"`
	MinFrameRate            string                 `xml:"minFrameRate,attr"`
	MaxFrameRate            string                 `xml:"maxFrameRate,attr"`
	SAR                     string                 `xml:"sar,attr"`
	AudioSamplingRate       string                 `xml:"audioSamplingRate,attr"`
	MinBandwidth            string                 `xml:"minBandwidth,attr"`
	MaxBandwidth            string                 `xml:"maxBandwidth,attr"`
	SegmentAlignment        string                 `xml:"segmentAlignment,attr"`
	SubsegmentAlignment     string                 `xml:"subsegmentAlignment,attr"`
	SubsegmentStartsWithSAP string                 `xml:"subsegmentStartsWithSAP,attr"`
	StartWithSAP            string                 `xml:"startWithSAP,attr"`
	BaseURLs                []valBaseURL           `xml:"BaseURL"`
	SegmentTemplate         *valSegmentTemplate    `xml:"SegmentTemplate"`
	SegmentList             *valSegmentList        `xml:"SegmentList"`
	SegmentBase             *valSegmentBase        `xml:"SegmentBase"`
	Representations         []valRepresentation    `xml:"Representation"`
	ContentProtections      []valContentProtection `xml:"ContentProtection"`
	AudioChannelConfigs     []valDescriptor        `xml:"AudioChannelConfiguration"`
	Roles                   []valDescriptor        `xml:"Role"`
	Accessibility           []valDescriptor        `xml:"Accessibility"`
	Viewpoints              []valDescriptor        `xml:"Viewpoint"`
	Ratings                 []valDescriptor        `xml:"Rating"`
	Labels                  []valLabel             `xml:"Label"`
	GroupLabels             []valLabel             `xml:"GroupLabel"`
	FramePacking            []valDescriptor        `xml:"FramePacking"`
	ContentComponents       []valContentComponent  `xml:"ContentComponent"`
	EssentialProperties     []valDescriptor        `xml:"EssentialProperty"`
	SupplementalProperties  []valDescriptor        `xml:"SupplementalProperty"`
	InbandEventStreams      []valInbandEventStream `xml:"InbandEventStream"`
}

type valRepresentation struct {
	ID                      string                 `xml:"id,attr"`
	Href                    string                 `xml:"http://www.w3.org/1999/xlink href,attr"`
	Actuate                 string                 `xml:"http://www.w3.org/1999/xlink actuate,attr"`
	MimeType                string                 `xml:"mimeType,attr"`
	Codecs                  string                 `xml:"codecs,attr"`
	Bandwidth               string                 `xml:"bandwidth,attr"`
	AverageBandwidth        string                 `xml:"averageBandwidth,attr"`
	Width                   string                 `xml:"width,attr"`
	Height                  string                 `xml:"height,attr"`
	FrameRate               string                 `xml:"frameRate,attr"`
	SAR                     string                 `xml:"sar,attr"`
	AudioSamplingRate       string                 `xml:"audioSamplingRate,attr"`
	QualityRanking          string                 `xml:"qualityRanking,attr"`
	StartWithSAP            string                 `xml:"startWithSAP,attr"`
	SubsegmentStartsWithSAP string                 `xml:"subsegmentStartsWithSAP,attr"`
	ScanType                string                 `xml:"scanType,attr"`
	Profiles                string                 `xml:"profiles,attr"`
	DependencyID            string                 `xml:"dependencyId,attr"`
	MediaStreamStructureID  string                 `xml:"mediaStreamStructureId,attr"`
	BaseURLs                []valBaseURL           `xml:"BaseURL"`
	SegmentTemplate         *valSegmentTemplate    `xml:"SegmentTemplate"`
	SegmentList             *valSegmentList        `xml:"SegmentList"`
	SegmentBase             *valSegmentBase        `xml:"SegmentBase"`
	ContentProtections      []valContentProtection `xml:"ContentProtection"`
	AudioChannelConfigs     []valDescriptor        `xml:"AudioChannelConfiguration"`
	Roles                   []valDescriptor        `xml:"Role"`
	Accessibility           []valDescriptor        `xml:"Accessibility"`
	Viewpoints              []valDescriptor        `xml:"Viewpoint"`
	Ratings                 []valDescriptor        `xml:"Rating"`
	Labels                  []valLabel             `xml:"Label"`
	GroupLabels             []valLabel             `xml:"GroupLabel"`
	FramePacking            []valDescriptor        `xml:"FramePacking"`
	SubRepresentations      []valSubRepresentation `xml:"SubRepresentation"`
	EssentialProperties     []valDescriptor        `xml:"EssentialProperty"`
	SupplementalProperties  []valDescriptor        `xml:"SupplementalProperty"`
	InbandEventStreams      []valInbandEventStream `xml:"InbandEventStream"`
}

type valSegmentTemplate struct {
	Timescale                string              `xml:"timescale,attr"`
	Duration                 string              `xml:"duration,attr"`
	StartNumber              string              `xml:"startNumber,attr"`
	EndNumber                string              `xml:"endNumber,attr"`
	PresentationTimeOffset   string              `xml:"presentationTimeOffset,attr"`
	AvailabilityTimeOffset   string              `xml:"availabilityTimeOffset,attr"`
	AvailabilityTimeComplete string              `xml:"availabilityTimeComplete,attr"`
	Media                    string              `xml:"media,attr"`
	Initialization           string              `xml:"initialization,attr"`
	Index                    string              `xml:"index,attr"`
	BitstreamSwitching       string              `xml:"bitstreamSwitching,attr"`
	IndexRange               string              `xml:"indexRange,attr"`
	IndexRangeExact          string              `xml:"indexRangeExact,attr"`
	SegmentTimeline          *valSegmentTimeline `xml:"SegmentTimeline"`
}

type valSegmentList struct {
	Timescale                string              `xml:"timescale,attr"`
	Duration                 string              `xml:"duration,attr"`
	StartNumber              string              `xml:"startNumber,attr"`
	PresentationTimeOffset   string              `xml:"presentationTimeOffset,attr"`
	AvailabilityTimeOffset   string              `xml:"availabilityTimeOffset,attr"`
	AvailabilityTimeComplete string              `xml:"availabilityTimeComplete,attr"`
	IndexRange               string              `xml:"indexRange,attr"`
	IndexRangeExact          string              `xml:"indexRangeExact,attr"`
	Initialization           *valInitialization  `xml:"Initialization"`
	SegmentURLs              []valSegmentURL     `xml:"SegmentURL"`
	SegmentTimeline          *valSegmentTimeline `xml:"SegmentTimeline"`
}

type valSegmentURL struct {
	Media      string `xml:"media,attr"`
	MediaRange string `xml:"mediaRange,attr"`
	Index      string `xml:"index,attr"`
	IndexRange string `xml:"indexRange,attr"`
}

type valSegmentBase struct {
	Timescale                string             `xml:"timescale,attr"`
	PresentationTimeOffset   string             `xml:"presentationTimeOffset,attr"`
	AvailabilityTimeOffset   string             `xml:"availabilityTimeOffset,attr"`
	AvailabilityTimeComplete string             `xml:"availabilityTimeComplete,attr"`
	IndexRange               string             `xml:"indexRange,attr"`
	IndexRangeExact          string             `xml:"indexRangeExact,attr"`
	TimeShiftBufferDepth     string             `xml:"timeShiftBufferDepth,attr"`
	Initialization           *valInitialization `xml:"Initialization"`
	RepresentationIndex      *valInitialization `xml:"RepresentationIndex"`
}

type valInitialization struct {
	SourceURL string `xml:"sourceURL,attr"`
	Range     string `xml:"range,attr"`
}

type valSegmentTimeline struct {
	S []valS `xml:"S"`
}

type valS struct {
	T string `xml:"t,attr"`
	D string `xml:"d,attr"`
	R string `xml:"r,attr"`
	N string `xml:"n,attr"`
}

type valEventStream struct {
	SchemeIDURI string     `xml:"schemeIdUri,attr"`
	Value       string     `xml:"value,attr"`
	Timescale   string     `xml:"timescale,attr"`
	Href        string     `xml:"http://www.w3.org/1999/xlink href,attr"`
	Actuate     string     `xml:"http://www.w3.org/1999/xlink actuate,attr"`
	Events      []valEvent `xml:"Event"`
}

type valEvent struct {
	PresentationTime string `xml:"presentationTime,attr"`
	Duration         string `xml:"duration,attr"`
	ID               string `xml:"id,attr"`
	MessageData      string `xml:"messageData,attr"`
	ContentEncoding  string `xml:"contentEncoding,attr"`
	InnerXML         string `xml:",innerxml"`
}

type valInbandEventStream struct {
	SchemeIDURI string `xml:"schemeIdUri,attr"`
	Value       string `xml:"value,attr"`
	Timescale   string `xml:"timescale,attr"`
}

var (
	valByteRangeRe = regexp.MustCompile(`^[0-9]+-[0-9]*$`)
	valUUIDRe      = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	valHex4Re      = regexp.MustCompile(`^[0-9a-fA-F]{4}$`)
	valLayoutRe    = regexp.MustCompile(`^[1-9][0-9]*x[1-9][0-9]*$`)
	valFormatRe    = regexp.MustCompile(`^%0?[0-9]*d$`)
	valRatioRe     = regexp.MustCompile(`^[0-9]*:[0-9]*$`)
	valCondUintRe  = regexp.MustCompile(`^(true|false|[0-9]+)$`)
)

func parseValInt(s string) (int64, bool) {
	n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	if err != nil {
		return 0, false
	}
	return n, true
}

func parseValUint(s string) (int64, bool) {
	n, err := strconv.ParseUint(strings.TrimSpace(s), 10, 64)
	if err != nil {
		return 0, false
	}
	return int64(n), true
}

func checkIntAttr(c *vcollector, ctx, name, v string, min int64) (int64, bool) {
	if v == "" {
		return 0, false
	}
	n, ok := parseValInt(v)
	if !ok || n < min {
		c.add("attr-number", fmt.Sprintf("%s: @%s=%q must be an integer >= %d", ctx, name, v, min))
		return 0, false
	}
	return n, true
}

func checkBoolAttr(c *vcollector, ctx, name, v string) {
	if v != "" && v != "true" && v != "false" {
		c.add("attr-bool", fmt.Sprintf("%s: @%s=%q must be true or false", ctx, name, v))
	}
}

func checkDurationAttr(c *vcollector, ctx, name, v string, allowZero bool) (float64, bool) {
	if v == "" {
		return 0, false
	}
	d, err := ParseISODuration(v)
	if err != nil || d < 0 || (!allowZero && d == 0) {
		c.add("duration", fmt.Sprintf("%s: @%s=%q is not a valid %s ISO 8601 duration", ctx, name, v, map[bool]string{true: "non-negative", false: "positive"}[allowZero]))
		return 0, false
	}
	return d, true
}

func checkATOAttr(c *vcollector, ctx, v string) {
	if v == "" {
		return
	}
	s := strings.TrimSpace(v)
	if strings.EqualFold(s, "INF") {
		return
	}
	if _, err := strconv.ParseFloat(s, 64); err != nil {
		c.add("attr-number", fmt.Sprintf("%s: @availabilityTimeOffset=%q must be a decimal number or INF", ctx, v))
	}
}

func checkByteRange(c *vcollector, ctx, name, v string) {
	if v == "" {
		return
	}
	if !valByteRangeRe.MatchString(strings.TrimSpace(v)) {
		c.add("byte-range", fmt.Sprintf("%s: @%s=%q must be a single byte-range first-last range", ctx, name, v))
	}
}

func checkXLink(c *vcollector, ctx, href, actuate string) {
	if actuate != "" && href == "" {
		c.add("xlink", fmt.Sprintf("%s: xlink:actuate must not be present without xlink:href", ctx))
	}
}

func validateEventStreams(c *vcollector, ctx string, streams []valEventStream) {
	for _, es := range streams {
		ec := ctx + " EventStream"
		checkXLink(c, ec, es.Href, es.Actuate)
		if strings.TrimSpace(es.SchemeIDURI) == "" {
			c.add("eventstream", ec+" requires schemeIdUri")
		}
		if es.Timescale != "" {
			checkIntAttr(c, ec, "timescale", es.Timescale, 1)
		}
		for _, ev := range es.Events {
			if ev.PresentationTime != "" {
				checkIntAttr(c, ec+" Event", "presentationTime", ev.PresentationTime, 0)
			}
			if ev.Duration != "" {
				checkIntAttr(c, ec+" Event", "duration", ev.Duration, 0)
			}
			if ev.ID != "" {
				if _, ok := parseValUint(ev.ID); !ok {
					c.add("eventstream", fmt.Sprintf("%s Event@id=%q must be an unsigned integer", ec, ev.ID))
				}
			}
		}
	}
}

func validateInbandStreams(c *vcollector, ctx string, streams []valInbandEventStream) {
	for _, ib := range streams {
		if strings.TrimSpace(ib.SchemeIDURI) == "" {
			c.add("inband-eventstream", ctx+" InbandEventStream requires schemeIdUri")
		}
		if ib.Timescale != "" {
			checkIntAttr(c, ctx+" InbandEventStream", "timescale", ib.Timescale, 1)
		}
	}
}

func validateSegmentTimelineRaw(c *vcollector, ctx string, tl *valSegmentTimeline) {
	if tl == nil {
		return
	}
	if len(tl.S) == 0 {
		c.add("timeline", ctx+": SegmentTimeline must contain at least one S element")
		return
	}
	for i, s := range tl.S {
		sc := fmt.Sprintf("%s S[%d]", ctx, i)
		if strings.TrimSpace(s.D) == "" {
			c.add("timeline", sc+" requires @d")
		} else if d, ok := parseValUint(s.D); !ok || d == 0 {
			c.add("timeline", fmt.Sprintf("%s: @d=%q must be a positive integer", sc, s.D))
		}
		if s.T != "" {
			if _, ok := parseValUint(s.T); !ok {
				c.add("timeline", fmt.Sprintf("%s: @t=%q must be a non-negative integer", sc, s.T))
			}
		}
		if s.R != "" {
			if _, ok := parseValInt(s.R); !ok {
				c.add("timeline", fmt.Sprintf("%s: @r=%q must be an integer", sc, s.R))
			}
		}
		if s.N != "" {
			if n, ok := parseValUint(s.N); !ok || n == 0 {
				c.add("timeline", fmt.Sprintf("%s: @n=%q must be a positive integer", sc, s.N))
			}
		}
	}
}

func validateSegmentTemplateRaw(c *vcollector, ctx string, t *valSegmentTemplate) {
	if t == nil {
		return
	}
	ec := ctx + " SegmentTemplate"
	if t.Timescale != "" {
		checkIntAttr(c, ec, "timescale", t.Timescale, 1)
	}
	if t.Duration != "" {
		checkIntAttr(c, ec, "duration", t.Duration, 1)
	}
	if t.StartNumber != "" {
		checkIntAttr(c, ec, "startNumber", t.StartNumber, 0)
	}
	if t.EndNumber != "" {
		checkIntAttr(c, ec, "endNumber", t.EndNumber, 0)
	}
	if t.PresentationTimeOffset != "" {
		checkIntAttr(c, ec, "presentationTimeOffset", t.PresentationTimeOffset, 0)
	}
	checkATOAttr(c, ec, t.AvailabilityTimeOffset)
	checkBoolAttr(c, ec, "availabilityTimeComplete", t.AvailabilityTimeComplete)
	checkByteRange(c, ec, "indexRange", t.IndexRange)
	checkBoolAttr(c, ec, "indexRangeExact", t.IndexRangeExact)
	if t.IndexRangeExact != "" && t.IndexRange == "" {
		c.add("segment-index", ec+": @indexRangeExact requires @indexRange")
	}
	if t.Duration != "" && t.SegmentTimeline != nil {
		c.add("segment-template-exclusive", ec+": @duration and SegmentTimeline must not both be present")
	}
	validateSegmentTimelineRaw(c, ec, t.SegmentTimeline)
}

func validateSegmentListRaw(c *vcollector, ctx string, l *valSegmentList) {
	if l == nil {
		return
	}
	ec := ctx + " SegmentList"
	if l.Timescale != "" {
		checkIntAttr(c, ec, "timescale", l.Timescale, 1)
	}
	if l.Duration != "" {
		checkIntAttr(c, ec, "duration", l.Duration, 1)
	}
	if l.StartNumber != "" {
		checkIntAttr(c, ec, "startNumber", l.StartNumber, 0)
	}
	if l.PresentationTimeOffset != "" {
		checkIntAttr(c, ec, "presentationTimeOffset", l.PresentationTimeOffset, 0)
	}
	checkATOAttr(c, ec, l.AvailabilityTimeOffset)
	checkBoolAttr(c, ec, "availabilityTimeComplete", l.AvailabilityTimeComplete)
	checkByteRange(c, ec, "indexRange", l.IndexRange)
	checkBoolAttr(c, ec, "indexRangeExact", l.IndexRangeExact)
	if l.IndexRangeExact != "" && l.IndexRange == "" {
		c.add("segment-index", ec+": @indexRangeExact requires @indexRange")
	}
	if l.Duration != "" && l.SegmentTimeline != nil {
		c.add("segment-list-exclusive", ec+": @duration and SegmentTimeline must not both be present")
	}
	if len(l.SegmentURLs) > 1 && l.Duration == "" && l.SegmentTimeline == nil {
		c.add("segment-list-duration", ec+": more than one SegmentURL requires @duration or SegmentTimeline")
	}
	if l.Initialization != nil {
		checkByteRange(c, ec+" Initialization", "range", l.Initialization.Range)
	}
	for i, u := range l.SegmentURLs {
		uc := fmt.Sprintf("%s SegmentURL[%d]", ec, i)
		checkByteRange(c, uc, "mediaRange", u.MediaRange)
		checkByteRange(c, uc, "indexRange", u.IndexRange)
	}
	validateSegmentTimelineRaw(c, ec, l.SegmentTimeline)
}

func validateSegmentBaseRaw(c *vcollector, ctx string, b *valSegmentBase) {
	if b == nil {
		return
	}
	ec := ctx + " SegmentBase"
	if b.Timescale != "" {
		checkIntAttr(c, ec, "timescale", b.Timescale, 1)
	}
	if b.PresentationTimeOffset != "" {
		checkIntAttr(c, ec, "presentationTimeOffset", b.PresentationTimeOffset, 0)
	}
	checkATOAttr(c, ec, b.AvailabilityTimeOffset)
	checkBoolAttr(c, ec, "availabilityTimeComplete", b.AvailabilityTimeComplete)
	checkByteRange(c, ec, "indexRange", b.IndexRange)
	checkBoolAttr(c, ec, "indexRangeExact", b.IndexRangeExact)
	if b.IndexRangeExact != "" && b.IndexRange == "" {
		c.add("segment-index", ec+": @indexRangeExact requires @indexRange")
	}
	if b.TimeShiftBufferDepth != "" {
		checkDurationAttr(c, ec, "timeShiftBufferDepth", b.TimeShiftBufferDepth, false)
	}
	if b.Initialization != nil {
		checkByteRange(c, ec+" Initialization", "range", b.Initialization.Range)
	}
	if b.RepresentationIndex != nil {
		checkByteRange(c, ec+" RepresentationIndex", "range", b.RepresentationIndex.Range)
	}
}

func validateSegmentInfoRaw(c *vcollector, ctx string, t *valSegmentTemplate, l *valSegmentList, b *valSegmentBase) {
	n := 0
	if t != nil {
		n++
		validateSegmentTemplateRaw(c, ctx, t)
	}
	if l != nil {
		n++
		validateSegmentListRaw(c, ctx, l)
	}
	if b != nil {
		n++
		validateSegmentBaseRaw(c, ctx, b)
	}
	if n > 1 {
		c.add("segment-exclusive", ctx+": at most one of SegmentTemplate, SegmentList or SegmentBase may be present")
	}
}

func validateDescriptorCommon(c *vcollector, ctx, scheme string, atMPD bool) bool {
	if strings.TrimSpace(scheme) == "" {
		c.add("descriptor", ctx+" descriptor requires schemeIdUri")
		return false
	}
	if strings.TrimSpace(scheme) == "urn:mpeg:dash:fallback:2016" && !atMPD {
		c.add("descriptor", ctx+": urn:mpeg:dash:fallback:2016 must be a SupplementalProperty on MPD level")
	}
	return true
}

func validateRoles(c *vcollector, ctx string, roles []valDescriptor) {
	for _, r := range roles {
		if !validateDescriptorCommon(c, ctx+" Role", r.SchemeIDURI, false) {
			continue
		}
		switch r.SchemeIDURI {
		case "urn:mpeg:dash:role:2011":
			switch r.Value {
			case "caption", "subtitle", "main", "alternate", "supplementary", "commentary", "dub", "sign", "emergency":
			default:
				c.add("role", fmt.Sprintf("%s: Role value %q must be caption, subtitle, main, alternate, supplementary, commentary, dub, sign or emergency", ctx, r.Value))
			}
		case "urn:mpeg:dash:stereoid:2011":
			if !strings.HasPrefix(r.Value, "l") && !strings.HasPrefix(r.Value, "r") {
				c.add("role", fmt.Sprintf("%s: Role stereoid value %q must start with 'l' or 'r'", ctx, r.Value))
			}
		}
	}
}

func validateAudioChannelConfigs(c *vcollector, ctx string, list []valDescriptor) {
	for _, d := range list {
		if !validateDescriptorCommon(c, ctx+" AudioChannelConfiguration", d.SchemeIDURI, false) {
			continue
		}
		if strings.TrimSpace(d.Value) == "" {
			c.add("audio-channel", ctx+" AudioChannelConfiguration requires value")
		}
		if d.SchemeIDURI == "urn:mpeg:dash:outputChannelPositionList:2012" && len(strings.Fields(d.Value)) <= 1 {
			c.add("audio-channel", ctx+" AudioChannelConfiguration outputChannelPositionList needs a space-delimited position list")
		}
	}
}

func validateContentProtections(c *vcollector, ctx string, list []valContentProtection, fromRep bool) {
	for _, cp := range list {
		scheme := strings.TrimSpace(cp.SchemeIDURI)
		if scheme == "" {
			c.add("content-protection", ctx+" ContentProtection requires schemeIdUri")
			continue
		}
		if fromRep {
			c.add("content-protection", ctx+" ContentProtection should be signalled on AdaptationSet (DASH-IF)")
		}
		switch scheme {
		case "urn:mpeg:dash:mp4protection:2011":
			if len(strings.TrimSpace(cp.Value)) != 4 {
				c.add("content-protection", fmt.Sprintf("%s: ContentProtection mp4protection value %q must be a 4-character scheme fourCC", ctx, cp.Value))
			}
		case "urn:mpeg:dash:13818:1:CA_descriptor:2011":
			if !valHex4Re.MatchString(strings.TrimSpace(cp.Value)) {
				c.add("content-protection", fmt.Sprintf("%s: ContentProtection CA_descriptor value %q must be 4 hexadecimal digits", ctx, cp.Value))
			}
		}
		if kid := strings.TrimSpace(cp.DefaultKID); kid != "" {
			k := strings.TrimPrefix(strings.ToLower(kid), "urn:uuid:")
			if !valUUIDRe.MatchString(k) {
				c.add("content-protection", fmt.Sprintf("%s: ContentProtection default_KID %q is not a UUID", ctx, cp.DefaultKID))
			}
		}
	}
}

func validateThumbnailDescriptor(c *vcollector, ctx string, d valDescriptor, hasBandwidth bool, width, height string) {
	if d.SchemeIDURI != "http://dashif.org/guidelines/thumbnail_tile" {
		return
	}
	if !valLayoutRe.MatchString(strings.TrimSpace(d.Value)) {
		c.add("thumbnail-tile", fmt.Sprintf("%s: thumbnail_tile value %q must be <cols>x<rows> with positive integers", ctx, d.Value))
	}
	if !hasBandwidth {
		c.add("thumbnail-tile", ctx+": thumbnail_tile requires Representation@bandwidth")
	}
	if strings.TrimSpace(width) == "" || strings.TrimSpace(height) == "" {
		c.add("thumbnail-tile", ctx+": thumbnail_tile requires width and height on the Representation or AdaptationSet")
	}
}

func validateEssentialProps(c *vcollector, ctx string, props []valDescriptor, hasBandwidth bool, width, height string) {
	for _, d := range props {
		if !validateDescriptorCommon(c, ctx+" EssentialProperty", d.SchemeIDURI, false) {
			continue
		}
		validateThumbnailDescriptor(c, ctx, d, hasBandwidth, width, height)
	}
}

func validateSupplementalProps(c *vcollector, ctx string, props []valDescriptor, atMPD bool) {
	for _, d := range props {
		validateDescriptorCommon(c, ctx+" SupplementalProperty", d.SchemeIDURI, atMPD)
	}
}

func validateTemplateString(c *vcollector, ctx, field, s string) (hasNumber, hasTime bool) {
	for i := 0; i < len(s); {
		start := strings.IndexByte(s[i:], '$')
		if start < 0 {
			break
		}
		start += i
		if start+1 < len(s) && s[start+1] == '$' {
			i = start + 2
			continue
		}
		end := strings.IndexByte(s[start+1:], '$')
		if end < 0 {
			c.add("segment-template-var", fmt.Sprintf("%s: %s has an unterminated $ template identifier", ctx, field))
			break
		}
		token := s[start+1 : start+1+end]
		i = start + 1 + end + 1
		if token == "" {
			c.add("segment-template-var", fmt.Sprintf("%s: %s contains an empty $ identifier", ctx, field))
			continue
		}
		name := token
		format := ""
		if p := strings.IndexByte(token, '%'); p >= 0 {
			name = token[:p]
			format = token[p:]
		}
		switch name {
		case "RepresentationID":
			if format != "" {
				c.add("segment-template-var", fmt.Sprintf("%s: $RepresentationID$ in %s must not carry a format tag", ctx, field))
			}
		case "Number":
			hasNumber = true
		case "Time":
			hasTime = true
		case "Bandwidth", "SubNumber":
		default:
			c.add("segment-template-var", fmt.Sprintf("%s: unknown template identifier $%s$ in %s", ctx, name, field))
		}
		if format != "" && !valFormatRe.MatchString(format) {
			c.add("segment-template-var", fmt.Sprintf("%s: invalid format tag %q on template identifier in %s", ctx, format, field))
		}
	}
	return
}

func validateEffectiveTimeline(c *vcollector, ctx string, tl []TimelineS, timescale int64, maxSegDur float64) {
	if len(tl) == 0 {
		return
	}
	if timescale <= 0 {
		timescale = 1
	}
	var end int64
	for i, s := range tl {
		if s.D <= 0 {
			continue
		}
		if maxSegDur > 0 {
			secs := float64(s.D) / float64(timescale)
			if secs > maxSegDur+0.001 {
				c.add("timeline-maxduration", fmt.Sprintf("%s: S[%d] duration %.3fs exceeds MPD@maxSegmentDuration %.3fs", ctx, i, secs, maxSegDur))
			}
		}
		start := end
		if s.HasT {
			if s.T < 0 {
				c.add("timeline", fmt.Sprintf("%s: S[%d]@t must be non-negative", ctx, i))
			} else {
				if s.T < end {
					c.add("timeline-overlap", fmt.Sprintf("%s: S[%d]@t=%d overlaps previous segment end %d", ctx, i, s.T, end))
				}
				start = s.T
			}
		}
		if s.R < 0 {
			if i+1 < len(tl) {
				if !tl[i+1].HasT {
					c.add("timeline-r", fmt.Sprintf("%s: negative S[%d]@r requires the next S to carry @t", ctx, i))
				}
				end = start
			} else {
				end = start
			}
			continue
		}
		reps := s.R + 1
		if s.D > 0 && reps > (1<<62)/s.D {
			c.add("timeline", fmt.Sprintf("%s: S[%d] duration overflow", ctx, i))
			continue
		}
		end = start + s.D*reps
	}
}

func validateEffectiveTemplate(c *vcollector, rep Representation, maxSegDur float64) {
	t := rep.Template
	if t == nil {
		return
	}
	ctx := fmt.Sprintf("Representation %q", rep.ID)
	if t.HasDuration && t.HasTimeline {
		c.add("segment-template-exclusive", ctx+": effective SegmentTemplate has both @duration and SegmentTimeline")
	}
	if strings.TrimSpace(t.Media) == "" {
		c.add("segment-template-media", ctx+": effective SegmentTemplate has no @media template")
	}
	if t.Timescale <= 0 {
		c.add("segment-template-attr", ctx+": effective SegmentTemplate timescale must be positive")
	}
	if strings.TrimSpace(t.Media) != "" {
		hasNum, hasTime := validateTemplateString(c, ctx+" media", "SegmentTemplate@media", t.Media)
		if (t.HasDuration || t.HasTimeline) && !hasNum && !hasTime {
			c.add("segment-template-var", ctx+": SegmentTemplate@media needs $Number$ or $Time$ when using duration/SegmentTimeline")
		}
		if hasTime && !t.HasTimeline {
			c.add("segment-template-time", ctx+": $Time$ addressing requires SegmentTimeline")
		}
	}
	if t.Init != "" {
		hasNum, hasTime := validateTemplateString(c, ctx+" initialization", "SegmentTemplate@initialization", t.Init)
		if hasNum || hasTime {
			c.add("segment-template-attr", ctx+": SegmentTemplate@initialization must not include $Number$ or $Time$")
		}
	}
	if t.Index != "" {
		validateTemplateString(c, ctx+" index", "SegmentTemplate@index", t.Index)
	}
	if t.HasTimeline {
		validateEffectiveTimeline(c, ctx, t.Timeline, t.Timescale, maxSegDur)
	}
}

func validatePeriodsRaw(c *vcollector, mpd *valMPD, doc *MPD, dynamic bool) {
	seenPeriodIDs := map[string]bool{}
	for pi, p := range mpd.Periods {
		pc := fmt.Sprintf("Period[%d]", pi)
		if p.ID != "" {
			if seenPeriodIDs[p.ID] {
				c.add("period-id", fmt.Sprintf("duplicate Period@id %q", p.ID))
			}
			seenPeriodIDs[p.ID] = true
		} else if dynamic {
			c.add("period-id", pc+" requires @id in a dynamic MPD")
		}
		checkXLink(c, pc, p.Href, p.Actuate)
		if p.Start != "" {
			checkDurationAttr(c, pc, "start", p.Start, true)
		}
		if p.Duration != "" {
			checkDurationAttr(c, pc, "duration", p.Duration, true)
		}
		validateSegmentInfoRaw(c, pc, p.SegmentTemplate, p.SegmentList, p.SegmentBase)
		validateEventStreams(c, pc, p.EventStreams)
		validateSupplementalProps(c, pc, p.Supplemental, false)
		validatePeriodAdaptationSets(c, pc, &p, pi)
	}
	if doc != nil {
		if len(doc.Periods) == 0 {
			c.add("mpd-periods", "MPD must contain at least one Period")
		}
		for i := 1; i < len(doc.Periods); i++ {
			prev, cur := doc.Periods[i-1], doc.Periods[i]
			if cur.HasStart && prev.HasStart && cur.Start < prev.Start-0.001 {
				c.add("period-order", fmt.Sprintf("Period[%d] starts at %.3fs before Period[%d] (%.3fs)", i, cur.Start, i-1, prev.Start))
			}
			if prev.HasDuration && cur.HasStart && prev.Start+prev.Duration > cur.Start+0.001 {
				c.add("period-overlap", fmt.Sprintf("Period[%d] ends at %.3fs after Period[%d] starts (%.3fs)", i-1, prev.Start+prev.Duration, i, cur.Start))
			}
		}
	}
}

func validatePeriodAdaptationSets(c *vcollector, pc string, p *valPeriod, pi int) {
	periodRepIDs := map[string]bool{}
	seenPeriodRep := map[string]bool{}
	for _, aset := range p.AdaptationSets {
		for _, r := range aset.Representations {
			if r.Href != "" {
				continue
			}
			if r.ID != "" {
				periodRepIDs[r.ID] = true
				if seenPeriodRep[r.ID] {
					c.add("rep-duplicate-id", fmt.Sprintf("%s: duplicate Representation@id %q within Period", pc, r.ID))
				}
				seenPeriodRep[r.ID] = true
			}
		}
	}
	seenAS := map[string]bool{}
	for ai, as := range p.AdaptationSets {
		ac := fmt.Sprintf("%s AdaptationSet[%d]", pc, ai)
		if as.ID != "" {
			if seenAS[as.ID] {
				c.add("adaptation-id", fmt.Sprintf("%s: duplicate AdaptationSet@id %q within Period", pc, as.ID))
			}
			seenAS[as.ID] = true
		}
		checkXLink(c, ac, as.Href, as.Actuate)
		validateSegmentInfoRaw(c, ac, as.SegmentTemplate, as.SegmentList, as.SegmentBase)
		if len(as.Representations) == 0 && as.Href == "" {
			c.add("adaptation-empty", ac+" must contain at least one Representation")
		}
		validateAdaptationBounds(c, ac, &as)

		// Common attributes must not be repeated on both AdaptationSet and its Representations.
		common := []string{"profiles", "width", "height", "sar", "frameRate", "audioSamplingRate", "mimeType", "codecs", "startWithSAP", "scanType"}
		asAttrs := map[string]string{
			"profiles": as.Profiles, "width": as.Width, "height": as.Height, "sar": as.SAR,
			"frameRate": as.FrameRate, "audioSamplingRate": as.AudioSamplingRate,
			"mimeType": as.MimeType, "codecs": as.Codecs, "startWithSAP": as.StartWithSAP,
		}
		for _, rep := range as.Representations {
			repAttrs := map[string]string{
				"profiles": rep.Profiles, "width": rep.Width, "height": rep.Height, "sar": rep.SAR,
				"frameRate": rep.FrameRate, "audioSamplingRate": rep.AudioSamplingRate,
				"mimeType": rep.MimeType, "codecs": rep.Codecs, "scanType": rep.ScanType,
			}
			for _, k := range common {
				if asAttrs[k] != "" && repAttrs[k] != "" {
					c.add("adaptation-rep-attrs", fmt.Sprintf("%s: common attribute @%s is repeated on both AdaptationSet and Representation", ac, k))
				}
			}
		}

		mimes := map[string]bool{}
		kinds := map[string]bool{}
		for ri, rep := range as.Representations {
			rc := fmt.Sprintf("%s Representation[%d]", ac, ri)
			if rep.ID != "" {
				rc = fmt.Sprintf("%s Representation %q", ac, rep.ID)
			}
			checkXLink(c, rc, rep.Href, rep.Actuate)
			if rep.Href == "" {
				if strings.TrimSpace(rep.ID) == "" {
					c.add("rep-id", rc+" requires @id")
				} else if strings.ContainsAny(rep.ID, " \t\r\n") {
					c.add("rep-id", fmt.Sprintf("%s: @id=%q must not contain whitespace", rc, rep.ID))
				}
				if strings.TrimSpace(rep.Bandwidth) == "" {
					c.add("rep-bandwidth", rc+" requires @bandwidth")
				} else if bw, ok := parseValUint(rep.Bandwidth); !ok || bw == 0 {
					c.add("rep-bandwidth", fmt.Sprintf("%s: @bandwidth=%q must be a positive integer", rc, rep.Bandwidth))
				}
			}
			if rep.AverageBandwidth != "" {
				if bw, ok := parseValUint(rep.AverageBandwidth); !ok || bw == 0 {
					c.add("attr-number", fmt.Sprintf("%s: @averageBandwidth=%q must be a positive integer", rc, rep.AverageBandwidth))
				}
			}
			for _, nv := range []struct{ name, v string }{{"width", rep.Width}, {"height", rep.Height}, {"audioSamplingRate", rep.AudioSamplingRate}} {
				if nv.v != "" {
					if n, ok := parseValUint(nv.v); !ok || n == 0 {
						c.add("attr-number", fmt.Sprintf("%s: @%s=%q must be a positive integer", rc, nv.name, nv.v))
					}
				}
			}
			if rep.FrameRate != "" {
				if ParseFrameRate(rep.FrameRate) <= 0 {
					c.add("attr-number", fmt.Sprintf("%s: @frameRate=%q is invalid", rc, rep.FrameRate))
				}
			}
			if rep.QualityRanking != "" {
				if n, ok := parseValUint(rep.QualityRanking); !ok || n == 0 {
					c.add("attr-number", fmt.Sprintf("%s: @qualityRanking=%q must be a positive integer", rc, rep.QualityRanking))
				}
			}
			if rep.ScanType != "" && rep.ScanType != "progressive" && rep.ScanType != "interlaced" && rep.ScanType != "unknown" {
				c.add("attr-enum", fmt.Sprintf("%s: @scanType=%q must be progressive, interlaced or unknown", rc, rep.ScanType))
			}
			if rep.DependencyID != "" && !periodRepIDs[rep.DependencyID] {
				c.add("rep-dependency", fmt.Sprintf("%s: @dependencyId %q does not reference a Representation in the same Period", rc, rep.DependencyID))
			}
			validateSegmentInfoRaw(c, rc, rep.SegmentTemplate, rep.SegmentList, rep.SegmentBase)
			validateContentProtections(c, rc, rep.ContentProtections, true)
			validateRoles(c, rc, rep.Roles)
			validateAudioChannelConfigs(c, rc, rep.AudioChannelConfigs)
			validateInbandStreams(c, rc, rep.InbandEventStreams)
			validateSupplementalProps(c, rc, rep.SupplementalProperties, false)
			effMime := rep.MimeType
			if effMime == "" {
				effMime = as.MimeType
			}
			if effMime == "" {
				c.add("rep-mimetype", rc+" has no mimeType and AdaptationSet has none")
			} else {
				mimes[effMime] = true
			}
			effCodecs := rep.Codecs
			if effCodecs == "" {
				effCodecs = as.Codecs
			}
			effCT := as.ContentType
			kind := inferKind(strings.ToLower(effCT), effMime, effCodecs)
			if kind != "" && kind != "unknown" {
				kinds[kind] = true
			}
			effW, effH := rep.Width, rep.Height
			if effW == "" {
				effW = as.Width
			}
			if effH == "" {
				effH = as.Height
			}
			validateEssentialProps(c, rc, rep.EssentialProperties, rep.Bandwidth != "", effW, effH)
		}
		if len(mimes) > 1 {
			c.add("rep-mimetype-mixed", fmt.Sprintf("%s: Representations have mixed mimeType values", ac))
		}
		if len(kinds) > 1 {
			c.add("adaptation-kind-mixed", fmt.Sprintf("%s: AdaptationSet mixes media types", ac))
		}
		for _, d := range as.EssentialProperties {
			if validateDescriptorCommon(c, ac+" EssentialProperty", d.SchemeIDURI, false) &&
				d.SchemeIDURI == "http://dashif.org/guidelines/thumbnail_tile" {
				hasBW := false
				w, h := as.Width, as.Height
				for _, r := range as.Representations {
					if r.Bandwidth != "" {
						hasBW = true
					}
					if w == "" {
						w = r.Width
					}
					if h == "" {
						h = r.Height
					}
				}
				validateThumbnailDescriptor(c, ac, d, hasBW, w, h)
			}
		}
		validateRoles(c, ac, as.Roles)
		validateAudioChannelConfigs(c, ac, as.AudioChannelConfigs)
		validateContentProtections(c, ac, as.ContentProtections, false)
		validateSupplementalProps(c, ac, as.SupplementalProperties, false)
		validateInbandStreams(c, ac, as.InbandEventStreams)
	}
}

func validateAdaptationBounds(c *vcollector, ac string, as *valAdaptationSet) {
	if id := strings.TrimSpace(as.ID); id != "" {
		if _, ok := parseValUint(id); !ok {
			c.add("adaptation-id", fmt.Sprintf("%s: @id=%q must be an unsigned integer", ac, as.ID))
		}
	}
	if as.Group != "" {
		if _, ok := parseValUint(as.Group); !ok {
			c.add("attr-number", fmt.Sprintf("%s: @group=%q must be an unsigned integer", ac, as.Group))
		}
	}
	if as.Par != "" && !valRatioRe.MatchString(as.Par) {
		c.add("attr-format", fmt.Sprintf("%s: @par=%q must match width:height ratio syntax", ac, as.Par))
	}
	for _, nv := range []struct{ name, v string }{
		{"segmentAlignment", as.SegmentAlignment}, {"subsegmentAlignment", as.SubsegmentAlignment},
	} {
		if nv.v != "" && !valCondUintRe.MatchString(strings.TrimSpace(nv.v)) {
			c.add("attr-bool", fmt.Sprintf("%s: @%s=%q must be true, false or an unsigned integer", ac, nv.name, nv.v))
		}
	}
	for _, nv := range []struct{ name, v string }{
		{"startWithSAP", as.StartWithSAP}, {"subsegmentStartsWithSAP", as.SubsegmentStartsWithSAP},
	} {
		if nv.v != "" {
			if n, ok := parseValUint(nv.v); !ok || n > 6 {
				c.add("attr-number", fmt.Sprintf("%s: @%s=%q must be an SAP type 0..6", ac, nv.name, nv.v))
			}
		}
	}
	parseOpt := func(name, v string) (int64, bool) {
		if v == "" {
			return 0, false
		}
		n, ok := parseValInt(v)
		if !ok || n < 0 {
			c.add("attr-number", fmt.Sprintf("%s: @%s=%q must be a non-negative integer", ac, name, v))
			return 0, false
		}
		return n, true
	}
	minW, okMinW := parseOpt("minWidth", as.MinWidth)
	maxW, okMaxW := parseOpt("maxWidth", as.MaxWidth)
	minH, okMinH := parseOpt("minHeight", as.MinHeight)
	maxH, okMaxH := parseOpt("maxHeight", as.MaxHeight)
	minB, okMinB := parseOpt("minBandwidth", as.MinBandwidth)
	maxB, okMaxB := parseOpt("maxBandwidth", as.MaxBandwidth)
	if okMinW && okMaxW && minW > maxW {
		c.add("adaptation-bounds", fmt.Sprintf("%s: @minWidth %d exceeds @maxWidth %d", ac, minW, maxW))
	}
	if okMinH && okMaxH && minH > maxH {
		c.add("adaptation-bounds", fmt.Sprintf("%s: @minHeight %d exceeds @maxHeight %d", ac, minH, maxH))
	}
	if okMinB && okMaxB && minB > maxB {
		c.add("adaptation-bounds", fmt.Sprintf("%s: @minBandwidth %d exceeds @maxBandwidth %d", ac, minB, maxB))
	}
	parseRate := func(name, v string) (float64, bool) {
		if v == "" {
			return 0, false
		}
		f := ParseFrameRate(v)
		if f <= 0 {
			c.add("attr-number", fmt.Sprintf("%s: @%s=%q is an invalid frame rate", ac, name, v))
			return 0, false
		}
		return f, true
	}
	minF, okMinF := parseRate("minFrameRate", as.MinFrameRate)
	maxF, okMaxF := parseRate("maxFrameRate", as.MaxFrameRate)
	if okMinF && okMaxF && minF > maxF {
		c.add("adaptation-bounds", fmt.Sprintf("%s: @minFrameRate %.3f exceeds @maxFrameRate %.3f", ac, minF, maxF))
	}
	if as.Width != "" {
		if w, ok := parseValUint(as.Width); !ok || w == 0 {
			c.add("attr-number", fmt.Sprintf("%s: @width=%q must be a positive integer", ac, as.Width))
		}
	}
	if as.Height != "" {
		if h, ok := parseValUint(as.Height); !ok || h == 0 {
			c.add("attr-number", fmt.Sprintf("%s: @height=%q must be a positive integer", ac, as.Height))
		}
	}
	if as.FrameRate != "" && ParseFrameRate(as.FrameRate) <= 0 {
		c.add("attr-number", fmt.Sprintf("%s: @frameRate=%q is invalid", ac, as.FrameRate))
	}
	for _, rep := range as.Representations {
		if rep.Href != "" {
			continue
		}
		if bw, ok := parseValUint(rep.Bandwidth); ok {
			if okMinB && bw < minB {
				c.add("adaptation-bounds", fmt.Sprintf("%s: Representation %q bandwidth %d is below @minBandwidth %d", ac, rep.ID, bw, minB))
			}
			if okMaxB && bw > maxB {
				c.add("adaptation-bounds", fmt.Sprintf("%s: Representation %q bandwidth %d exceeds @maxBandwidth %d", ac, rep.ID, bw, maxB))
			}
		}
		if w, ok := parseValUint(rep.Width); ok {
			if okMinW && w < minW {
				c.add("adaptation-bounds", fmt.Sprintf("%s: Representation %q width %d is below @minWidth %d", ac, rep.ID, w, minW))
			}
			if okMaxW && w > maxW {
				c.add("adaptation-bounds", fmt.Sprintf("%s: Representation %q width %d exceeds @maxWidth %d", ac, rep.ID, w, maxW))
			}
		}
		if h, ok := parseValUint(rep.Height); ok {
			if okMinH && h < minH {
				c.add("adaptation-bounds", fmt.Sprintf("%s: Representation %q height %d is below @minHeight %d", ac, rep.ID, h, minH))
			}
			if okMaxH && h > maxH {
				c.add("adaptation-bounds", fmt.Sprintf("%s: Representation %q height %d exceeds @maxHeight %d", ac, rep.ID, h, maxH))
			}
		}
		if rep.FrameRate != "" {
			f := ParseFrameRate(rep.FrameRate)
			if f > 0 {
				if okMinF && f < minF-0.0001 {
					c.add("adaptation-bounds", fmt.Sprintf("%s: Representation %q frameRate %.3f is below @minFrameRate %.3f", ac, rep.ID, f, minF))
				}
				if okMaxF && f > maxF+0.0001 {
					c.add("adaptation-bounds", fmt.Sprintf("%s: Representation %q frameRate %.3f exceeds @maxFrameRate %.3f", ac, rep.ID, f, maxF))
				}
			}
		}
	}
}

// Validate checks an MPD for ISO/IEC 23009-1 and DASH-IF structural
// requirements. It never mutates the MPD.
func Validate(doc *MPD) []Violation {
	if doc == nil {
		return nil
	}
	c := newVCollector()
	var vmpd valMPD
	if strings.TrimSpace(doc.Raw) == "" {
		c.add("mpd-xml", "MPD has no raw XML document for structural validation")
		return c.violations()
	}
	if err := xml.Unmarshal([]byte(doc.Raw), &vmpd); err != nil {
		c.add("mpd-xml", fmt.Sprintf("MPD XML cannot be inspected structurally: %v", err))
		return c.violations()
	}
	validateMPDXSD(c, []byte(doc.Raw))
	typ := strings.ToLower(strings.TrimSpace(vmpd.Type))
	if typ == "" {
		typ = "static"
	}
	if typ != "static" && typ != "dynamic" {
		c.add("mpd-type", fmt.Sprintf("MPD@type=%q must be static or dynamic", vmpd.Type))
	}

	// MPD-level durations and required attributes.
	if strings.TrimSpace(vmpd.MinBufferTime) == "" {
		c.add("mpd-minbuffer", "MPD requires @minBufferTime")
	} else {
		checkDurationAttr(c, "MPD", "minBufferTime", vmpd.MinBufferTime, true)
	}
	if vmpd.MediaPresentationDuration != "" {
		checkDurationAttr(c, "MPD", "mediaPresentationDuration", vmpd.MediaPresentationDuration, true)
	}
	if vmpd.MinimumUpdatePeriod != "" {
		checkDurationAttr(c, "MPD", "minimumUpdatePeriod", vmpd.MinimumUpdatePeriod, true)
	}
	if vmpd.TimeShiftBufferDepth != "" {
		checkDurationAttr(c, "MPD", "timeShiftBufferDepth", vmpd.TimeShiftBufferDepth, true)
	}
	if vmpd.SuggestedPresentationDelay != "" {
		checkDurationAttr(c, "MPD", "suggestedPresentationDelay", vmpd.SuggestedPresentationDelay, true)
	}
	if vmpd.MaxSegmentDuration != "" {
		checkDurationAttr(c, "MPD", "maxSegmentDuration", vmpd.MaxSegmentDuration, false)
	}
	if typ == "dynamic" {
		if strings.TrimSpace(vmpd.AvailabilityStartTime) == "" {
			c.add("mpd-dynamic", "dynamic MPD requires @availabilityStartTime")
		} else if _, ok := parseTime(vmpd.AvailabilityStartTime); !ok {
			c.add("mpd-dynamic", fmt.Sprintf("availabilityStartTime %q is not a valid dateTime", vmpd.AvailabilityStartTime))
		}
		if strings.TrimSpace(vmpd.PublishTime) == "" {
			c.add("mpd-dynamic", "dynamic MPD requires @publishTime")
		} else if _, ok := parseTime(vmpd.PublishTime); !ok {
			c.add("mpd-dynamic", fmt.Sprintf("publishTime %q is not a valid dateTime", vmpd.PublishTime))
		}
	} else {
		if vmpd.AvailabilityStartTime != "" {
			if _, ok := parseTime(vmpd.AvailabilityStartTime); !ok {
				c.add("mpd-time", fmt.Sprintf("availabilityStartTime %q is not a valid dateTime", vmpd.AvailabilityStartTime))
			}
		}
		if vmpd.PublishTime != "" {
			if _, ok := parseTime(vmpd.PublishTime); !ok {
				c.add("mpd-time", fmt.Sprintf("publishTime %q is not a valid dateTime", vmpd.PublishTime))
			}
		}
	}
	// mediaPresentationDuration / minimumUpdatePeriod / last Period duration.
	if vmpd.MediaPresentationDuration == "" && vmpd.MinimumUpdatePeriod == "" {
		lastHasDur := len(vmpd.Periods) > 0 && strings.TrimSpace(vmpd.Periods[len(vmpd.Periods)-1].Duration) != ""
		if !lastHasDur {
			c.add("mpd-duration", "MPD requires @mediaPresentationDuration, @minimumUpdatePeriod or a last Period @duration")
		}
	}
	// Static first Period@start must be zero (DASH-IF schematron R1.4).
	if typ == "static" && len(vmpd.Periods) > 0 && vmpd.Periods[0].Start != "" {
		if d, err := ParseISODuration(vmpd.Periods[0].Start); err == nil && d > 0.001 {
			c.add("mpd-static-start", fmt.Sprintf("static MPD first Period@start=%q must be zero", vmpd.Periods[0].Start))
		}
	}
	// Profile-specific DASH-IF IOP rules (only when the guideline profile is declared).
	profiles := vmpd.Profiles
	if strings.Contains(profiles, "http://dashif.org/guidelines/dash") {
		if typ == "static" && vmpd.TimeShiftBufferDepth != "" {
			c.add("mpd-profile", "static MPD with a DASH-IF guideline profile must not define @timeShiftBufferDepth")
		}
		if typ == "static" && vmpd.MinimumUpdatePeriod != "" {
			c.add("mpd-profile", "static MPD with a DASH-IF guideline profile must not define @minimumUpdatePeriod")
		}
		if typ == "dynamic" && !strings.Contains(profiles, "urn:mpeg:dash:profile:isoff-live:2011") {
			c.add("mpd-profile", "dynamic MPD with a DASH-IF guideline profile must include urn:mpeg:dash:profile:isoff-live:2011")
		}
	}
	if typ != "static" && strings.Contains(profiles, "urn:mpeg:dash:profile:isoff-on-demand:2011") {
		c.add("mpd-profile", "On-Demand profile requires MPD@type=static")
	}

	// UTCTiming scheme validation (ISO/DASH-IF seven defined schemes).
	if len(vmpd.UTCTimings) > 0 {
		allowed := map[string]bool{
			"urn:mpeg:dash:utc:ntp:2014": true, "urn:mpeg:dash:utc:sntp:2014": true,
			"urn:mpeg:dash:utc:http-head:2014": true, "urn:mpeg:dash:utc:http-xsdate:2014": true,
			"urn:mpeg:dash:utc:http-iso:2014": true, "urn:mpeg:dash:utc:http-ntp:2014": true,
			"urn:mpeg:dash:utc:direct:2014": true,
		}
		for _, ut := range vmpd.UTCTimings {
			if !allowed[ut.SchemeIDURI] {
				c.add("mpd-utc", fmt.Sprintf("UTCTiming schemeIdUri %q is not one of the seven ISO/DASH-IF schemes", ut.SchemeIDURI))
			}
		}
	}
	// Content steering / patch locations.
	if vmpd.ContentSteering != nil {
		if strings.TrimSpace(vmpd.ContentSteering.URL) == "" {
			c.add("mpd-steering", "ContentSteering element requires a server URL as text content")
		}
		checkBoolAttr(c, "ContentSteering", "queryBeforeStart", strings.TrimSpace(vmpd.ContentSteering.QueryBeforeStart))
	}
	for _, pl := range vmpd.PatchLocations {
		if strings.TrimSpace(pl.URL) == "" {
			c.add("mpd-patch", "PatchLocation requires a URL")
		}
		if pl.TTL != "" {
			if f, ok := parseFloatStrictDash(pl.TTL); !ok || f < 0 {
				c.add("mpd-patch", fmt.Sprintf("PatchLocation@ttl=%q must be a non-negative number", pl.TTL))
			}
		}
	}
	validateEventStreams(c, "MPD", vmpd.EventStreams)
	validateSupplementalProps(c, "MPD", vmpd.SupplementalProperties, true)
	validateProgramInformation(c, &vmpd)
	validatePeriodsRaw(c, &vmpd, doc, typ == "dynamic")
	validateExtendedDescriptors(c, &vmpd)
	validateDASHIFRules(c, &vmpd)
	validateHbbTVDVBWaveRules(c, &vmpd)
	validateDVBDashExtended(c, &vmpd, len(doc.Raw), doc.DocURL)
	validateISOProfileRules(c, &vmpd)
	validateCMAFProfileRules(c, &vmpd)

	// Effective segment information from resolved representations.
	for _, rep := range doc.Reps {
		if rep.SegmentKind == "none" {
			c.add("rep-addressing", fmt.Sprintf("Representation %q has no usable segment addressing", rep.ID))
		}
		if rep.Template != nil {
			validateEffectiveTemplate(c, rep, doc.MaxSegmentDuration)
		}
		if rep.List != nil {
			l := rep.List
			if l.HasDuration && l.HasTimeline {
				c.add("segment-list-exclusive", fmt.Sprintf("Representation %q: effective SegmentList has both @duration and SegmentTimeline", rep.ID))
			}
			if len(l.URLs) > 1 && !l.HasDuration && !l.HasTimeline {
				c.add("segment-list-duration", fmt.Sprintf("Representation %q: SegmentList with multiple SegmentURLs needs @duration or SegmentTimeline", rep.ID))
			}
			if l.HasTimeline {
				validateEffectiveTimeline(c, fmt.Sprintf("Representation %q SegmentList", rep.ID), l.Timeline, l.Timescale, doc.MaxSegmentDuration)
			}
			if l.InitRange != "" {
				checkByteRange(c, fmt.Sprintf("Representation %q SegmentList Initialization", rep.ID), "range", l.InitRange)
			}
			for i, u := range l.URLs {
				checkByteRange(c, fmt.Sprintf("Representation %q SegmentURL[%d]", rep.ID, i), "mediaRange", u.MediaRange)
				checkByteRange(c, fmt.Sprintf("Representation %q SegmentURL[%d]", rep.ID, i), "indexRange", u.IndexRange)
			}
		}
		if rep.Base != nil {
			b := rep.Base
			if b.IndexRangeExact && b.IndexRange == "" {
				c.add("segment-index", fmt.Sprintf("Representation %q: SegmentBase indexRangeExact requires indexRange", rep.ID))
			}
			checkByteRange(c, fmt.Sprintf("Representation %q SegmentBase", rep.ID), "indexRange", b.IndexRange)
			if b.InitRange != "" {
				checkByteRange(c, fmt.Sprintf("Representation %q SegmentBase Initialization", rep.ID), "range", b.InitRange)
			}
			if b.RepIndexRange != "" {
				checkByteRange(c, fmt.Sprintf("Representation %q SegmentBase RepresentationIndex", rep.ID), "range", b.RepIndexRange)
			}
		}
	}
	// Also validate all raw SegmentBase/Template/List at Period/AdaptationSet/Representation
	// levels for index/attribute checks after inheritance is resolved (already done in raw walk).
	return c.violations()
}

func parseFloatStrictDash(s string) (float64, bool) {
	f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil {
		return 0, false
	}
	return f, true
}
