package syncer

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestSafeSegment(t *testing.T) {
	got := safeSegment("  lecture / one:\nnotes  ")
	if got != "lecture - one- notes" {
		t.Fatalf("safeSegment() = %q", got)
	}
}

func TestSafeSegmentTruncatesUTF8Safely(t *testing.T) {
	got := safeSegment(strings.Repeat("å", 100))
	if len(got) > 120 || !utf8.ValidString(got) {
		t.Fatalf("invalid truncation: bytes=%d valid=%v", len(got), utf8.ValidString(got))
	}
}

func TestFilePathKeepsExtension(t *testing.T) {
	if got := filePath("files", "lecture.final.pdf", 42, false); got != "files/lecture.final [file-42].pdf" {
		t.Fatalf("filePath() = %q", got)
	}
}
