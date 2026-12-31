package hml

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"html"
	"math"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

var voidElements = map[string]bool{
	"area": true, "base": true, "br": true, "col": true,
	"embed": true, "hr": true, "img": true, "input": true,
	"link": true, "meta": true, "source": true, "track": true,
	"wbr": true,
}

var preserveElements = map[string]bool{
	"textarea": true, "pre": true,
}

func renderNodes(nodes []node, buf *strings.Builder, ctx context, partialFn PartialWriter, path string) error {
	i := 0
	for i < len(nodes) {
		n := nodes[i]
		switch n.kind {
		case kindDoctype:
			buf.WriteString("<!DOCTYPE html>\n")
		case kindComment:
			// skip
		case kindText:
			s, err := evalInterp(n.textSegs, ctx, true)
			if err != nil {
				return fmt.Errorf("%s: text interpolation: %w", path, err)
			}
			buf.WriteString(s)
			buf.WriteByte('\n')
		case kindOutput:
			val, err := evaluate(n.exprAST, ctx)
			if err != nil {
				return fmt.Errorf("%s: output eval %q: %w", path, n.text, err)
			}
			if s, ok := val.(SafeString); ok {
				buf.WriteString(string(s))
			} else {
				writeEscapedHTML(buf, stringify(val))
			}
			buf.WriteByte('\n')
		case kindTransform:
			val, err := evaluate(n.exprAST, ctx)
			if err != nil {
				return fmt.Errorf("%s: transform eval %q: %w", path, n.expr, err)
			}
			buf.WriteString(n.transform(stringify(val)))
			buf.WriteByte('\n')
		case kindRender:
			if err := renderPartialCall(n, buf, ctx, partialFn, path); err != nil {
				return err
			}
		case kindTag:
			if err := renderTag(n, buf, ctx, partialFn, path); err != nil {
				return err
			}
		case kindFilter:
			if err := renderFilter(n, buf, ctx, path); err != nil {
				return err
			}
		case kindIf:
			// compileNodes counted the - else if and - else
			// siblings, so the chain is a slice of nodes.
			chain := nodes[i : i+1+n.elseCount]
			i += n.elseCount
			if err := renderConditional(chain, buf, ctx, partialFn, path); err != nil {
				return err
			}
		case kindFor:
			if err := renderFor(n, buf, ctx, partialFn, path); err != nil {
				return err
			}
		default:
			return fmt.Errorf("%s: unsupported node kind: %d", path, n.kind)
		}
		i++
	}
	return nil
}

func renderTag(n node, buf *strings.Builder, ctx context, partialFn PartialWriter, path string) error {
	tag := n.tag

	// A lone text child is one leaf, so its string is known before
	// the opening tag is written. Evaluating it first, rather than
	// rendering it into a second buffer, is what lets the tag choose
	// its layout without a copy.
	if n.layout == layoutInline {
		text, escape, err := renderLeaf(n.children[0], ctx, path)
		if err != nil {
			return err
		}
		buf.WriteByte('<')
		buf.WriteString(tag)
		if err := writeAttrs(n, buf, ctx, path); err != nil {
			return err
		}
		// A run of text can turn out to be several lines: a
		// transform emits the HTML it was given, and markdown of
		// two paragraphs is two blocks. Hanging those off the
		// opening tag buys nothing -- the collapsed space they
		// would have is between blocks, where nothing sees it --
		// and costs the shape that makes the output readable.
		// Escaping adds no newline and removes none, so the raw
		// text answers the question for the escaped text.
		multiline := strings.Contains(text, "\n")
		if multiline {
			buf.WriteString(">\n")
		} else {
			buf.WriteByte('>')
		}
		if escape {
			writeEscapedHTML(buf, text)
		} else {
			buf.WriteString(text)
		}
		if multiline {
			buf.WriteString("\n</")
		} else {
			buf.WriteString("</")
		}
		buf.WriteString(tag)
		buf.WriteString(">\n")
		return nil
	}

	buf.WriteByte('<')
	buf.WriteString(tag)
	if err := writeAttrs(n, buf, ctx, path); err != nil {
		return err
	}

	switch n.layout {
	case layoutVoid:
		buf.WriteString(">\n")
		return nil
	case layoutEmpty:
		buf.WriteString("></")
	case layoutPreserve:
		// A preserve element keeps its lines regardless; there
		// the whitespace is the content.
		var inner strings.Builder
		if err := renderNodes(n.children, &inner, ctx, partialFn, path); err != nil {
			return err
		}
		buf.WriteByte('>')
		buf.WriteString(trimRenderedNewline(inner.String()))
		buf.WriteString("</")
	default:
		buf.WriteString(">\n")
		if err := renderNodes(n.children, buf, ctx, partialFn, path); err != nil {
			return err
		}
		buf.WriteString("</")
	}
	buf.WriteString(tag)
	buf.WriteString(">\n")
	return nil
}

// renderLeaf evaluates a text, output, or transform node to the string
// renderNodes would write for it, without the trailing newline. When
// escape is true, the caller must escape the string as it writes it.
// The caller escapes into its buffer, so an escaped value costs no
// second string.
func renderLeaf(n node, ctx context, path string) (text string, escape bool, err error) {
	switch n.kind {
	case kindText:
		s, err := evalInterp(n.textSegs, ctx, true)
		if err != nil {
			return "", false, fmt.Errorf("%s: text interpolation: %w", path, err)
		}
		return s, false, nil
	case kindOutput:
		val, err := evaluate(n.exprAST, ctx)
		if err != nil {
			return "", false, fmt.Errorf("%s: output eval %q: %w", path, n.text, err)
		}
		if s, ok := val.(SafeString); ok {
			return string(s), false, nil
		}
		return stringify(val), true, nil
	case kindTransform:
		val, err := evaluate(n.exprAST, ctx)
		if err != nil {
			return "", false, fmt.Errorf("%s: transform eval %q: %w", path, n.expr, err)
		}
		return n.transform(stringify(val)), false, nil
	}
	return "", false, fmt.Errorf("%s: not a leaf: %d", path, n.kind)
}

// writeAttrs writes a tag's attributes after its name, each preceded
// by a space. Sentinel values from toAttrVal: \x00true is a boolean
// attribute, \x00false and \x00nil are omitted.
func writeAttrs(n node, buf *strings.Builder, ctx context, path string) error {
	if n.attrsAreStatic {
		buf.WriteString(n.staticAttrs)
		return nil
	}
	return writeAttrsDynamic(n, buf, ctx, path)
}

// writeAttrsDynamic evaluates and writes a tag's attributes. Parse calls
// it once for a static tag; render calls it for the rest.
func writeAttrsDynamic(n node, buf *strings.Builder, ctx context, path string) error {
	if n.attrs == nil && len(n.classes) == 0 && n.id == "" {
		return nil
	}
	attrs, err := buildAttrs(n, ctx, path)
	if err != nil {
		return err
	}
	for _, a := range attrs {
		switch a.val {
		case "\x00true":
			buf.WriteByte(' ')
			buf.WriteString(a.key)
		case "\x00false", "\x00nil":
			// omit
		default:
			val, err := policyAttr(n.tag, a)
			if err != nil {
				return fmt.Errorf("%s: %w", path, err)
			}
			buf.WriteByte(' ')
			buf.WriteString(a.key)
			buf.WriteString("=\"")
			writeEscapedHTML(buf, val)
			buf.WriteByte('"')
		}
	}
	return nil
}

// trimRenderedNewline drops the single trailing newline the renderer
// itself wrote after the last child. Inside a preserve element the
// rest of the whitespace is content: a diff patch or a terminal
// transcript begins its lines with the spaces that align them, and a
// blanket trim would silently reflow the text the element exists to
// preserve.
func trimRenderedNewline(s string) string {
	return strings.TrimSuffix(s, "\n")
}

// loneTextChild reports whether children are a single run of text, so
// the tag can hold it on one line: <a href="/">home</a>.
//
// Otherwise a tag's content starts on the line below, and the newline
// before the closing tag is whitespace inside the element. HTML
// collapses it to a space, which is usually nothing to look at and
// occasionally the whole problem: inside an anchor it is a space the
// underline runs through, past the end of the word.
//
// One child only. Two lines of text are two lines the author separated,
// and joining them would close a gap that is in the source on purpose.
// Elements, partials, and conditionals are left alone: they bring their
// own lines, and a tag holding them reads as the block it is.
//
// The newline between siblings stays either way, so words in a row are
// still words in a row -- what goes is the space inside the element,
// which nothing was spacing.
func loneTextChild(children []node) bool {
	if len(children) != 1 {
		return false
	}
	switch children[0].kind {
	case kindText, kindOutput, kindTransform:
		return true
	default:
		return false
	}
}

func buildAttrs(n node, ctx context, path string) ([]attrVal, error) {
	class := n.classStr

	// evalAttrs appends into the one slice that buildAttrs returns,
	// and the class pairs leave it in place. The two extra slots
	// hold the class and the id.
	var result []attrVal
	if n.attrs != nil {
		pairs, err := evalAttrs(make([]attrVal, 0, len(n.attrs)+2), n.attrs, ctx)
		if err != nil {
			return nil, fmt.Errorf("%s: attribute eval: %w", path, err)
		}
		result = pairs[:0]
		var seen map[string]int
		if len(pairs) > 16 {
			seen = make(map[string]int, len(pairs))
		}
		for _, p := range pairs {
			if len(p.key) == 5 && strings.EqualFold(p.key, "class") {
				// Omit nil/false/empty class values so conditional
				// classes don't leave sentinels or stray spaces.
				if p.val == "\x00true" || p.val == "\x00false" || p.val == "\x00nil" || p.val == "" {
					continue
				}
				if class == "" {
					class = p.val
				} else {
					class += " " + p.val
				}
				continue
			}
			if n.id != "" && len(p.key) == 2 && strings.EqualFold(p.key, "id") {
				continue
			}
			idx := -1
			var lower string
			if seen != nil {
				lower = strings.ToLower(p.key)
				if i, ok := seen[lower]; ok {
					idx = i
				}
			} else {
				for i, existing := range result {
					if strings.EqualFold(existing.key, p.key) {
						idx = i
						break
					}
				}
			}
			if idx < 0 {
				if seen != nil {
					seen[lower] = len(result)
				}
				result = append(result, p)
			} else if result[idx].splat && !p.splat {
				result[idx] = p
			}
		}
	} else {
		result = make([]attrVal, 0, 2)
	}

	if class != "" {
		result = append(result, attrVal{key: "class", val: class, authored: true})
	}

	if n.id != "" {
		result = append(result, attrVal{key: "id", val: n.id, authored: true})
	}

	// Sort alphabetically by key for stable output
	sortAttrs(result)

	return result, nil
}

// urlAttrs are the attributes a browser fetches or navigates to. Their
// values are URLs, so a scheme in them is code, not text.
var urlAttrs = map[string]bool{
	"href": true, "src": true, "action": true, "formaction": true,
	"poster": true, "cite": true, "background": true, "ping": true,
	"xlink:href": true, "data": true, "codebase": true, "classid": true,
	"archive": true, "longdesc": true, "usemap": true, "manifest": true,
	"icon": true, "profile": true,
}

// validAttrName reports whether s is safe to write as an attribute
// name: not empty, and only ASCII letters, digits, -, _, :, and . A
// name from a splat map is data, and a space, a slash, a quote, =, or
// > in it would add an attribute the policy never saw, or end the tag.
// With this set, the name policyAttr reads is the name the browser
// reads.
func validAttrName(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z', '0' <= c && c <= '9':
		case c == '-', c == '_', c == ':', c == '.':
		default:
			return false
		}
	}
	return true
}

// urlSchemes is the allowlist for absolute URLs. Everything else —
// javascript:, data:, vbscript:, and any scheme nobody has thought of —
// is rejected.
var urlSchemes = map[string]bool{
	"http": true, "https": true, "mailto": true, "tel": true,
}

// unsafeURL replaces a rejected URL. It is a sentinel, not a link
// target. The about:invalid scheme makes a browser fetch nothing for
// it. A bare fragment resolves to the page itself, so an img src or an
// icon link that held one loaded the page again. The fragment keeps
// html/template's name, so the string is greppable in rendered output.
const unsafeURL = "about:invalid#ZgotmplZ"

// policyAttr constrains a value by the context its attribute puts it in.
// hml needs no HTML state machine for this the way html/template does:
// the renderer holds the attribute name and the value together, so it
// can decide per attribute.
//
// URL attributes take only relative URLs and an allowlisted scheme. A
// refused value from data becomes the sentinel. A refused literal is an
// error: it would be the sentinel on every render, so it is a mistake
// in the template. on* and style attributes are code, so they take code
// the template author wrote — that is application source — or a value
// the handler marked SafeJS or SafeCSS. A plain dynamic value in either
// is an error rather than an escape, because there is no escaping that
// makes untrusted data safe as code. srcdoc is a whole document in the
// page origin, so it takes authored markup only. hml has no trust type
// for HTML in an attribute.
//
// Where the author wrote it does not enter into it. A string literal is
// authored wherever it is typed, and it stays so through a hash literal,
// a partial argument, and a splat, so markup factored into a partial
// means what it meant inline.
func policyAttr(tag string, a attrVal) (string, error) {
	name := strings.ToLower(a.key)
	switch {
	case urlAttrs[name], animationValue(tag, name):
		if !safeURLAttr(name, a.val) {
			if a.authored {
				return "", fmt.Errorf("attribute %s: literal URL needs a relative path or an http, https, mailto, or tel scheme", a.key)
			}
			return unsafeURL, nil
		}
	case strings.HasPrefix(name, "on"):
		if !a.authored && a.trust != trustJS {
			return "", fmt.Errorf("attribute %s: dynamic value in a JavaScript context requires hml.SafeJS", a.key)
		}
	case name == "style":
		if !a.authored && a.trust != trustCSS {
			return "", fmt.Errorf("attribute %s: dynamic value in a CSS context requires hml.SafeCSS", a.key)
		}
	case name == "srcdoc":
		if !a.authored {
			return "", fmt.Errorf("attribute %s: a document from data needs its own response; point src at it", a.key)
		}
	}
	return a.val, nil
}

// animationValue reports whether name holds a value that an SVG
// animate or set element writes into another attribute. That attribute
// can be href. The rule does not read attributeName, which can come
// from data, and numbers, colors, and transforms pass it.
func animationValue(tag, name string) bool {
	if !strings.EqualFold(tag, "animate") && !strings.EqualFold(tag, "set") {
		return false
	}
	return name == "to" || name == "from" || name == "by" || name == "values"
}

// safeURLAttr applies safeURL to an attribute value. A values
// attribute is a list, so each entry must pass.
func safeURLAttr(name, s string) bool {
	if name != "values" {
		return safeURL(s)
	}
	for v := range strings.SplitSeq(s, ";") {
		if !safeURL(v) {
			return false
		}
	}
	return true
}

// safeURL reports whether s is a relative URL or carries an allowlisted
// scheme. Control characters and spaces are dropped before the scheme is
// read, because browsers drop them too: "java\tscript:" navigates.
func safeURL(s string) bool {
	s = strings.Map(func(r rune) rune {
		if r <= ' ' || r == 0x7f {
			return -1
		}
		return r
	}, s)
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == ':' {
			// A scheme must be a non-empty run of scheme
			// characters; "foo/bar:baz" never reaches here.
			return i > 0 && urlSchemes[strings.ToLower(s[:i])]
		}
		if !isSchemeChar(c) {
			// No scheme: a path, query, fragment, or
			// interpolated value. Relative URLs are safe.
			return true
		}
	}
	return true
}

func isSchemeChar(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') ||
		(c >= '0' && c <= '9') || c == '+' || c == '-' || c == '.'
}

// renderConditional takes a bool and nothing else. Implicit truthiness
// asks the engine to guess what presence means for a value whose type
// it cannot see: "" and 0 are present, a nil pointer is not, and which
// of those a field is depends on how the handler happened to build it.
// Go knows the type, so the decision belongs there -- as a comparison
// the template states, or a bool the handler computed.
//
// truthy survives for && and ||. Those keep operand-return, so
// `- if hasX || hasY` still reads as one, while `- if title` and
// `- if title || "Untitled"` are errors that name the view and the line.
// ! is held to the same rule as a condition, or it would be the one
// character that puts implicit truthiness back.
//
// A condition whose type the AST already settles is refused at Parse
// instead; see neverBool. This is for the rest, which is most of them:
// a field's type is the handler's to know.
func renderConditional(chain []node, buf *strings.Builder, ctx context, partialFn PartialWriter, path string) error {
	for i := range chain {
		n := &chain[i]
		switch n.kind {
		case kindIf, kindElseIf:
			val, err := evaluate(n.exprAST, ctx)
			if err != nil {
				return fmt.Errorf("%s:%d: condition eval %q: %w", path, n.line, n.expr, err)
			}
			b, ok := val.(bool)
			if !ok {
				return fmt.Errorf("%s:%d: condition %q requires a bool, got %s", path, n.line, n.expr, typeName(val))
			}
			if b {
				return renderNodes(n.children, buf, ctx, partialFn, path)
			}
		case kindElse:
			return renderNodes(n.children, buf, ctx, partialFn, path)
		}
	}
	return nil
}

func renderFor(n node, buf *strings.Builder, ctx context, partialFn PartialWriter, path string) error {
	val, err := evaluate(n.exprAST, ctx)
	if err != nil {
		return fmt.Errorf("%s: for collection eval %q: %w", path, n.expr, err)
	}
	collection, ok := toAnySlice(val)
	if !ok {
		return fmt.Errorf("%s: for requires a slice, got %s", path, typeName(val))
	}
	if err := ctx.budget.spend(len(collection)); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	// Overlay a single child on the parent context and rebind the loop
	// variables each iteration. The parent is read through, not copied, so a
	// loop costs one small map regardless of how wide the parent locals are.
	// Loop bodies never mutate the context (nested loops overlay their own;
	// partials get their own child), so reusing one overlay is safe.
	overlay := map[string]any{}
	childCtx := ctx.Child(overlay)
	for i, item := range collection {
		overlay[n.elemVar] = item
		if n.indexVar != "" {
			overlay[n.indexVar] = int64(i)
		}
		if err := renderNodes(n.children, buf, childCtx, partialFn, path); err != nil {
			return err
		}
	}
	return nil
}

func renderFilter(n node, buf *strings.Builder, ctx context, path string) error {
	if n.filterName == "javascript" {
		return renderJavaScript(n, buf, ctx, path)
	}
	buf.WriteString("<style>\n")
	for _, segs := range n.filterSegs {
		for _, s := range segs {
			if s.expr == nil {
				buf.WriteString(s.lit)
				continue
			}
			val, err := evaluate(s.expr, ctx)
			if err != nil {
				return fmt.Errorf("%s: filter interpolation: %w", path, err)
			}
			// CSS has no string escape that holds in every place, so a
			// :css value is a number or a SafeCSS that the handler built.
			switch v := val.(type) {
			case SafeCSS:
				buf.WriteString(string(v))
			case int, int64, float64:
				buf.WriteString(stringify(v))
			default:
				return fmt.Errorf("%s: filter interpolation: a :css value must be a number or hml.SafeCSS, got %s", path, typeName(val))
			}
		}
		buf.WriteByte('\n')
	}
	buf.WriteString("</style>\n")
	return nil
}

// renderJavaScript writes a :javascript block. No value goes into the
// script source. The block starts with one statement that holds every
// value, in order, as an element of an array:
//
//	var __hml_<hash> = ["/users/7",42];
//
// Each #{} in the source becomes a read of its element: __hml_<hash>[0]
// in code, ${__hml_<hash>[0]} in a template literal. Parse rewrote each
// quoted string that holds a #{} as a template literal. So a lexer
// error can move only text that hml or the author wrote, and data never
// runs as code. The array is JSON with <, >, and & as \u escapes, so no
// value can end the script element either.
//
// The name holds a SHA-256 hash of the array (see jsValuesName). A
// page that holds two blocks has two globals, and a function in one
// block that runs later reads its own values, not the other block's.
// Two blocks with the same values share one name and the same array.
func renderJavaScript(n node, buf *strings.Builder, ctx context, path string) error {
	buf.WriteString("<script>\n")
	var name []byte
	if n.filterValues > 0 {
		var vals strings.Builder
		for _, segs := range n.filterSegs {
			for _, s := range segs {
				if s.expr == nil {
					continue
				}
				val, err := evaluate(s.expr, ctx)
				if err != nil {
					return fmt.Errorf("%s: filter interpolation: %w", path, err)
				}
				if vals.Len() > 0 {
					vals.WriteByte(',')
				}
				if err := writeJSValue(&vals, s.place, val); err != nil {
					return fmt.Errorf("%s: filter interpolation: %w", path, err)
				}
			}
		}
		name = jsValuesName(vals.String())
		buf.WriteString("var ")
		buf.Write(name)
		buf.WriteString(" = [")
		buf.WriteString(vals.String())
		buf.WriteString("];\n")
	}
	i := 0
	for _, segs := range n.filterSegs {
		for _, s := range segs {
			if s.expr == nil {
				buf.WriteString(s.lit)
				continue
			}
			if s.place == placeJSString {
				buf.WriteString("${")
			}
			buf.Write(name)
			buf.WriteByte('[')
			buf.WriteString(strconv.Itoa(i))
			buf.WriteByte(']')
			if s.place == placeJSString {
				buf.WriteByte('}')
			}
			i++
		}
		buf.WriteByte('\n')
	}
	buf.WriteString("</script>\n")
	return nil
}

// jsValuesName names the array of a :javascript block: __hml_ and the
// full SHA-256 hash of the array, in hex.
//
// The name is all that keeps the arrays of two blocks on a page apart,
// and an end user can choose values in a block. The hash must
// therefore be one that no choice of values can steer to the name of
// another block. A hash with no such property, such as FNV-1a, lets a
// search of 2^32 steps give a block the name of an earlier block. Its
// var then replaces the earlier array, and the earlier block's later
// code reads the attacker's values.
//
// The name keeps all 256 bits, because one end user's data can reach
// two blocks, such as a display name in each. The attacker then needs
// any pair of arrays with one name, not the name of a fixed array. A
// birthday search finds a pair of n-bit names in about 2^(n/2) steps.
// So 128 bits gave 2^64 steps, and 256 bits give 2^128 steps.
//
// The name stays a function of the values only, so a page renders the
// same each time, and a script that a client loader runs again finds
// its array.
func jsValuesName(vals string) []byte {
	sum := sha256.Sum256([]byte(vals))
	name := append(make([]byte, 0, 6+2*sha256.Size), "__hml_"...)
	return hex.AppendEncode(name, sum[:])
}

// writeJSValue writes a value as one element of a :javascript block's
// array. In a string place, the value is its text, as a quoted string,
// so nil reads as "" and 42 as "42", as they would in markup. In
// code, a string is a quoted string, a finite number, a bool, and nil
// are 42, true, and null, a SafeJS value is the expression the handler
// built, in ( ) so a comma in it cannot add an element, and any other
// value is its JSON. A non-finite float64 returns an error, matching
// JSON, because Go writes +Inf as an undefined JavaScript identifier.
func writeJSValue(buf *strings.Builder, place filterPlace, val any) error {
	if place == placeJSString {
		buf.WriteByte('"')
		writeJSStringContent(buf, stringify(val))
		buf.WriteByte('"')
		return nil
	}
	switch v := val.(type) {
	case nil:
		buf.WriteString("null")
	case SafeJS:
		buf.WriteByte('(')
		buf.WriteString(string(v))
		buf.WriteByte(')')
	case bool, int, int64:
		buf.WriteString(stringify(v))
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return errors.New("a :javascript value: non-finite float64")
		}
		buf.WriteString(stringify(v))
	case string, authored, SafeString, SafeCSS:
		buf.WriteByte('"')
		writeJSStringContent(buf, stringify(v))
		buf.WriteByte('"')
	default:
		b, err := json.Marshal(v, jsValueOptions)
		if err != nil {
			// The encoder error can quote a map key or a value.
			return fmt.Errorf("a :javascript value: cannot encode %s as JSON", typeName(val))
		}
		// A MarshalJSONTo method can replace the escape options, so
		// escape the finished bytes too.
		jsMarkup.WriteString(buf, string(b))
	}
	return nil
}

// jsMarkup escapes the characters that can end a script element or a
// line. Valid JSON holds them only inside a string, where a \u escape
// has the same value.
var jsMarkup = strings.NewReplacer(
	"<", `\u003c`, ">", `\u003e`, "&", `\u0026`,
	"\u2028", `\u2028`, "\u2029", `\u2029`,
)

// jsValueOptions sets how writeJSValue writes a map, a slice, or a
// struct as JSON in a script. The output must not end the script
// element, so EscapeForHTML writes <, >, and & as \u escapes, and
// EscapeForJS writes U+2028 and U+2029 as \u escapes. The other
// options keep the output of encoding/json v1, so a page does not
// change: map keys in sorted order, null for a nil slice or map,
// U+FFFD for invalid UTF-8, and a time.Duration as its nanoseconds.
var jsValueOptions = json.JoinOptions(
	jsontext.EscapeForHTML(true),
	jsontext.EscapeForJS(true),
	json.Deterministic(true),
	json.FormatNilSliceAsNull(true),
	json.FormatNilMapAsNull(true),
	jsontext.AllowInvalidUTF8(true),
	json.WithMarshalers(json.MarshalFunc(func(d time.Duration) ([]byte, error) {
		return strconv.AppendInt(nil, int64(d), 10), nil
	})),
)

// writeJSEscape writes the ASCII byte c as a \u escape.
func writeJSEscape(buf *strings.Builder, c byte) {
	const hex = "0123456789abcdef"
	buf.WriteString(`\u00`)
	buf.WriteByte(hex[c>>4])
	buf.WriteByte(hex[c&0xf])
}

// writeJSStringContent writes s as the content of a JavaScript string,
// a template literal, or a quoted literal. It escapes each quote, the
// backslash, $, the characters of HTML markup, the control characters,
// and the two line separators, so the content cannot end its string,
// start a substitution, or end the script element.
func writeJSStringContent(buf *strings.Builder, s string) {
	for _, r := range s {
		switch {
		case r < 0x20 || strings.ContainsRune("\"'`\\$<>&", r):
			writeJSEscape(buf, byte(r))
		case r == '\u2028':
			buf.WriteString(`\u2028`)
		case r == '\u2029':
			buf.WriteString(`\u2029`)
		default:
			buf.WriteRune(r)
		}
	}
}

func stripFilterIndent(line string, baseIndent int) string {
	expected := baseIndent + 2
	if len(line) >= expected {
		prefix := line[:expected]
		if strings.TrimSpace(prefix) == "" {
			return line[expected:]
		}
	}
	return strings.TrimLeft(line, " \t")
}

// renderCallRE / renderVarRE split a `render` call into name + args. They run
// once per node at Parse time (compileRender), never during Render.
var renderCallRE = regexp.MustCompile(`\Arender\s+"([^"]+)"(?:,\s*(.*))?\z`)
var renderVarRE = regexp.MustCompile(`\Arender\s+(\w[\w.]*)(?:,\s*(.*))?\z`)

// maxPartialDepth is the most partials one render can nest. A partial
// that renders itself, by a literal name or by a name from data,
// otherwise recurses until the Go runtime stops the process with a
// stack overflow, which no recover catches. Real pages nest a few
// levels: a layout, a list, a row, an icon.
const maxPartialDepth = 64

// renderPartialCall resolves a precompiled render node (see compileRender):
// the name comes from renderNameSegs (literal, possibly interpolated) or
// renderNameExpr (variable), and args from the compiled renderArgs. The args
// become a child context layered on the caller's, so the partial inherits the
// caller's locals without copying them.
func renderPartialCall(n node, buf *strings.Builder, ctx context, partialFn PartialWriter, path string) error {
	if partialFn == nil {
		return fmt.Errorf("%s: no partialFn provided for: %s", path, n.text)
	}

	var name string
	if n.renderNameSegs != nil {
		s, err := evalInterp(n.renderNameSegs, ctx, false)
		if err != nil {
			return err
		}
		name = s
	} else {
		val, err := evaluate(n.renderNameExpr, ctx)
		if err != nil {
			return err
		}
		name = stringify(val)
	}
	if ctx.depth >= maxPartialDepth {
		// A name from a local stays out of the error.
		call := n.text
		if segs := n.renderNameSegs; segs != nil && !slices.ContainsFunc(segs, func(s interpSeg) bool { return s.expr != nil }) {
			call = fmt.Sprintf("partial %q", name)
		}
		return fmt.Errorf("%s: %s: %w than %d", path, call, ErrPartialDepth, maxPartialDepth)
	}
	if err := ctx.budget.spend(1); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}

	var overlay map[string]any
	if n.renderArgs != nil {
		var err error
		overlay, err = evalLocals(n.renderArgs, ctx)
		if err != nil {
			return fmt.Errorf("%s: render args eval: %w", path, err)
		}
	}

	child := ctx.Child(overlay)
	child.depth++
	return partialFn(name, child, buf)
}

// stringify converts a value to a string: nil becomes "" (not "<nil>").
func stringify(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case authored:
		return string(x)
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case bool:
		if x {
			return "true"
		}
		return "false"
	case float64:
		if x == float64(int64(x)) {
			return strconv.FormatInt(int64(x), 10)
		}
		return strconv.FormatFloat(x, 'g', -1, 64)
	case SafeString:
		return string(x)
	default:
		return fmt.Sprintf("%v", v)
	}
}

func sortAttrs(result []attrVal) {
	switch len(result) {
	case 0, 1:
		// already sorted
	case 2:
		if result[0].key > result[1].key {
			result[0], result[1] = result[1], result[0]
		}
	case 3:
		if result[0].key > result[1].key {
			result[0], result[1] = result[1], result[0]
		}
		if result[1].key > result[2].key {
			result[1], result[2] = result[2], result[1]
		}
		if result[0].key > result[1].key {
			result[0], result[1] = result[1], result[0]
		}
	default:
		// slices.SortFunc and sort.Slice run the same pdqsort, so
		// the order is the same. slices.SortFunc needs no reflect
		// swapper, which sort.Slice allocates on each call.
		slices.SortFunc(result, func(a, b attrVal) int {
			return strings.Compare(a.key, b.key)
		})
	}
}

// toAnySlice converts any slice type ([]string, []int, []map[string]any,
// etc.) to []any using reflection. Returns false if v is not a slice.
func toAnySlice(v any) ([]any, bool) {
	if v == nil {
		return nil, false
	}
	switch s := v.(type) {
	case []any:
		return s, true
	case []map[string]any:
		out := make([]any, len(s))
		for i := range s {
			out[i] = s[i]
		}
		return out, true
	case []string:
		out := make([]any, len(s))
		for i := range s {
			out[i] = s[i]
		}
		return out, true
	case []int64:
		out := make([]any, len(s))
		for i := range s {
			out[i] = s[i]
		}
		return out, true
	}
	rv := reflect.ValueOf(v)
	if rv.Kind() != reflect.Slice {
		return nil, false
	}
	result := make([]any, rv.Len())
	for i := range result {
		result[i] = rv.Index(i).Interface()
	}
	return result, true
}

// escapeHTML escapes &, ', <, >, and " for HTML output. Most values
// hold none of them, and html.EscapeString scans once per character it
// replaces, so one scan first answers the common case.
func escapeHTML(s string) string {
	if !strings.ContainsAny(s, "&'<>\"") {
		return s
	}
	return html.EscapeString(s)
}

// htmlEscapes maps each byte that escapeHTML replaces to its
// replacement, the one html.EscapeString writes. Every other byte maps
// to "". A table lookup costs less than a switch for each byte.
var htmlEscapes = [256]string{
	'&':  "&amp;",
	'\'': "&#39;",
	'<':  "&lt;",
	'>':  "&gt;",
	'"':  "&#34;",
}

// escapeRunLimit is the most special characters writeEscapedHTML
// writes run by run. Above it, html.EscapeString is faster: it sizes
// one string and fills it, while each run costs two buffer writes.
const escapeRunLimit = 16

// writeEscapedHTML writes s to buf with the escapes of escapeHTML.
// Most values hold no special character or a few. For those it writes
// each run between special characters as it is, so an escaped value
// costs no second string.
func writeEscapedHTML(buf *strings.Builder, s string) {
	// The count stops past escapeRunLimit, so dense text pays for
	// a short scan only.
	n := 0
	for i := 0; i < len(s) && n <= escapeRunLimit; i++ {
		if htmlEscapes[s[i]] != "" {
			n++
		}
	}
	if n == 0 {
		buf.WriteString(s)
		return
	}
	if n > escapeRunLimit {
		buf.WriteString(html.EscapeString(s))
		return
	}
	buf.Grow(len(s) + 4*n)
	last := 0
	for i := 0; i < len(s); i++ {
		esc := htmlEscapes[s[i]]
		if esc == "" {
			continue
		}
		buf.WriteString(s[last:i])
		buf.WriteString(esc)
		last = i + 1
	}
	buf.WriteString(s[last:])
}
