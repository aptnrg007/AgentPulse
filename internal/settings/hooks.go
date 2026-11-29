package settings

// Hook files shaped {"hooks": {Event: [ {matcher, hooks: [handler]} ]}}, which
// several agents read.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
)

// Field is a member of a handler that install keeps current.
type Field struct {
	Key   string
	Value any
}

// Hooks describes the handlers to keep in such a file.
type Hooks struct {
	Events []string
	// Group is the matcher group to add for an event.
	Group func(event string) any
	// Owned reports whether a handler is one of ours.
	Owned func(doc []byte, handler *Node) bool
	// Fields are brought up to date in a handler that is already there.
	Fields []Field
}

// HandlerAt is the position of a handler: hooks.<Event>[Group].hooks[Index].
type HandlerAt struct {
	Event        string
	Group, Index int
	Node         *Node
}

// Find lists our handlers in a parsed file.
func (h Hooks) Find(doc []byte, root *Node) []HandlerAt {
	hooks := root.Child("hooks")
	if hooks == nil || hooks.Kind != '{' {
		return nil
	}
	var out []HandlerAt
	for _, ev := range hooks.Members {
		for g, group := range ev.Value.Members {
			list := group.Value.Child("hooks")
			if ev.Value.Kind != '[' || list == nil || list.Kind != '[' {
				continue
			}
			for i, entry := range list.Members {
				if h.Owned(doc, entry.Value) {
					out = append(out, HandlerAt{ev.Key, g, i, entry.Value})
				}
			}
		}
	}
	return out
}

// Load parses a file, rejecting one whose hooks cannot safely be edited.
func Load(doc []byte) (*Node, error) {
	root, err := Parse(doc)
	if err != nil {
		return nil, err
	}
	hooks := root.Child("hooks")
	if hooks == nil {
		return root, nil
	}
	if hooks.Kind != '{' {
		return nil, errors.New(`"hooks" is not an object`)
	}
	for _, ev := range hooks.Members {
		if ev.Value.Kind != '[' {
			return nil, fmt.Errorf(`"hooks.%s" is not an array`, ev.Key)
		}
	}
	return root, nil
}

// remove removes one handler, and then whatever that leaves empty: its group,
// the event, and "hooks" itself.
func remove(doc []byte, root *Node, at HandlerAt) []byte {
	hooks := root.Child("hooks")
	ev := hooks.Child(at.Event)
	list := ev.Members[at.Group].Value.Child("hooks")
	switch {
	case len(list.Members) > 1:
		return RemoveMember(doc, list, at.Index)
	case len(ev.Members) > 1:
		return RemoveMember(doc, ev, at.Group)
	case len(hooks.Members) > 1:
		return RemoveMember(doc, hooks, hooks.Get(at.Event))
	default:
		return RemoveMember(doc, root, root.Get("hooks"))
	}
}

// Install returns doc with exactly one up-to-date handler per event.
func (h Hooks) Install(doc []byte) ([]byte, error) {
	root, err := Load(doc)
	if err != nil {
		return nil, err
	}
	add := func(c *Node, key string, value any) error {
		data, err := Marshal(value)
		if err != nil {
			return err
		}
		if doc, err = AppendMember(doc, root, c, key, data); err != nil {
			return err
		}
		root, err = Load(doc)
		return err
	}

	if root.Child("hooks") == nil {
		// All at once, in a stable order.
		var all bytes.Buffer
		all.WriteByte('{')
		for i, name := range h.Events {
			value, err := Marshal([]any{h.Group(name)})
			if err != nil {
				return nil, err
			}
			if i > 0 {
				all.WriteByte(',')
			}
			fmt.Fprintf(&all, "%q:%s", name, value)
		}
		all.WriteByte('}')
		if doc, err = AppendMember(doc, root, root, "hooks", all.Bytes()); err != nil {
			return nil, err
		}
		_, err = Load(doc)
		return doc, err
	}

	for _, name := range h.Events {
		mine := slices.DeleteFunc(h.Find(doc, root), func(at HandlerAt) bool { return at.Event != name })
		switch {
		case len(mine) == 0 && root.Child("hooks").Child(name) == nil:
			err = add(root.Child("hooks"), name, []any{h.Group(name)})
		case len(mine) == 0:
			err = add(root.Child("hooks").Child(name), "", h.Group(name))
		default:
			// Remove duplicates from the last, so earlier positions hold.
			for i := len(mine) - 1; i > 0 && err == nil; i-- {
				doc = remove(doc, root, mine[i])
				root, err = Load(doc)
			}
			// Change only what is stale, keeping anything the user added.
			for _, f := range h.Fields {
				if err != nil {
					break
				}
				doc, root, err = setField(doc, root, mine[0], f)
			}
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
	}
	return doc, nil
}

// setField brings one member of a handler up to date.
func setField(doc []byte, root *Node, at HandlerAt, f Field) ([]byte, *Node, error) {
	handler := root.Child("hooks").Child(at.Event).Members[at.Group].Value.Child("hooks").Members[at.Index].Value
	want, err := Marshal(f.Value)
	if err != nil {
		return doc, root, err
	}
	current := handler.Child(f.Key)
	switch {
	case current == nil:
		doc, err = AppendMember(doc, root, handler, f.Key, want)
	case !sameJSON(doc[current.Start:current.End], want):
		doc = Splice(doc, current.Start, current.End, want)
	}
	if err != nil {
		return doc, root, err
	}
	root, err = Load(doc)
	return doc, root, err
}

// Uninstall returns doc without any of our handlers.
func (h Hooks) Uninstall(doc []byte) ([]byte, error) {
	for {
		root, err := Load(doc)
		if err != nil {
			return nil, err
		}
		mine := h.Find(doc, root)
		if len(mine) == 0 {
			return doc, nil
		}
		doc = remove(doc, root, mine[len(mine)-1])
	}
}

// sameJSON compares two JSON values, however they are spaced.
func sameJSON(a, b []byte) bool {
	var x, y bytes.Buffer
	if json.Compact(&x, a) != nil || json.Compact(&y, b) != nil {
		return false
	}
	return bytes.Equal(x.Bytes(), y.Bytes())
}
