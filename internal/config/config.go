// Package config writes rampe.yml, the file that describes an app's schemes
// and signing.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"go.yaml.in/yaml/v3"
)

// FileName is the name of Rampe's configuration file.
const FileName = "rampe.yml"

// Config is the content of rampe.yml.
type Config struct {
	Team    string            `yaml:"team"`
	Schemes map[string]Scheme `yaml:"schemes"`
}

// Scheme is one version of the app, such as dev or prod.
type Scheme struct {
	BundleID string `yaml:"bundle_id"`
}

// Starter is the configuration for a folder without an Xcode project.
func Starter() Config {
	return Config{Schemes: map[string]Scheme{"MyApp": {BundleID: "com.example.myapp"}}}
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
