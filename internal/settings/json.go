// Package settings edits an agent's configuration file without rewriting it: a
// JSON editor that changes only the bytes it must, so that key order,
// indentation and everything else survive, and a Change that backs the file up
// and replaces it atomically.
package settings

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// Node is a JSON value and where it lies: doc[Start:End].
type Node struct {
	Start, End int
	Kind       byte // '{', '[', '"', or 0 for a number, boolean or null
	Members    []Member
}

// Member is an object member or an array element. Start is where it begins: its
// key in an object, its value in an array.
type Member struct {
	Key   string
	Start int
	Value *Node
}

// Get returns the index of an object's member, or -1.
func (n *Node) Get(key string) int {
	return slices.IndexFunc(n.Members, func(m Member) bool { return m.Key == key })
}

// Child returns an object member's value, or nil.
func (n *Node) Child(key string) *Node {
	if n == nil || n.Kind != '{' {
		return nil
	}
	if i := n.Get(key); i >= 0 {
		return n.Members[i].Value
	}
	return nil
}

// Parse parses doc, which must be a JSON object without repeated keys.
func Parse(doc []byte) (*Node, error) {
	if !json.Valid(doc) {
		return nil, errors.New("not valid JSON")
	}
	p := &parser{doc: doc}
	root, err := p.value()
	if err != nil {
		return nil, err
	}
	if root.Kind != '{' {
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

func (p *parser) value() (*Node, error) {
	p.skip()
	n := &Node{Start: p.at}
	switch c := p.doc[p.at]; c {
	case '{', '[':
		n.Kind = c
		p.at++
		seen := map[string]bool{}
		for p.skip(); p.doc[p.at] != '}' && p.doc[p.at] != ']'; p.skip() {
			m := Member{Start: p.at}
			if c == '{' {
				key, err := p.value()
				if err != nil {
					return nil, err
				}
				if err := json.Unmarshal(p.doc[key.Start:key.End], &m.Key); err != nil {
					return nil, fmt.Errorf("decode key: %w", err)
				}
				if seen[m.Key] {
					return nil, fmt.Errorf("key %q appears twice in one object", m.Key)
				}
				seen[m.Key] = true
			}
			value, err := p.value()
			if err != nil {
				return nil, err
			}
			m.Value = value
			n.Members = append(n.Members, m)
		}
		p.at++
	case '"':
		n.Kind = c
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
	n.End = p.at
	return n, nil
}

// Splice replaces doc[from:to].
func Splice(doc []byte, from, to int, insert []byte) []byte {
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

// AppendMember adds a member to the object or array c, after its last one, in
// the document's style. value is compact JSON; key is ignored for an array.
// RemoveMember is its exact inverse.
func AppendMember(doc []byte, root, c *Node, key string, value []byte) ([]byte, error) {
	var item []byte
	if c.Kind == '{' {
		name, err := Marshal(key)
		if err != nil {
			return nil, err
		}
		item = append(name, ':')
	}
	// A document written on one line stays on one line. An empty one does not
	// count: there is no style to follow.
	compact := !bytes.Contains(bytes.TrimSpace(doc), []byte("\n")) && len(root.Members) > 0
	if n := len(c.Members); n > 0 && !bytes.Contains(doc[c.Start:c.End], []byte("\n")) {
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
		if c.Kind == '{' {
			out = append(out, ' ')
		}
		return append(out, bytes.ReplaceAll(b.Bytes(), []byte("\n"), []byte(nl))...), nil
	}

	if n := len(c.Members); n > 0 {
		last := c.Members[n-1]
		if compact {
			return Splice(doc, last.Value.End, last.Value.End, slices.Concat([]byte(","), item, value)), nil
		}
		indent := lineIndent(doc, last.Start)
		rendered, err := render(indent)
		if err != nil {
			return nil, err
		}
		return Splice(doc, last.Value.End, last.Value.End, slices.Concat([]byte(","+nl+indent), rendered)), nil
	}

	if compact {
		return Splice(doc, c.Start+1, c.End-1, slices.Concat(item, value)), nil
	}
	outer := lineIndent(doc, c.Start)
	indent := outer + indentUnit(doc)
	rendered, err := render(indent)
	if err != nil {
		return nil, err
	}
	return Splice(doc, c.Start+1, c.End-1, slices.Concat([]byte(nl+indent), rendered, []byte(nl+outer))), nil
}

// RemoveMember removes c's i-th member along with its separator.
func RemoveMember(doc []byte, c *Node, i int) []byte {
	switch last := len(c.Members) - 1; {
	case last == 0:
		return Splice(doc, c.Start+1, c.End-1, nil)
	case i == last:
		return Splice(doc, c.Members[i-1].Value.End, c.Members[i].Value.End, nil)
	default:
		return Splice(doc, c.Members[i].Start, c.Members[i+1].Start, nil)
	}
}

// Marshal is json.Marshal without HTML escaping, which would rewrite a path
// containing & or <.
func Marshal(v any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, fmt.Errorf("encode: %w", err)
	}
	return bytes.TrimRight(b.Bytes(), "\n"), nil
}

// StringAt is the value of a string node, or "" for anything else.
func StringAt(doc []byte, n *Node) string {
	var s string
	if n != nil && n.Kind == '"' {
		_ = json.Unmarshal(doc[n.Start:n.End], &s) // a valid string always decodes
	}
	return s
}
