package syncer

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"canvas-scraper/internal/canvas"
)

type fakeAPI struct {
	file          canvas.File
	fileBody      string
	pageBody      string
	pageUpdated   string
	includeFile   bool
	includePage   bool
	downloadCalls int
}

func (f *fakeAPI) BaseURL() string { return "https://canvas.example" }
func (f *fakeAPI) Courses(context.Context) ([]canvas.Course, error) {
	return []canvas.Course{{ID: 7, Name: "Algorithms"}}, nil
}
func (f *fakeAPI) Course(context.Context, int64) (canvas.Course, error) {
	return canvas.Course{ID: 7, Name: "Algorithms"}, nil
}
func (f *fakeAPI) Modules(context.Context, int64) ([]canvas.Module, error) {
	return []canvas.Module{{ID: 10, Name: "Week One", Position: 1}}, nil
}
func (f *fakeAPI) ModuleItems(context.Context, int64, int64) ([]canvas.ModuleItem, error) {
	var items []canvas.ModuleItem
	if f.includePage {
		items = append(items, canvas.ModuleItem{ID: 100, Title: "Overview", Type: "Page", PageURL: "overview", Position: 1})
	}
	if f.includeFile {
		id := f.file.ID
		items = append(items, canvas.ModuleItem{ID: 101, Title: f.file.Name(), Type: "File", ContentID: &id, Position: 2})
	}
	return items, nil
}
func (f *fakeAPI) File(context.Context, int64) (canvas.File, error) { return f.file, nil }
func (f *fakeAPI) CourseFiles(context.Context, int64) ([]canvas.File, error) {
	if f.includeFile {
		return []canvas.File{f.file}, nil
	}
	return nil, nil
}
func (f *fakeAPI) Page(context.Context, int64, string) (canvas.Page, error) {
	body := f.pageBody
	return canvas.Page{PageID: 20, Title: "Overview", Body: &body, UpdatedAt: f.pageUpdated}, nil
}
func (f *fakeAPI) Assignment(context.Context, int64, int64) (canvas.Assignment, error) {
	return canvas.Assignment{}, fmt.Errorf("unexpected Assignment call")
}
func (f *fakeAPI) Download(context.Context, string) (io.ReadCloser, error) {
	f.downloadCalls++
	return io.NopCloser(strings.NewReader(f.fileBody)), nil
}

func TestIncrementalSyncConvertsMarkdownSkipsAndMoves(t *testing.T) {
	output := t.TempDir()
	manifest := filepath.Join(output, "state", "manifest.json")
	api := &fakeAPI{
		file:        canvas.File{ID: 30, DisplayName: "slides.pdf", URL: "https://canvas.example/files/30", Size: 3, UpdatedAt: "v1", ContentTypeSnake: "application/pdf"},
		fileBody:    "PDF",
		pageBody:    `<p>Hello <strong>world</strong>. <a href="/courses/7">Course</a></p><table><tr><th>A</th><th>B</th></tr><tr><td>1</td><td>2</td></tr></table>`,
		pageUpdated: "v1",
		includeFile: true,
		includePage: true,
	}

	first, err := New(api, output, manifest, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	stats, err := first.Run(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if stats.Downloaded != 1 || api.downloadCalls != 1 {
		t.Fatalf("first sync stats=%+v downloads=%d", stats, api.downloadCalls)
	}
	pagePath := filepath.Join(output, "courses", "Algorithms [course-7]", "modules", "001 Week One [module-10]", "001 Overview [page-20].md")
	page, err := os.ReadFile(pagePath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(page, []byte("**world**")) || !bytes.Contains(page, []byte("https://canvas.example/courses/7")) {
		t.Fatalf("unexpected Markdown:\n%s", page)
	}
	if !bytes.Contains(page, []byte("| A")) || !bytes.Contains(page, []byte("| 1")) {
		t.Fatalf("HTML table was not converted:\n%s", page)
	}

	api.file.DisplayName = "renamed.pdf"
	second, err := New(api, output, manifest, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	stats, err = second.Run(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if api.downloadCalls != 1 || stats.Moved != 1 || stats.Downloaded != 0 {
		t.Fatalf("incremental sync stats=%+v downloads=%d", stats, api.downloadCalls)
	}
	newFile := filepath.Join(output, "courses", "Algorithms [course-7]", "modules", "001 Week One [module-10]", "renamed [file-30].pdf")
	if _, err := os.Stat(newFile); err != nil {
		t.Fatalf("renamed file missing: %v", err)
	}
}

func TestSyncPrunesRemovedAssets(t *testing.T) {
	output := t.TempDir()
	manifest := filepath.Join(output, "state", "manifest.json")
	api := &fakeAPI{
		file:        canvas.File{ID: 30, DisplayName: "slides.pdf", URL: "https://canvas.example/files/30", Size: 3, UpdatedAt: "v1"},
		fileBody:    "PDF",
		pageBody:    "<p>Hello</p>",
		pageUpdated: "v1",
		includeFile: true,
		includePage: true,
	}
	first, _ := New(api, output, manifest, io.Discard)
	if _, err := first.Run(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	api.includeFile = false
	api.includePage = false
	second, _ := New(api, output, manifest, io.Discard)
	stats, err := second.Run(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if stats.Removed != 2 {
		t.Fatalf("removed = %d, want 2", stats.Removed)
	}
}
