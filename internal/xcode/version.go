package xcode

import (
	"fmt"
	"slices"
	"strings"
)

const (
	versionKey = "MARKETING_VERSION"
	buildKey   = "CURRENT_PROJECT_VERSION"
)

// Number is a version or build number that a release changes.
type Number struct {
	Key      string // the build setting that holds it
	From, To string

	elsewhere map[place]string // the values that come from .xcconfig files
}

// Numbers lists the ones that differ from what Xcode works out for the app now.
// Only these are saved, so that a number from somewhere else than the project
// stays there.
func Numbers(oldVersion, version, oldBuild, build string) []Number {
	numbers := []Number{{Key: versionKey, From: oldVersion, To: version}, {Key: buildKey, From: oldBuild, To: build}}
	return slices.DeleteFunc(numbers, func(n Number) bool { return n.From == n.To })
}

// Number is the app's own or the project's value for a number's build setting, as
// it's written there.
func (p *Project) Number(s *Scheme, key string) string { return p.setting(s.app, s.archive, key) }

// Savable says whether the app takes n from the project's build settings, where
// SetNumbers can change it.
func (p *Project) Savable(s *Scheme, n Number) bool {
	_, elsewhere := n.elsewhere[place{s.app, s.archive}]
	return !elsewhere && p.Number(s, n.Key) == n.From
}

// Target is the name of the app target that s archives.
func (p *Project) Target(s *Scheme) string { return p.object(s.app).string("name") }

// ProductNames lists the names that the schemes' apps are built with.
func (p *Project) ProductNames() []string {
	var names []string
	for _, s := range p.Schemes {
		names = append(names, p.productName(s.app, s.archive))
	}
	return names
}

// IsMac says whether the app that s archives runs on macOS.
func (p *Project) IsMac(s *Scheme) bool { return p.isMac(s.app, s.archive) }

// SetNumbers changes numbers of the app that s archives, in memory. Every
// configuration with the old number changes, so that all schemes of the app keep
// counting together.
func (p *Project) SetNumbers(s *Scheme, numbers []Number) error {
	for _, n := range numbers {
		if now := p.Number(s, n.Key); now != n.From {
			return fmt.Errorf("%s changed from %q to %q during the release", n.Key, n.From, now)
		}
		if err := p.setNumber(s, n); err != nil {
			return err
		}
	}
	return nil
}

func (p *Project) setNumber(s *Scheme, n Number) error {
	// The app takes a number it lacks from the project.
	own := p.object(p.configuration(p.object(s.app), s.archive)).get("buildSettings").get(n.Key)
	if own == nil && n.From != "" && !p.splitsOtherApp(s.app, n) {
		project := p.doc.root.string("rootObject")
		for _, id := range p.configurations(project) {
			settings := p.object(id).get("buildSettings")
			if old := settings.get(n.Key); old != nil && old.str == n.From {
				if err := p.doc.set(settings, n.Key, n.To); err != nil {
					return err
				}
			}
		}
	}
	for _, target := range p.released(s.app) {
		if n.From == "" && target != s.app {
			continue
		}
		for _, id := range p.configurations(target) {
			name := p.object(id).string("name")
			if _, ok := n.elsewhere[place{target, name}]; ok {
				continue
			}
			// This also finds an old number from the project, which the target
			// would keep when only the app has its own.
			if p.object(id).get("buildSettings") == nil || p.setting(target, name, n.Key) != n.From {
				continue
			}
			if err := p.set(target, name, n.Key, n.To); err != nil {
				return err
			}
		}
	}
	return nil
}

// configurations lists the IDs of the build configurations of a target or the
// project.
func (p *Project) configurations(owner string) []string {
	return p.object(p.object(owner).string("buildConfigurationList")).strings("buildConfigurations")
}

// splitsOtherApp says whether a new number in the project would reach only some of
// the targets of another app, because the others have their own.
func (p *Project) splitsOtherApp(app string, n Number) bool {
	released := p.embedded(app)
	for _, other := range p.apps() {
		if slices.Contains(released, other) {
			continue
		}
		type use struct{ own, inherited bool }
		uses := map[string]use{} // by configuration
		for _, target := range p.embedded(other) {
			if slices.Contains(released, target) {
				continue
			}
			for _, id := range p.configurations(target) {
				name := p.object(id).string("name")
				u := uses[name]
				if p.object(id).get("buildSettings").get(n.Key) != nil {
					u.own = true
				} else if p.setting(target, name, n.Key) == n.From {
					u.inherited = true
				}
				if u.own && u.inherited {
					return true
				}
				uses[name] = u
			}
		}
	}
	return false
}

// embedded lists app and the targets it embeds or depends on, which need the same
// numbers.
func (p *Project) embedded(app string) []string {
	found := []string{app}
	for i := 0; i < len(found); i++ {
		for _, target := range p.dependencies(found[i]) {
			if !slices.Contains(found, target) {
				found = append(found, target)
			}
		}
	}
	return found
}

// released lists the targets that need app's numbers.
func (p *Project) released(app string) []string {
	return append(p.embedded(app), p.testsOf(app)...)
}

// testsOf lists the targets with tests of app.
func (p *Project) testsOf(app string) []string {
	return slices.DeleteFunc(p.targets(), func(target string) bool { return !p.tests(target, app) })
}

// dependencies lists the targets of this project that target depends on, or whose
// products it links or embeds.
func (p *Project) dependencies(target string) []string {
	var found []string
	for _, id := range p.object(target).strings("dependencies") {
		dependency := p.object(id)
		on := dependency.string("target")
		if on == "" {
			on = p.object(dependency.string("targetProxy")).string("remoteGlobalIDString")
		}
		found = append(found, on)
	}
	for _, phase := range p.object(target).strings("buildPhases") {
		for _, file := range p.object(phase).strings("files") {
			product := p.object(file).string("fileRef")
			for _, other := range p.targets() {
				if product != "" && p.object(other).string("productReference") == product {
					found = append(found, other)
				}
			}
		}
	}
	// Another project's targets aren't in this one.
	return slices.DeleteFunc(found, func(id string) bool { return !slices.Contains(p.targets(), id) })
}

// tests says whether target has unit or UI tests of app.
func (p *Project) tests(target, app string) bool {
	kind, ok := strings.CutPrefix(p.object(target).string("productType"), "com.apple.product-type.bundle.")
	if !ok || kind != "unit-test" && kind != "ui-testing" && kind != "ocunit-test" {
		return false
	}
	if slices.Contains(p.dependencies(target), app) {
		return true
	}
	for _, id := range p.configurations(target) {
		name := p.object(id).string("name")
		if p.setting(target, name, "TEST_TARGET_NAME") == p.object(app).string("name") ||
			strings.Contains(p.setting(target, name, "TEST_HOST"), "/"+p.productName(app, name)+".app/") {
			return true
		}
	}
	return false
}
