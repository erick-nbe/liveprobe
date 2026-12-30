package dash

// MPD Patch XML profile implemented here (DASH-IF / ISO 23009-1 patching):
//   - Absolute paths rooted at /MPD, '/', '//' descendant abbreviation,
//     child::, descendant::, descendant-or-self::, self::, parent::/..,
//     ancestor:: and ancestor-or-self:: axes, '.' self step, '*'/prefix:*
//     wildcards and top-level union '|' selectors.
//   - Per-step predicates (multiple, left to right): positional [N],
//     [last()], [position()=N]; attribute existence [@a]/[@*] and comparisons
//     = != < <= > >= (numeric when the literal is a number); text()/'.'
//     value tests; contains(), starts-with(), string-length() and
//     normalize-space() over @attr/text()/'.'; boolean and/or/not() and
//     grouping parentheses.
//   - Targets: element, attribute (@attr or @*) and text().
//   - Operations: add (child prepend/append, sibling before/after,
//     type="@attr"), replace and remove, applied to every selected node.
//   - Compatibility validation: mpdId, originalPublishTime == MPD publishTime
//     and patch publishTime > MPD publishTime.
// This is a broad XPath 1.0 profile used by DASH-IF/MPD Patch samples, not a
// full XPath 1.0 implementation (no arbitrary functions, arithmetic, node-set
// comparisons or axes outside the list above). Any unsupported selector fails
// closed (the operation is skipped) and the engine falls back to a full MPD
// fetch when a patch cannot be applied.

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"time"
)

// xmlNode is a small namespace-preserving XML DOM used to apply MPD Patch
// documents (urn:mpeg:dash:schema:mpd-patch:2020). Raw prefixes are kept in
// Name.Space so serialize->parse round-trips xlink/xmlns attributes correctly.
type xmlNode struct {
	Name     xml.Name
	Attrs    []xml.Attr
	Children []*xmlNode
	Text     string // set when Name.Local == "" (text node)
}

func isTextNode(n *xmlNode) bool { return n != nil && n.Name.Local == "" }

func parseXMLDOM(data []byte) (*xmlNode, error) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	// Keep raw (unresolved) namespace prefixes so the DOM can be serialized
	// back into XML accepted by the main MPD parser.
	dec.Strict = false
	var root *xmlNode
	var stack []*xmlNode
	for {
		tok, err := dec.RawToken()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("XML DOM parse: %w", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			n := &xmlNode{Name: t.Name, Attrs: append([]xml.Attr(nil), t.Attr...)}
			if len(stack) == 0 {
				if root != nil {
					return nil, fmt.Errorf("XML DOM parse: multiple root elements")
				}
				root = n
			} else {
				p := stack[len(stack)-1]
				p.Children = append(p.Children, n)
			}
			stack = append(stack, n)
		case xml.EndElement:
			if len(stack) == 0 {
				return nil, fmt.Errorf("XML DOM parse: unexpected closing element %s", t.Name.Local)
			}
			stack = stack[:len(stack)-1]
		case xml.CharData:
			if len(stack) == 0 {
				continue
			}
			s := string(t)
			if strings.TrimSpace(s) == "" {
				continue // formatting whitespace between elements
			}
			p := stack[len(stack)-1]
			if len(p.Children) > 0 && isTextNode(p.Children[len(p.Children)-1]) {
				p.Children[len(p.Children)-1].Text += s
			} else {
				p.Children = append(p.Children, &xmlNode{Text: s})
			}
		}
	}
	if root == nil {
		return nil, fmt.Errorf("XML DOM parse: empty document")
	}
	return root, nil
}

func escapeXMLAttr(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	out := b.String()
	out = strings.ReplaceAll(out, `"`, "&#34;")
	return out
}

func qname(name xml.Name) string {
	if name.Space != "" {
		return name.Space + ":" + name.Local
	}
	return name.Local
}

func (n *xmlNode) writeTo(b *strings.Builder) {
	if isTextNode(n) {
		var eb bytes.Buffer
		_ = xml.EscapeText(&eb, []byte(n.Text))
		b.WriteString(eb.String())
		return
	}
	b.WriteByte('<')
	b.WriteString(qname(n.Name))
	for _, a := range n.Attrs {
		b.WriteByte(' ')
		b.WriteString(qname(a.Name))
		b.WriteString(`="`)
		b.WriteString(escapeXMLAttr(a.Value))
		b.WriteByte('"')
	}
	if len(n.Children) == 0 {
		b.WriteString("/>")
		return
	}
	b.WriteByte('>')
	for _, c := range n.Children {
		c.writeTo(b)
	}
	b.WriteString("</")
	b.WriteString(qname(n.Name))
	b.WriteByte('>')
}

func (n *xmlNode) serialize() []byte {
	var b strings.Builder
	n.writeTo(&b)
	return []byte(b.String())
}

func (n *xmlNode) getAttr(local string) (string, bool) {
	for _, a := range n.Attrs {
		if a.Name.Local == local {
			return a.Value, true
		}
	}
	return "", false
}

func (n *xmlNode) setAttr(local, value string) {
	for i := range n.Attrs {
		if n.Attrs[i].Name.Local == local {
			n.Attrs[i].Value = value
			return
		}
	}
	n.Attrs = append(n.Attrs, xml.Attr{Name: xml.Name{Local: local}, Value: value})
}

func (n *xmlNode) delAttr(local string) {
	out := n.Attrs[:0]
	for _, a := range n.Attrs {
		if a.Name.Local != local {
			out = append(out, a)
		}
	}
	n.Attrs = out
}

func (n *xmlNode) attrMatch(stepName, want string) bool {
	prefix, local := splitQName(stepName)
	for _, a := range n.Attrs {
		if a.Name.Local != local {
			continue
		}
		if prefix != "" && a.Name.Space != prefix {
			continue
		}
		if a.Value == want {
			return true
		}
	}
	return false
}

func (n *xmlNode) deleteAttrName(name string) bool {
	prefix, local := splitQName(name)
	out := n.Attrs[:0]
	removed := false
	for _, a := range n.Attrs {
		if a.Name.Local == local && (prefix == "" || a.Name.Space == prefix) {
			removed = true
			continue
		}
		out = append(out, a)
	}
	n.Attrs = out
	return removed
}

func splitQName(s string) (prefix, local string) {
	if i := strings.IndexByte(s, ':'); i >= 0 {
		return s[:i], s[i+1:]
	}
	return "", s
}

type xpathPredKind int

const (
	predAttr xpathPredKind = iota
	predText
	predContains
	predStartsWith
	predLength
	predNormalize
	predPosition
	predLogic
	predNot
)

type xpathPred struct {
	kind    xpathPredKind
	name    string // attribute name for predAttr
	operand string // "@attr", "text()" or "." for value functions
	op      string // exists, =, !=, <, <=, >, >=, and, or
	value   string
	num     float64
	isNum   bool
	pos     int // position predicate: 0-based, -1 = last()
	left    *xpathPred
	right   *xpathPred
}

func unquoteXPathValue(v string) string {
	v = strings.TrimSpace(v)
	if len(v) >= 2 && ((v[0] == '\'' && v[len(v)-1] == '\'') || (v[0] == '"' && v[len(v)-1] == '"')) {
		return v[1 : len(v)-1]
	}
	return v
}

func isQuotedXPath(v string) bool {
	v = strings.TrimSpace(v)
	return len(v) >= 2 && ((v[0] == '\'' && v[len(v)-1] == '\'') || (v[0] == '"' && v[len(v)-1] == '"'))
}

// matchOuterParens reports whether s starts with '(' whose matching ')' is the
// final byte of the expression.
func matchOuterParens(s string) bool {
	s = strings.TrimSpace(s)
	if len(s) < 2 || s[0] != '(' {
		return false
	}
	depth := 0
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if c == quote {
				quote = 0
			}
			continue
		}
		switch c {
		case '\'', '"':
			quote = c
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return i == len(s)-1
			}
		}
	}
	return false
}

func splitTopLevelKeyword(s, kw string) (left, right string, ok bool) {
	depth := 0
	var quote byte
	n := len(s)
	kl := len(kw)
	for i := 0; i < n; i++ {
		c := s[i]
		if quote != 0 {
			if c == quote {
				quote = 0
			}
			continue
		}
		switch c {
		case '\'', '"':
			quote = c
			continue
		case '(':
			depth++
			continue
		case ')':
			if depth > 0 {
				depth--
			}
			continue
		}
		if depth != 0 || i+kl > n {
			continue
		}
		if !strings.EqualFold(s[i:i+kl], kw) {
			continue
		}
		if i > 0 && isGlossaryWordByte(s[i-1]) {
			continue
		}
		if i+kl < n && isGlossaryWordByte(s[i+kl]) {
			continue
		}
		// Require at least one boundary character; avoid matching inside words.
		return strings.TrimSpace(s[:i]), strings.TrimSpace(s[i+kl:]), true
	}
	return "", "", false
}

func isGlossaryWordByte(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || b == '_' || b == '-'
}

func splitTopLevelComparison(s string) (lhs, op, rhs string, ok bool) {
	depth := 0
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if c == quote {
				quote = 0
			}
			continue
		}
		switch c {
		case '\'', '"':
			quote = c
			continue
		case '(', '[':
			depth++
			continue
		case ')', ']':
			if depth > 0 {
				depth--
			}
			continue
		}
		if depth != 0 {
			continue
		}
		if i+1 < len(s) {
			two := s[i : i+2]
			if two == "!=" || two == "<=" || two == ">=" {
				return strings.TrimSpace(s[:i]), two, strings.TrimSpace(s[i+2:]), true
			}
		}
		if c == '=' || c == '<' || c == '>' {
			return strings.TrimSpace(s[:i]), string(c), strings.TrimSpace(s[i+1:]), true
		}
	}
	return "", "", "", false
}

func splitTopLevelComma(s string) []string {
	var out []string
	depth := 0
	var quote byte
	start := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if c == quote {
				quote = 0
			}
			continue
		}
		switch c {
		case '\'', '"':
			quote = c
		case '(', '[':
			depth++
		case ')', ']':
			if depth > 0 {
				depth--
			}
		case ',':
			if depth == 0 {
				out = append(out, strings.TrimSpace(s[start:i]))
				start = i + 1
			}
		}
	}
	out = append(out, strings.TrimSpace(s[start:]))
	return out
}

func parsePredOperand(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if s == "text()" || s == "." {
		return s, true
	}
	if strings.HasPrefix(s, "@") && len(s) > 1 {
		return s, true
	}
	return "", false
}

func parsePredFunctionCall(s string) (name, args string, ok bool) {
	s = strings.TrimSpace(s)
	open := strings.IndexByte(s, '(')
	if open <= 0 || !strings.HasSuffix(s, ")") {
		return "", "", false
	}
	// Ensure the closing ')' matches the opening '(' and consumes the string.
	depth := 0
	var quote byte
	for i := open; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if c == quote {
				quote = 0
			}
			continue
		}
		switch c {
		case '\'', '"':
			quote = c
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				if i != len(s)-1 {
					return "", "", false
				}
				return strings.TrimSpace(s[:open]), strings.TrimSpace(s[open+1 : i]), true
			}
		}
	}
	return "", "", false
}

func parseNumericLiteral(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	if isQuotedXPath(s) {
		return 0, false
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

func predHasPosition(p *xpathPred) bool {
	if p == nil {
		return false
	}
	if p.kind == predPosition {
		return true
	}
	return predHasPosition(p.left) || predHasPosition(p.right)
}

func parseXPathPredicate(pred, sel string) (xpathPred, error) {
	p := strings.TrimSpace(pred)
	if p == "" {
		return xpathPred{}, fmt.Errorf("empty predicate in selector %q", sel)
	}
	for matchOuterParens(p) {
		p = strings.TrimSpace(p[1 : len(p)-1])
	}
	if p == "last()" {
		return xpathPred{kind: predPosition, pos: -1}, nil
	}
	// Boolean operators at the top level (lowest precedence first).
	if l, r, ok := splitTopLevelKeyword(p, "or"); ok {
		lp, err := parseXPathPredicate(l, sel)
		if err != nil {
			return xpathPred{}, err
		}
		rp, err := parseXPathPredicate(r, sel)
		if err != nil {
			return xpathPred{}, err
		}
		if predHasPosition(&lp) || predHasPosition(&rp) {
			return xpathPred{}, fmt.Errorf("position() cannot be combined with boolean predicates in %q", sel)
		}
		return xpathPred{kind: predLogic, op: "or", left: &lp, right: &rp}, nil
	}
	if l, r, ok := splitTopLevelKeyword(p, "and"); ok {
		lp, err := parseXPathPredicate(l, sel)
		if err != nil {
			return xpathPred{}, err
		}
		rp, err := parseXPathPredicate(r, sel)
		if err != nil {
			return xpathPred{}, err
		}
		if predHasPosition(&lp) || predHasPosition(&rp) {
			return xpathPred{}, fmt.Errorf("position() cannot be combined with boolean predicates in %q", sel)
		}
		return xpathPred{kind: predLogic, op: "and", left: &lp, right: &rp}, nil
	}
	if name, args, ok := parsePredFunctionCall(p); ok && strings.EqualFold(name, "not") {
		sub, err := parseXPathPredicate(args, sel)
		if err != nil {
			return xpathPred{}, err
		}
		if predHasPosition(&sub) {
			return xpathPred{}, fmt.Errorf("position() cannot be used inside not() in %q", sel)
		}
		return xpathPred{kind: predNot, left: &sub}, nil
	}
	// Comparisons.
	if lhs, op, rhs, ok := splitTopLevelComparison(p); ok {
		lhs = strings.TrimSpace(lhs)
		rhs = strings.TrimSpace(rhs)
		if lhs == "position()" {
			if op != "=" {
				return xpathPred{}, fmt.Errorf("unsupported position() comparison in %q", sel)
			}
			n, err := strconv.Atoi(strings.TrimSpace(unquoteXPathValue(rhs)))
			if err != nil || n <= 0 {
				return xpathPred{}, fmt.Errorf("invalid position() predicate in %q", sel)
			}
			return xpathPred{kind: predPosition, pos: n - 1}, nil
		}
		// Function on the left side: string-length(...) / normalize-space(...).
		if fn, args, ok := parsePredFunctionCall(lhs); ok {
			switch strings.ToLower(fn) {
			case "string-length":
				operand, ok := parsePredOperand(args)
				if !ok {
					return xpathPred{}, fmt.Errorf("unsupported string-length argument in %q", sel)
				}
				num, ok := parseNumericLiteral(rhs)
				if !ok {
					return xpathPred{}, fmt.Errorf("string-length comparison needs numeric value in %q", sel)
				}
				return xpathPred{kind: predLength, operand: operand, op: op, num: num, isNum: true}, nil
			case "normalize-space":
				operand, ok := parsePredOperand(args)
				if !ok {
					return xpathPred{}, fmt.Errorf("unsupported normalize-space argument in %q", sel)
				}
				val := unquoteXPathValue(rhs)
				num, isNum := parseNumericLiteral(rhs)
				return xpathPred{kind: predNormalize, operand: operand, op: op, value: val, num: num, isNum: isNum}, nil
			case "contains", "starts-with":
				// contains(expr,'v')='true' style is not part of the profile.
				return xpathPred{}, fmt.Errorf("unsupported function comparison in %q", sel)
			}
		}
		if operand, ok := parsePredOperand(lhs); ok {
			rhsVal := unquoteXPathValue(rhs)
			num, isNum := parseNumericLiteral(rhs)
			if strings.HasPrefix(operand, "@") {
				return xpathPred{kind: predAttr, name: strings.TrimPrefix(operand, "@"), op: op, value: rhsVal, num: num, isNum: isNum}, nil
			}
			return xpathPred{kind: predText, op: op, value: rhsVal, num: num, isNum: isNum}, nil
		}
		return xpathPred{}, fmt.Errorf("unsupported comparison in predicate [%s] of %q", pred, sel)
	}
	// Function predicates without comparison.
	if fn, args, ok := parsePredFunctionCall(p); ok {
		switch strings.ToLower(fn) {
		case "contains", "starts-with":
			parts := splitTopLevelComma(args)
			if len(parts) != 2 {
				return xpathPred{}, fmt.Errorf("invalid %s predicate in %q", fn, sel)
			}
			operand, ok := parsePredOperand(parts[0])
			if !ok {
				return xpathPred{}, fmt.Errorf("unsupported %s argument in %q", fn, sel)
			}
			val := unquoteXPathValue(parts[1])
			kind := predContains
			if strings.EqualFold(fn, "starts-with") {
				kind = predStartsWith
			}
			return xpathPred{kind: kind, operand: operand, value: val}, nil
		case "string-length":
			operand, ok := parsePredOperand(args)
			if !ok {
				return xpathPred{}, fmt.Errorf("unsupported string-length argument in %q", sel)
			}
			return xpathPred{kind: predLength, operand: operand, op: ">", num: 0, isNum: true}, nil
		case "normalize-space":
			operand, ok := parsePredOperand(args)
			if !ok {
				return xpathPred{}, fmt.Errorf("unsupported normalize-space argument in %q", sel)
			}
			return xpathPred{kind: predNormalize, operand: operand, op: "exists"}, nil
		case "position":
			return xpathPred{}, fmt.Errorf("position() requires a comparison in %q", sel)
		}
	}
	// Existence tests: @attr, text(), .
	if operand, ok := parsePredOperand(p); ok {
		if strings.HasPrefix(operand, "@") {
			return xpathPred{kind: predAttr, name: strings.TrimPrefix(operand, "@"), op: "exists"}, nil
		}
		return xpathPred{kind: predText, op: "exists"}, nil
	}
	if n, err := strconv.Atoi(p); err == nil {
		if n <= 0 {
			return xpathPred{}, fmt.Errorf("invalid positional predicate in %q", sel)
		}
		return xpathPred{kind: predPosition, pos: n - 1}, nil
	}
	return xpathPred{}, fmt.Errorf("unsupported predicate [%s] in selector %q", pred, sel)
}

type xpathStep struct {
	name  string
	desc  bool   // legacy // flag
	axis  string // child, descendant, descendant-or-self, self, parent, ancestor, ancestor-or-self
	preds []xpathPred
}

func (st xpathStep) effectiveAxis() string {
	if st.axis != "" {
		return st.axis
	}
	if st.desc {
		return "descendant"
	}
	return "child"
}

var xpathAxes = map[string]bool{
	"child": true, "descendant": true, "descendant-or-self": true,
	"self": true, "parent": true, "ancestor": true, "ancestor-or-self": true,
}

func parsePatchSelector(sel string) (steps []xpathStep, tail, tailName string, err error) {
	s := strings.TrimSpace(sel)
	if !strings.HasPrefix(s, "/") {
		return nil, "", "", fmt.Errorf("unsupported selector %q: must be absolute", sel)
	}
	var comps []string
	var descs []bool
	pos := 0
	for pos < len(s) {
		if s[pos] != '/' {
			return nil, "", "", fmt.Errorf("invalid selector %q", sel)
		}
		desc := false
		if pos+1 < len(s) && s[pos+1] == '/' {
			desc, pos = true, pos+2
		} else {
			pos++
		}
		if pos >= len(s) {
			return nil, "", "", fmt.Errorf("trailing slash in selector %q", sel)
		}
		start := pos
		depth := 0
		var quote byte
		for pos < len(s) {
			c := s[pos]
			if quote != 0 {
				if c == quote {
					quote = 0
				}
				pos++
				continue
			}
			if c == '\'' || c == '"' {
				quote = c
				pos++
				continue
			}
			if c == '[' {
				depth++
				pos++
				continue
			}
			if c == ']' {
				if depth > 0 {
					depth--
				}
				pos++
				continue
			}
			if c == '/' && depth == 0 {
				break
			}
			pos++
		}
		comp := strings.TrimSpace(s[start:pos])
		if comp == "" {
			return nil, "", "", fmt.Errorf("empty step in selector %q", sel)
		}
		comps = append(comps, comp)
		descs = append(descs, desc)
	}
	if len(comps) == 0 {
		return nil, "", "", fmt.Errorf("empty selector")
	}
	tail = "element"
	last := comps[len(comps)-1]
	if strings.HasPrefix(last, "@") && !strings.Contains(last, "[") {
		tail, tailName = "attr", strings.TrimPrefix(last, "@")
		comps = comps[:len(comps)-1]
	} else if last == "text()" {
		tail = "text"
		comps = comps[:len(comps)-1]
	}
	for i, comp := range comps {
		st := xpathStep{desc: descs[i]}
		// Parse element/test name (possibly axis::test or .. / .) up to the first predicate.
		nameEnd := len(comp)
		if j := strings.IndexByte(comp, '['); j >= 0 {
			nameEnd = j
		}
		namePart := strings.TrimSpace(comp[:nameEnd])
		if namePart == "" {
			return nil, "", "", fmt.Errorf("missing element name in selector %q", sel)
		}
		if namePart == ".." {
			st.axis = "parent"
			st.name = "*"
		} else if namePart == "." {
			st.axis = "self"
			st.name = "*"
		} else if idx := strings.Index(namePart, "::"); idx >= 0 {
			ax := strings.ToLower(strings.TrimSpace(namePart[:idx]))
			if !xpathAxes[ax] {
				return nil, "", "", fmt.Errorf("unsupported XPath axis %q in selector %q", ax, sel)
			}
			nm := strings.TrimSpace(namePart[idx+2:])
			if nm == "node()" {
				nm = "*"
			}
			if nm == "" {
				return nil, "", "", fmt.Errorf("missing node test after %s:: in selector %q", ax, sel)
			}
			st.axis = ax
			st.name = nm
		} else {
			if strings.HasSuffix(namePart, "()") && namePart != "node()" && namePart != "text()" {
				return nil, "", "", fmt.Errorf("unsupported node test %q in selector %q", namePart, sel)
			}
			if namePart == "node()" {
				namePart = "*"
			} else if namePart == "text()" {
				return nil, "", "", fmt.Errorf("text() is only supported as a final target in selector %q", sel)
			}
			st.name = namePart
			if descs[i] {
				st.axis = "descendant"
			} else {
				st.axis = "child"
			}
		}
		rest := comp[nameEnd:]
		for len(rest) > 0 {
			rest = strings.TrimSpace(rest)
			if rest == "" {
				break
			}
			if rest[0] != '[' {
				return nil, "", "", fmt.Errorf("unexpected token in selector %q", sel)
			}
			depth := 0
			var quote byte
			end := -1
			for j := 0; j < len(rest); j++ {
				c := rest[j]
				if quote != 0 {
					if c == quote {
						quote = 0
					}
					continue
				}
				if c == '\'' || c == '"' {
					quote = c
					continue
				}
				if c == '[' {
					depth++
				} else if c == ']' {
					depth--
					if depth == 0 {
						end = j
						break
					}
				}
			}
			if end < 0 {
				return nil, "", "", fmt.Errorf("unclosed predicate in selector %q", sel)
			}
			pred, perr := parseXPathPredicate(rest[1:end], sel)
			if perr != nil {
				return nil, "", "", perr
			}
			st.preds = append(st.preds, pred)
			rest = rest[end+1:]
		}
		steps = append(steps, st)
	}
	if len(steps) == 0 {
		if tail == "element" {
			return nil, "", "", fmt.Errorf("empty selector")
		}
	}
	return steps, tail, tailName, nil
}

type nodeLoc struct {
	node   *xmlNode
	parent *xmlNode
	index  int // index in parent.Children (or -1 for root)
	up     *nodeLoc
}

func childIndex(parent *xmlNode, child *xmlNode) int {
	if parent == nil {
		return -1
	}
	for i, c := range parent.Children {
		if c == child {
			return i
		}
	}
	return -1
}

func elementNameMatches(n *xmlNode, want string) bool {
	if isTextNode(n) {
		return false
	}
	if want == "*" {
		return true
	}
	prefix, local := splitQName(want)
	if local != "*" && n.Name.Local != local {
		return false
	}
	if prefix != "" && prefix != "*" && n.Name.Space != prefix {
		return false
	}
	return true
}

func nodeText(n *xmlNode) string {
	if isTextNode(n) {
		return n.Text
	}
	var b strings.Builder
	for _, c := range n.Children {
		if isTextNode(c) {
			b.WriteString(c.Text)
		}
	}
	return b.String()
}

func nodeStringValue(n *xmlNode) string {
	if isTextNode(n) {
		return n.Text
	}
	var b strings.Builder
	var walk func(*xmlNode)
	walk = func(x *xmlNode) {
		for _, c := range x.Children {
			if isTextNode(c) {
				b.WriteString(c.Text)
			} else {
				walk(c)
			}
		}
	}
	walk(n)
	return b.String()
}

func attrMatchName(a xml.Attr, want string) bool {
	if want == "*" {
		return true
	}
	prefix, local := splitQName(want)
	if local != "*" && a.Name.Local != local {
		return false
	}
	return prefix == "" || prefix == "*" || a.Name.Space == prefix
}

func (n *xmlNode) attrValue(name string) (string, bool) {
	for _, a := range n.Attrs {
		if attrMatchName(a, name) {
			return a.Value, true
		}
	}
	return "", false
}

func attrPredMatches(n *xmlNode, pr xpathPred) bool {
	if pr.name == "*" {
		if pr.op == "exists" || pr.op == "" {
			return len(n.Attrs) > 0
		}
		for _, a := range n.Attrs {
			if compareXPathValues(a.Value, pr) {
				return true
			}
		}
		return false
	}
	val, ok := n.attrValue(pr.name)
	if !ok {
		return false
	}
	return compareXPathValues(val, pr)
}

func xpathCompareString(op, lhs, rhs string) bool {
	switch op {
	case "", "exists":
		return true
	case "=":
		return lhs == rhs
	case "!=":
		return lhs != rhs
	case "<":
		return lhs < rhs
	case "<=":
		return lhs <= rhs
	case ">":
		return lhs > rhs
	case ">=":
		return lhs >= rhs
	}
	return false
}

func xpathCompareNumber(op string, lhs, rhs float64) bool {
	switch op {
	case "", "exists":
		return true
	case "=":
		return lhs == rhs
	case "!=":
		return lhs != rhs
	case "<":
		return lhs < rhs
	case "<=":
		return lhs <= rhs
	case ">":
		return lhs > rhs
	case ">=":
		return lhs >= rhs
	}
	return false
}

func compareXPathValues(val string, pr xpathPred) bool {
	if pr.isNum {
		f, err := strconv.ParseFloat(strings.TrimSpace(val), 64)
		if err != nil {
			return false
		}
		return xpathCompareNumber(pr.op, f, pr.num)
	}
	return xpathCompareString(pr.op, val, pr.value)
}

func xpathOperandValue(n *xmlNode, operand string) (string, bool) {
	operand = strings.TrimSpace(operand)
	if strings.HasPrefix(operand, "@") {
		return n.attrValue(strings.TrimPrefix(operand, "@"))
	}
	return nodeStringValue(n), true
}

func hasDirectText(n *xmlNode) bool {
	for _, c := range n.Children {
		if isTextNode(c) && strings.TrimSpace(c.Text) != "" {
			return true
		}
	}
	return false
}

func evalPredicateNode(n *xmlNode, pr xpathPred) bool {
	switch pr.kind {
	case predLogic:
		if pr.op == "and" {
			return evalPredicateNode(n, *pr.left) && evalPredicateNode(n, *pr.right)
		}
		return evalPredicateNode(n, *pr.left) || evalPredicateNode(n, *pr.right)
	case predNot:
		return !evalPredicateNode(n, *pr.left)
	case predAttr:
		return attrPredMatches(n, pr)
	case predText:
		val := nodeStringValue(n)
		if pr.op == "" || pr.op == "exists" {
			return hasDirectText(n) || val != ""
		}
		return compareXPathValues(val, pr)
	case predContains, predStartsWith:
		val, ok := xpathOperandValue(n, pr.operand)
		if !ok {
			return false
		}
		if pr.kind == predContains {
			return strings.Contains(val, pr.value)
		}
		return strings.HasPrefix(val, pr.value)
	case predLength:
		val, ok := xpathOperandValue(n, pr.operand)
		if !ok {
			return false
		}
		l := float64(len([]rune(val)))
		return xpathCompareNumber(pr.op, l, pr.num)
	case predNormalize:
		val, ok := xpathOperandValue(n, pr.operand)
		if !ok {
			return false
		}
		norm := strings.Join(strings.Fields(val), " ")
		if pr.op == "" || pr.op == "exists" {
			return norm != ""
		}
		if pr.isNum {
			f, err := strconv.ParseFloat(norm, 64)
			if err != nil {
				return false
			}
			return xpathCompareNumber(pr.op, f, pr.num)
		}
		return xpathCompareString(pr.op, norm, pr.value)
	case predPosition:
		return pr.pos == 0
	}
	return false
}

func collectMatchingDescendantLocs(parent *xmlNode, parentLoc *nodeLoc, want string, out *[]*nodeLoc) {
	for i, c := range parent.Children {
		if isTextNode(c) {
			continue
		}
		loc := &nodeLoc{node: c, parent: parent, index: i, up: parentLoc}
		if elementNameMatches(c, want) {
			*out = append(*out, loc)
		}
		collectMatchingDescendantLocs(c, loc, want, out)
	}
}

func appendUniqueLocs(dst []*nodeLoc, seen map[*xmlNode]bool, locs ...*nodeLoc) []*nodeLoc {
	for _, l := range locs {
		if l == nil || l.node == nil || seen[l.node] {
			continue
		}
		seen[l.node] = true
		dst = append(dst, l)
	}
	return dst
}

func collectAxisStepLocs(cur *nodeLoc, st xpathStep) []*nodeLoc {
	if cur == nil || cur.node == nil {
		return nil
	}
	axis := st.effectiveAxis()
	var out []*nodeLoc
	seen := map[*xmlNode]bool{}
	switch axis {
	case "child":
		for i, c := range cur.node.Children {
			if !isTextNode(c) && elementNameMatches(c, st.name) {
				out = appendUniqueLocs(out, seen, &nodeLoc{node: c, parent: cur.node, index: i, up: cur})
			}
		}
	case "descendant":
		collectMatchingDescendantLocs(cur.node, cur, st.name, &out)
	case "descendant-or-self":
		if elementNameMatches(cur.node, st.name) {
			out = appendUniqueLocs(out, seen, cur)
		}
		collectMatchingDescendantLocs(cur.node, cur, st.name, &out)
	case "self":
		if elementNameMatches(cur.node, st.name) {
			out = appendUniqueLocs(out, seen, cur)
		}
	case "parent":
		if cur.up != nil && (st.name == "*" || elementNameMatches(cur.up.node, st.name)) {
			out = appendUniqueLocs(out, seen, cur.up)
		}
	case "ancestor", "ancestor-or-self":
		if axis == "ancestor-or-self" && elementNameMatches(cur.node, st.name) {
			out = appendUniqueLocs(out, seen, cur)
		}
		for p := cur.up; p != nil; p = p.up {
			if st.name == "*" || elementNameMatches(p.node, st.name) {
				out = appendUniqueLocs(out, seen, p)
			}
		}
	}
	return out
}

func filterNodeLocsPredicates(locs []*nodeLoc, preds []xpathPred) []*nodeLoc {
	if len(preds) == 0 || len(locs) == 0 {
		return locs
	}
	out := locs
	for _, pr := range preds {
		if len(out) == 0 {
			return nil
		}
		if pr.kind == predPosition {
			idx := pr.posFor(len(out))
			if idx < 0 || idx >= len(out) {
				return nil
			}
			out = []*nodeLoc{out[idx]}
			continue
		}
		next := make([]*nodeLoc, 0, len(out))
		for _, l := range out {
			if evalPredicateNode(l.node, pr) {
				next = append(next, l)
			}
		}
		out = next
	}
	return out
}

func resolvePatchNodes(root *xmlNode, steps []xpathStep) []*nodeLoc {
	if root == nil || len(steps) == 0 {
		return nil
	}
	var current []*nodeLoc
	first := steps[0]
	rootLoc := &nodeLoc{node: root, parent: nil, index: -1}
	switch first.effectiveAxis() {
	case "descendant", "descendant-or-self":
		var out []*nodeLoc
		if elementNameMatches(root, first.name) {
			out = append(out, rootLoc)
		}
		collectMatchingDescendantLocs(root, rootLoc, first.name, &out)
		current = out
	case "self":
		if elementNameMatches(root, first.name) {
			current = []*nodeLoc{rootLoc}
		}
	case "child":
		if !elementNameMatches(root, first.name) {
			return nil
		}
		current = []*nodeLoc{rootLoc}
	default:
		return nil
	}
	seen := map[*xmlNode]bool{}
	var dedup []*nodeLoc
	for _, l := range current {
		dedup = appendUniqueLocs(dedup, seen, l)
	}
	current = filterNodeLocsPredicates(dedup, first.preds)
	for _, st := range steps[1:] {
		var next []*nodeLoc
		seen := map[*xmlNode]bool{}
		for _, cur := range current {
			locs := collectAxisStepLocs(cur, st)
			locs = filterNodeLocsPredicates(locs, st.preds)
			next = appendUniqueLocs(next, seen, locs...)
		}
		current = next
	}
	return current
}

func (pr xpathPred) posFor(n int) int {
	if pr.pos == -1 {
		return n - 1
	}
	return pr.pos
}

type parsedPatchOp struct {
	action  string
	sel     string
	pos     string
	typ     string
	text    string
	payload []*xmlNode
}

func patchPayloadNodes(op *xmlNode) ([]*xmlNode, string) {
	var elems []*xmlNode
	var txt strings.Builder
	for _, c := range op.Children {
		if isTextNode(c) {
			txt.WriteString(c.Text)
			continue
		}
		elems = append(elems, cloneXMLNode(c))
	}
	return elems, txt.String()
}

func cloneXMLNode(n *xmlNode) *xmlNode {
	if n == nil {
		return nil
	}
	cp := &xmlNode{Name: n.Name, Attrs: append([]xml.Attr(nil), n.Attrs...), Text: n.Text}
	for _, c := range n.Children {
		cp.Children = append(cp.Children, cloneXMLNode(c))
	}
	return cp
}

func insertAt(parent *xmlNode, idx int, nodes []*xmlNode) {
	if parent == nil || len(nodes) == 0 {
		return
	}
	if idx < 0 {
		idx = 0
	}
	if idx > len(parent.Children) {
		idx = len(parent.Children)
	}
	tail := append([]*xmlNode(nil), parent.Children[idx:]...)
	parent.Children = append(parent.Children[:idx], nodes...)
	parent.Children = append(parent.Children, tail...)
}

func cloneNodes(nodes []*xmlNode) []*xmlNode {
	out := make([]*xmlNode, len(nodes))
	for i, n := range nodes {
		out[i] = cloneXMLNode(n)
	}
	return out
}

func splitTopLevelUnion(sel string) []string {
	var parts []string
	depth := 0
	var quote byte
	start := 0
	for i := 0; i < len(sel); i++ {
		c := sel[i]
		if quote != 0 {
			if c == quote {
				quote = 0
			}
			continue
		}
		switch c {
		case '\'', '"':
			quote = c
		case '(', '[':
			depth++
		case ')', ']':
			if depth > 0 {
				depth--
			}
		case '|':
			if depth == 0 {
				parts = append(parts, strings.TrimSpace(sel[start:i]))
				start = i + 1
			}
		}
	}
	parts = append(parts, strings.TrimSpace(sel[start:]))
	return parts
}

func resolvePatchSelector(root *xmlNode, sel string) ([]*nodeLoc, string, string, error) {
	parts := splitTopLevelUnion(sel)
	if len(parts) == 0 {
		return nil, "", "", fmt.Errorf("empty selector")
	}
	var matches []*nodeLoc
	var tail, tailName string
	seen := map[*xmlNode]bool{}
	for i, part := range parts {
		if part == "" {
			return nil, "", "", fmt.Errorf("empty selector union member in %q", sel)
		}
		steps, t, tn, err := parsePatchSelector(part)
		if err != nil {
			return nil, "", "", err
		}
		if i == 0 {
			tail, tailName = t, tn
		} else if t != tail || tn != tailName {
			return nil, "", "", fmt.Errorf("selector union targets differ (/%s vs /%s) in %q", tailName, tn, sel)
		}
		locs := resolvePatchNodes(root, steps)
		for _, l := range locs {
			if l == nil || l.node == nil || seen[l.node] {
				continue
			}
			seen[l.node] = true
			matches = append(matches, l)
		}
	}
	return matches, tail, tailName, nil
}

func applyPatchOp(root *xmlNode, op *parsedPatchOp) bool {
	matches, tail, tailName, err := resolvePatchSelector(root, op.sel)
	if err != nil || len(matches) == 0 {
		return false
	}
	// Add/replace attribute via explicit type="@name".
	if op.action == "add" && strings.HasPrefix(op.typ, "@") {
		name := strings.TrimPrefix(op.typ, "@")
		for _, loc := range matches {
			loc.node.setAttr(name, strings.TrimSpace(op.text))
		}
		return true
	}
	if tail == "attr" {
		changed := false
		for _, loc := range matches {
			switch op.action {
			case "add", "replace":
				loc.node.setAttr(tailName, strings.TrimSpace(op.text))
				changed = true
			case "remove":
				if tailName == "*" {
					if len(loc.node.Attrs) > 0 {
						loc.node.Attrs = nil
						changed = true
					}
				} else if loc.node.deleteAttrName(tailName) {
					changed = true
				}
			}
		}
		return changed
	}
	if tail == "text" {
		changed := false
		for _, loc := range matches {
			switch op.action {
			case "add", "replace":
				loc.node.Children = []*xmlNode{{Text: op.text}}
				changed = true
			case "remove":
				if len(loc.node.Children) > 0 {
					loc.node.Children = nil
					changed = true
				}
			}
		}
		return changed
	}
	switch op.action {
	case "remove":
		// Group by parent and delete from highest index to lowest.
		byParent := map[*xmlNode][]int{}
		for _, loc := range matches {
			if loc.parent != nil && loc.index >= 0 {
				byParent[loc.parent] = append(byParent[loc.parent], loc.index)
			}
		}
		changed := false
		for parent, indices := range byParent {
			sort.Sort(sort.Reverse(sort.IntSlice(indices)))
			last := -1
			for _, idx := range indices {
				if idx == last || idx < 0 || idx >= len(parent.Children) {
					continue
				}
				parent.Children = append(parent.Children[:idx], parent.Children[idx+1:]...)
				last = idx
				changed = true
			}
		}
		return changed
	case "replace":
		payload, _ := patchPayloadNodes(&xmlNode{Children: op.payload})
		if len(payload) == 0 {
			if strings.TrimSpace(op.text) == "" {
				return false
			}
			payload = []*xmlNode{{Text: strings.TrimSpace(op.text)}}
		}
		// Process in reverse document order within each parent so indices remain valid.
		byParent := map[*xmlNode][]int{}
		for _, loc := range matches {
			if loc.parent != nil && loc.index >= 0 {
				byParent[loc.parent] = append(byParent[loc.parent], loc.index)
			}
		}
		changed := false
		for parent, indices := range byParent {
			sort.Sort(sort.Reverse(sort.IntSlice(indices)))
			for _, idx := range indices {
				if idx < 0 || idx >= len(parent.Children) {
					continue
				}
				repl := cloneNodes(payload)
				tailChildren := append([]*xmlNode(nil), parent.Children[idx+1:]...)
				parent.Children = append(parent.Children[:idx], repl...)
				parent.Children = append(parent.Children, tailChildren...)
				changed = true
			}
		}
		return changed
	case "add":
		payload, _ := patchPayloadNodes(&xmlNode{Children: op.payload})
		if len(payload) == 0 {
			return false
		}
		switch op.pos {
		case "before", "after":
			byParent := map[*xmlNode][]int{}
			for _, loc := range matches {
				if loc.parent != nil && loc.index >= 0 {
					byParent[loc.parent] = append(byParent[loc.parent], loc.index)
				}
			}
			changed := false
			for parent, indices := range byParent {
				sort.Sort(sort.Reverse(sort.IntSlice(indices)))
				for _, idx := range indices {
					insert := idx
					if op.pos == "after" {
						insert = idx + 1
					}
					insertAt(parent, insert, cloneNodes(payload))
					changed = true
				}
			}
			return changed
		default:
			changed := false
			for _, loc := range matches {
				if op.pos == "prepend" {
					insertAt(loc.node, 0, cloneNodes(payload))
				} else {
					loc.node.Children = append(loc.node.Children, cloneNodes(payload)...)
				}
				changed = true
			}
			return changed
		}
	}
	return false
}

// ApplyMPDPatch validates and applies a DASH MPD Patch XML document to the
// current parsed MPD, returning the patched MPD XML and the number of applied
// operations. Compatibility follows DASH-IF / ISO 23009-1 patch validation:
// matching MPD@id and publishTime, originalPublishTime == current publishTime,
// and a newer patch publishTime.
func ApplyMPDPatch(current *MPD, patchXML []byte) ([]byte, int, error) {
	if current == nil || strings.TrimSpace(current.Raw) == "" {
		return nil, 0, fmt.Errorf("no current MPD document to patch")
	}
	patchRoot, err := parseXMLDOM(patchXML)
	if err != nil {
		return nil, 0, err
	}
	if !strings.EqualFold(patchRoot.Name.Local, "Patch") {
		return nil, 0, fmt.Errorf("patch document root is %q, want Patch", patchRoot.Name.Local)
	}
	patchMPDID, _ := patchRoot.getAttr("mpdId")
	origPubStr, _ := patchRoot.getAttr("originalPublishTime")
	pubStr, _ := patchRoot.getAttr("publishTime")
	if current.ID == "" || patchMPDID == "" || current.ID != patchMPDID {
		return nil, 0, fmt.Errorf("patch MPD id mismatch (current=%q patch=%q)", current.ID, patchMPDID)
	}
	if !current.HasPublish {
		return nil, 0, fmt.Errorf("current MPD has no publishTime")
	}
	origPub, ok1 := parseTime(origPubStr)
	pubTime, ok2 := parseTime(pubStr)
	if !ok1 || !ok2 {
		return nil, 0, fmt.Errorf("patch publishTime fields invalid")
	}
	if !current.PublishTime.Equal(origPub) {
		return nil, 0, fmt.Errorf("patch originalPublishTime %s does not match MPD publishTime %s", origPubStr, current.PublishTime.Format(time.RFC3339))
	}
	if !pubTime.After(current.PublishTime) {
		return nil, 0, fmt.Errorf("patch publishTime %s is not newer than MPD publishTime %s", pubStr, current.PublishTime.Format(time.RFC3339))
	}
	mpdRoot, err := parseXMLDOM([]byte(current.Raw))
	if err != nil {
		return nil, 0, fmt.Errorf("current MPD XML: %w", err)
	}
	if !strings.EqualFold(mpdRoot.Name.Local, "MPD") {
		return nil, 0, fmt.Errorf("current document root is %q, want MPD", mpdRoot.Name.Local)
	}
	applied := 0
	for _, child := range patchRoot.Children {
		if isTextNode(child) {
			continue
		}
		action := strings.ToLower(child.Name.Local)
		if action != "add" && action != "replace" && action != "remove" {
			continue // ignore unknown patch actions like dash.js
		}
		sel, _ := child.getAttr("sel")
		pos, _ := child.getAttr("pos")
		typ, _ := child.getAttr("type")
		payload, text := patchPayloadNodes(child)
		op := &parsedPatchOp{action: action, sel: sel, pos: pos, typ: typ, text: text, payload: payload}
		if applyPatchOp(mpdRoot, op) {
			applied++
		}
	}
	if applied == 0 {
		return nil, 0, fmt.Errorf("patch applied no operations")
	}
	out := append([]byte(xml.Header), mpdRoot.serialize()...)
	return out, applied, nil
}
