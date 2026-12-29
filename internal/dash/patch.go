package dash

// MPD Patch XML profile implemented here (DASH-IF / ISO 23009-1 patching):
//   - Absolute paths rooted at /MPD, '/', '//' descendant axis and '*' wildcard
//     (including prefix wildcards such as 'xlink:*').
//   - Per-step predicates: positional [N] / [last()] / [position()=N],
//     attribute existence [@a] / [@*], equality and inequality
//     [@a='v'] / [@a!='v'], text() comparisons, contains(@a,'v'),
//     starts-with(@a,'v'), contains(text(),'v').
//   - Targets: element, attribute (@attr or @*) and text().
//   - Operations: add (child prepend/append, sibling before/after,
//     type="@attr"), replace and remove, applied to every selected node.
//   - Compatibility validation: mpdId, originalPublishTime == MPD publishTime
//     and patch publishTime > MPD publishTime.
// Any unsupported selector fails closed (the operation is skipped); the
// engine then falls back to a full MPD fetch when a patch cannot be applied.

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
	predAttrContains
	predAttrPrefix
	predText
	predTextContains
	predPosition
)

type xpathPred struct {
	kind  xpathPredKind
	name  string
	op    string // "=" or "!="
	value string
	pos   int // 0-based; -1 = last()
}

type xpathStep struct {
	name  string
	desc  bool // // descendant axis
	preds []xpathPred
}

func unquoteXPathValue(v string) string {
	v = strings.TrimSpace(v)
	if len(v) >= 2 && ((v[0] == '\'' && v[len(v)-1] == '\'') || (v[0] == '"' && v[len(v)-1] == '"')) {
		return v[1 : len(v)-1]
	}
	return v
}

func parseXPathPredicate(pred, sel string) (xpathPred, error) {
	p := strings.TrimSpace(pred)
	if p == "" {
		return xpathPred{}, fmt.Errorf("empty predicate in selector %q", sel)
	}
	if p == "last()" {
		return xpathPred{kind: predPosition, pos: -1}, nil
	}
	if strings.HasPrefix(p, "position()") {
		rhs := strings.TrimSpace(strings.TrimPrefix(p, "position()"))
		rhs = strings.TrimPrefix(rhs, "=")
		n, err := strconv.Atoi(strings.TrimSpace(rhs))
		if err != nil || n <= 0 {
			return xpathPred{}, fmt.Errorf("invalid position() predicate in %q", sel)
		}
		return xpathPred{kind: predPosition, pos: n - 1}, nil
	}
	if n, err := strconv.Atoi(p); err == nil {
		if n <= 0 {
			return xpathPred{}, fmt.Errorf("invalid positional predicate in %q", sel)
		}
		return xpathPred{kind: predPosition, pos: n - 1}, nil
	}
	for _, fn := range []struct {
		name string
		kind xpathPredKind
	}{{"contains(", predAttrContains}, {"starts-with(", predAttrPrefix}} {
		if strings.HasPrefix(p, fn.name) && strings.HasSuffix(p, ")") {
			inner := strings.TrimSpace(p[len(fn.name) : len(p)-1])
			comma := strings.IndexByte(inner, ',')
			if comma < 0 {
				return xpathPred{}, fmt.Errorf("invalid %s predicate in %q", fn.name, sel)
			}
			arg := strings.TrimSpace(inner[:comma])
			val := unquoteXPathValue(inner[comma+1:])
			switch {
			case strings.HasPrefix(arg, "@"):
				return xpathPred{kind: fn.kind, name: strings.TrimPrefix(arg, "@"), value: val}, nil
			case arg == "text()":
				return xpathPred{kind: predTextContains, value: val}, nil
			default:
				return xpathPred{}, fmt.Errorf("unsupported %s argument in %q", fn.name, sel)
			}
		}
	}
	if strings.HasPrefix(p, "@") {
		rest := strings.TrimPrefix(p, "@")
		idx := -1
		op := ""
		if i := strings.Index(rest, "!="); i >= 0 {
			idx, op = i, "!="
		} else if i := strings.IndexByte(rest, '='); i >= 0 {
			idx, op = i, "="
		}
		if idx < 0 {
			return xpathPred{kind: predAttr, name: strings.TrimSpace(rest), op: "exists"}, nil
		}
		name := strings.TrimSpace(rest[:idx])
		if name == "" {
			return xpathPred{}, fmt.Errorf("empty attribute name in %q", sel)
		}
		return xpathPred{kind: predAttr, name: name, op: op, value: unquoteXPathValue(rest[idx+len(op):])}, nil
	}
	if strings.HasPrefix(p, "text()") {
		rest := strings.TrimSpace(strings.TrimPrefix(p, "text()"))
		if rest == "" {
			return xpathPred{kind: predText, op: "exists"}, nil
		}
		for _, op := range []string{"!=", "="} {
			if strings.HasPrefix(rest, op) {
				return xpathPred{kind: predText, op: op, value: unquoteXPathValue(strings.TrimPrefix(rest, op))}, nil
			}
		}
		return xpathPred{}, fmt.Errorf("invalid text() predicate in %q", sel)
	}
	return xpathPred{}, fmt.Errorf("unsupported predicate [%s] in selector %q", pred, sel)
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
		// Parse element/test name up to the first predicate.
		nameEnd := len(comp)
		if j := strings.IndexByte(comp, '['); j >= 0 {
			nameEnd = j
		}
		st.name = strings.TrimSpace(comp[:nameEnd])
		if st.name == "" {
			return nil, "", "", fmt.Errorf("missing element name in selector %q", sel)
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
		matched := false
		for _, a := range n.Attrs {
			ok := a.Value == pr.value
			if pr.op == "!=" {
				ok = a.Value != pr.value
			}
			if ok {
				matched = true
				break
			}
		}
		return matched
	}
	val, ok := n.attrValue(pr.name)
	switch pr.op {
	case "", "exists":
		return ok
	case "!=":
		return ok && val != pr.value
	default:
		return ok && val == pr.value
	}
}

func applyStepPredicates(list []*xmlNode, preds []xpathPred) []*xmlNode {
	for _, pr := range preds {
		if len(list) == 0 {
			return nil
		}
		switch pr.kind {
		case predPosition:
			if pr.pos == -1 {
				list = list[len(list)-1:]
			} else if pr.pos >= 0 && pr.pos < len(list) {
				list = list[pr.pos : pr.pos+1]
			} else {
				list = nil
			}
		case predAttr:
			out := list[:0:0]
			for _, n := range list {
				if attrPredMatches(n, pr) {
					out = append(out, n)
				}
			}
			list = out
		case predAttrContains:
			out := list[:0:0]
			for _, n := range list {
				if v, ok := n.attrValue(pr.name); ok && strings.Contains(v, pr.value) {
					out = append(out, n)
				}
			}
			list = out
		case predAttrPrefix:
			out := list[:0:0]
			for _, n := range list {
				if v, ok := n.attrValue(pr.name); ok && strings.HasPrefix(v, pr.value) {
					out = append(out, n)
				}
			}
			list = out
		case predText:
			out := list[:0:0]
			for _, n := range list {
				val := nodeStringValue(n)
				ok := true
				switch pr.op {
				case "", "exists":
					ok = len(nodeText(n)) > 0 || len(val) > 0
				case "!=":
					ok = val != pr.value
				default:
					ok = val == pr.value
				}
				if ok {
					out = append(out, n)
				}
			}
			list = out
		case predTextContains:
			out := list[:0:0]
			for _, n := range list {
				if strings.Contains(nodeStringValue(n), pr.value) {
					out = append(out, n)
				}
			}
			list = out
		}
	}
	return list
}

func collectMatchingDescendantLocs(parent *xmlNode, want string, out *[]*nodeLoc) {
	for i, c := range parent.Children {
		if isTextNode(c) {
			continue
		}
		if elementNameMatches(c, want) {
			*out = append(*out, &nodeLoc{node: c, parent: parent, index: i})
		}
		collectMatchingDescendantLocs(c, want, out)
	}
}

func resolvePatchNodes(root *xmlNode, steps []xpathStep) []*nodeLoc {
	if root == nil || len(steps) == 0 {
		return nil
	}
	var current []*nodeLoc
	first := steps[0]
	if first.desc {
		// Descendant-or-self style from the document root.
		if elementNameMatches(root, first.name) {
			current = append(current, &nodeLoc{node: root, parent: nil, index: -1})
		}
		collectMatchingDescendantLocs(root, first.name, &current)
	} else {
		if !elementNameMatches(root, first.name) {
			return nil
		}
		current = []*nodeLoc{{node: root, parent: nil, index: -1}}
	}
	current = filterNodeLocsPredicates(current, first.preds)
	for _, st := range steps[1:] {
		var next []*nodeLoc
		for _, cur := range current {
			var locs []*nodeLoc
			if st.desc {
				collectMatchingDescendantLocs(cur.node, st.name, &locs)
			} else {
				for i, c := range cur.node.Children {
					if !isTextNode(c) && elementNameMatches(c, st.name) {
						locs = append(locs, &nodeLoc{node: c, parent: cur.node, index: i})
					}
				}
			}
			locs = filterNodeLocsPredicates(locs, st.preds)
			next = append(next, locs...)
		}
		current = next
	}
	return current
}

func filterNodeLocsPredicates(locs []*nodeLoc, preds []xpathPred) []*nodeLoc {
	if len(preds) == 0 || len(locs) == 0 {
		return locs
	}
	out := locs
	for _, pr := range preds {
		nodes := make([]*xmlNode, len(out))
		for i := range out {
			nodes[i] = out[i].node
		}
		matched := applyStepPredicates(nodes, []xpathPred{pr})
		if len(matched) == 0 {
			return nil
		}
		if pr.kind == predPosition {
			// Position selects within the candidate list.
			out = []*nodeLoc{out[pr.posFor(len(out))]}
			continue
		}
		next := make([]*nodeLoc, 0, len(matched))
		mi := 0
		for _, l := range out {
			if mi < len(matched) && l.node == matched[mi] {
				next = append(next, l)
				mi++
			}
		}
		out = next
	}
	return out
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

func applyPatchOp(root *xmlNode, op *parsedPatchOp) bool {
	steps, tail, tailName, err := parsePatchSelector(op.sel)
	if err != nil {
		return false
	}
	matches := resolvePatchNodes(root, steps)
	if len(matches) == 0 {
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
