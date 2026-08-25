package history

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestEnsureCommitAndDiff(t *testing.T) {
	dir := t.TempDir()
	repo, err := Ensure(dir)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "note.md")
	if err := os.WriteFile(path, []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, committed, err := repo.Commit(time.Unix(1, 0)); err != nil || !committed {
		t.Fatalf("first commit: committed=%v err=%v", committed, err)
	}
	if err := os.WriteFile(path, []byte("two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, committed, err := repo.Commit(time.Unix(2, 0)); err != nil || !committed {
		t.Fatalf("second commit: committed=%v err=%v", committed, err)
	}
	diff, err := repo.Diff("", "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(diff, "-one") || !strings.Contains(diff, "+two") {
		t.Fatalf("unexpected diff:\n%s", diff)
	}
}

func TestEnsureRejectsRemotes(t *testing.T) {
	dir := t.TempDir()
	repo, err := Ensure(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.run("remote", "add", "origin", "https://example.invalid/repo.git"); err != nil {
		t.Fatal(err)
	}
	if _, err := Ensure(dir); err == nil || !strings.Contains(err.Error(), "remotes configured") {
		t.Fatalf("expected remote rejection, got %v", err)
	}
}
