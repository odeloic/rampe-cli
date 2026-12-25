package xcode

import (
	"fmt"
	"regexp"
	"strings"
)

// document is the text of a project.pbxproj together with its parsed values.
// Edits change only the text they need to, so comments, order and formatting
// survive. Each edit parses the text again, which invalidates earlier nodes.
type document struct {
	text string
	root *node
}

// node is a value in the file: a string, a dictionary or a list.
type node struct {
	start, end int // span in the text, brackets and quotes included
	kind       byte
	str        string
	entries    []entry // of a dictionary
	items      []item  // of a list
}

const (
	stringKind = 's'
	dictKind   = '{'
	listKind   = '('
)

type entry struct {
	key, value *node
	end        int // after the semicolon
}

type item struct {
	*node
	end   int // after the comma, or after the value when there is none
	comma bool
}

func parse(text string) (*document, error) {
	p := parser{text: text}
	root, err := p.value()
	if err != nil {
		return nil, err
	}
	p.skipSpace()
	if p.pos != len(text) {
		return nil, p.errorf("unexpected text after the end")
	}
	if root.kind != dictKind {
		return nil, p.errorf("expected a dictionary")
	}
	return &document{text, root}, nil
}

func (n *node) get(key string) *node {
	if n == nil {
		return nil
	}
	for _, e := range n.entries {
		if e.key.str == key {
			return e.value
		}
	}
	return nil
}

// string returns the string stored under key, or "".
func (n *node) string(key string) string {
	if v := n.get(key); v != nil {
		return v.str
	}
	return ""
}

// strings returns the strings of the list stored under key.
func (n *node) strings(key string) []string {
	list := n.get(key)
	if list == nil {
		return nil
	}
	var out []string
	for _, i := range list.items {
		out = append(out, i.str)
	}
	return out
}

func (d *document) splice(start, end int, text string) error {
	next, err := parse(d.text[:start] + text + d.text[end:])
	if err != nil {
		return err
	}
	*d = *next
	return nil
}

// set stores a string in dict, keeping the keys sorted when it adds one.
func (d *document) set(dict *node, key, value string) error {
	if old := dict.get(key); old != nil {
		return d.splice(old.start, old.end, quote(value))
	}
	at := dict.start + 1
	for _, e := range dict.entries {
		if e.key.str < key {
			at = e.end
		}
	}
	first := dict.end - 1
	if len(dict.entries) > 0 {
		first = dict.entries[0].key.start
	}
	return d.splice(at, at, d.separator(dict, first)+quote(key)+" = "+quote(value)+";")
}

// appendRef adds an object ID to the end of list, with its name as a comment.
func (d *document) appendRef(list *node, id, name string) error {
	ref := id + " /* " + name + " */"
	if len(list.items) == 0 {
		return d.splice(list.start+1, list.start+1, d.separator(list, list.end-1)+ref+",")
	}
	last := list.items[len(list.items)-1]
	sep := d.separator(list, list.items[0].start)
	if last.comma {
		return d.splice(last.end, last.end, sep+ref+",")
	}
	return d.splice(last.end, last.end, ","+sep+ref)
}

// duplicate copies the entry of dict stored under id to a new one after it.
func (d *document) duplicate(dict *node, id, newID, name string) error {
	for _, e := range dict.entries {
		if e.key.str == id {
			sep := " "
			if line := strings.LastIndexByte(d.text[:e.key.start], '\n'); line >= 0 {
				if indent := d.text[line:e.key.start]; strings.TrimSpace(indent) == "" {
					sep = indent
				}
			}
			return d.splice(e.end, e.end, sep+newID+" /* "+name+" */ = "+d.text[e.value.start:e.end])
		}
	}
	return fmt.Errorf("object %s is missing", id)
}

// separator is the whitespace that goes before each child of a dictionary or
// list whose first child, or closing bracket when it is empty, starts at first.
func (d *document) separator(parent *node, first int) string {
	space := d.text[parent.start+1 : first]
	if strings.TrimSpace(space) != "" {
		return " "
	}
	if first == parent.end-1 && strings.Contains(space, "\n") {
		return space + "\t"
	}
	return space
}

var plain = regexp.MustCompile(`^[A-Za-z0-9_./]+$`)

func quote(s string) string {
	if plain.MatchString(s) && !strings.Contains(s, "//") {
		return s
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`, "\t", `\t`).Replace(s) + `"`
}

type parser struct {
	text string
	pos  int
}

func (p *parser) errorf(format string, args ...any) error {
	line := 1 + strings.Count(p.text[:min(p.pos, len(p.text))], "\n")
	return fmt.Errorf("line %d: %s", line, fmt.Sprintf(format, args...))
}

func (p *parser) skipSpace() {
	for p.pos < len(p.text) {
		rest := p.text[p.pos:]
		switch {
		case strings.IndexByte(" \t\r\n", rest[0]) >= 0:
			p.pos++
		case strings.HasPrefix(rest, "//"):
			p.skipPast("\n")
		case strings.HasPrefix(rest, "/*"):
			p.skipPast("*/")
		default:
			return
		}
	}
}

func (p *parser) skipPast(mark string) {
	if i := strings.Index(p.text[p.pos:], mark); i >= 0 {
		p.pos += i + len(mark)
	} else {
		p.pos = len(p.text)
	}
}

// peek returns the next character after any space, or 0 at the end.
func (p *parser) peek() byte {
	p.skipSpace()
	if p.pos == len(p.text) {
		return 0
	}
	return p.text[p.pos]
}

func (p *parser) expect(c byte) error {
	if p.peek() != c {
		return p.errorf("expected %q", c)
	}
	p.pos++
	return nil
}

func (p *parser) value() (*node, error) {
	switch p.peek() {
	case '{':
		return p.dict()
	case '(':
		return p.list()
	case '"', '\'':
		return p.quoted()
	}
	start := p.pos
	for p.pos < len(p.text) && !strings.ContainsRune(" \t\r\n{}();,=\"", rune(p.text[p.pos])) {
		p.pos++
	}
	if p.pos == start {
		return nil, p.errorf("expected a value")
	}
	return &node{start: start, end: p.pos, kind: stringKind, str: p.text[start:p.pos]}, nil
}

func (p *parser) dict() (*node, error) {
	n := &node{start: p.pos, kind: dictKind}
	p.pos++
	for p.peek() != '}' {
		key, err := p.value()
		if err != nil {
			return nil, err
		}
		if key.kind != stringKind {
			return nil, p.errorf("expected a key")
		}
		if err := p.expect('='); err != nil {
			return nil, err
		}
		value, err := p.value()
		if err != nil {
			return nil, err
		}
		if err := p.expect(';'); err != nil {
			return nil, err
		}
		n.entries = append(n.entries, entry{key, value, p.pos})
	}
	p.pos++
	n.end = p.pos
	return n, nil
}

func (p *parser) list() (*node, error) {
	n := &node{start: p.pos, kind: listKind}
	p.pos++
	for p.peek() != ')' {
		value, err := p.value()
		if err != nil {
			return nil, err
		}
		i := item{node: value, end: value.end}
		if p.peek() == ',' {
			p.pos++
			i.end, i.comma = p.pos, true
		} else if p.peek() != ')' {
			return nil, p.errorf("expected a comma")
		}
		n.items = append(n.items, i)
	}
	p.pos++
	n.end = p.pos
	return n, nil
}

func (p *parser) quoted() (*node, error) {
	start, mark := p.pos, p.text[p.pos]
	var out strings.Builder
	for p.pos++; p.pos < len(p.text); p.pos++ {
		switch c := p.text[p.pos]; {
		case c == mark:
			p.pos++
			return &node{start: start, end: p.pos, kind: stringKind, str: out.String()}, nil
		case c == '\\' && p.pos+1 < len(p.text):
			p.pos++
			switch e := p.text[p.pos]; e {
			case 'n':
				out.WriteByte('\n')
			case 't':
				out.WriteByte('\t')
			default:
				out.WriteByte(e)
			}
		default:
			out.WriteByte(c)
		}
	}
	return nil, p.errorf("a quoted string never ends")
}
