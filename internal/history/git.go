package history

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

type Repo struct {
	Dir string
}

func Ensure(dir string) (*Repo, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, fmt.Errorf("resolve output directory: %w", err)
	}
	if err := os.MkdirAll(abs, 0o755); err != nil {
		return nil, fmt.Errorf("create output directory: %w", err)
	}
	repo := &Repo{Dir: abs}
	gitPath := filepath.Join(abs, ".git")
	if _, err := os.Stat(gitPath); os.IsNotExist(err) {
		if _, err := repo.run("init", "-b", "main"); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, fmt.Errorf("inspect output Git repository: %w", err)
	}

	top, err := repo.run("rev-parse", "--show-toplevel")
	if err != nil {
		return nil, fmt.Errorf("output contains an invalid Git repository: %w", err)
	}
	resolvedTop, err := filepath.EvalSymlinks(strings.TrimSpace(top))
	if err != nil {
		return nil, fmt.Errorf("resolve Git root: %w", err)
	}
	resolvedDir, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return nil, fmt.Errorf("resolve output directory: %w", err)
	}
	if resolvedTop != resolvedDir {
		return nil, fmt.Errorf("refusing to use parent Git repository %s; output must have its own .git directory", resolvedTop)
	}
	remotes, err := repo.run("remote")
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(remotes) != "" {
		return nil, fmt.Errorf("output repository has remotes configured (%s); remove them before syncing", strings.Join(strings.Fields(remotes), ", "))
	}
	for key, value := range map[string]string{
		"user.name":  "Canvas Scraper",
		"user.email": "canvas-scraper@localhost",
	} {
		if _, err := repo.run("config", "--local", key, value); err != nil {
			return nil, err
		}
	}
	return repo, nil
}

func (r *Repo) StateDir() string {
	return filepath.Join(r.Dir, ".git", "canvas-scraper")
}

func (r *Repo) Commit(now time.Time) (hash string, committed bool, err error) {
	if _, err := r.run("add", "--all", "--", "."); err != nil {
		return "", false, err
	}
	staged, err := r.run("diff", "--cached", "--name-only", "--")
	if err != nil {
		return "", false, fmt.Errorf("check staged changes: %w", err)
	}
	if strings.TrimSpace(staged) == "" {
		return "", false, nil
	}
	message := "Canvas sync " + now.Format(time.RFC3339)
	if _, err := r.run("commit", "-m", message); err != nil {
		return "", false, err
	}
	hash, err = r.run("rev-parse", "--short", "HEAD")
	return strings.TrimSpace(hash), true, err
}

func (r *Repo) Diff(from, to string) (string, error) {
	if from == "" && to == "" {
		hasParent, _ := r.run("rev-parse", "--verify", "HEAD^")
		if strings.TrimSpace(hasParent) == "" {
			return r.run("show", "--no-ext-diff", "--format=fuller", "--stat", "--patch", "HEAD")
		}
		from, to = "HEAD^", "HEAD"
	} else if from == "" {
		from = "HEAD"
	}
	args := []string{"diff", "--no-ext-diff", "--text"}
	args = append(args, from)
	if to != "" {
		args = append(args, to)
	}
	args = append(args, "--")
	return r.run(args...)
}

func (r *Repo) Log(max int) (string, error) {
	if max <= 0 {
		max = 20
	}
	return r.run("log", fmt.Sprintf("-%d", max), "--date=iso", "--pretty=format:%h %ad %s", "--stat")
}

func (r *Repo) Status() (string, error) {
	return r.run("status", "--short")
}

func (r *Repo) run(args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-C", r.Dir}, args...)...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		message := strings.TrimSpace(stderr.String())
		if message == "" {
			message = strings.TrimSpace(stdout.String())
		}
		return stdout.String(), fmt.Errorf("git %s: %s: %w", strings.Join(args, " "), message, err)
	}
	return stdout.String(), nil
}
