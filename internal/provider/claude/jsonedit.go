package claude

// A minimal editor for a JSON document that changes only the bytes it must, so
// that key order, indentation and everything else in a settings file survives.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// node is a JSON value and where it lies: doc[start:end].
type node struct {
	start, end int
	kind       byte // '{', '[', '"', or 0 for a number, boolean or null
	members    []member
}

// member is an object member or an array element. start is where it begins: its
// key in an object, its value in an array.
type member struct {
	key   string
	start int
	value *node
}

// get returns the index of an object's member, or -1.
func (n *node) get(key string) int {
	return slices.IndexFunc(n.members, func(m member) bool { return m.key == key })
}

// child returns an object member's value, or nil.
func (n *node) child(key string) *node {
	if n == nil || n.kind != '{' {
		return nil
	}
	if i := n.get(key); i >= 0 {
		return n.members[i].value
	}
	return nil
}

// parseDocument parses doc, which must be a JSON object without repeated keys.
func parseDocument(doc []byte) (*node, error) {
	if !json.Valid(doc) {
		return nil, errors.New("not valid JSON")
	}
	p := &parser{doc: doc}
	root, err := p.value()
	if err != nil {
		return nil, err
	}
	if root.kind != '{' {
		return nil, errors.New("not a JSON object")
	}
	return root, nil
}

// parser walks a document already known to be valid.
type parser struct {
	doc []byte
	at  int
}

// skip passes whitespace and the separators between values.
func (p *parser) skip() {
	for p.at < len(p.doc) && strings.IndexByte(" \t\r\n,:", p.doc[p.at]) >= 0 {
		p.at++
	}
}

func (p *parser) value() (*node, error) {
	p.skip()
	n := &node{start: p.at}
	switch c := p.doc[p.at]; c {
	case '{', '[':
		n.kind = c
		p.at++
		seen := map[string]bool{}
		for p.skip(); p.doc[p.at] != '}' && p.doc[p.at] != ']'; p.skip() {
			m := member{start: p.at}
			if c == '{' {
				key, err := p.value()
				if err != nil {
					return nil, err
				}
				if err := json.Unmarshal(p.doc[key.start:key.end], &m.key); err != nil {
					return nil, fmt.Errorf("decode key: %w", err)
				}
				if seen[m.key] {
					return nil, fmt.Errorf("key %q appears twice in one object", m.key)
				}
				seen[m.key] = true
			}
			value, err := p.value()
			if err != nil {
				return nil, err
			}
			m.value = value
			n.members = append(n.members, m)
		}
		p.at++
	case '"':
		n.kind = c
		for p.at++; p.doc[p.at] != '"'; p.at++ {
			if p.doc[p.at] == '\\' {
				p.at++
			}
		}
		p.at++
	default:
		for p.at < len(p.doc) && strings.IndexByte(" \t\r\n,]}", p.doc[p.at]) < 0 {
			p.at++
		}
	}
	n.end = p.at
	return n, nil
}

func splice(doc []byte, from, to int, insert []byte) []byte {
	return slices.Concat(doc[:from], insert, doc[to:])
}

// lineIndent is the whitespace that starts the line containing position at.
func lineIndent(doc []byte, at int) string {
	line := doc[bytes.LastIndexByte(doc[:at], '\n')+1 : at]
	return string(line[:len(line)-len(bytes.TrimLeft(line, " \t"))])
}

// indentUnit is one level of the document's indentation.
func indentUnit(doc []byte) string {
	for _, line := range bytes.Split(doc, []byte("\n")) {
		if trimmed := bytes.TrimLeft(line, " \t"); len(trimmed) > 0 && len(trimmed) < len(line) {
			return string(line[:len(line)-len(trimmed)])
		}
	}
	return "  "
}

// appendMember adds a member to the object or array c, after its last one, in
// the document's style. value is compact JSON; key is ignored for an array.
// removeMember is its exact inverse.
func appendMember(doc []byte, root, c *node, key string, value []byte) ([]byte, error) {
	var item []byte
	if c.kind == '{' {
		name, err := marshal(key)
		if err != nil {
			return nil, err
		}
		item = append(name, ':')
	}
	// A document written on one line stays on one line. An empty one does not
	// count: there is no style to follow.
	compact := !bytes.Contains(bytes.TrimSpace(doc), []byte("\n")) && len(root.members) > 0
	if n := len(c.members); n > 0 && !bytes.Contains(doc[c.start:c.end], []byte("\n")) {
		compact = true
	}
	nl := "\n"
	if bytes.Contains(doc, []byte("\r\n")) {
		nl = "\r\n"
	}
	// render lays the item out on lines starting with indent.
	render := func(indent string) ([]byte, error) {
		var b bytes.Buffer
		if err := json.Indent(&b, value, indent, indentUnit(doc)); err != nil {
			return nil, fmt.Errorf("indent: %w", err)
		}
		out := slices.Clone(item)
		if c.kind == '{' {
			out = append(out, ' ')
		}
		return append(out, bytes.ReplaceAll(b.Bytes(), []byte("\n"), []byte(nl))...), nil
	}

	if n := len(c.members); n > 0 {
		last := c.members[n-1]
		if compact {
			return splice(doc, last.value.end, last.value.end, slices.Concat([]byte(","), item, value)), nil
		}
		indent := lineIndent(doc, last.start)
		rendered, err := render(indent)
		if err != nil {
			return nil, err
		}
		return splice(doc, last.value.end, last.value.end, slices.Concat([]byte(","+nl+indent), rendered)), nil
	}

	if compact {
		return splice(doc, c.start+1, c.end-1, slices.Concat(item, value)), nil
	}
	outer := lineIndent(doc, c.start)
	indent := outer + indentUnit(doc)
	rendered, err := render(indent)
	if err != nil {
		return nil, err
	}
	return splice(doc, c.start+1, c.end-1, slices.Concat([]byte(nl+indent), rendered, []byte(nl+outer))), nil
}

// removeMember removes c's i-th member along with its separator.
func removeMember(doc []byte, c *node, i int) []byte {
	switch last := len(c.members) - 1; {
	case last == 0:
		return splice(doc, c.start+1, c.end-1, nil)
	case i == last:
		return splice(doc, c.members[i-1].value.end, c.members[i].value.end, nil)
	default:
		return splice(doc, c.members[i].start, c.members[i+1].start, nil)
	}
}

// marshal is json.Marshal without HTML escaping, which would rewrite a path
// containing & or <.
func marshal(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, fmt.Errorf("encode: %w", err)
	}
	return bytes.TrimRight(b.Bytes(), "\n"), nil
}
