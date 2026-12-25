package xcode

import (
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Scheme is a scheme that builds an app.
type Scheme struct {
	Name string

	app     string // the app target's ID
	archive string // the configuration it archives with
	text    string // the .xcscheme file
	unsaved bool
}

var configurationAttribute = regexp.MustCompile(`(buildConfiguration\s*=\s*")([^"]*)"`)

// configurations lists the build configurations s uses, the archive one first.
func (s *Scheme) configurations() []string {
	names := []string{s.archive}
	for _, m := range configurationAttribute.FindAllStringSubmatch(s.text, -1) {
		if name := html.UnescapeString(m[2]); !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return names
}

func (p *Project) schemeFile(name string) string {
	return filepath.Join(p.Path, "xcshareddata", "xcschemes", name+".xcscheme")
}

// readSchemes reads the shared schemes. When none builds an app, it lists the
// ones Xcode makes up itself, one for each app target.
func (p *Project) readSchemes() error {
	files, err := os.ReadDir(filepath.Dir(p.schemeFile("")))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	for _, f := range files {
		name, ok := strings.CutSuffix(f.Name(), ".xcscheme")
		if !ok {
			continue
		}
		data, err := os.ReadFile(p.schemeFile(name))
		if err != nil {
			return err
		}
		var content struct {
			Targets []struct {
				ID string `xml:"BlueprintIdentifier,attr"`
			} `xml:"BuildAction>BuildActionEntries>BuildActionEntry>BuildableReference"`
			Archive struct {
				Configuration string `xml:"buildConfiguration,attr"`
			} `xml:"ArchiveAction"`
		}
		if err := xml.Unmarshal(data, &content); err != nil {
			return fmt.Errorf("can't read %s: %w", f.Name(), err)
		}
		for _, t := range content.Targets {
			if p.isApp(t.ID) {
				s := &Scheme{Name: name, app: t.ID, archive: content.Archive.Configuration, text: string(data)}
				if s.archive == "" {
					s.archive = p.defaultConfiguration(t.ID)
				}
				p.Schemes = append(p.Schemes, s)
				break
			}
		}
	}

	slices.SortFunc(p.Schemes, func(a, b *Scheme) int { return strings.Compare(a.Name, b.Name) })

	p.shared = len(p.Schemes) > 0
	if !p.shared {
		for _, id := range p.apps() {
			p.Schemes = append(p.Schemes, p.defaultScheme(id))
		}
	}
	return nil
}

// defaultScheme is what Xcode uses for an app target that has no scheme.
func (p *Project) defaultScheme(app string) *Scheme {
	release := p.defaultConfiguration(app)
	debug := release
	if p.configuration(p.object(app), "Debug") != "" {
		debug = "Debug"
	}
	target := p.object(app)
	product := p.object(target.string("productReference")).string("path")
	if product == "" {
		product = target.string("name") + ".app"
	}
	reference := fmt.Sprintf(`<BuildableReference BuildableIdentifier = "primary" BlueprintIdentifier = "%s" BuildableName = "%s" BlueprintName = "%s" ReferencedContainer = "container:%s"/>`,
		app, html.EscapeString(product), html.EscapeString(target.string("name")), html.EscapeString(p.Name()))

	text := strings.NewReplacer("REFERENCE", reference, "DEBUG", html.EscapeString(debug), "RELEASE", html.EscapeString(release)).Replace(`<?xml version="1.0" encoding="UTF-8"?>
<Scheme version = "1.7">
   <BuildAction parallelizeBuildables = "YES" buildImplicitDependencies = "YES">
      <BuildActionEntries>
         <BuildActionEntry buildForTesting = "YES" buildForRunning = "YES" buildForProfiling = "YES" buildForArchiving = "YES" buildForAnalyzing = "YES">
            REFERENCE
         </BuildActionEntry>
      </BuildActionEntries>
   </BuildAction>
   <TestAction buildConfiguration = "DEBUG" selectedDebuggerIdentifier = "Xcode.DebuggerFoundation.Debugger.LLDB" selectedLauncherIdentifier = "Xcode.DebuggerFoundation.Launcher.LLDB" shouldUseLaunchSchemeArgsEnv = "YES" shouldAutocreateTestPlan = "YES"/>
   <LaunchAction buildConfiguration = "DEBUG" selectedDebuggerIdentifier = "Xcode.DebuggerFoundation.Debugger.LLDB" selectedLauncherIdentifier = "Xcode.DebuggerFoundation.Launcher.LLDB" launchStyle = "0" useCustomWorkingDirectory = "NO" ignoresPersistentStateOnLaunch = "NO" debugDocumentVersioning = "YES" debugServiceExtension = "internal" allowLocationSimulation = "YES">
      <BuildableProductRunnable runnableDebuggingMode = "0">
         REFERENCE
      </BuildableProductRunnable>
   </LaunchAction>
   <ProfileAction buildConfiguration = "RELEASE" shouldUseLaunchSchemeArgsEnv = "YES" savedToolIdentifier = "" useCustomWorkingDirectory = "NO" debugDocumentVersioning = "YES">
      <BuildableProductRunnable runnableDebuggingMode = "0">
         REFERENCE
      </BuildableProductRunnable>
   </ProfileAction>
   <AnalyzeAction buildConfiguration = "DEBUG"/>
   <ArchiveAction buildConfiguration = "RELEASE" revealArchiveInOrganizer = "YES"/>
</Scheme>
`)
	return &Scheme{Name: target.string("name"), app: app, archive: release, text: text}
}
