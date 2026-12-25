// Package config reads and writes rampe.yml, the file that describes an app's
// schemes and signing.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"go.yaml.in/yaml/v3"
)

// FileName is the name of Rampe's configuration file.
const FileName = "rampe.yml"

// Config is the content of rampe.yml.
type Config struct {
	Team    string  `yaml:"team"`
	Schemes Schemes `yaml:"schemes"`
}

// Schemes keeps the order of the file, where each scheme is a key.
type Schemes []Scheme

// Scheme is one version of the app, such as dev or prod.
type Scheme struct {
	Name     string `yaml:"-"`
	AppName  string `yaml:"name,omitempty"`
	BundleID string `yaml:"bundle_id"`
}

var (
	teamID = regexp.MustCompile(`^[A-Z0-9]{10}$`)
	// Xcode variables such as $(PRODUCT_NAME) are allowed.
	bundleID = regexp.MustCompile(`^([A-Za-z0-9.-]|\$\([A-Za-z0-9_:]+\))+$`)
	// The names of schemes and apps are also file names.
	fileName = regexp.MustCompile(`^[^./\\:$\pC][^/\\:$\pC]*$`)
)

// Starter is the configuration for a folder without an Xcode project.
func Starter() Config {
	return Config{Schemes: Schemes{{"MyApp", "MyApp", "com.example.myapp"}}}
}

// CheckTeam returns an error if id doesn't look like an Apple team ID.
func CheckTeam(id string) error {
	if !teamID.MatchString(id) {
		return fmt.Errorf("%q is not an Apple team ID, which is 10 capital letters and digits", id)
	}
	return nil
}

// Check returns an error if Xcode couldn't use the scheme's names or bundle ID.
func (s Scheme) Check() error {
	switch {
	case !isFileName(s.Name):
		return fmt.Errorf("%q can't be a scheme name", s.Name)
	case s.AppName != "" && !isFileName(s.AppName):
		return fmt.Errorf("%q can't be an app name", s.AppName)
	case s.BundleID == "":
		return fmt.Errorf("%s needs a bundle_id", s.Name)
	case !bundleID.MatchString(s.BundleID):
		return fmt.Errorf("%q is not a bundle ID", s.BundleID)
	}
	return nil
}

func isFileName(name string) bool {
	return fileName.MatchString(name) && strings.TrimSpace(name) == name
}

// Load reads rampe.yml from dir.
func Load(dir string) (Config, error) {
	data, err := os.ReadFile(filepath.Join(dir, FileName))
	if errors.Is(err, fs.ErrNotExist) {
		return Config{}, fmt.Errorf("no %s in this folder; run rampe init to create one", FileName)
	}
	if err != nil {
		return Config{}, err
	}
	return parse(data)
}

func parse(data []byte) (Config, error) {
	var c Config
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&c); err != nil && !errors.Is(err, io.EOF) {
		return c, fmt.Errorf("can't read %s: %w", FileName, err)
	}
	if c.Team != "" {
		if err := CheckTeam(c.Team); err != nil {
			return c, fmt.Errorf("%s: %w", FileName, err)
		}
	}
	if len(c.Schemes) == 0 {
		return c, fmt.Errorf("%s has no schemes", FileName)
	}
	return c, nil
}

// Create writes c to a new rampe.yml in dir and returns what it wrote. It never
// overwrites an existing file.
func Create(dir string, c Config) ([]byte, error) {
	var out bytes.Buffer
	enc := yaml.NewEncoder(&out)
	enc.SetIndent(2)
	if err := enc.Encode(c); err != nil {
		return nil, err
	}

	file, err := os.OpenFile(filepath.Join(dir, FileName), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if errors.Is(err, fs.ErrExist) {
		return nil, fmt.Errorf("%s already exists; edit it, or delete it to start again", FileName)
	}
	if err != nil {
		return nil, err
	}
	_, err = file.Write(out.Bytes())
	return out.Bytes(), errors.Join(err, file.Close())
}

// MarshalYAML writes the schemes as a mapping from name to settings.
func (s Schemes) MarshalYAML() (any, error) {
	mapping := &yaml.Node{Kind: yaml.MappingNode}
	for _, scheme := range s {
		var key, value yaml.Node
		if err := errors.Join(key.Encode(scheme.Name), value.Encode(scheme)); err != nil {
			return nil, err
		}
		mapping.Content = append(mapping.Content, &key, &value)
	}
	return mapping, nil
}

// UnmarshalYAML reads the mapping and checks every scheme.
func (s *Schemes) UnmarshalYAML(mapping *yaml.Node) error {
	if mapping.Kind != yaml.MappingNode {
		return fmt.Errorf("line %d: schemes should list each scheme by name", mapping.Line)
	}
	seen := map[string]bool{}
	for i := 0; i < len(mapping.Content); i += 2 {
		key, value := mapping.Content[i], mapping.Content[i+1]
		scheme := Scheme{Name: key.Value}
		// Two names that differ only in case would be the same file on a Mac.
		if folded := strings.ToLower(scheme.Name); seen[folded] {
			return fmt.Errorf("line %d: %s is listed twice", key.Line, scheme.Name)
		} else {
			seen[folded] = true
		}
		if value.Kind == yaml.MappingNode {
			for j := 0; j < len(value.Content); j += 2 {
				if field := value.Content[j]; field.Value != "bundle_id" && field.Value != "name" {
					return fmt.Errorf("line %d: unknown setting %s in %s", field.Line, field.Value, scheme.Name)
				}
			}
		}
		if err := value.Decode(&scheme); err != nil {
			return err
		}
		if err := scheme.Check(); err != nil {
			return fmt.Errorf("line %d: %w", key.Line, err)
		}
		*s = append(*s, scheme)
	}
	return nil
}
