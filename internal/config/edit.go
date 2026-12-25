package config

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/odeloic/rampe-cli/internal/file"
)

// Add puts a new scheme after the others in rampe.yml and returns the lines it
// added. The rest of the file, comments included, stays as it is.
func Add(dir string, s Scheme) (string, error) {
	if err := s.Check(); err != nil {
		return "", err
	}
	doc, err := open(dir)
	if err != nil {
		return "", err
	}
	for _, other := range doc.config.Schemes {
		if strings.EqualFold(other.Name, s.Name) {
			return "", fmt.Errorf("%s is already in %s", other.Name, FileName)
		}
	}

	last := len(doc.config.Schemes) - 1
	_, end := doc.span(last)
	added, err := doc.format(s, last)
	if err != nil {
		return "", err
	}
	if before := doc.lines[end-1]; !strings.HasSuffix(before, "\n") {
		doc.lines[end-1] = before + doc.newline()
	}
	doc.lines = slices.Insert(doc.lines, end, added)
	return added, doc.save(append(slices.Clone(doc.config.Schemes), s))
}

// Remove takes a scheme out of rampe.yml, along with the comment right above it.
func Remove(dir, name string) error {
	doc, err := open(dir)
	if err != nil {
		return err
	}
	var names []string
	for _, s := range doc.config.Schemes {
		names = append(names, s.Name)
	}
	i := slices.Index(names, name)
	if i < 0 {
		return fmt.Errorf("no scheme %q in %s, which has %s", name, FileName, strings.Join(names, ", "))
	}
	if len(names) == 1 {
		return fmt.Errorf("%s is the only scheme in %s, which needs at least one", name, FileName)
	}

	start, end := doc.span(i)
	// Don't leave two blank lines where the scheme was.
	if isBlank(doc.lines[start-1]) && (end == len(doc.lines) || isBlank(doc.lines[end])) {
		start--
	}
	doc.lines = slices.Delete(doc.lines, start, end)
	return doc.save(slices.Delete(slices.Clone(doc.config.Schemes), i, i+1))
}

// document is rampe.yml as text, with the place of each scheme in it.
type document struct {
	path    string
	lines   []string // with their line endings
	config  Config
	schemes []*yaml.Node // name and settings of each scheme in turn
}

func open(dir string) (*document, error) {
	c, err := Load(dir)
	if err != nil {
		return nil, err
	}
	// A linked file is changed where it really is.
	path, err := filepath.EvalSymlinks(filepath.Join(dir, FileName))
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var places struct {
		Schemes yaml.Node `yaml:"schemes"`
	}
	if err := yaml.Unmarshal(data, &places); err != nil {
		return nil, err
	}
	lines := slices.Collect(strings.Lines(string(data)))
	return &document{path, lines, c, places.Schemes.Content}, nil
}

// span is the range of lines that belong to scheme i, with the comments right
// above its name and the indented ones below its settings.
func (d *document) span(i int) (start, end int) {
	key := d.schemes[2*i]
	start, end = key.Line-1, lastLine(d.schemes[2*i+1])
	for start > 0 && commentIndent(d.lines[start-1]) == key.Column-1 {
		start--
	}
	for end < len(d.lines) && commentIndent(d.lines[end]) > key.Column-1 {
		end++
	}
	return start, end
}

// format writes s with the same indentation as scheme i.
func (d *document) format(s Scheme, i int) (string, error) {
	key, value := d.schemes[2*i], d.schemes[2*i+1]
	step := 2
	if value.Kind == yaml.MappingNode && value.Line > key.Line {
		step = value.Column - key.Column
	}
	var out bytes.Buffer
	enc := yaml.NewEncoder(&out)
	enc.SetIndent(step)
	if err := enc.Encode(Schemes{s}); err != nil {
		return "", err
	}
	var text strings.Builder
	for line := range strings.Lines(out.String()) {
		text.WriteString(strings.Repeat(" ", key.Column-1) + strings.TrimSuffix(line, "\n") + d.newline())
	}
	return text.String(), nil
}

func (d *document) newline() string {
	if strings.HasSuffix(d.lines[0], "\r\n") {
		return "\r\n"
	}
	return "\n"
}

// save writes the edited lines, but only if they read back as the same team and
// the wanted schemes. YAML has forms that can't be edited line by line.
func (d *document) save(want Schemes) error {
	text := strings.Join(d.lines, "")
	got, err := parse([]byte(text))
	if err != nil || got.Team != d.config.Team || !slices.Equal(got.Schemes, want) {
		return fmt.Errorf("can't change %s without breaking its layout; edit it by hand", FileName)
	}
	return file.Replace(d.path, text)
}

func lastLine(n *yaml.Node) int {
	last := n.Line
	for _, child := range n.Content {
		last = max(last, lastLine(child))
	}
	return last
}

// commentIndent is the indentation of a line with only a comment, or -1.
func commentIndent(line string) int {
	text := strings.TrimLeft(line, " ")
	if !strings.HasPrefix(text, "#") {
		return -1
	}
	return len(line) - len(text)
}

func isBlank(line string) bool { return strings.TrimSpace(line) == "" }
