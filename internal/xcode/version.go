package xcode

import "slices"

const (
	versionKey = "MARKETING_VERSION"
	buildKey   = "CURRENT_PROJECT_VERSION"
)

// Version is the version of the app that s archives, such as 1.2.0.
func (p *Project) Version(s *Scheme) string { return p.setting(s.app, s.archive, versionKey) }

// Build is the build number of the app that s archives.
func (p *Project) Build(s *Scheme) string { return p.setting(s.app, s.archive, buildKey) }

// Target is the name of the app target that s archives.
func (p *Project) Target(s *Scheme) string { return p.object(s.app).string("name") }

// IsMac says whether the app that s archives runs on macOS.
func (p *Project) IsMac(s *Scheme) bool { return p.isMac(s.app, s.archive) }

// SetNumbers changes the version and build number of the app that s archives, in
// memory. Every configuration with the old number changes, so that all schemes of
// the app keep counting together.
func (p *Project) SetNumbers(s *Scheme, version, build string) error {
	if err := p.setNumber(s, versionKey, p.Version(s), version); err != nil {
		return err
	}
	return p.setNumber(s, buildKey, p.Build(s), build)
}

func (p *Project) setNumber(s *Scheme, key, from, to string) error {
	if from == to {
		return nil
	}
	owners := []string{s.app}
	// Extensions need the app's numbers. Other apps have their own.
	for _, target := range p.targets() {
		if !slices.ContainsFunc(p.Schemes, func(s *Scheme) bool { return s.app == target }) {
			owners = append(owners, target)
		}
	}
	// The app takes a number it lacks from the project.
	own := p.object(p.configuration(p.object(s.app), s.archive)).get("buildSettings").get(key)
	if own == nil && from != "" {
		owners = append(owners, p.doc.root.string("rootObject"))
	}

	for _, owner := range owners {
		list := p.object(p.object(owner).string("buildConfigurationList"))
		for _, id := range list.strings("buildConfigurations") {
			settings := p.object(id).get("buildSettings")
			old := settings.get(key)
			missing := old == nil && from == "" && owner == s.app
			if settings == nil || !missing && (old == nil || old.str != from) {
				continue
			}
			if err := p.doc.set(settings, key, to); err != nil {
				return err
			}
		}
	}
	return nil
}
