// Package git runs the few git commands that a release needs.
package git

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Repo is a git repository.
type Repo struct{ dir, root string }

// Open returns the repository that dir is in, or nil if the project doesn't use
// git or git isn't installed.
func Open(dir string) (*Repo, error) {
	r := &Repo{dir: dir}
	root, err := r.run("rev-parse", "--show-toplevel")
	switch {
	case err == nil:
		r.root = root
		return r, nil
	case errors.Is(err, exec.ErrNotFound), strings.Contains(err.Error(), "not a git repository"):
		return nil, nil
	}
	return nil, err
}

// Changes lists the uncommitted changes as git status does, new files included.
// It leaves out new files for which ignore, given their full path, is true.
func (r *Repo) Changes(ignore func(path string) bool) ([]string, error) {
	// The person's own settings may hide new files. With -z, names have no quotes.
	out, err := r.run("status", "--porcelain", "--untracked-files=normal", "-z")
	if err != nil {
		return nil, err
	}
	var changes []string
	entries := fields(out)
	for i := 0; i < len(entries); i++ {
		change := entries[i]
		path, untracked := strings.CutPrefix(change, "?? ")
		switch {
		case untracked:
			left, err := r.untracked(path, ignore)
			if err != nil {
				return nil, err
			}
			changes = append(changes, left...)
			continue
		case strings.ContainsAny(change[:2], "RC") && i+1 < len(entries):
			// The old name of a renamed file comes after the new one.
			i++
			change = change[:3] + entries[i] + " -> " + change[3:]
		}
		changes = append(changes, change)
	}
	return changes, nil
}

// untracked lists what is new at path, which git status gives as only a folder
// when everything in it is new.
func (r *Repo) untracked(path string, ignore func(string) bool) ([]string, error) {
	files := []string{path}
	if strings.HasSuffix(path, "/") {
		out, err := r.run("ls-files", "--others", "--exclude-standard", "--full-name", "-z", "--", ":(top,literal)"+path)
		if err != nil {
			return nil, err
		}
		files = fields(out)
	}
	left := slices.DeleteFunc(slices.Clone(files), func(f string) bool { return ignore(filepath.Join(r.root, f)) })
	if len(left) == len(files) {
		left = []string{path}
	}
	for i := range left {
		left[i] = "?? " + left[i]
	}
	return left, nil
}

// fields splits what git prints with -z.
func fields(out string) []string {
	return strings.FieldsFunc(out, func(c rune) bool { return c == 0 })
}

// Head is the current commit.
func (r *Repo) Head() (string, error) { return r.run("rev-parse", "HEAD") }

// CheckNewTag returns an error if name is taken or can't be a tag.
func (r *Repo) CheckNewTag(name string) error {
	_, err := r.run("check-ref-format", "refs/tags/"+name)
	// git tag refuses these two as well.
	if err != nil || strings.HasPrefix(name, "-") || name == "HEAD" {
		return fmt.Errorf("git can't have a tag named %q", name)
	}
	tags, err := r.run("for-each-ref", "--format=%(refname)", "refs/tags")
	if err != nil {
		return err
	}
	for ref := range strings.Lines(tags) {
		taken := strings.TrimPrefix(strings.TrimSpace(ref), "refs/tags/")
		if taken == name {
			return fmt.Errorf("the git tag %s already exists", name)
		}
		// Git may store tags as files, so one can't be a folder of another.
		if strings.HasPrefix(taken, name+"/") || strings.HasPrefix(name, taken+"/") {
			return fmt.Errorf("git can't have a tag named %s next to the tag %s", name, taken)
		}
	}
	return nil
}

// Tracks says whether path is in git, or has anything in git if it's a folder.
func (r *Repo) Tracks(path string) bool {
	out, err := r.run("ls-files", "--", path)
	return err == nil && out != ""
}

// Commit commits only the file at path.
func (r *Repo) Commit(path, message string) error {
	_, err := r.run("commit", "--quiet", "-m", message, "--", path)
	return err
}

// Tag tags the current commit.
func (r *Repo) Tag(name, message string) error {
	_, err := r.run("tag", "--annotate", "-m", message, name)
	return err
}

func (r *Repo) run(args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = r.dir
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	// A commit may need the terminal, for example to sign.
	cmd.Stdin = os.Stdin
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if text := strings.TrimSpace(stderr.String()); text != "" {
			return "", fmt.Errorf("git %s: %s", args[0], text)
		}
		return "", fmt.Errorf("git %s: %w", args[0], err)
	}
	return strings.TrimRight(string(out), "\n"), nil
}

var (
	notInName = regexp.MustCompile(`[^\pL\pN._+-]+`)
	dots      = regexp.MustCompile(`\.{2,}`)
)

// SafeName replaces what a tag or a file name can't hold.
func SafeName(text string) string {
	return dots.ReplaceAllString(notInName.ReplaceAllString(text, "-"), ".")
}
