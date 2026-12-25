package xcode

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"html"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Want is a scheme as it should be.
type Want struct {
	Name     string
	AppName  string // "" keeps the name the app has
	BundleID string
}

// Change is one difference that Apply made.
type Change struct {
	Scheme   string // "" for the signing team
	Field    Field
	From, To string // for an added scheme, To is its bundle ID
}

// Field is what a Change is about.
type Field int

const (
	Team Field = iota
	Added
	BundleID
	AppName
)

// Result says what Apply did and what it left alone.
type Result struct {
	Changes   []Change
	Unchanged []string // schemes that already matched
	Unlisted  []string // schemes that are in the project but weren't asked for
	Manual    []string // target configurations with manual signing, left alone
	Hidden    []string // app names that won't show, and why
}

// Apply makes the project match the wanted team and schemes, in memory. An empty
// team leaves signing alone. Schemes that aren't wanted are never removed.
func (p *Project) Apply(team string, wants []Want) (Result, error) {
	var r Result
	if err := p.checkConflicts(wants); err != nil {
		return r, err
	}

	// New schemes start as copies, so existing ones are brought up to date first.
	for _, w := range wants {
		s := p.scheme(w.Name)
		if s == nil {
			continue
		}
		before := len(r.Changes)
		if from := p.AppName(s); w.AppName != "" && w.AppName != from {
			if err := p.changeAppName(s, w.AppName, wants); err != nil {
				return r, err
			}
			r.Changes = append(r.Changes, Change{w.Name, AppName, from, w.AppName})
		}
		if from := p.BundleID(s); from != w.BundleID {
			if err := p.changeBundleID(s, w.BundleID, wants); err != nil {
				return r, err
			}
			r.Changes = append(r.Changes, Change{w.Name, BundleID, from, w.BundleID})
		}
		if len(r.Changes) == before {
			r.Unchanged = append(r.Unchanged, w.Name)
		}
	}
	existing := slices.Clone(p.Schemes)
	for _, w := range wants {
		if p.scheme(w.Name) != nil {
			continue
		}
		template, err := p.template(w.Name, wants, existing)
		if err != nil {
			return r, err
		}
		if err := p.addScheme(w, template); err != nil {
			return r, err
		}
		r.Changes = append(r.Changes, Change{Scheme: w.Name, Field: Added, To: w.BundleID})
	}

	if team != "" {
		from := p.Team()
		changed, manual, err := p.setTeam(team)
		if err != nil {
			return r, err
		}
		r.Manual = manual
		if changed {
			r.Changes = slices.Insert(r.Changes, 0, Change{Field: Team, From: from, To: team})
		}
	}
	for _, w := range wants {
		if w.AppName == "" {
			continue
		}
		if hidden := p.fixedName(p.scheme(w.Name), w.AppName); hidden != "" {
			r.Hidden = append(r.Hidden, hidden)
		}
	}
	for _, s := range existing {
		if !slices.ContainsFunc(wants, func(w Want) bool { return w.Name == s.Name }) {
			r.Unlisted = append(r.Unlisted, s.Name)
		}
	}
	return r, nil
}

// Save writes the changed files.
func (p *Project) Save() error {
	old, err := os.ReadFile(p.file())
	if err != nil {
		return err
	}
	if string(old) != p.doc.text {
		if err := replaceFile(p.file(), p.doc.text); err != nil {
			return err
		}
	}
	for _, s := range p.Schemes {
		if !s.unsaved {
			continue
		}
		file := p.schemeFile(s.Name)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			return err
		}
		if err := replaceFile(file, s.text); err != nil {
			return err
		}
		s.unsaved = false
	}
	return nil
}

// replaceFile swaps in the new text in one step, so a crash can't leave half a file.
func replaceFile(path, text string) error {
	mode := fs.FileMode(0o644)
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".rampe-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.WriteString(text)
	if err := errors.Join(err, tmp.Chmod(mode), tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func (p *Project) scheme(name string) *Scheme {
	for _, s := range p.Schemes {
		if s.Name == name {
			return s
		}
	}
	return nil
}

// checkConflicts finds schemes that share a configuration, which holds only one
// bundle ID and app name, but want different ones.
func (p *Project) checkConflicts(wants []Want) error {
	type place struct{ app, configuration string }
	claims := map[place]Want{}
	for _, w := range wants {
		s := p.scheme(w.Name)
		if s == nil {
			continue
		}
		at := place{s.app, s.archive}
		if other, ok := claims[at]; ok && other.BundleID != w.BundleID {
			return fmt.Errorf("%s and %s can't have different bundle IDs, because both archive with the %s configuration in Xcode",
				other.Name, w.Name, s.archive)
		}
		if other, ok := claims[at]; ok && other.AppName != "" && w.AppName != "" && other.AppName != w.AppName {
			return fmt.Errorf("%s and %s can't have different names, because both archive with the %s configuration in Xcode",
				other.Name, w.Name, s.archive)
		}
		claims[at] = w
	}
	return nil
}

// changeBundleID updates the configurations of s that have its current bundle ID.
// Others, such as a Debug configuration with its own ID, stay as they are.
func (p *Project) changeBundleID(s *Scheme, bundleID string, wants []Want) error {
	from := p.BundleID(s)
	for _, name := range s.configurations() {
		if name != s.archive && (p.setting(s.app, name, bundleIDKey) != from || p.archivedByOther(s, name, wants)) {
			continue
		}
		if err := p.setBundleID(s.app, name, from, bundleID, wants); err != nil {
			return err
		}
	}
	return nil
}

// changeAppName updates the configurations of s that have its current name.
func (p *Project) changeAppName(s *Scheme, name string, wants []Want) error {
	from := p.AppName(s)
	for _, configuration := range s.configurations() {
		if configuration != s.archive && (p.appName(s.app, configuration) != from || p.archivedByOther(s, configuration, wants)) {
			continue
		}
		if err := p.setAppName(s.app, configuration, name); err != nil {
			return err
		}
	}
	return nil
}

func (p *Project) archivedByOther(s *Scheme, configuration string, wants []Want) bool {
	return slices.ContainsFunc(wants, func(w Want) bool {
		other := p.scheme(w.Name)
		return other != nil && other != s && other.app == s.app && other.archive == configuration
	})
}

// setBundleID changes an app's bundle ID in one configuration. The IDs of its
// extensions and tests start with the app's ID, so they change with it. Other apps
// that one of the wanted schemes builds keep theirs.
func (p *Project) setBundleID(app, configuration, from, to string, wants []Want) error {
	if err := p.set(app, configuration, bundleIDKey, to); err != nil {
		return err
	}
	if from == "" {
		return nil
	}
	for _, target := range p.targets() {
		wanted := slices.ContainsFunc(wants, func(w Want) bool {
			s := p.scheme(w.Name)
			return s != nil && s.app == target
		})
		if target == app || wanted {
			continue
		}
		id := p.configuration(p.object(target), configuration)
		rest, ok := strings.CutPrefix(p.object(id).get("buildSettings").string(bundleIDKey), from+".")
		if ok {
			if err := p.set(target, configuration, bundleIDKey, to+"."+rest); err != nil {
				return err
			}
		}
	}
	return nil
}

// set changes a target's own setting, if it has that configuration.
func (p *Project) set(target, configuration, key, value string) error {
	id := p.configuration(p.object(target), configuration)
	settings := p.object(id).get("buildSettings")
	if settings == nil {
		return fmt.Errorf("%s has no %s configuration", p.object(target).string("name"), configuration)
	}
	return p.doc.set(settings, key, value)
}

// template picks the scheme that a new one is copied from: the one whose name it
// extends, as in "MyApp Dev", or else the first wanted scheme that exists.
func (p *Project) template(name string, wants []Want, existing []*Scheme) (*Scheme, error) {
	var best *Scheme
	for _, s := range existing {
		if strings.HasPrefix(name, s.Name) && (best == nil || len(s.Name) > len(best.Name)) {
			best = s
		}
	}
	if best != nil {
		return best, nil
	}
	if len(p.apps()) > 1 {
		return nil, fmt.Errorf("can't tell which app the new scheme %s is for; start its name with one of the existing schemes", name)
	}
	for _, w := range wants {
		for _, s := range existing {
			if s.Name == w.Name {
				return s, nil
			}
		}
	}
	return existing[0], nil
}

func (p *Project) addScheme(w Want, template *Scheme) error {
	if _, err := os.Stat(p.schemeFile(w.Name)); err == nil {
		return fmt.Errorf("the project already has a scheme named %s, but it doesn't build an app", w.Name)
	}
	// Xcode stops making up default schemes once a project has a shared one.
	if !p.shared {
		for _, s := range p.Schemes {
			s.unsaved = true
		}
		p.shared = true
	}

	from := p.BundleID(template)
	renamed := map[string]string{}
	for _, name := range template.configurations() {
		copied := strings.TrimSuffix(name, " "+template.Name) + " " + w.Name
		if err := p.copyConfiguration(name, copied); err != nil {
			return err
		}
		if err := p.setBundleID(template.app, copied, from, w.BundleID, nil); err != nil {
			return err
		}
		if w.AppName != "" && w.AppName != p.appName(template.app, copied) {
			if err := p.setAppName(template.app, copied, w.AppName); err != nil {
				return err
			}
		}
		renamed[name] = copied
	}

	text := configurationAttribute.ReplaceAllStringFunc(template.text, func(match string) string {
		m := configurationAttribute.FindStringSubmatch(match)
		return m[1] + html.EscapeString(renamed[html.UnescapeString(m[2])]) + `"`
	})
	p.Schemes = append(p.Schemes, &Scheme{Name: w.Name, app: template.app, archive: renamed[template.archive], text: text, unsaved: true})
	return nil
}

// copyConfiguration copies a build configuration in the project and in every
// target, except where one with the new name exists.
func (p *Project) copyConfiguration(name, copied string) error {
	owners := append([]string{p.doc.root.string("rootObject")}, p.targets()...)
	for _, owner := range owners {
		source := p.configuration(p.object(owner), name)
		if source == "" || p.configuration(p.object(owner), copied) != "" {
			continue
		}
		id := p.newID(source + copied)
		if err := p.doc.duplicate(p.objects(), source, id, copied); err != nil {
			return err
		}
		if err := p.doc.set(p.object(id), "name", copied); err != nil {
			return err
		}
		list := p.object(p.object(owner).string("buildConfigurationList")).get("buildConfigurations")
		if err := p.doc.appendRef(list, id, copied); err != nil {
			return err
		}
	}
	return nil
}

// newID derives an unused object ID from seed, so the same change always gives
// the same file.
func (p *Project) newID(seed string) string {
	for {
		id := fmt.Sprintf("%X", sha256.Sum256([]byte(seed)))[:24]
		if p.object(id) == nil {
			return id
		}
		seed = id
	}
}

// setTeam turns on automatic signing with team in every target. It leaves
// configurations with manual signing alone and returns their names.
func (p *Project) setTeam(team string) (changed bool, manual []string, err error) {
	before := p.doc.text
	for _, target := range p.targets() {
		list := p.object(p.object(target).string("buildConfigurationList"))
		for _, id := range list.strings("buildConfigurations") {
			name := p.object(id).string("name")
			if p.setting(target, name, styleKey) == "Manual" {
				manual = append(manual, p.object(target).string("name")+" "+name)
				continue
			}
			values := map[string]string{teamKey: team, styleKey: "Automatic"}
			// "-" signs the app to run on this Mac only, without the team.
			if p.setting(target, name, identityKey) == "-" {
				values[identityKey] = "Apple Development"
			}
			// Values can also be set for one platform, as in KEY[sdk=macosx*].
			for _, e := range p.object(id).get("buildSettings").entries {
				if strings.HasPrefix(e.key.str, teamKey+"[") {
					values[e.key.str] = team
				}
				if strings.HasPrefix(e.key.str, identityKey+"[") && e.value.str == "-" {
					values[e.key.str] = "Apple Development"
				}
			}
			for key, value := range values {
				if p.setting(target, name, key) == value {
					continue
				}
				if err := p.set(target, name, key, value); err != nil {
					return false, nil, err
				}
			}
		}
	}
	return p.doc.text != before, manual, nil
}
