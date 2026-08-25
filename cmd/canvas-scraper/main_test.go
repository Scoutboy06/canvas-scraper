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

func TestCourseFilterFromFlags(t *testing.T) {
	tests := []struct {
		name      string
		legacy    string
		include   string
		exclude   string
		legacySet bool
		wantIn    []int64
		wantOut   []int64
		wantPrune bool
		wantErr   bool
	}{
		{name: "default all", legacy: "all"},
		{name: "legacy selection", legacy: "12,34", legacySet: true, wantIn: []int64{12, 34}},
		{name: "whitelist", legacy: "all", include: "39010, 42", wantIn: []int64{39010, 42}, wantPrune: true},
		{name: "blacklist", legacy: "all", exclude: "39010", wantOut: []int64{39010}, wantPrune: true},
		{name: "conflict", legacy: "12", include: "34", legacySet: true, wantErr: true},
		{name: "both filters", legacy: "all", include: "12", exclude: "34", wantErr: true},
		{name: "all not an id", legacy: "all", include: "all", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			filter, err := courseFilterFromFlags(tt.legacy, tt.include, tt.exclude, tt.legacySet)
			if (err != nil) != tt.wantErr {
				t.Fatalf("error = %v", err)
			}
			if tt.wantErr {
				return
			}
			if !equalIDs(filter.Include, tt.wantIn) || !equalIDs(filter.Exclude, tt.wantOut) || filter.Prune != tt.wantPrune {
				t.Fatalf("filter = %+v", filter)
			}
		})
	}
}

func equalIDs(a, b []int64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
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
