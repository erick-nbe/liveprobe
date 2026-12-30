package hls

import (
	"fmt"
	"math"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Violation is a structural RFC 8216bis / Apple HLS playlist finding detected
// by ValidateMaster / ValidateMedia. Severity is "warn" by default or "info".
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

func (c *vcollector) info(code, msg string) { c.addSev("info", code, msg) }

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

type plLine struct {
	no    int
	raw   string
	tag   string // "#EXT..." tag, "#EXTM3U", or "URI"
	attr  string
	attrs map[string]string
}

// scanPlaylistLines tokenizes a playlist into tag/URI lines. Comments are
// skipped; URI lines are tagged "URI". The first non-empty line is returned
// for the #EXTM3U check.
func scanPlaylistLines(raw string) ([]plLine, string) {
	raw = strings.TrimPrefix(raw, "\ufeff")
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	lines := strings.Split(raw, "\n")
	out := make([]plLine, 0, len(lines))
	first := ""
	for i, l := range lines {
		s := strings.TrimSpace(l)
		if s == "" {
			continue
		}
		if first == "" {
			first = s
		}
		if strings.HasPrefix(s, "#EXT") {
			tag, attrStr := splitTag(s)
			out = append(out, plLine{no: i + 1, raw: s, tag: tag, attr: attrStr, attrs: ParseAttrs(attrStr)})
		} else if strings.HasPrefix(s, "#") {
			continue // comment
		} else {
			out = append(out, plLine{no: i + 1, raw: s, tag: "URI"})
		}
	}
	return out, first
}

// duplicateAttrNames returns attribute names that occur more than once in an
// attribute-list (RFC 8216bis 4.2: a given AttributeName MUST NOT repeat).
func duplicateAttrNames(s string) []string {
	seen := map[string]int{}
	var dups []string
	i, n := 0, len(s)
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
			for i < n && s[i] != ',' {
				i++
			}
			continue
		}
		i++ // '='
		if i < n && s[i] == '"' {
			i++
			for i < n && s[i] != '"' {
				if s[i] == '\\' && i+1 < n {
					i += 2
					continue
				}
				i++
			}
			if i < n {
				i++
			}
		} else {
			for i < n && s[i] != ',' {
				i++
			}
		}
		if key != "" {
			seen[key]++
			if seen[key] == 2 {
				dups = append(dups, key)
			}
		}
		for i < n && s[i] != ',' {
			i++
		}
	}
	return dups
}

var (
	resolutionRe   = regexp.MustCompile(`^[0-9]+x[0-9]+$`)
	stableIDRe     = regexp.MustCompile(`^[A-Za-z0-9+/=._-]+$`)
	varNameRe      = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	ivRe           = regexp.MustCompile(`^0[xX][0-9A-Fa-f]{32}$`)
	keyVersionsRe  = regexp.MustCompile(`^[1-9][0-9]*(/[1-9][0-9]*)*$`)
	instreamCCRe   = regexp.MustCompile(`^(CC[1-4]|SERVICE([1-9]|[1-5][0-9]|6[0-3]))$`)
	instreamIDRe   = regexp.MustCompile(`^[A-Za-z0-9.]+$`)
	byteRangeRe    = regexp.MustCompile(`^[0-9]+(@[0-9]+)?$`)
	mapByteRangeRe = regexp.MustCompile(`^[0-9]+@[0-9]+$`)
	yesNoRe        = regexp.MustCompile(`^(YES|NO)$`)
	skipLabelRe    = regexp.MustCompile(`^[A-Za-z_-]+$`)
	digitsRe       = regexp.MustCompile(`^[0-9]+$`)
)

func parseFloatStrict(s string) (float64, bool) {
	f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, false
	}
	return f, true
}

func parseIntStrict(s string) (int64, bool) {
	v, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

func reportVersion(c *vcollector, version int, reqs map[int]map[string]bool) {
	type need struct {
		v      int
		reason []string
	}
	var list []need
	for v, reasons := range reqs {
		if v > version && len(reasons) > 0 {
			rs := make([]string, 0, len(reasons))
			for r := range reasons {
				rs = append(rs, r)
			}
			sort.Strings(rs)
			list = append(list, need{v: v, reason: rs})
		}
	}
	if len(list) == 0 {
		return
	}
	sort.Slice(list, func(i, j int) bool { return list[i].v < list[j].v })
	parts := make([]string, 0, len(list))
	maxV := 0
	for _, n := range list {
		parts = append(parts, fmt.Sprintf("version %d for %s", n.v, strings.Join(n.reason, ", ")))
		if n.v > maxV {
			maxV = n.v
		}
	}
	c.add("version", fmt.Sprintf("declared #EXT-X-VERSION:%d is below required version %d (%s)", version, maxV, strings.Join(parts, "; ")))
}

func addVersionReq(reqs map[int]map[string]bool, v int, reason string) {
	if reqs[v] == nil {
		reqs[v] = map[string]bool{}
	}
	reqs[v][reason] = true
}

func defineSelectorCount(attrs map[string]string) int {
	n := 0
	for _, k := range []string{"NAME", "IMPORT", "QUERYPARAM"} {
		if _, ok := attrs[k]; ok {
			n++
		}
	}
	return n
}

func queryParamHas(baseURL, name string) bool {
	u, err := url.Parse(baseURL)
	if err != nil {
		return false
	}
	vals, ok := u.Query()[name]
	return ok && len(vals) > 0 && vals[0] != ""
}

func validateStartTag(c *vcollector, ln plLine) {
	off, ok := ln.attrs["TIME-OFFSET"]
	if !ok {
		c.add("start", "EXT-X-START requires TIME-OFFSET")
		return
	}
	if _, ok := parseFloatStrict(off); !ok {
		c.add("start", fmt.Sprintf("EXT-X-START TIME-OFFSET %q must be a signed decimal-floating-point", off))
	}
	if p, ok := ln.attrs["PRECISE"]; ok && !yesNoRe.MatchString(p) {
		c.add("start", fmt.Sprintf("EXT-X-START PRECISE %q must be YES or NO", p))
	}
}

func validateDefineTag(c *vcollector, ln plLine, isMaster bool, names map[string]bool, reqs map[int]map[string]bool) {
	attrs := ln.attrs
	_, hasName := attrs["NAME"]
	_, hasImport := attrs["IMPORT"]
	_, hasQP := attrs["QUERYPARAM"]
	n := 0
	if hasName {
		n++
	}
	if hasImport {
		n++
	}
	if hasQP {
		n++
	}
	if n != 1 {
		c.add("define", "EXT-X-DEFINE must contain exactly one of NAME, IMPORT or QUERYPARAM")
	}
	if hasName {
		name := attrs["NAME"]
		if _, ok := attrs["VALUE"]; !ok {
			c.add("define", fmt.Sprintf("EXT-X-DEFINE NAME=%q requires VALUE", name))
		}
		if !varNameRe.MatchString(name) {
			c.add("define", fmt.Sprintf("EXT-X-DEFINE variable name %q must use [A-Za-z0-9_-]", name))
		}
		if names[name] {
			c.add("define", fmt.Sprintf("duplicate EXT-X-DEFINE variable name %q", name))
		}
		names[name] = true
	}
	if hasImport {
		if isMaster {
			c.add("define-import", "EXT-X-DEFINE IMPORT must not appear in a multivariant playlist")
		}
		name := attrs["IMPORT"]
		if !varNameRe.MatchString(name) {
			c.add("define", fmt.Sprintf("EXT-X-DEFINE IMPORT name %q must use [A-Za-z0-9_-]", name))
		}
		if names[name] {
			c.add("define", fmt.Sprintf("duplicate EXT-X-DEFINE variable name %q", name))
		}
		names[name] = true
	}
	if hasQP {
		addVersionReq(reqs, 11, "EXT-X-DEFINE QUERYPARAM")
		name := attrs["QUERYPARAM"]
		if !varNameRe.MatchString(name) {
			c.add("define", fmt.Sprintf("EXT-X-DEFINE QUERYPARAM name %q must use [A-Za-z0-9_-]", name))
		}
		if names[name] {
			c.add("define", fmt.Sprintf("duplicate EXT-X-DEFINE variable name %q", name))
		}
		names[name] = true
	}
}

func validateKeyAttrs(c *vcollector, tag string, attrs map[string]string, session bool, reqs map[int]map[string]bool) {
	method := attrs["METHOD"]
	switch method {
	case "":
		c.add("key-method", tag+": METHOD attribute is required")
	case "NONE", "AES-128", "SAMPLE-AES", "SAMPLE-AES-CTR":
	default:
		c.add("key-method", fmt.Sprintf("%s: unknown METHOD %q (expected NONE, AES-128, SAMPLE-AES or SAMPLE-AES-CTR)", tag, method))
	}
	if session && method == "NONE" {
		c.add("session-key-method", tag+": METHOD MUST NOT be NONE")
	}
	if method == "NONE" {
		var extra []string
		for k := range attrs {
			if k != "METHOD" {
				extra = append(extra, k)
			}
		}
		sort.Strings(extra)
		if len(extra) > 0 {
			c.add("key-none-attrs", fmt.Sprintf("%s: METHOD=NONE must not carry other attributes (%s)", tag, strings.Join(extra, ", ")))
		}
	} else if method != "" {
		if strings.TrimSpace(attrs["URI"]) == "" {
			c.add("key-uri", tag+": URI attribute is required unless METHOD=NONE")
		}
	}
	if _, ok := attrs["IV"]; ok {
		addVersionReq(reqs, 2, "EXT-X-KEY IV attribute")
		if !ivRe.MatchString(attrs["IV"]) {
			c.add("key-iv", fmt.Sprintf("%s: IV must be a 128-bit hexadecimal-sequence (0x + 32 hex digits), got %q", tag, attrs["IV"]))
		}
		if method == "SAMPLE-AES-CTR" {
			c.add("key-ctr-iv", tag+": IV attribute MUST NOT be present with METHOD=SAMPLE-AES-CTR")
		}
	}
	if _, ok := attrs["KEYFORMAT"]; ok {
		addVersionReq(reqs, 5, "EXT-X-KEY KEYFORMAT attribute")
	}
	if v, ok := attrs["KEYFORMATVERSIONS"]; ok {
		addVersionReq(reqs, 5, "EXT-X-KEY KEYFORMATVERSIONS attribute")
		if !keyVersionsRe.MatchString(v) {
			c.add("key-keyformatversions", fmt.Sprintf("%s: KEYFORMATVERSIONS %q must be slash-separated positive integers", tag, v))
		}
	}
	if strings.HasPrefix(method, "SAMPLE-AES") {
		addVersionReq(reqs, 5, "SAMPLE-AES encryption method")
	}
}

func validateSessionData(c *vcollector, ln plLine, seen map[string]bool) {
	attrs := ln.attrs
	id := attrs["DATA-ID"]
	if id == "" {
		c.add("session-data", "EXT-X-SESSION-DATA requires DATA-ID")
	}
	_, hasV := attrs["VALUE"]
	_, hasU := attrs["URI"]
	if hasV == hasU {
		c.add("session-data", "EXT-X-SESSION-DATA MUST contain either VALUE or URI, but not both")
	}
	if f, ok := attrs["FORMAT"]; ok && f != "JSON" && f != "RAW" {
		c.add("session-data", fmt.Sprintf("EXT-X-SESSION-DATA FORMAT %q must be JSON or RAW", f))
	}
	key := id + "\x00" + attrs["LANGUAGE"]
	if seen[key] {
		c.add("session-data", fmt.Sprintf("duplicate EXT-X-SESSION-DATA DATA-ID=%q LANGUAGE=%q", id, attrs["LANGUAGE"]))
	}
	seen[key] = true
}

func validateResolutionAttr(c *vcollector, code, tag string, attrs map[string]string) {
	r, ok := attrs["RESOLUTION"]
	if !ok {
		return
	}
	if !resolutionRe.MatchString(r) {
		c.add(code, fmt.Sprintf("%s: invalid RESOLUTION %q (expected WIDTHxHEIGHT)", tag, r))
		return
	}
	parts := strings.SplitN(strings.ToLower(r), "x", 2)
	w, wok := parseIntStrict(parts[0])
	h, hok := parseIntStrict(parts[1])
	if !wok || !hok || w <= 0 || h <= 0 {
		c.add(code, fmt.Sprintf("%s: RESOLUTION %q must have positive dimensions", tag, r))
	}
}

func validatePositiveFloatAttr(c *vcollector, code, tag string, attrs map[string]string, name string) {
	if v, ok := attrs[name]; ok {
		f, okf := parseFloatStrict(v)
		if !okf || f <= 0 {
			c.add(code, fmt.Sprintf("%s: %s %q must be a positive decimal-floating-point number", tag, name, v))
		}
	}
}

func validateEnumAttr(c *vcollector, code, tag string, attrs map[string]string, name string) {
	if v, ok := attrs[name]; ok && !yesNoRe.MatchString(v) {
		c.add(code, fmt.Sprintf("%s: %s %q must be YES or NO", tag, name, v))
	}
}

func validateReqLayout(c *vcollector, tag string, attrs map[string]string) {
	v, ok := attrs["REQ-VIDEO-LAYOUT"]
	if !ok {
		return
	}
	if strings.TrimSpace(v) == "" {
		c.add("req-layout", tag+": REQ-VIDEO-LAYOUT must not be empty")
		return
	}
	for _, part := range strings.Split(v, ",") {
		if strings.TrimSpace(part) == "" {
			c.add("req-layout", fmt.Sprintf("%s: REQ-VIDEO-LAYOUT %q contains an empty view presentation entry", tag, v))
		}
	}
}

// ValidateMaster checks a parsed multivariant playlist for RFC 8216bis
// structural requirements. It never mutates the playlist.
func ValidateMaster(m *Master) []Violation {
	if m == nil {
		return nil
	}
	c := newVCollector()
	lines, first := scanPlaylistLines(m.Raw)
	if first != "#EXTM3U" {
		c.add("extm3u", "multivariant playlist must start with #EXTM3U")
	}
	version := m.Version
	if version <= 0 {
		version = 1
	}
	reqs := map[int]map[string]bool{}
	defineNames := map[string]bool{}
	sessionDataSeen := map[string]bool{}
	sessionKeySeen := map[string]bool{}
	counts := map[string]int{}
	var steeringLine map[string]string
	var mediaRecs, streamRecs, iframeRecs []plLine
	pendingStream := false
	pendingLine := 0
	for _, ln := range lines {
		if ln.tag == "URI" {
			if strings.Contains(ln.raw, "{$") || strings.Contains(ln.raw, "${") {
				addVersionReq(reqs, 8, "variable substitution")
			}
			pendingStream = false
			continue
		}
		if ln.attr != "" {
			if dups := duplicateAttrNames(ln.attr); len(dups) > 0 {
				c.add("attr-duplicate", fmt.Sprintf("%s: duplicate attribute(s) %s", ln.tag, strings.Join(dups, ", ")))
			}
			for k := range ln.attrs {
				if strings.HasPrefix(k, "REQ-") {
					addVersionReq(reqs, 12, "REQ-* attributes")
				}
			}
		}
		if strings.Contains(ln.raw, "{$") || strings.Contains(ln.raw, "${") {
			addVersionReq(reqs, 8, "variable substitution")
		}
		counts[ln.tag]++
		switch ln.tag {
		case "#EXT-X-VERSION":
			if counts[ln.tag] > 1 {
				c.add("version-tag", "EXT-X-VERSION must not appear more than once")
			}
			if _, err := strconv.Atoi(strings.TrimSpace(ln.attr)); err != nil {
				c.add("version-tag", "EXT-X-VERSION must contain an integer")
			}
		case "#EXT-X-INDEPENDENT-SEGMENTS":
			if counts[ln.tag] > 1 {
				c.add("duplicate-tag", "EXT-X-INDEPENDENT-SEGMENTS must not appear more than once")
			}
		case "#EXT-X-START":
			if counts[ln.tag] > 1 {
				c.add("duplicate-tag", "EXT-X-START must not appear more than once")
			}
			validateStartTag(c, ln)
		case "#EXT-X-DEFINE":
			validateDefineTag(c, ln, true, defineNames, reqs)
			if defineSelectorCount(ln.attrs) == 1 {
				if q := ln.attrs["QUERYPARAM"]; q != "" && !queryParamHas(m.BaseURL, q) {
					c.add("define-queryparam", fmt.Sprintf("EXT-X-DEFINE QUERYPARAM=%q is not present with a value in the playlist URI query", q))
				}
			}
		case "#EXT-X-STREAM-INF":
			if pendingStream {
				c.add("stream-uri", fmt.Sprintf("EXT-X-STREAM-INF at line %d has no following URI line", pendingLine))
			}
			pendingStream = true
			pendingLine = ln.no
			validateStreamInfAttrs(c, ln, reqs)
			streamRecs = append(streamRecs, ln)
		case "#EXT-X-I-FRAME-STREAM-INF":
			if pendingStream {
				c.add("stream-uri", fmt.Sprintf("EXT-X-STREAM-INF at line %d has no following URI line", pendingLine))
				pendingStream = false
			}
			validateIFrameAttrs(c, ln, reqs)
			iframeRecs = append(iframeRecs, ln)
		case "#EXT-X-IMAGE-STREAM-INF":
			if pendingStream {
				c.add("stream-uri", fmt.Sprintf("EXT-X-STREAM-INF at line %d has no following URI line", pendingLine))
				pendingStream = false
			}
			validateImageStreamAttrs(c, ln)
		case "#EXT-X-MEDIA":
			mediaRecs = append(mediaRecs, ln)
		case "#EXT-X-SESSION-DATA":
			validateSessionData(c, ln, sessionDataSeen)
		case "#EXT-X-SESSION-KEY":
			validateKeyAttrs(c, ln.tag, ln.attrs, true, reqs)
			key := strings.Join([]string{ln.attrs["METHOD"], ln.attrs["URI"], ln.attrs["IV"], ln.attrs["KEYFORMAT"], ln.attrs["KEYFORMATVERSIONS"]}, "\x00")
			if sessionKeySeen[key] {
				c.add("session-key-duplicate", "duplicate EXT-X-SESSION-KEY with identical METHOD/URI/IV/KEYFORMAT/KEYFORMATVERSIONS")
			}
			sessionKeySeen[key] = true
		case "#EXT-X-CONTENT-STEERING":
			if steeringLine == nil {
				steeringLine = ln.attrs
			}
			if counts[ln.tag] > 1 {
				c.add("steering", "EXT-X-CONTENT-STEERING must not appear more than once")
			}
			if strings.TrimSpace(ln.attrs["SERVER-URI"]) == "" {
				c.add("steering", "EXT-X-CONTENT-STEERING requires SERVER-URI")
			}
		default:
			if isMediaPlaylistTag(ln.tag) {
				c.add("mixed-tags", fmt.Sprintf("media playlist tag %s appears in a multivariant playlist", ln.tag))
			}
		}
	}
	if pendingStream {
		c.add("stream-uri", fmt.Sprintf("EXT-X-STREAM-INF at line %d has no following URI line", pendingLine))
	}
	if len(m.Variants) == 0 && len(m.Media) == 0 && len(m.IFrameVariants) == 0 {
		c.add("master-empty", "multivariant playlist has no variant streams or renditions")
	}
	validateMasterMedia(c, mediaRecs, &reqs)
	reportVersion(c, version, reqs)
	validateMasterGroupsAndRefs(c, mediaRecs, streamRecs, iframeRecs)
	validateMasterSteering(c, m, steeringLine)
	return c.violations()
}

func isMediaPlaylistTag(tag string) bool {
	switch tag {
	case "#EXTINF", "#EXT-X-TARGETDURATION", "#EXT-X-MEDIA-SEQUENCE", "#EXT-X-DISCONTINUITY-SEQUENCE",
		"#EXT-X-ENDLIST", "#EXT-X-PLAYLIST-TYPE", "#EXT-X-I-FRAMES-ONLY", "#EXT-X-IMAGES-ONLY", "#EXT-X-TILES",
		"#EXT-X-PART-INF", "#EXT-X-SERVER-CONTROL", "#EXT-X-BYTERANGE", "#EXT-X-DISCONTINUITY",
		"#EXT-X-KEY", "#EXT-X-MAP", "#EXT-X-PROGRAM-DATE-TIME", "#EXT-X-GAP", "#EXT-X-BITRATE",
		"#EXT-X-PART", "#EXT-X-DATERANGE", "#EXT-X-SKIP", "#EXT-X-PRELOAD-HINT", "#EXT-X-RENDITION-REPORT":
		return true
	}
	return false
}

func isMasterPlaylistTag(tag string) bool {
	switch tag {
	case "#EXT-X-STREAM-INF", "#EXT-X-I-FRAME-STREAM-INF", "#EXT-X-IMAGE-STREAM-INF",
		"#EXT-X-MEDIA", "#EXT-X-SESSION-DATA", "#EXT-X-SESSION-KEY", "#EXT-X-CONTENT-STEERING":
		return true
	}
	return false
}

func validateAverageBandwidth(c *vcollector, code, tag string, attrs map[string]string, bandwidthOK bool, bandwidth int64) {
	v, ok := attrs["AVERAGE-BANDWIDTH"]
	if !ok {
		return
	}
	n, okNum := parseIntStrict(v)
	if !okNum || n <= 0 {
		c.add(code, fmt.Sprintf("%s AVERAGE-BANDWIDTH %q must be a positive decimal-integer", tag, v))
		return
	}
	if bandwidthOK && n > bandwidth {
		c.add(code, fmt.Sprintf("%s AVERAGE-BANDWIDTH %d must not exceed BANDWIDTH %d", tag, n, bandwidth))
	}
}

func validateStreamInfAttrs(c *vcollector, ln plLine, reqs map[int]map[string]bool) {
	attrs := ln.attrs
	bwOK := false
	var bw int64
	if v, ok := attrs["BANDWIDTH"]; !ok {
		c.add("stream-bandwidth", "EXT-X-STREAM-INF requires BANDWIDTH")
	} else if n, ok := parseIntStrict(v); !ok || n <= 0 {
		c.add("stream-bandwidth", fmt.Sprintf("EXT-X-STREAM-INF BANDWIDTH %q must be a positive decimal-integer", v))
	} else {
		bw, bwOK = n, true
	}
	validateAverageBandwidth(c, "stream-bandwidth", "EXT-X-STREAM-INF", attrs, bwOK, bw)
	validateResolutionAttr(c, "stream-resolution", "EXT-X-STREAM-INF", attrs)
	validatePositiveFloatAttr(c, "stream-framerate", "EXT-X-STREAM-INF", attrs, "FRAME-RATE")
	validatePositiveFloatAttr(c, "stream-score", "EXT-X-STREAM-INF", attrs, "SCORE")
	if id, ok := attrs["STABLE-VARIANT-ID"]; ok && !stableIDRe.MatchString(id) {
		c.add("stream-stable-id", fmt.Sprintf("EXT-X-STREAM-INF STABLE-VARIANT-ID %q contains characters outside [A-Za-z0-9+/=._-]", id))
	}
	if v, ok := attrs["HDCP-LEVEL"]; ok && v != "TYPE-0" && v != "TYPE-1" && v != "NONE" {
		c.add("stream-hdcp", fmt.Sprintf("EXT-X-STREAM-INF HDCP-LEVEL %q must be TYPE-0, TYPE-1 or NONE", v))
	}
	validateReqLayout(c, "EXT-X-STREAM-INF", attrs)
	if p, ok := attrs["PATHWAY-ID"]; ok && strings.TrimSpace(p) == "" {
		c.add("stream-pathway", "EXT-X-STREAM-INF PATHWAY-ID must not be empty")
	}
}

func validateIFrameAttrs(c *vcollector, ln plLine, reqs map[int]map[string]bool) {
	attrs := ln.attrs
	bwOK := false
	var bw int64
	if v, ok := attrs["BANDWIDTH"]; !ok {
		c.add("iframe-attr", "EXT-X-I-FRAME-STREAM-INF requires BANDWIDTH")
	} else if n, ok := parseIntStrict(v); !ok || n <= 0 {
		c.add("iframe-attr", fmt.Sprintf("EXT-X-I-FRAME-STREAM-INF BANDWIDTH %q must be a positive decimal-integer", v))
	} else {
		bw, bwOK = n, true
	}
	validateAverageBandwidth(c, "iframe-attr", "EXT-X-I-FRAME-STREAM-INF", attrs, bwOK, bw)
	if strings.TrimSpace(attrs["URI"]) == "" {
		c.add("iframe-attr", "EXT-X-I-FRAME-STREAM-INF requires URI")
	}
	for _, forbidden := range []string{"FRAME-RATE", "AUDIO", "SUBTITLES", "CLOSED-CAPTIONS"} {
		if _, ok := attrs[forbidden]; ok {
			c.add("iframe-attr", fmt.Sprintf("EXT-X-I-FRAME-STREAM-INF must not carry %s", forbidden))
		}
	}
	validateResolutionAttr(c, "iframe-attr", "EXT-X-I-FRAME-STREAM-INF", attrs)
	validatePositiveFloatAttr(c, "iframe-attr", "EXT-X-I-FRAME-STREAM-INF", attrs, "SCORE")
	if id, ok := attrs["STABLE-VARIANT-ID"]; ok && !stableIDRe.MatchString(id) {
		c.add("iframe-attr", fmt.Sprintf("EXT-X-I-FRAME-STREAM-INF STABLE-VARIANT-ID %q contains invalid characters", id))
	}
	if v, ok := attrs["HDCP-LEVEL"]; ok && v != "TYPE-0" && v != "TYPE-1" && v != "NONE" {
		c.add("iframe-attr", fmt.Sprintf("EXT-X-I-FRAME-STREAM-INF HDCP-LEVEL %q must be TYPE-0, TYPE-1 or NONE", v))
	}
	validateReqLayout(c, "EXT-X-I-FRAME-STREAM-INF", attrs)
}

func validateImageStreamAttrs(c *vcollector, ln plLine) {
	attrs := ln.attrs
	bwOK := false
	var bw int64
	if v, ok := attrs["BANDWIDTH"]; !ok {
		c.add("image-stream", "EXT-X-IMAGE-STREAM-INF requires BANDWIDTH")
	} else if n, ok := parseIntStrict(v); !ok || n <= 0 {
		c.add("image-stream", fmt.Sprintf("EXT-X-IMAGE-STREAM-INF BANDWIDTH %q must be a positive decimal-integer", v))
	} else {
		bw, bwOK = n, true
	}
	validateAverageBandwidth(c, "image-stream", "EXT-X-IMAGE-STREAM-INF", attrs, bwOK, bw)
	if strings.TrimSpace(attrs["URI"]) == "" {
		c.add("image-stream", "EXT-X-IMAGE-STREAM-INF requires URI")
	}
	validateResolutionAttr(c, "image-stream", "EXT-X-IMAGE-STREAM-INF", attrs)
	if r, ok := attrs["RESOLUTION"]; !ok || strings.TrimSpace(r) == "" {
		c.add("image-stream", "EXT-X-IMAGE-STREAM-INF requires RESOLUTION")
	}
}

func validateMasterMedia(c *vcollector, recs []plLine, reqs *map[int]map[string]bool) {
	type groupKey struct{ typ, group string }
	namesByGroup := map[groupKey]map[string]bool{}
	defaultByGroup := map[groupKey]int{}
	type groupInfo struct {
		attrs map[string]map[string]string // name -> attrs
	}
	groupsByType := map[string]map[string]groupInfo{}
	for _, ln := range recs {
		attrs := ln.attrs
		typ := attrs["TYPE"]
		group := attrs["GROUP-ID"]
		name := attrs["NAME"]
		uri := attrs["URI"]
		instream := attrs["INSTREAM-ID"]
		switch typ {
		case "AUDIO", "VIDEO", "SUBTITLES", "CLOSED-CAPTIONS":
		default:
			c.add("media-type", fmt.Sprintf("EXT-X-MEDIA TYPE %q must be AUDIO, VIDEO, SUBTITLES or CLOSED-CAPTIONS", typ))
		}
		if group == "" {
			c.add("media-group", "EXT-X-MEDIA requires GROUP-ID")
		}
		if name == "" {
			c.add("media-name", "EXT-X-MEDIA requires NAME")
		}
		if typ == "CLOSED-CAPTIONS" {
			if strings.TrimSpace(uri) != "" {
				c.add("media-uri", "EXT-X-MEDIA TYPE=CLOSED-CAPTIONS must not include URI")
			}
			if !instreamCCRe.MatchString(instream) {
				c.add("media-instream", fmt.Sprintf("EXT-X-MEDIA CLOSED-CAPTIONS INSTREAM-ID %q must be CC1-CC4 or SERVICE1-SERVICE63", instream))
			}
			if strings.HasPrefix(instream, "SERVICE") {
				addVersionReq(*reqs, 7, "INSTREAM-ID SERVICE value")
			}
		} else {
			if typ == "SUBTITLES" && strings.TrimSpace(uri) == "" {
				c.add("media-uri", "EXT-X-MEDIA TYPE=SUBTITLES requires URI")
			}
			if instream != "" {
				addVersionReq(*reqs, 13, "EXT-X-MEDIA INSTREAM-ID for non-CLOSED-CAPTIONS")
				if !instreamIDRe.MatchString(instream) {
					c.add("media-instream", fmt.Sprintf("EXT-X-MEDIA INSTREAM-ID %q must use [A-Za-z0-9.]", instream))
				}
			}
		}
		if _, ok := attrs["FORCED"]; ok {
			validateEnumAttr(c, "media-enum", "EXT-X-MEDIA", attrs, "FORCED")
			if typ != "SUBTITLES" {
				c.add("media-forced", "EXT-X-MEDIA FORCED must not be present unless TYPE=SUBTITLES")
			}
		}
		validateEnumAttr(c, "media-enum", "EXT-X-MEDIA", attrs, "DEFAULT")
		validateEnumAttr(c, "media-enum", "EXT-X-MEDIA", attrs, "AUTOSELECT")
		if attrs["DEFAULT"] == "YES" {
			if v, ok := attrs["AUTOSELECT"]; ok && v != "YES" {
				c.add("media-default-auto", "EXT-X-MEDIA AUTOSELECT must be YES when DEFAULT=YES")
			}
		}
		if ch, ok := attrs["CHANNELS"]; ok {
			if typ != "AUDIO" {
				c.add("media-audio-attrs", "EXT-X-MEDIA CHANNELS must not be present unless TYPE=AUDIO")
			} else {
				first := strings.SplitN(ch, "/", 2)[0]
				n, ok := parseIntStrict(first)
				if !ok || n <= 0 {
					c.add("media-channels", fmt.Sprintf("EXT-X-MEDIA CHANNELS %q must start with a positive channel count", ch))
				}
			}
		}
		for _, field := range []string{"BIT-DEPTH", "SAMPLE-RATE"} {
			if v, ok := attrs[field]; ok {
				if typ != "AUDIO" {
					c.add("media-audio-attrs", fmt.Sprintf("EXT-X-MEDIA %s must not be present unless TYPE=AUDIO", field))
				}
				if n, ok := parseIntStrict(v); !ok || n < 0 {
					c.add("media-audio-attrs", fmt.Sprintf("EXT-X-MEDIA %s %q must be a non-negative decimal-integer", field, v))
				}
			}
		}
		if id, ok := attrs["STABLE-RENDITION-ID"]; ok && !stableIDRe.MatchString(id) {
			c.add("media-stable-id", fmt.Sprintf("EXT-X-MEDIA STABLE-RENDITION-ID %q contains characters outside [A-Za-z0-9+/=._-]", id))
		}
		gk := groupKey{typ, group}
		if namesByGroup[gk] == nil {
			namesByGroup[gk] = map[string]bool{}
		}
		if namesByGroup[gk][name] {
			c.add("media-duplicate", fmt.Sprintf("EXT-X-MEDIA group %s/%s repeats NAME %q", typ, group, name))
		}
		namesByGroup[gk][name] = true
		if attrs["DEFAULT"] == "YES" {
			defaultByGroup[gk]++
			if defaultByGroup[gk] > 1 {
				c.add("media-default-dup", fmt.Sprintf("EXT-X-MEDIA group %s/%s has more than one DEFAULT=YES member", typ, group))
			}
		}
		if groupsByType[typ] == nil {
			groupsByType[typ] = map[string]groupInfo{}
		}
		gi, ok := groupsByType[typ][group]
		if !ok {
			gi = groupInfo{attrs: map[string]map[string]string{}}
			groupsByType[typ][group] = gi
		}
		gi.attrs[name] = attrs
	}
	// 4.4.6.1.1: multiple Groups of the same TYPE must have the same set of
	// members and identical attributes except URI, CHANNELS, BIT-DEPTH,
	// SAMPLE-RATE (and the group's own ID/stable ID).
	excluded := map[string]bool{"URI": true, "GROUP-ID": true, "CHANNELS": true, "BIT-DEPTH": true, "SAMPLE-RATE": true, "STABLE-RENDITION-ID": true}
	for typ, groups := range groupsByType {
		if len(groups) < 2 {
			continue
		}
		gids := make([]string, 0, len(groups))
		for g := range groups {
			gids = append(gids, g)
		}
		sort.Strings(gids)
		base := groups[gids[0]]
		for _, g := range gids[1:] {
			other := groups[g]
			if len(other.attrs) != len(base.attrs) {
				c.add("media-group-members", fmt.Sprintf("EXT-X-MEDIA %s groups %q and %q have different member sets", typ, gids[0], g))
				continue
			}
			for name, battrs := range base.attrs {
				oattrs, ok := other.attrs[name]
				if !ok {
					c.add("media-group-members", fmt.Sprintf("EXT-X-MEDIA %s groups %q and %q have different member sets", typ, gids[0], g))
					continue
				}
				if signatureAttrs(battrs, excluded) != signatureAttrs(oattrs, excluded) {
					c.add("media-group-attrs", fmt.Sprintf("EXT-X-MEDIA %s group %q member %q differs from group %q beyond URI/CHANNELS/BIT-DEPTH/SAMPLE-RATE", typ, g, name, gids[0]))
				}
			}
		}
	}
}

func signatureAttrs(attrs map[string]string, excluded map[string]bool) string {
	keys := make([]string, 0, len(attrs))
	for k := range attrs {
		if excluded[k] {
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		b.WriteString(k)
		b.WriteByte('=')
		b.WriteString(attrs[k])
		b.WriteByte('\x00')
	}
	return b.String()
}

func validateMasterGroupsAndRefs(c *vcollector, mediaRecs, streamRecs, iframeRecs []plLine) {
	groups := map[string]map[string]bool{}
	for _, ln := range mediaRecs {
		typ := ln.attrs["TYPE"]
		if groups[typ] == nil {
			groups[typ] = map[string]bool{}
		}
		if g := ln.attrs["GROUP-ID"]; g != "" {
			groups[typ][g] = true
		}
	}
	requireGroup := func(typ, group, tag string) {
		if group == "" || group == "NONE" {
			return
		}
		if !groups[typ][group] {
			c.add("group-ref", fmt.Sprintf("%s references GROUP-ID %q but no EXT-X-MEDIA with TYPE=%s GROUP-ID=%q exists", tag, group, typ, group))
		}
	}
	for _, ln := range streamRecs {
		a := ln.attrs
		requireGroup("AUDIO", a["AUDIO"], "EXT-X-STREAM-INF AUDIO")
		requireGroup("VIDEO", a["VIDEO"], "EXT-X-STREAM-INF VIDEO")
		requireGroup("SUBTITLES", a["SUBTITLES"], "EXT-X-STREAM-INF SUBTITLES")
		requireGroup("CLOSED-CAPTIONS", a["CLOSED-CAPTIONS"], "EXT-X-STREAM-INF CLOSED-CAPTIONS")
	}
	for _, ln := range iframeRecs {
		requireGroup("VIDEO", ln.attrs["VIDEO"], "EXT-X-I-FRAME-STREAM-INF VIDEO")
	}
	// CLOSED-CAPTIONS=NONE must be used consistently by every STREAM-INF.
	hasNone := false
	for _, ln := range streamRecs {
		if ln.attrs["CLOSED-CAPTIONS"] == "NONE" {
			hasNone = true
			break
		}
	}
	if hasNone {
		for _, ln := range streamRecs {
			if ln.attrs["CLOSED-CAPTIONS"] != "NONE" {
				c.add("cc-none-consistency", "when any EXT-X-STREAM-INF declares CLOSED-CAPTIONS=NONE, every EXT-X-STREAM-INF must declare CLOSED-CAPTIONS=NONE")
				break
			}
		}
	}
}

func validateMasterSteering(c *vcollector, m *Master, steeringAttrs map[string]string) {
	id := strings.TrimSpace(steeringAttrs["PATHWAY-ID"])
	if id == "" {
		return
	}
	found := false
	for _, v := range m.Variants {
		if v.Pathway() == id {
			found = true
			break
		}
	}
	if !found {
		for _, v := range m.IFrameVariants {
			if v.Pathway() == id {
				found = true
				break
			}
		}
	}
	if !found {
		c.add("steering-pathway", fmt.Sprintf("EXT-X-CONTENT-STEERING PATHWAY-ID %q is not declared by any variant stream", id))
	}
}

// ValidateMedia checks a parsed media playlist for RFC 8216bis structural
// requirements. It never mutates the playlist.
func ValidateMedia(p *MediaPlaylist) []Violation {
	if p == nil {
		return nil
	}
	c := newVCollector()
	lines, first := scanPlaylistLines(p.Raw)
	if first != "#EXTM3U" {
		c.add("extm3u", "media playlist must start with #EXTM3U")
	}
	version := p.Version
	if version <= 0 {
		version = 1
	}
	reqs := map[int]map[string]bool{}
	defineNames := map[string]bool{}
	counts := map[string]int{}
	drMerged := map[string]map[string]string{}
	drOrder := []string{}
	hasMap := false
	hasPartInf := false
	hasServerControl := false
	scAttrs := map[string]string{}
	partTags := 0
	pdtSeen := false
	hasPrevByteRange := false
	firstSegIdx := -1
	mediaSeqIdx := -1
	discSeqIdx := -1
	firstDiscIdx := -1
	pendingExtinf := false
	partRangeSeen := false
	hintTypes := map[string]int{}
	for idx, ln := range lines {
		if ln.tag == "URI" {
			if strings.Contains(ln.raw, "{$") || strings.Contains(ln.raw, "${") {
				addVersionReq(reqs, 8, "variable substitution")
			}
			if firstSegIdx < 0 {
				firstSegIdx = idx
			}
			if !pendingExtinf {
				c.add("extinf-missing", fmt.Sprintf("media segment URI at line %d has no preceding EXTINF tag", ln.no))
			}
			pendingExtinf = false
			partRangeSeen = false
			continue
		}
		if ln.attr != "" {
			if dups := duplicateAttrNames(ln.attr); len(dups) > 0 {
				c.add("attr-duplicate", fmt.Sprintf("%s: duplicate attribute(s) %s", ln.tag, strings.Join(dups, ", ")))
			}
			for k := range ln.attrs {
				if strings.HasPrefix(k, "REQ-") {
					addVersionReq(reqs, 12, "REQ-* attributes")
				}
			}
		}
		if strings.Contains(ln.raw, "{$") || strings.Contains(ln.raw, "${") {
			addVersionReq(reqs, 8, "variable substitution")
		}
		counts[ln.tag]++
		switch ln.tag {
		case "#EXT-X-VERSION":
			if counts[ln.tag] > 1 {
				c.add("version-tag", "EXT-X-VERSION must not appear more than once")
			}
			if _, err := strconv.Atoi(strings.TrimSpace(ln.attr)); err != nil {
				c.add("version-tag", "EXT-X-VERSION must contain an integer")
			}
		case "#EXT-X-INDEPENDENT-SEGMENTS":
			if counts[ln.tag] > 1 {
				c.add("duplicate-tag", "EXT-X-INDEPENDENT-SEGMENTS must not appear more than once")
			}
		case "#EXT-X-START":
			if counts[ln.tag] > 1 {
				c.add("duplicate-tag", "EXT-X-START must not appear more than once")
			}
			validateStartTag(c, ln)
		case "#EXT-X-DEFINE":
			validateDefineTag(c, ln, false, defineNames, reqs)
			if defineSelectorCount(ln.attrs) == 1 {
				if imp := ln.attrs["IMPORT"]; imp != "" {
					if _, ok := p.Defines[imp]; !ok {
						c.add("define-import", fmt.Sprintf("EXT-X-DEFINE IMPORT=%q is not defined in the multivariant playlist", imp))
					}
				}
				if q := ln.attrs["QUERYPARAM"]; q != "" && !queryParamHas(p.BaseURL, q) {
					c.add("define-queryparam", fmt.Sprintf("EXT-X-DEFINE QUERYPARAM=%q is not present with a value in the playlist URI query", q))
				}
			}
		case "#EXT-X-TARGETDURATION":
			if n, err := strconv.Atoi(strings.TrimSpace(ln.attr)); err != nil || n < 0 {
				c.add("targetdur", fmt.Sprintf("EXT-X-TARGETDURATION %q must be a decimal-integer", ln.attr))
			}
		case "#EXT-X-MEDIA-SEQUENCE":
			mediaSeqIdx = idx
			if n, ok := parseIntStrict(ln.attr); !ok || n < 0 {
				c.add("media-seq", fmt.Sprintf("EXT-X-MEDIA-SEQUENCE %q must be a non-negative decimal-integer", ln.attr))
			}
		case "#EXT-X-DISCONTINUITY-SEQUENCE":
			discSeqIdx = idx
			if n, ok := parseIntStrict(ln.attr); !ok || n < 0 {
				c.add("disc-seq", fmt.Sprintf("EXT-X-DISCONTINUITY-SEQUENCE %q must be a non-negative decimal-integer", ln.attr))
			}
		case "#EXT-X-PLAYLIST-TYPE":
			t := strings.ToUpper(strings.TrimSpace(ln.attr))
			if t != "VOD" && t != "EVENT" {
				c.add("playlist-type", fmt.Sprintf("EXT-X-PLAYLIST-TYPE %q must be EVENT or VOD", ln.attr))
			}
		case "#EXT-X-I-FRAMES-ONLY":
			addVersionReq(reqs, 4, "EXT-X-I-FRAMES-ONLY")
		case "#EXT-X-PART-INF":
			hasPartInf = true
			pt, ok := ln.attrs["PART-TARGET"]
			if !ok {
				c.add("partinf", "EXT-X-PART-INF requires PART-TARGET")
			} else if f, ok := parseFloatStrict(pt); !ok || f <= 0 {
				c.add("partinf", fmt.Sprintf("EXT-X-PART-INF PART-TARGET %q must be a positive decimal-floating-point", pt))
			}
		case "#EXT-X-SERVER-CONTROL":
			hasServerControl = true
			scAttrs = ln.attrs
		case "#EXT-X-MAP":
			hasMap = true
			validateMapAttrs(c, ln)
		case "#EXT-X-KEY":
			validateKeyAttrs(c, ln.tag, ln.attrs, false, reqs)
		case "#EXT-X-BYTERANGE":
			addVersionReq(reqs, 4, "EXT-X-BYTERANGE")
			validateSegmentByteRange(c, ln, hasPrevByteRange)
			hasPrevByteRange = true
		case "#EXT-X-DISCONTINUITY":
			if firstDiscIdx < 0 {
				firstDiscIdx = idx
			}
			partRangeSeen = false
		case "#EXT-X-PROGRAM-DATE-TIME":
			pdtSeen = true
			if _, ok := parsePDT(ln.attr); !ok {
				c.add("pdt", fmt.Sprintf("EXT-X-PROGRAM-DATE-TIME at line %d is not a valid ISO 8601 date/time", ln.no))
			}
		case "#EXT-X-BITRATE":
			if n, ok := parseIntStrict(ln.attr); !ok || n <= 0 {
				c.add("bitrate", fmt.Sprintf("EXT-X-BITRATE %q must be a positive decimal-integer (kbps)", ln.attr))
			}
		case "#EXTINF":
			pendingExtinf = true
			dpart := ln.attr
			if i := strings.IndexByte(dpart, ','); i >= 0 {
				dpart = dpart[:i]
			}
			dpart = strings.TrimSpace(dpart)
			if dpart == "" {
				c.add("extinf", "EXTINF duration is missing")
			} else {
				f, ok := parseFloatStrict(dpart)
				if !ok {
					c.add("extinf", fmt.Sprintf("EXTINF duration %q must be decimal-floating-point", dpart))
				} else if f <= 0 {
					c.add("extinf", fmt.Sprintf("EXTINF duration %q must be positive", dpart))
				}
				if strings.ContainsAny(dpart, ".eE") {
					addVersionReq(reqs, 3, "floating-point EXTINF duration values")
				}
			}
		case "#EXT-X-PART":
			partTags++
			validatePartAttrs(c, ln, partRangeSeen)
			_, partHasRange := ln.attrs["BYTERANGE"]
			partRangeSeen = partHasRange
			if partHasRange {
				hasPrevByteRange = true
			}
		case "#EXT-X-PRELOAD-HINT":
			validateHintAttrs(c, ln)
			if typ := strings.TrimSpace(ln.attrs["TYPE"]); typ != "" {
				hintTypes[typ]++
				if hintTypes[typ] > 1 {
					c.add("hint-attr", fmt.Sprintf("EXT-X-PRELOAD-HINT TYPE %s must appear at most once per playlist", typ))
				}
			}
		case "#EXT-X-RENDITION-REPORT":
			validateReportAttrs(c, ln)
		case "#EXT-X-SKIP":
			addVersionReq(reqs, 9, "EXT-X-SKIP")
			if counts[ln.tag] > 1 {
				c.add("skip", "EXT-X-SKIP must not appear more than once")
			}
			if v, ok := ln.attrs["SKIPPED-SEGMENTS"]; !ok {
				c.add("skip", "EXT-X-SKIP requires SKIPPED-SEGMENTS")
			} else if n, ok := parseIntStrict(v); !ok || n <= 0 {
				c.add("skip", fmt.Sprintf("EXT-X-SKIP SKIPPED-SEGMENTS %q must be a positive decimal-integer", v))
			}
			if _, ok := ln.attrs["RECENTLY-REMOVED-DATERANGES"]; ok {
				addVersionReq(reqs, 10, "EXT-X-SKIP replacing EXT-X-DATERANGE tags")
			}
		case "#EXT-X-DATERANGE":
			validateDateRangeLine(c, ln, drMerged, &drOrder)
		default:
			if isMasterPlaylistTag(ln.tag) {
				c.add("mixed-tags", fmt.Sprintf("multivariant playlist tag %s appears in a media playlist", ln.tag))
			}
		}
	}
	if pendingExtinf {
		c.add("extinf", "EXTINF tag is not followed by a media segment URI")
	}
	if hasMap {
		if p.IFramesOnly {
			addVersionReq(reqs, 5, "EXT-X-MAP in an I-frames-only playlist")
		} else {
			addVersionReq(reqs, 6, "EXT-X-MAP")
		}
	}
	if p.TargetDuration <= 0 {
		c.add("targetdur", "EXT-X-TARGETDURATION is required")
	}
	if firstSegIdx >= 0 {
		if mediaSeqIdx > firstSegIdx {
			c.add("media-seq-order", "EXT-X-MEDIA-SEQUENCE must appear before the first Media Segment")
		}
		if discSeqIdx > firstSegIdx {
			c.add("disc-seq-order", "EXT-X-DISCONTINUITY-SEQUENCE must appear before the first Media Segment")
		}
		if discSeqIdx >= 0 && firstDiscIdx >= 0 && discSeqIdx > firstDiscIdx {
			c.add("disc-seq-order", "EXT-X-DISCONTINUITY-SEQUENCE must appear before any EXT-X-DISCONTINUITY")
		}
	}
	for _, tag := range []string{
		"#EXT-X-TARGETDURATION", "#EXT-X-MEDIA-SEQUENCE", "#EXT-X-DISCONTINUITY-SEQUENCE",
		"#EXT-X-ENDLIST", "#EXT-X-PLAYLIST-TYPE", "#EXT-X-I-FRAMES-ONLY", "#EXT-X-PART-INF",
		"#EXT-X-SERVER-CONTROL", "#EXT-X-IMAGES-ONLY",
	} {
		if counts[tag] > 1 {
			c.add("duplicate-tag", fmt.Sprintf("%s must not appear more than once in a media playlist", tag))
		}
	}
	if p.TargetDuration > 0 {
		for _, seg := range p.Segments {
			if seg.Duration <= 0 {
				continue
			}
			var exceeds bool
			if version >= 6 {
				exceeds = math.Round(seg.Duration) > p.TargetDuration+0.0001
			} else {
				exceeds = seg.Duration > p.TargetDuration+0.0001
			}
			if exceeds {
				c.add("targetdur-exceeded", fmt.Sprintf("segment #%d duration %.3fs exceeds EXT-X-TARGETDURATION %.0fs", seg.Sequence, seg.Duration, p.TargetDuration))
			}
		}
	}
	if partTags > 0 && !hasPartInf {
		c.add("llhls-partinf", "LL-HLS parts present without EXT-X-PART-INF PART-TARGET")
	}
	validatePartDurations(c, p)
	validateServerControl(c, p, scAttrs, hasServerControl, hasPartInf)
	if len(drMerged) > 0 {
		if !pdtSeen {
			c.add("daterange-pdt", "EXT-X-DATERANGE requires at least one EXT-X-PROGRAM-DATE-TIME tag in the playlist")
		}
		validateDateRangesMerged(c, drMerged, drOrder)
	}
	if counts["#EXT-X-PRELOAD-HINT"] > 0 && counts["#EXT-X-ENDLIST"] > 0 {
		c.add("hint-endlist", "a playlist with EXT-X-ENDLIST must not contain EXT-X-PRELOAD-HINT")
	}
	for _, seg := range p.Segments {
		if seg.Map != nil && seg.Map.Key != nil && strings.EqualFold(seg.Map.Key.Method, "AES-128") && seg.Map.Key.IV == "" {
			c.add("map-iv", "EXT-X-MAP encrypted with AES-128 requires the IV attribute on the applying EXT-X-KEY")
			break
		}
	}
	_ = hasPrevByteRange
	reportVersion(c, version, reqs)
	return c.violations()
}

func validateMapAttrs(c *vcollector, ln plLine) {
	attrs := ln.attrs
	if strings.TrimSpace(attrs["URI"]) == "" {
		c.add("map-attr", "EXT-X-MAP requires URI")
	}
	if br, ok := attrs["BYTERANGE"]; ok {
		s := strings.TrimSpace(strings.Trim(br, `"`))
		if !mapByteRangeRe.MatchString(s) {
			c.add("map-attr", fmt.Sprintf("EXT-X-MAP BYTERANGE %q must be \"<length>@<offset>\" (offset is REQUIRED)", br))
			return
		}
		parts := strings.SplitN(s, "@", 2)
		l, lok := parseIntStrict(parts[0])
		o, ook := parseIntStrict(parts[1])
		if !lok || !ook || l <= 0 || o < 0 {
			c.add("map-attr", fmt.Sprintf("EXT-X-MAP BYTERANGE %q has invalid length/offset", br))
		}
	}
}

func validateSegmentByteRange(c *vcollector, ln plLine, hasPrev bool) {
	s := strings.TrimSpace(strings.Trim(ln.attr, `"`))
	if !byteRangeRe.MatchString(s) {
		c.add("byterange", fmt.Sprintf("EXT-X-BYTERANGE %q must be \"<n>[@<o>]\"", ln.attr))
		return
	}
	if !strings.Contains(s, "@") && !hasPrev {
		c.add("byterange", "EXT-X-BYTERANGE without offset requires a previous sub-range of the same media resource")
		return
	}
	parts := strings.SplitN(s, "@", 2)
	l, lok := parseIntStrict(parts[0])
	if !lok || l <= 0 {
		c.add("byterange", fmt.Sprintf("EXT-X-BYTERANGE %q has invalid length", ln.attr))
	}
	if len(parts) == 2 {
		if o, ook := parseIntStrict(parts[1]); !ook || o < 0 {
			c.add("byterange", fmt.Sprintf("EXT-X-BYTERANGE %q has invalid offset", ln.attr))
		}
	}
}

func validatePartAttrs(c *vcollector, ln plLine, hasPrevByteRange bool) {
	attrs := ln.attrs
	if strings.TrimSpace(attrs["URI"]) == "" {
		c.add("part-attr", "EXT-X-PART requires URI")
	}
	d, ok := attrs["DURATION"]
	if !ok {
		c.add("part-attr", "EXT-X-PART requires DURATION")
	} else if f, ok := parseFloatStrict(d); !ok || f <= 0 {
		c.add("part-attr", fmt.Sprintf("EXT-X-PART DURATION %q must be a positive decimal-floating-point", d))
	}
	validateEnumAttr(c, "part-attr", "EXT-X-PART", attrs, "INDEPENDENT")
	validateEnumAttr(c, "part-attr", "EXT-X-PART", attrs, "GAP")
	if br, ok := attrs["BYTERANGE"]; ok {
		s := strings.TrimSpace(strings.Trim(br, `"`))
		if !byteRangeRe.MatchString(s) {
			c.add("part-attr", fmt.Sprintf("EXT-X-PART BYTERANGE %q must be \"<n>[@<o>]\"", br))
		} else if !strings.Contains(s, "@") && !hasPrevByteRange {
			c.add("part-attr", "EXT-X-PART BYTERANGE without offset requires a previous sub-range of the same parent segment")
		} else {
			parts := strings.SplitN(s, "@", 2)
			if l, ok := parseIntStrict(parts[0]); !ok || l <= 0 {
				c.add("part-attr", fmt.Sprintf("EXT-X-PART BYTERANGE %q has invalid length", br))
			}
			if len(parts) == 2 {
				if o, ok := parseIntStrict(parts[1]); !ok || o < 0 {
					c.add("part-attr", fmt.Sprintf("EXT-X-PART BYTERANGE %q has invalid offset", br))
				}
			}
		}
	}
}

func validatePartDurations(c *vcollector, p *MediaPlaylist) {
	if p.PartTarget <= 0 {
		return
	}
	check := func(parts []Part) {
		for i, part := range parts {
			if part.Duration <= 0 {
				continue
			}
			if part.Duration > p.PartTarget+0.005 {
				c.add("part-duration", fmt.Sprintf("partial segment duration %.3fs exceeds PART-TARGET %.3fs", part.Duration, p.PartTarget))
			}
			last := i == len(parts)-1
			nextGap := !last && parts[i+1].Gap
			if !last && !part.Independent && !part.Gap && !nextGap && part.Duration < 0.85*p.PartTarget-0.005 {
				c.add("part-duration", fmt.Sprintf("partial segment duration %.3fs is below 85%% of PART-TARGET (%.3fs)", part.Duration, p.PartTarget))
			}
		}
	}
	for _, seg := range p.Segments {
		check(seg.Parts)
	}
	check(p.TrailingParts)
}

func validateServerControl(c *vcollector, p *MediaPlaylist, sc map[string]string, hasSC, hasPartInf bool) {
	if !hasSC {
		if hasPartInf {
			c.add("llhls-holdback", "EXT-X-PART-INF requires EXT-X-SERVER-CONTROL with PART-HOLD-BACK")
		}
		return
	}
	for _, name := range []string{"CAN-BLOCK-RELOAD", "CAN-SKIP-DATERANGES"} {
		if v, ok := sc[name]; ok && !yesNoRe.MatchString(v) {
			c.add("servercontrol", fmt.Sprintf("EXT-X-SERVER-CONTROL %s %q must be YES or NO", name, v))
		}
	}
	if v, ok := sc["HOLD-BACK"]; ok {
		f, okf := parseFloatStrict(v)
		if !okf || f < 0 {
			c.add("servercontrol", fmt.Sprintf("EXT-X-SERVER-CONTROL HOLD-BACK %q must be a non-negative decimal-floating-point", v))
		} else if p.TargetDuration > 0 && f < 3*p.TargetDuration-0.005 {
			c.add("hls-holdback", fmt.Sprintf("HOLD-BACK %.3fs is below 3x TARGETDURATION (%.3fs)", f, 3*p.TargetDuration))
		}
	}
	if v, ok := sc["PART-HOLD-BACK"]; ok {
		f, okf := parseFloatStrict(v)
		if !okf || f < 0 {
			c.add("servercontrol", fmt.Sprintf("EXT-X-SERVER-CONTROL PART-HOLD-BACK %q must be a non-negative decimal-floating-point", v))
		} else if p.PartTarget > 0 && f < 2*p.PartTarget-0.005 {
			c.add("llhls-holdback", fmt.Sprintf("PART-HOLD-BACK %.3fs is below 2x PART-TARGET (%.3fs)", f, 2*p.PartTarget))
		}
	} else if hasPartInf {
		c.add("llhls-holdback", "EXT-X-PART-INF requires EXT-X-SERVER-CONTROL PART-HOLD-BACK")
	}
	if v, ok := sc["CAN-SKIP-UNTIL"]; ok {
		f, okf := parseFloatStrict(v)
		if !okf || f < 0 {
			c.add("servercontrol", fmt.Sprintf("EXT-X-SERVER-CONTROL CAN-SKIP-UNTIL %q must be a non-negative decimal-floating-point", v))
		} else if p.TargetDuration > 0 && f < 6*p.TargetDuration-0.005 {
			c.add("skipuntil", fmt.Sprintf("CAN-SKIP-UNTIL %.3fs is below 6x TARGETDURATION (%.3fs)", f, 6*p.TargetDuration))
		}
	} else if v, ok := sc["CAN-SKIP-DATERANGES"]; ok && v != "" {
		c.add("skipdateranges", fmt.Sprintf("CAN-SKIP-DATERANGES=%s requires the CAN-SKIP-UNTIL attribute", v))
	}
}

func validateHintAttrs(c *vcollector, ln plLine) {
	attrs := ln.attrs
	typ := attrs["TYPE"]
	if typ != "PART" && typ != "MAP" {
		c.add("hint-attr", fmt.Sprintf("EXT-X-PRELOAD-HINT TYPE %q must be PART or MAP", typ))
	}
	if strings.TrimSpace(attrs["URI"]) == "" {
		c.add("hint-attr", "EXT-X-PRELOAD-HINT requires URI")
	}
	for _, name := range []string{"BYTERANGE-START", "BYTERANGE-LENGTH"} {
		if v, ok := attrs[name]; ok {
			if n, ok := parseIntStrict(v); !ok || n < 0 {
				c.add("hint-attr", fmt.Sprintf("EXT-X-PRELOAD-HINT %s %q must be a non-negative decimal-integer", name, v))
			}
		}
	}
}

func validateReportAttrs(c *vcollector, ln plLine) {
	attrs := ln.attrs
	if strings.TrimSpace(attrs["URI"]) == "" {
		c.add("report-attr", "EXT-X-RENDITION-REPORT requires URI")
	}
	for _, name := range []string{"LAST-MSN", "LAST-PART"} {
		if v, ok := attrs[name]; ok {
			if n, ok := parseIntStrict(v); !ok || n < 0 {
				c.add("report-attr", fmt.Sprintf("EXT-X-RENDITION-REPORT %s %q must be a non-negative decimal-integer", name, v))
			}
		}
	}
}

func validateDateRangeLine(c *vcollector, ln plLine, merged map[string]map[string]string, order *[]string) {
	attrs := ln.attrs
	id := attrs["ID"]
	hasID := id != ""
	if !hasID {
		c.add("daterange-id", "EXT-X-DATERANGE requires ID")
	} else {
		cur, exists := merged[id]
		if !exists {
			cur = map[string]string{}
			merged[id] = cur
			*order = append(*order, id)
			if _, ok := attrs["START-DATE"]; !ok {
				c.add("daterange-start", fmt.Sprintf("first EXT-X-DATERANGE with ID %q requires START-DATE", id))
			}
		}
		for k, v := range attrs {
			if old, ok := cur[k]; ok {
				if old != v {
					c.add("daterange-conflict", fmt.Sprintf("EXT-X-DATERANGE ID %q repeats attribute %s with a different value", id, k))
				}
			} else {
				cur[k] = v
			}
		}
	}
	if v, ok := attrs["START-DATE"]; ok {
		if _, ok := parsePDT(v); !ok {
			c.add("daterange-date", fmt.Sprintf("EXT-X-DATERANGE START-DATE %q is not a valid ISO 8601 date/time", v))
		}
	}
	if v, ok := attrs["END-DATE"]; ok {
		if _, ok := parsePDT(v); !ok {
			c.add("daterange-date", fmt.Sprintf("EXT-X-DATERANGE END-DATE %q is not a valid ISO 8601 date/time", v))
		}
	}
	for _, name := range []string{"DURATION", "PLANNED-DURATION"} {
		if v, ok := attrs[name]; ok {
			f, okf := parseFloatStrict(v)
			if !okf || f < 0 {
				c.add("daterange-duration", fmt.Sprintf("EXT-X-DATERANGE %s %q must be a non-negative decimal-floating-point", name, v))
			}
		}
	}
	if v, ok := attrs["END-ON-NEXT"]; ok && v != "YES" {
		c.add("daterange-endonnext", fmt.Sprintf("EXT-X-DATERANGE END-ON-NEXT %q must be YES", v))
	}
	if cue, ok := attrs["CUE"]; ok {
		hasPre, hasPost := false, false
		for _, tok := range strings.Split(cue, ",") {
			switch strings.TrimSpace(tok) {
			case "PRE":
				hasPre = true
			case "POST":
				hasPost = true
			}
		}
		if hasPre && hasPost {
			c.add("daterange-cue", fmt.Sprintf("EXT-X-DATERANGE CUE %q must not include both PRE and POST", cue))
		}
	}
}

func validateInterstitialAttrs(c *vcollector, id string, attrs map[string]string) {
	class := strings.TrimSpace(attrs["CLASS"])
	assetURI, hasURI := attrs["X-ASSET-URI"]
	assetList, hasList := attrs["X-ASSET-LIST"]
	if class != "com.apple.hls.interstitial" {
		hasInterstitialAttr := false
		for _, k := range interstitialAttrKeys {
			if _, ok := attrs[k]; ok {
				hasInterstitialAttr = true
				break
			}
		}
		if hasInterstitialAttr {
			c.add("interstitial", fmt.Sprintf("EXT-X-DATERANGE ID %q with interstitial attributes requires CLASS=\"com.apple.hls.interstitial\"", id))
		}
		return
	}
	if hasURI == hasList {
		c.add("interstitial", fmt.Sprintf("interstitial EXT-X-DATERANGE ID %q must contain exactly one of X-ASSET-URI or X-ASSET-LIST", id))
	}
	if hasURI {
		u := strings.TrimSpace(assetURI)
		parsed, err := url.Parse(u)
		if u == "" || err != nil || !parsed.IsAbs() {
			c.add("interstitial", fmt.Sprintf("interstitial ID %q X-ASSET-URI %q must be an absolute URI", id, assetURI))
		}
	}
	if hasList && strings.TrimSpace(assetList) == "" {
		c.add("interstitial", fmt.Sprintf("interstitial ID %q X-ASSET-LIST must not be empty", id))
	}
	if v, ok := attrs["X-RESUME-OFFSET"]; ok {
		if _, ok := parseFloatStrict(v); !ok {
			c.add("interstitial", fmt.Sprintf("interstitial ID %q X-RESUME-OFFSET %q must be a signed decimal-floating-point", id, v))
		}
	}
	if v, ok := attrs["X-PLAYOUT-LIMIT"]; ok {
		f, okf := parseFloatStrict(v)
		if !okf || f < 0 {
			c.add("interstitial", fmt.Sprintf("interstitial ID %q X-PLAYOUT-LIMIT %q must be a non-negative decimal-floating-point", id, v))
		}
	}
	for _, name := range []string{"X-SNAP", "X-RESTRICT"} {
		if v, ok := attrs[name]; ok {
			if len(parseEnumList(v)) == 0 {
				c.add("interstitial", fmt.Sprintf("interstitial ID %q %s must be a non-empty enumerated-string-list", id, name))
			}
		}
	}
	if v, ok := attrs["X-CONTENT-MAY-VARY"]; ok && v != "YES" && v != "NO" {
		c.add("interstitial", fmt.Sprintf("interstitial ID %q X-CONTENT-MAY-VARY %q must be YES or NO", id, v))
	}
	if v, ok := attrs["X-TIMELINE-OCCUPIES"]; ok && v != "POINT" && v != "RANGE" {
		c.add("interstitial", fmt.Sprintf("interstitial ID %q X-TIMELINE-OCCUPIES %q must be POINT or RANGE", id, v))
	}
	if v, ok := attrs["X-TIMELINE-STYLE"]; ok && v != "HIGHLIGHT" && v != "PRIMARY" {
		c.add("interstitial", fmt.Sprintf("interstitial ID %q X-TIMELINE-STYLE %q must be HIGHLIGHT or PRIMARY", id, v))
	}
	for _, name := range []string{"X-SKIP-CONTROL-OFFSET", "X-SKIP-CONTROL-DURATION"} {
		if v, ok := attrs[name]; ok {
			if !digitsRe.MatchString(strings.TrimSpace(v)) {
				c.add("interstitial", fmt.Sprintf("interstitial ID %q %s %q must be a non-negative decimal-integer", id, name, v))
			}
		}
	}
	if v, ok := attrs["X-SKIP-CONTROL-LABEL-ID"]; ok && !skipLabelRe.MatchString(strings.TrimSpace(v)) {
		c.add("interstitial", fmt.Sprintf("interstitial ID %q X-SKIP-CONTROL-LABEL-ID %q must use [A-Za-z_-]", id, v))
	}
}

func validatePreloadAttrs(c *vcollector, id string, attrs map[string]string) {
	if strings.TrimSpace(attrs["CLASS"]) != "com.apple.hls.preload" {
		return
	}
	for _, req := range []string{"X-URI", "X-TARGET-ID", "X-TARGET-CLASS"} {
		if strings.TrimSpace(attrs[req]) == "" {
			c.add("preload", fmt.Sprintf("preload EXT-X-DATERANGE ID %q requires %s", id, req))
		}
	}
	if attrs["DURATION"] == "" && attrs["END-DATE"] == "" {
		c.add("preload", fmt.Sprintf("preload EXT-X-DATERANGE ID %q must contain DURATION or END-DATE", id))
	}
	if _, ok := attrs["CUE"]; ok {
		c.add("preload", fmt.Sprintf("preload EXT-X-DATERANGE ID %q must not contain CUE", id))
	}
	if _, ok := attrs["END-ON-NEXT"]; ok {
		c.add("preload", fmt.Sprintf("preload EXT-X-DATERANGE ID %q must not contain END-ON-NEXT", id))
	}
}

func validateDateRangesMerged(c *vcollector, merged map[string]map[string]string, order []string) {
	type drRange struct {
		id        string
		class     string
		start     time.Time
		end       time.Time
		hasEnd    bool
		endOnNext bool
	}
	byClass := map[string][]drRange{}
	for _, id := range order {
		attrs := merged[id]
		validateInterstitialAttrs(c, id, attrs)
		validatePreloadAttrs(c, id, attrs)
		start, hasStart := parsePDT(attrs["START-DATE"])
		if !hasStart {
			continue // already reported
		}
		class := attrs["CLASS"]
		endOnNext := attrs["END-ON-NEXT"] == "YES"
		var end time.Time
		hasEnd := false
		if endOnNext {
			if class == "" {
				c.add("daterange-endonnext", fmt.Sprintf("EXT-X-DATERANGE ID %q with END-ON-NEXT=YES requires CLASS", id))
			}
			if _, ok := attrs["DURATION"]; ok {
				c.add("daterange-endonnext", fmt.Sprintf("EXT-X-DATERANGE ID %q with END-ON-NEXT=YES must not contain DURATION", id))
			}
			if _, ok := attrs["END-DATE"]; ok {
				c.add("daterange-endonnext", fmt.Sprintf("EXT-X-DATERANGE ID %q with END-ON-NEXT=YES must not contain END-DATE", id))
			}
		} else {
			if v, ok := attrs["END-DATE"]; ok {
				if t, ok := parsePDT(v); ok {
					end, hasEnd = t, true
				}
			}
			if v, ok := attrs["DURATION"]; ok {
				if d, ok := parseFloatStrict(v); ok && d >= 0 {
					if hasEnd {
						if diff := math.Abs(end.Sub(start).Seconds() - d); diff > 0.1 {
							c.add("daterange-duration-end", fmt.Sprintf("EXT-X-DATERANGE ID %q END-DATE does not equal START-DATE + DURATION (delta %.3fs)", id, diff))
						}
					} else {
						end, hasEnd = start.Add(time.Duration(d*float64(time.Second))), true
					}
				}
			}
		}
		if hasEnd && end.Before(start) {
			c.add("daterange-order", fmt.Sprintf("EXT-X-DATERANGE ID %q END-DATE is before START-DATE", id))
		}
		if class == "" {
			continue
		}
		r := drRange{id: id, class: class, start: start, end: end, hasEnd: hasEnd, endOnNext: endOnNext}
		byClass[class] = append(byClass[class], r)
	}
	// END-ON-NEXT ranges end at the following range's start in the same class.
	for class, ranges := range byClass {
		sort.Slice(ranges, func(i, j int) bool {
			if ranges[i].start.Equal(ranges[j].start) {
				return ranges[i].id < ranges[j].id
			}
			return ranges[i].start.Before(ranges[j].start)
		})
		for i := range ranges {
			if ranges[i].endOnNext && !ranges[i].hasEnd {
				for j := range ranges {
					if ranges[j].start.After(ranges[i].start) {
						ranges[i].end, ranges[i].hasEnd = ranges[j].start, true
						break
					}
				}
			}
		}
		byClass[class] = ranges
		var maxEnd time.Time
		for _, r := range ranges {
			if !maxEnd.IsZero() && r.start.Before(maxEnd.Add(-time.Millisecond)) {
				c.add("daterange-overlap", fmt.Sprintf("EXT-X-DATERANGE ranges with CLASS %q overlap (IDs %q)", class, r.id))
			}
			if r.hasEnd && r.end.After(maxEnd) {
				maxEnd = r.end
			}
		}
	}
}
