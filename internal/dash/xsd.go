package dash

import (
	"bytes"
	"encoding/base64"
	"encoding/xml"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

// This file implements a compact XSD validator for the MPEG-DASH MPD schema
// (ISO/IEC 23009-1 6th edition, MPEGGroup/DASHSchema). The schema model in
// xsd_schema_data.go is generated from DASH-MPD.xsd + DASH-MPD-UP.xsd; the
// runtime below checks element order, unknown/missing/prohibited attributes,
// required elements, simple types (enumerations, patterns, bounds, lists) and
// text content.

const (
	xsdMPDNamespace   = "urn:mpeg:dash:schema:mpd:2011"
	xsdXLinkNamespace = "http://www.w3.org/1999/xlink"
)

type xsdParticle struct {
	Kind     string // "seq", "choice", "elem", "any"
	Min      int
	Max      int // -1 = unbounded
	Name     string
	Type     string
	Children []*xsdParticle
}

func ptrParticle(p xsdParticle) *xsdParticle { return &p }

type xsdAttrDef struct {
	Name  string
	Type  string
	Use   string // optional, required, prohibited
	Fixed string
}

type xsdComplexDef struct {
	Base       string
	SimpleBase string
	Mixed      bool
	Particle   *xsdParticle
	Attrs      []xsdAttrDef
	AnyAttr    bool
}

type xsdSimpleDef struct {
	Base         string
	Enums        []string
	Patterns     []string
	MinInclusive string
	MaxInclusive string
	MinLength    int
	MaxLength    int
	Length       int
	ListItem     string
}

type xsdSchemaDef struct {
	Complex map[string]xsdComplexDef
	Simple  map[string]xsdSimpleDef
}

type xsdIssue struct {
	Code string
	Msg  string
}

type xsdXMLAttr struct {
	Space string
	Local string
	Value string
}

type xsdXMLNode struct {
	Space    string
	Local    string
	Attrs    []xsdXMLAttr
	Children []*xsdXMLNode
	Text     strings.Builder
	Line     int
	Parent   *xsdXMLNode
	Index    int
}

func xsdLineAt(starts []int, off int64) int {
	lo, hi := 0, len(starts)
	for lo < hi {
		mid := (lo + hi) / 2
		if int64(starts[mid]) <= off {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	if lo < 1 {
		return 1
	}
	return lo
}

func parseXSDXML(raw []byte) (*xsdXMLNode, []xsdIssue, error) {
	starts := []int{0}
	for i, b := range raw {
		if b == '\n' {
			starts = append(starts, i+1)
		}
	}
	dec := xml.NewDecoder(bytes.NewReader(raw))
	var root *xsdXMLNode
	var stack []*xsdXMLNode
	var issues []xsdIssue
	for {
		off := dec.InputOffset()
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, issues, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			n := &xsdXMLNode{Space: t.Name.Space, Local: t.Name.Local, Line: xsdLineAt(starts, off)}
			for _, a := range t.Attr {
				if a.Name.Local == "xmlns" || a.Name.Space == "xmlns" || a.Name.Space == "http://www.w3.org/2000/xmlns/" {
					continue
				}
				n.Attrs = append(n.Attrs, xsdXMLAttr{Space: a.Name.Space, Local: a.Name.Local, Value: a.Value})
			}
			if len(stack) == 0 {
				if root != nil {
					issues = append(issues, xsdIssue{Code: "mpd-xsd-root", Msg: fmt.Sprintf("line %d: multiple root elements", n.Line)})
				} else {
					root = n
				}
			} else {
				p := stack[len(stack)-1]
				n.Parent = p
				n.Index = len(p.Children)
				p.Children = append(p.Children, n)
			}
			stack = append(stack, n)
		case xml.EndElement:
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		case xml.CharData:
			if len(stack) > 0 {
				stack[len(stack)-1].Text.Write(t)
			}
		case xml.Directive:
			if strings.Contains(strings.ToUpper(string(t)), "DOCTYPE") {
				issues = append(issues, xsdIssue{Code: "mpd-xsd-doctype", Msg: fmt.Sprintf("line %d: XML DOCTYPE/DTD declaration is not allowed in an MPD", xsdLineAt(starts, off))})
			}
		}
	}
	if root == nil {
		return nil, issues, fmt.Errorf("empty XML document")
	}
	return root, issues, nil
}

// validateMPDXSD checks the raw MPD against the MPEG-DASH MPD XML Schema
// model and reports issues through the validation collector.
func validateMPDXSD(c *vcollector, raw []byte) {
	root, parseIssues, err := parseXSDXML(raw)
	for _, is := range parseIssues {
		c.add(is.Code, is.Msg)
	}
	if err != nil {
		c.add("mpd-xml", fmt.Sprintf("MPD XML cannot be inspected by XSD validation: %v", err))
		return
	}
	if root.Local != "MPD" || root.Space != xsdMPDNamespace {
		c.add("mpd-xsd-root", fmt.Sprintf("line %d: root element must be {%s}MPD (got {%s}%s)", root.Line, xsdMPDNamespace, root.Space, root.Local))
		return
	}
	v := &xsdValidator{}
	v.validateElement(root, "MPDtype", "MPD")
	for _, is := range v.issues {
		c.add(is.Code, is.Msg)
	}
}

type xsdValidator struct {
	issues []xsdIssue
}

func (v *xsdValidator) add(code, format string, args ...any) {
	v.issues = append(v.issues, xsdIssue{Code: code, Msg: fmt.Sprintf(format, args...)})
}

func shortXSDValue(s string) string {
	s = strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(s, "\n", " "), "\r", " "))
	if len(s) > 80 {
		return s[:77] + "..."
	}
	return s
}

func xsdChildPath(parentPath string, parent, n *xsdXMLNode) string {
	idx := 0
	for i := 0; i < n.Index && i < len(parent.Children); i++ {
		if parent.Children[i].Local == n.Local {
			idx++
		}
	}
	return fmt.Sprintf("%s/%s[%d]", parentPath, n.Local, idx)
}

func (v *xsdValidator) effectiveComplex(name string, depth int) (attrs []xsdAttrDef, anyAttr bool, simpleBase string, particles []*xsdParticle, mixed bool) {
	if depth > 32 {
		return
	}
	def, ok := mpdXSD.Complex[name]
	if !ok {
		return
	}
	if def.Base != "" {
		ba, bAny, bSimple, bp, bMixed := v.effectiveComplex(def.Base, depth+1)
		attrs = append(attrs, ba...)
		anyAttr = anyAttr || bAny
		simpleBase = bSimple
		particles = append(particles, bp...)
		mixed = mixed || bMixed
	}
	if def.SimpleBase != "" {
		simpleBase = def.SimpleBase
	}
	attrs = append(attrs, def.Attrs...)
	anyAttr = anyAttr || def.AnyAttr
	if def.Particle != nil {
		particles = append(particles, def.Particle)
	}
	mixed = mixed || def.Mixed
	return
}

func (v *xsdValidator) validateElement(n *xsdXMLNode, typeName, path string) {
	if _, ok := mpdXSD.Complex[typeName]; ok {
		v.validateComplex(n, typeName, path)
		return
	}
	if _, ok := mpdXSD.Simple[typeName]; ok || strings.HasPrefix(typeName, "xs:") {
		if len(n.Children) > 0 {
			v.add("mpd-xsd-element", "line %d: element %s (%s) must not contain child elements", n.Line, path, typeName)
			for _, ch := range n.Children {
				chPath := xsdChildPath(path, n, ch)
				v.add("mpd-xsd-element", "line %d: element %s (%s) is not allowed in %s", ch.Line, chPath, ch.Local, path)
			}
		}
		if msg := checkSimpleValue(typeName, n.Text.String()); msg != "" {
			v.add("mpd-xsd-type", "line %d: element %s value %q (%s): %s", n.Line, path, shortXSDValue(n.Text.String()), typeName, msg)
		}
		return
	}
	// Unknown schema type (e.g. extension import): process contents lax.
}

func (v *xsdValidator) validateComplex(n *xsdXMLNode, typeName, path string) {
	attrs, anyAttr, simpleBase, particles, mixed := v.effectiveComplex(typeName, 0)
	v.checkAttributes(n, path, attrs, anyAttr)
	if simpleBase != "" {
		if len(n.Children) > 0 {
			v.add("mpd-xsd-element", "line %d: element %s (%s) must not contain child elements", n.Line, path, typeName)
			for _, ch := range n.Children {
				chPath := xsdChildPath(path, n, ch)
				v.add("mpd-xsd-element", "line %d: element %s (%s) is not allowed in %s", ch.Line, chPath, ch.Local, path)
			}
		}
		if msg := checkSimpleValue(simpleBase, n.Text.String()); msg != "" {
			v.add("mpd-xsd-type", "line %d: element %s value %q (%s): %s", n.Line, path, shortXSDValue(n.Text.String()), simpleBase, msg)
		}
		return
	}
	if !mixed {
		if text := strings.TrimSpace(n.Text.String()); text != "" {
			v.add("mpd-xsd-text", "line %d: element %s must not contain character data %q", n.Line, path, shortXSDValue(text))
		}
	}
	if len(particles) == 0 {
		for _, ch := range n.Children {
			chPath := xsdChildPath(path, n, ch)
			if ch.Space != xsdMPDNamespace {
				v.add("mpd-xsd-element", "line %d: element %s: foreign element {%s}%s is not allowed here", ch.Line, chPath, ch.Space, ch.Local)
			} else {
				v.add("mpd-xsd-element", "line %d: element %s: child element %s is not allowed in %s", ch.Line, chPath, ch.Local, path)
			}
		}
		return
	}
	m := &xsdMatcher{v: v, nodes: n.Children, parent: n, parentPath: path}
	for _, p := range particles {
		m.matchParticle(p)
	}
	for m.pos < len(m.nodes) {
		ch := m.nodes[m.pos]
		m.pos++
		chPath := xsdChildPath(path, n, ch)
		switch {
		case ch.Space == xsdMPDNamespace && xsdParticlesContainElem(particles, ch.Local):
			v.add("mpd-xsd-element", "line %d: element %s (%s) is out of order in %s", ch.Line, ch.PathOr(chPath), ch.Local, path)
		case ch.Space != xsdMPDNamespace:
			v.add("mpd-xsd-element", "line %d: element %s: foreign element {%s}%s is not allowed here", ch.Line, chPath, ch.Space, ch.Local)
		default:
			v.add("mpd-xsd-element", "line %d: element %s: unknown element %s in %s", ch.Line, chPath, ch.Local, path)
		}
	}
}

func (n *xsdXMLNode) PathOr(p string) string { return p }

func (v *xsdValidator) checkAttributes(n *xsdXMLNode, path string, attrs []xsdAttrDef, anyAttr bool) {
	defs := make(map[string]xsdAttrDef, len(attrs))
	for _, a := range attrs {
		defs[a.Name] = a
	}
	seen := map[string]bool{}
	for _, a := range n.Attrs {
		if a.Space == xsdMPDNamespace {
			v.add("mpd-xsd-attribute", "line %d: element %s: attribute {%s}%s is not allowed", n.Line, path, a.Space, a.Local)
			continue
		}
		key := a.Local
		if a.Space == xsdXLinkNamespace {
			key = "xlink:" + a.Local
		} else if a.Space != "" {
			if anyAttr {
				continue
			}
			v.add("mpd-xsd-attribute", "line %d: element %s: attribute @%s (namespace %s) is not allowed", n.Line, path, a.Local, a.Space)
			continue
		}
		d, ok := defs[key]
		if !ok {
			if a.Space == xsdXLinkNamespace && anyAttr {
				continue
			}
			v.add("mpd-xsd-attribute", "line %d: element %s: unknown attribute @%s", n.Line, path, key)
			continue
		}
		seen[key] = true
		if d.Use == "prohibited" {
			v.add("mpd-xsd-attribute", "line %d: element %s: attribute @%s is prohibited by the XSD", n.Line, path, a.Local)
			continue
		}
		if d.Fixed != "" && a.Value != d.Fixed {
			v.add("mpd-xsd-type", "line %d: element %s: attribute @%s=%q must equal fixed value %q", n.Line, path, a.Local, shortXSDValue(a.Value), d.Fixed)
		}
		if d.Type != "" {
			if msg := checkSimpleValue(d.Type, a.Value); msg != "" {
				v.add("mpd-xsd-type", "line %d: element %s: attribute @%s=%q (%s): %s", n.Line, path, a.Local, shortXSDValue(a.Value), d.Type, msg)
			}
		}
	}
	for _, d := range attrs {
		if d.Use == "required" && !seen[d.Name] {
			v.add("mpd-xsd-attribute", "line %d: element %s: missing required attribute @%s", n.Line, path, strings.TrimPrefix(d.Name, "xlink:"))
		}
	}
}

type xsdMatcher struct {
	v          *xsdValidator
	nodes      []*xsdXMLNode
	pos        int
	parent     *xsdXMLNode
	parentPath string
}

func (m *xsdMatcher) matchParticle(p *xsdParticle) bool {
	count := 0
	for p.Max < 0 || count < p.Max {
		before := m.pos
		if !m.matchOnce(p) {
			break
		}
		count++
		if m.pos == before {
			break
		}
	}
	if count < p.Min {
		m.reportMissing(p)
		return false
	}
	return true
}

func (m *xsdMatcher) matchOnce(p *xsdParticle) bool {
	switch p.Kind {
	case "elem":
		if m.pos >= len(m.nodes) {
			return false
		}
		n := m.nodes[m.pos]
		if n.Space != xsdMPDNamespace || n.Local != p.Name {
			return false
		}
		m.pos++
		m.v.validateElement(n, p.Type, xsdChildPath(m.parentPath, m.parent, n))
		return true
	case "any":
		if m.pos >= len(m.nodes) {
			return false
		}
		n := m.nodes[m.pos]
		if n.Space == xsdMPDNamespace {
			return false
		}
		m.pos++ // processContents="lax": do not validate foreign subtree
		return true
	case "seq":
		for _, ch := range p.Children {
			m.matchParticle(ch)
		}
		return true
	case "choice":
		if m.pos >= len(m.nodes) {
			return false
		}
		n := m.nodes[m.pos]
		for _, alt := range p.Children {
			if xsdCanStart(alt, n) {
				m.matchParticle(alt)
				return true
			}
		}
		return false
	}
	return false
}

func xsdCanStart(p *xsdParticle, n *xsdXMLNode) bool {
	switch p.Kind {
	case "elem":
		return n.Space == xsdMPDNamespace && n.Local == p.Name
	case "any":
		return n.Space != xsdMPDNamespace
	case "seq", "choice":
		for _, ch := range p.Children {
			if xsdCanStart(ch, n) {
				return true
			}
		}
	}
	return false
}

func xsdParticleNames(p *xsdParticle, out map[string]bool) {
	switch p.Kind {
	case "elem":
		out[p.Name] = true
	case "seq", "choice":
		for _, ch := range p.Children {
			xsdParticleNames(ch, out)
		}
	}
}

func xsdParticlesContainElem(ps []*xsdParticle, name string) bool {
	names := map[string]bool{}
	for _, p := range ps {
		xsdParticleNames(p, names)
	}
	return names[name]
}

func (m *xsdMatcher) remainingHasElem(name string) bool {
	for i := m.pos; i < len(m.nodes); i++ {
		if m.nodes[i].Space == xsdMPDNamespace && m.nodes[i].Local == name {
			return true
		}
	}
	return false
}

func (m *xsdMatcher) reportMissing(p *xsdParticle) {
	switch p.Kind {
	case "elem":
		if p.Name == "" || m.remainingHasElem(p.Name) {
			return
		}
		m.v.add("mpd-xsd-element", "line %d: element %s: missing required element %s", m.parent.Line, m.parentPath, p.Name)
	case "choice":
		var names []string
		for _, ch := range p.Children {
			if ch.Kind == "elem" {
				names = append(names, ch.Name)
			}
		}
		if len(names) > 0 {
			m.v.add("mpd-xsd-element", "line %d: element %s: missing required choice of %s", m.parent.Line, m.parentPath, strings.Join(names, "/"))
		}
	}
}

// ---- simple type validation ----

var (
	xsdPatternOnce    sync.Once
	xsdPatternCache   map[string]*regexp.Regexp
	xsdPatternBad     map[string]bool
	xsdIntRe          = regexp.MustCompile(`^[+-]?[0-9]+$`)
	xsdFloatRe        = regexp.MustCompile(`^[+-]?(?:[0-9]+(?:\.[0-9]*)?|\.[0-9]+)(?:[eE][+-]?[0-9]+)?$`)
	xsdLanguageRe     = regexp.MustCompile(`^[A-Za-z]{1,8}(?:-[A-Za-z0-9]{1,8})*$`)
	xsdDurationDateRe = regexp.MustCompile(`^(?:[0-9]+Y)?(?:[0-9]+M)?(?:[0-9]+D)?$`)
	xsdDurationTimeRe = regexp.MustCompile(`^(?:[0-9]+H)?(?:[0-9]+M)?(?:[0-9]+(?:\.[0-9]+)?S)?$`)
	xsdDateTimeRe     = regexp.MustCompile(`^(-?[0-9]{4,})-([0-9]{2})-([0-9]{2})T([0-9]{2}):([0-9]{2}):([0-9]{2})(?:\.[0-9]+)?(Z|[+-][0-9]{2}:[0-9]{2})?$`)
	xsdNCNameRe       = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9._-]*$`)
)

func xsdPattern(pat string) *regexp.Regexp {
	xsdPatternOnce.Do(func() {
		xsdPatternCache = map[string]*regexp.Regexp{}
		xsdPatternBad = map[string]bool{}
	})
	if r, ok := xsdPatternCache[pat]; ok {
		return r
	}
	if xsdPatternBad[pat] {
		return nil
	}
	r, err := regexp.Compile("^(?:" + pat + ")$")
	if err != nil {
		xsdPatternBad[pat] = true
		return nil
	}
	xsdPatternCache[pat] = r
	return r
}

func xsdSimpleIsList(typeName string) bool {
	for i := 0; i < 32; i++ {
		d, ok := mpdXSD.Simple[typeName]
		if !ok {
			return false
		}
		if d.ListItem != "" {
			return true
		}
		if d.Base == "" {
			return false
		}
		typeName = d.Base
	}
	return false
}

func checkSimpleValue(typeName, raw string) string {
	if strings.HasPrefix(typeName, "xs:") {
		return checkXSDLXBuiltin(typeName, raw)
	}
	def, ok := mpdXSD.Simple[typeName]
	if !ok {
		return ""
	}
	if def.ListItem != "" {
		tokens := strings.Fields(raw)
		for _, tok := range tokens {
			if msg := checkSimpleValue(def.ListItem, tok); msg != "" {
				return fmt.Sprintf("list item %q: %s", tok, msg)
			}
		}
	} else if def.Base != "" {
		if msg := checkSimpleValue(def.Base, raw); msg != "" {
			return msg
		}
	}
	if len(def.Enums) > 0 {
		okEnum := false
		for _, e := range def.Enums {
			if raw == e {
				okEnum = true
				break
			}
		}
		if !okEnum {
			return fmt.Sprintf("must be one of %s", strings.Join(def.Enums, ", "))
		}
	}
	if len(def.Patterns) > 0 {
		patternValue := raw
		if xsdSimpleIsList(typeName) {
			patternValue = strings.Join(strings.Fields(raw), " ")
		}
		matched := false
		compiledAny := false
		for _, pat := range def.Patterns {
			r := xsdPattern(pat)
			if r == nil {
				continue
			}
			compiledAny = true
			if r.MatchString(patternValue) {
				matched = true
				break
			}
		}
		if compiledAny && !matched {
			return "does not match the XSD pattern"
		}
	}
	if def.MinInclusive != "" || def.MaxInclusive != "" {
		f, ok := parseXSDNumber(raw)
		if !ok {
			return "is not numeric for min/maxInclusive"
		}
		if def.MinInclusive != "" {
			if minV, okMin := parseXSDNumber(def.MinInclusive); okMin && f < minV {
				return fmt.Sprintf("must be >= %s", def.MinInclusive)
			}
		}
		if def.MaxInclusive != "" {
			if maxV, okMax := parseXSDNumber(def.MaxInclusive); okMax && f > maxV {
				return fmt.Sprintf("must be <= %s", def.MaxInclusive)
			}
		}
	}
	if def.Length >= 0 || def.MinLength >= 0 || def.MaxLength >= 0 {
		n := 0
		if xsdSimpleIsList(typeName) {
			n = len(strings.Fields(raw))
		} else {
			n = utf8.RuneCountInString(raw)
		}
		if def.Length >= 0 && n != def.Length {
			return fmt.Sprintf("has length %d, must be %d", n, def.Length)
		}
		if def.MinLength >= 0 && n < def.MinLength {
			return fmt.Sprintf("has length %d, minimum is %d", n, def.MinLength)
		}
		if def.MaxLength >= 0 && n > def.MaxLength {
			return fmt.Sprintf("has length %d, maximum is %d", n, def.MaxLength)
		}
	}
	return ""
}

func parseXSDNumber(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	if s == "INF" {
		return 1e308, true
	}
	if s == "-INF" {
		return -1e308, true
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, false
	}
	return f, true
}

func checkXSDLXBuiltin(typeName, raw string) string {
	s := strings.TrimSpace(raw)
	switch typeName {
	case "xs:string", "xs:anyURI", "xs:token", "xs:normalizedString":
		return ""
	case "xs:boolean":
		if s == "true" || s == "false" || s == "1" || s == "0" {
			return ""
		}
		return "must be true, false, 1 or 0"
	case "xs:unsignedInt":
		if _, err := strconv.ParseUint(s, 10, 32); err != nil {
			return "must be an unsigned 32-bit integer"
		}
		return ""
	case "xs:unsignedLong":
		if _, err := strconv.ParseUint(s, 10, 64); err != nil {
			return "must be an unsigned 64-bit integer"
		}
		return ""
	case "xs:unsignedShort":
		if _, err := strconv.ParseUint(s, 10, 16); err != nil {
			return "must be an unsigned 16-bit integer"
		}
		return ""
	case "xs:unsignedByte":
		if _, err := strconv.ParseUint(s, 10, 8); err != nil {
			return "must be an unsigned 8-bit integer"
		}
		return ""
	case "xs:int":
		if _, err := strconv.ParseInt(s, 10, 32); err != nil {
			return "must be a 32-bit integer"
		}
		return ""
	case "xs:long":
		if _, err := strconv.ParseInt(s, 10, 64); err != nil {
			return "must be a 64-bit integer"
		}
		return ""
	case "xs:integer":
		if !xsdIntRe.MatchString(s) {
			return "must be an integer"
		}
		return ""
	case "xs:double", "xs:float":
		if s == "INF" || s == "-INF" || s == "NaN" {
			return ""
		}
		if !xsdFloatRe.MatchString(s) {
			return "must be a floating-point number"
		}
		if _, err := strconv.ParseFloat(s, 64); err != nil {
			return "must be a floating-point number"
		}
		return ""
	case "xs:duration":
		return checkXSDDuration(s)
	case "xs:dateTime":
		return checkXSDDateTime(s)
	case "xs:language":
		if !xsdLanguageRe.MatchString(s) {
			return "must be a valid xs:language tag"
		}
		return ""
	case "xs:ID", "xs:IDREF":
		if !xsdNCNameRe.MatchString(s) {
			return "must be a valid XML NCName"
		}
		return ""
	case "xs:base64Binary":
		clean := strings.Map(func(r rune) rune {
			if unicode.IsSpace(r) {
				return -1
			}
			return r
		}, s)
		if _, err := base64.StdEncoding.DecodeString(clean); err != nil {
			return "must be valid base64Binary"
		}
		return ""
	case "xs:hexBinary":
		if len(s)%2 != 0 {
			return "must be valid hexBinary (even length)"
		}
		for _, r := range s {
			if !strings.ContainsRune("0123456789abcdefABCDEF", r) {
				return "must be valid hexBinary"
			}
		}
		return ""
	}
	return ""
}

func checkXSDDuration(s string) string {
	t := s
	if strings.HasPrefix(t, "-") {
		t = t[1:]
	}
	if !strings.HasPrefix(t, "P") || len(t) == 1 {
		return "must be a valid xs:duration"
	}
	body := t[1:]
	datePart, timePart := body, ""
	hasTime := false
	if i := strings.IndexByte(body, 'T'); i >= 0 {
		hasTime = true
		datePart, timePart = body[:i], body[i+1:]
		if timePart == "" {
			return "must be a valid xs:duration (empty time part)"
		}
	}
	if datePart != "" && !xsdDurationDateRe.MatchString(datePart) {
		return "must be a valid xs:duration"
	}
	if hasTime && !xsdDurationTimeRe.MatchString(timePart) {
		return "must be a valid xs:duration"
	}
	if datePart == "" && (!hasTime || timePart == "") {
		return "must be a valid xs:duration"
	}
	// Reject stray characters or duplicate/out-of-order components: the regexes above
	// already enforce component order and digits-only fields.
	if strings.ContainsAny(body, "+ ") {
		return "must be a valid xs:duration"
	}
	return ""
}

func checkXSDDateTime(s string) string {
	m := xsdDateTimeRe.FindStringSubmatch(s)
	if m == nil {
		return "must be a valid xs:dateTime"
	}
	year, _ := strconv.Atoi(m[1])
	month, _ := strconv.Atoi(m[2])
	day, _ := strconv.Atoi(m[3])
	hour, _ := strconv.Atoi(m[4])
	minute, _ := strconv.Atoi(m[5])
	sec, _ := strconv.Atoi(m[6])
	if month < 1 || month > 12 || day < 1 || day > 31 || minute > 59 || sec > 59 || hour > 24 {
		return "must be a valid xs:dateTime"
	}
	if hour == 24 && (minute != 0 || sec != 0) {
		return "must be a valid xs:dateTime"
	}
	if year == 0 || strings.HasPrefix(m[1], "-") {
		// Go's time package cannot represent year 0/negative years reliably;
		// the lexical checks above are sufficient here.
		return ""
	}
	layout := "2006-01-02T15:04:05"
	if m[7] != "" {
		layout += "Z07:00"
	}
	tz := m[7]
	if tz == "" {
		tz = ""
	}
	sample := s
	if hour == 24 {
		sample = strings.Replace(sample, "T24:", "T00:", 1)
	}
	t, err := time.Parse(layout, sample)
	if err != nil {
		// xsd:dateTime permits timezone offsets and fractional seconds; Go's
		// parser accepts fractional seconds. Handle >9 fractional digits by
		// trimming them.
		if i := strings.IndexByte(sample, '.'); i >= 0 {
			end := i + 1
			for end < len(sample) && sample[end] >= '0' && sample[end] <= '9' {
				end++
			}
			if end-i-1 > 9 {
				trimmed := sample[:i+1] + sample[i+1:i+10] + sample[end:]
				t, err = time.Parse(layout, trimmed)
			}
		}
	}
	if err != nil {
		return "must be a valid xs:dateTime"
	}
	_ = t
	return ""
}
