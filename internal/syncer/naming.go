package syncer

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

var whitespace = regexp.MustCompile(`\s+`)

func safeSegment(value string) string {
	value = strings.Map(func(r rune) rune {
		switch {
		case r == '\t' || r == '\n' || r == '\r':
			return ' '
		case r < 32 || r == 127:
			return -1
		case strings.ContainsRune(`/\\:*?"<>|`, r):
			return '-'
		default:
			return r
		}
	}, value)
	value = whitespace.ReplaceAllString(strings.TrimSpace(value), " ")
	value = strings.Trim(value, ". ")
	if value == "" || value == "." || value == ".." {
		value = "untitled"
	}
	const maxBytes = 120
	if len(value) > maxBytes {
		value = value[:maxBytes]
		for !utf8.ValidString(value) {
			value = value[:len(value)-1]
		}
		value = strings.TrimRightFunc(value, unicode.IsSpace)
	}
	return value
}

func coursePath(name string, id int64) string {
	return filepath.Join("courses", fmt.Sprintf("%s [course-%d]", safeSegment(name), id))
}

func modulePath(courseDir string, position int, name string, id int64) string {
	return filepath.Join(courseDir, "modules", fmt.Sprintf("%03d %s [module-%d]", position, safeSegment(name), id))
}

func itemPath(moduleDir string, position int, title, kind string, id int64, extension string) string {
	return filepath.Join(moduleDir, fmt.Sprintf("%03d %s [%s-%d]%s", position, safeSegment(title), kind, id, extension))
}

func filePath(dir, name string, id int64, markdown bool) string {
	name = safeSegment(name)
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	if markdown {
		ext = ".md"
	}
	return filepath.Join(dir, fmt.Sprintf("%s [file-%d]%s", base, id, ext))
}
