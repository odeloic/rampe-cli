package xcode

import (
	"path/filepath"
	"slices"
	"strings"
)

// marker stands in for the project's own numbers in a marked copy.
const marker = "rampe-marker"

// place is one build configuration of a target.
type place struct{ target, configuration string }

// Kept is a number that Rampe leaves alone, because the target takes it from an
// .xcconfig file.
type Kept struct {
	Target         string
	Configurations []string
}

// Unclear is a target that may take numbers from an .xcconfig file or from the
// project, which its own build settings don't tell.
type Unclear struct {
	Target         string
	Keys           []string
	Configurations []string
}

// Unclear lists the targets of the app that s archives which have an .xcconfig file
// but lack one of the numbers.
func (p *Project) Unclear(s *Scheme, numbers []Number) []Unclear {
	var found []Unclear
	for _, target := range p.released(s.app) {
		u := Unclear{Target: p.object(target).string("name")}
		for _, n := range numbers {
			for _, name := range p.unclear(target, n.Key) {
				if !slices.Contains(u.Keys, n.Key) {
					u.Keys = append(u.Keys, n.Key)
				}
				if !slices.Contains(u.Configurations, name) {
					u.Configurations = append(u.Configurations, name)
				}
			}
		}
		if len(u.Keys) > 0 {
			found = append(found, u)
		}
	}
	return found
}

func (p *Project) unclear(target, key string) []string {
	var names []string
	for _, id := range p.configurations(target) {
		c := p.object(id)
		// Files in a synchronized folder are given by that folder and a path.
		linked := c.get("baseConfigurationReference") != nil || c.get("baseConfigurationReferenceAnchor") != nil
		if linked && c.get("buildSettings").get(key) == nil {
			names = append(names, c.string("name"))
		}
	}
	return names
}

// Marked returns the text of a copy of the project that can be anywhere, in which
// the project's own numbers are replaced with a marker. A target that still gets
// the marker takes the number from the project. The copy has only the unclear
// targets, and nothing that would make Xcode look for packages or other projects.
func (p *Project) Marked(s *Scheme, numbers []Number) (string, error) {
	dir, err := filepath.Abs(filepath.Dir(p.Path))
	if err != nil {
		return "", err
	}
	if old := p.root().string("projectDirPath"); filepath.IsAbs(old) {
		dir = old
	} else {
		dir = filepath.Join(dir, old)
	}

	// All edits are made at once, because a big project takes long to parse.
	type edit struct {
		start, end int
		text       string
	}
	var edits []edit
	replace := func(n *node, text string) {
		if n != nil {
			edits = append(edits, edit{n.start, n.end, text})
		}
	}
	if old := p.root().get("projectDirPath"); old != nil {
		replace(old, quote(dir))
	} else {
		at := p.root().start + 1
		edits = append(edits, edit{at, at, "projectDirPath = " + quote(dir) + ";"})
	}
	for _, id := range p.configurations(p.doc.root.string("rootObject")) {
		for _, n := range numbers {
			replace(p.object(id).get("buildSettings").get(n.Key), quote(marker))
		}
	}

	var targets []string
	for _, target := range p.released(s.app) {
		if slices.ContainsFunc(numbers, func(n Number) bool { return len(p.unclear(target, n.Key)) > 0 }) {
			targets = append(targets, target)
		}
	}
	replace(p.root().get("targets"), refs(targets))
	replace(p.root().get("packageReferences"), "()")
	replace(p.root().get("projectReferences"), "()")
	for _, target := range targets {
		for _, key := range []string{"buildPhases", "dependencies", "packageProductDependencies"} {
			replace(p.object(target).get(key), "()")
		}
	}

	// A local package can also be a plain file reference, so only those to
	// .xcconfig files stay.
	configs := map[string]bool{}
	for _, e := range p.objects().entries {
		if file := e.value.string("baseConfigurationReference"); file != "" {
			configs[file] = true
		}
	}
	for _, e := range p.objects().entries {
		children := e.value.strings("children")
		left := slices.DeleteFunc(slices.Clone(children), func(id string) bool {
			return p.object(id).string("isa") == "PBXFileReference" && !configs[id]
		})
		if len(left) < len(children) {
			replace(e.value.get("children"), refs(left))
		}
	}

	slices.SortFunc(edits, func(a, b edit) int { return a.start - b.start })
	var text strings.Builder
	at := 0
	for _, e := range edits {
		text.WriteString(p.doc.text[at:e.start] + e.text)
		at = e.end
	}
	text.WriteString(p.doc.text[at:])
	_, err = parse(text.String())
	return text.String(), err
}

func refs(ids []string) string {
	quoted := make([]string, len(ids))
	for i, id := range ids {
		quoted[i] = quote(id)
	}
	return "(" + strings.Join(quoted, ", ") + ")"
}

// Settle works out which numbers come from an .xcconfig file, given the build
// settings of the marked copy by configuration, target and key. SetNumbers then
// leaves those alone.
func (p *Project) Settle(s *Scheme, numbers []Number, settings map[string]map[string]map[string]string) {
	for i := range numbers {
		n := &numbers[i]
		n.elsewhere = map[place]string{}
		for _, target := range p.released(s.app) {
			for _, name := range p.unclear(target, n.Key) {
				value := settings[name][p.object(target).string("name")][n.Key]
				project := p.object(p.configuration(p.root(), name)).get("buildSettings").get(n.Key)
				if value != marker && (value != "" || project != nil) {
					n.elsewhere[place{target, name}] = value
				}
			}
		}
	}
}

// Kept lists where SetNumbers leaves n alone although it isn't the new number.
func (p *Project) Kept(s *Scheme, n Number) []Kept {
	var found []Kept
	for _, target := range p.released(s.app) {
		k := Kept{Target: p.object(target).string("name")}
		for _, id := range p.configurations(target) {
			name := p.object(id).string("name")
			if value, ok := n.elsewhere[place{target, name}]; ok && value != n.To {
				k.Configurations = append(k.Configurations, name)
			}
		}
		if len(k.Configurations) > 0 {
			found = append(found, k)
		}
	}
	return found
}
