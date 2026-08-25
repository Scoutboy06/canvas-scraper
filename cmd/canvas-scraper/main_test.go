package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"canvas-scraper/internal/credentials"
)

func TestParseCourses(t *testing.T) {
	ids, err := parseCourses("12, 34,12")
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != 2 || ids[0] != 12 || ids[1] != 34 {
		t.Fatalf("unexpected IDs: %v", ids)
	}
	all, err := parseCourses("all")
	if err != nil || all != nil {
		t.Fatalf("all = %v, %v", all, err)
	}
}

func TestResolveTokenUsesImportedXDGToken(t *testing.T) {
	config := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", config)
	t.Setenv("CANVAS_TOKEN", "")
	path, err := credentials.StoreDefault("stored-token")
	if err != nil {
		t.Fatal(err)
	}
	if path != filepath.Join(config, "canvas-scraper", "token") {
		t.Fatalf("stored path = %q", path)
	}
	token, err := resolveToken("", "")
	if err != nil {
		t.Fatal(err)
	}
	if token != "stored-token" {
		t.Fatalf("token = %q", token)
	}
}

func TestAuthStatusAndPathDoNotRevealToken(t *testing.T) {
	config := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", config)
	if _, err := credentials.StoreDefault("do-not-print-me"); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if err := run([]string{"auth", "status"}, &stdout, &stderr); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(stdout.String(), "do-not-print-me") || !strings.Contains(stdout.String(), "secure file permissions") {
		t.Fatalf("unexpected status output: %q", stdout.String())
	}
	stdout.Reset()
	if err := run([]string{"auth", "path"}, &stdout, &stderr); err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(stdout.String()) != filepath.Join(config, "canvas-scraper", "token") {
		t.Fatalf("unexpected path output: %q", stdout.String())
	}
}
