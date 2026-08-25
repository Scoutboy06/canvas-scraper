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
	courses       []canvas.Course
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
	if f.courses != nil {
		return f.courses, nil
	}
	return []canvas.Course{{ID: 7, Name: "Algorithms"}}, nil
}
func (f *fakeAPI) Course(_ context.Context, id int64) (canvas.Course, error) {
	for _, course := range f.courses {
		if course.ID == id {
			return course, nil
		}
	}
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

func TestSelectCoursesIncludesOrExcludesByID(t *testing.T) {
	api := &fakeAPI{courses: []canvas.Course{{ID: 39010, Name: "Interfaces"}, {ID: 42, Name: "Algorithms"}}}
	var log bytes.Buffer
	runner, err := New(api, t.TempDir(), filepath.Join(t.TempDir(), "manifest.json"), &log)
	if err != nil {
		t.Fatal(err)
	}

	included, err := runner.selectCourses(context.Background(), CourseFilter{Include: []int64{39010}})
	if err != nil {
		t.Fatal(err)
	}
	if len(included) != 1 || included[0].ID != 39010 {
		t.Fatalf("included courses = %#v", included)
	}

	excluded, err := runner.selectCourses(context.Background(), CourseFilter{Exclude: []int64{39010}})
	if err != nil {
		t.Fatal(err)
	}
	if len(excluded) != 1 || excluded[0].ID != 42 {
		t.Fatalf("courses after exclusion = %#v", excluded)
	}
	if !strings.Contains(log.String(), "Skipping excluded course Interfaces (39010)") {
		t.Fatalf("missing exclusion log: %q", log.String())
	}

	if _, err := runner.selectCourses(context.Background(), CourseFilter{Include: []int64{1}, Exclude: []int64{2}}); err == nil {
		t.Fatal("expected mutually exclusive filter error")
	}
}

func TestPruneFilteredCoursesRemovesOnlyFilteredAssets(t *testing.T) {
	output := t.TempDir()
	api := &fakeAPI{}
	runner, err := New(api, output, filepath.Join(t.TempDir(), "manifest.json"), io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	keepPath := filepath.Join("courses", "keep.md")
	removePath := filepath.Join("courses", "remove.md")
	for _, relative := range []string{keepPath, removePath} {
		absolute := filepath.Join(output, relative)
		if err := os.MkdirAll(filepath.Dir(absolute), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(absolute, []byte(relative), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	runner.manifest.Assets["keep"] = &Asset{CourseID: 39010, Path: keepPath}
	runner.manifest.Assets["remove"] = &Asset{CourseID: 42, Path: removePath}

	if err := runner.pruneFilteredCourses(CourseFilter{Include: []int64{39010}, Prune: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(output, keepPath)); err != nil {
		t.Fatalf("whitelisted asset was removed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(output, removePath)); !os.IsNotExist(err) {
		t.Fatalf("filtered asset still exists: %v", err)
	}
	if runner.stats.Removed != 1 || runner.manifest.Assets["remove"] != nil {
		t.Fatalf("unexpected prune result: stats=%+v assets=%v", runner.stats, runner.manifest.Assets)
	}
}

func TestPruneFilteredCoursesBlacklist(t *testing.T) {
	output := t.TempDir()
	runner, err := New(&fakeAPI{}, output, filepath.Join(t.TempDir(), "manifest.json"), io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	excludedPath := filepath.Join("courses", "excluded.md")
	allowedPath := filepath.Join("courses", "allowed.md")
	for _, relative := range []string{excludedPath, allowedPath} {
		absolute := filepath.Join(output, relative)
		if err := os.MkdirAll(filepath.Dir(absolute), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(absolute, []byte(relative), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	runner.manifest.Assets["excluded"] = &Asset{CourseID: 39010, Path: excludedPath}
	runner.manifest.Assets["allowed"] = &Asset{CourseID: 42, Path: allowedPath}

	if err := runner.pruneFilteredCourses(CourseFilter{Exclude: []int64{39010}, Prune: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(output, excludedPath)); !os.IsNotExist(err) {
		t.Fatalf("blacklisted asset still exists: %v", err)
	}
	if _, err := os.Stat(filepath.Join(output, allowedPath)); err != nil {
		t.Fatalf("allowed asset was removed: %v", err)
	}
}
