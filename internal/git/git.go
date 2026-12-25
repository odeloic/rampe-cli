// Package git runs the few git commands that a release needs.
package git

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
)

// Repo is a git repository.
type Repo struct{ dir string }

// Open returns the repository that dir is in, or nil if the project doesn't use
// git or git isn't installed.
func Open(dir string) (*Repo, error) {
	r := &Repo{dir}
	_, err := r.run("rev-parse", "--show-toplevel")
	switch {
	case err == nil:
		return r, nil
	case errors.Is(err, exec.ErrNotFound), strings.Contains(err.Error(), "not a git repository"):
		return nil, nil
	}
	return nil, err
}

// Changes lists the uncommitted changes as git status does, new files included.
func (r *Repo) Changes() ([]string, error) {
	out, err := r.run("status", "--porcelain")
	if err != nil || out == "" {
		return nil, err
	}
	return strings.Split(out, "\n"), nil
}

// Head is the current commit.
func (r *Repo) Head() (string, error) { return r.run("rev-parse", "HEAD") }

// CheckNewTag returns an error if name is taken or can't be a tag.
func (r *Repo) CheckNewTag(name string) error {
	if _, err := r.run("check-ref-format", "refs/tags/"+name); err != nil {
		return fmt.Errorf("git can't have a tag named %s", name)
	}
	if _, err := r.run("rev-parse", "--quiet", "--verify", "refs/tags/"+name); err == nil {
		return fmt.Errorf("the git tag %s already exists", name)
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
