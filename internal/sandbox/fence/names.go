// Package fence shows folders to an agent as they are, but refuses to change certain names in them, such as "config" in a Git folder.
//
// It is a small file system of its own (FUSE). A mount on the file wouldn't be enough: Linux drops it as soon as somebody outside
// of the sandbox replaces the file, as git does with each change of its settings. And who opened "config.lock" before git renames it
// to "config" could still write to it afterwards. Here, each access goes through the name, so there is no such moment.
//
// It only works on Linux. Everything outside of the sandbox uses the real folders, and notices nothing of it.
package fence

import "strings"

// Folder is one that is shown.
type Folder struct {
	Path string // A full path without links in it
	// Keep has what nobody can change, make, rename or remove, as paths in Folder with slashes, also when it isn't there. What is in it is
	// kept too, and so are names that begin with it: "config" keeps "config.lock". A part can be "*": all but what is made through the fence itself.
	Keep []string
}

// names are those that are kept, in one folder.
type names struct {
	kept []string          // these, and all in them
	in   map[string]*names // folders on the way to others
	own  map[string]uint64 // folders that were made through the fence, by their number. They have nil in `in`
	any  *names            // for each other folder
}

func newNames(keep []string) *names {
	top := &names{}
	for _, p := range keep {
		at := top
		parts := strings.Split(p, "/")
		for _, part := range parts[:len(parts)-1] {
			at = at.child(part)
		}
		at.kept = append(at.kept, fold(parts[len(parts)-1]))
	}
	return top
}

func (n *names) child(name string) *names {
	if name == "*" {
		if n.any == nil {
			n.any = &names{}
		}
		return n.any
	}
	if n.in == nil {
		n.in = map[string]*names{}
	}
	if n.in[fold(name)] == nil {
		n.in[fold(name)] = &names{}
	}
	return n.in[fold(name)]
}

// fold makes names equal that are the same file on some disks, as .GIT/Config is.
func fold(name string) string { return strings.ToLower(strings.ToUpper(name)) }

// keeps says whether a name is one that is kept. Programs write a new file beside the old one and rename it, so what begins like it
// is kept as well.
func (n *names) keeps(name string) bool {
	if n == nil {
		return false
	}
	name = fold(name)
	for _, k := range n.kept {
		if strings.HasPrefix(name, k) || strings.HasPrefix(name, "."+k) {
			return true
		}
	}
	return false
}

// on gives what is kept in a folder with this name, or nil.
func (n *names) on(name string) *names {
	if n == nil {
		return nil
	}
	if in, ok := n.in[fold(name)]; ok {
		return in // nil for one that was made through the fence
	}
	return n.any
}

// made notes a folder that was made through the fence. Then it is the agent's own.
func (n *names) made(name string, number uint64) {
	if n == nil || n.any == nil {
		return
	}
	name = fold(name)
	if _, ok := n.in[name]; ok {
		return
	}
	if n.in == nil {
		n.in = map[string]*names{}
	}
	if n.own == nil {
		n.own = map[string]uint64{}
	}
	n.in[name], n.own[name] = nil, number
}

// gone is for a folder of the agent that isn't there any more. What gets its name later can be someone else's.
func (n *names) gone(name string) {
	if n == nil {
		return
	}
	if _, ok := n.own[fold(name)]; ok {
		delete(n.own, fold(name))
		delete(n.in, fold(name))
	}
}

// seen says which folder has the name now.
func (n *names) seen(name string, number uint64) {
	if n == nil {
		return
	}
	if own, ok := n.own[fold(name)]; ok && own != number {
		n.gone(name)
	}
}

// Touches says whether something is kept that has this name in the folder, or is in it.
func (f Folder) Touches(name string) bool {
	n := newNames(f.Keep)
	return n.keeps(name) || n.on(name) != nil
}
