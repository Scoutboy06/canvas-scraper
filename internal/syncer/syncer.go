package syncer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/JohannesKaufmann/html-to-markdown/v2/converter"
	"github.com/JohannesKaufmann/html-to-markdown/v2/plugin/base"
	"github.com/JohannesKaufmann/html-to-markdown/v2/plugin/commonmark"
	"github.com/JohannesKaufmann/html-to-markdown/v2/plugin/table"

	"canvas-scraper/internal/canvas"
)

var fileReference = regexp.MustCompile(`(?i)/files/(\d+)`)

type API interface {
	BaseURL() string
	Courses(context.Context) ([]canvas.Course, error)
	Course(context.Context, int64) (canvas.Course, error)
	Modules(context.Context, int64) ([]canvas.Module, error)
	ModuleItems(context.Context, int64, int64) ([]canvas.ModuleItem, error)
	File(context.Context, int64) (canvas.File, error)
	CourseFiles(context.Context, int64) ([]canvas.File, error)
	Page(context.Context, int64, string) (canvas.Page, error)
	Assignment(context.Context, int64, int64) (canvas.Assignment, error)
	Download(context.Context, string) (io.ReadCloser, error)
}

type Stats struct {
	Courses    int
	Downloaded int
	Skipped    int
	Written    int
	Moved      int
	Removed    int
	Warnings   int
}

type CourseFilter struct {
	Include []int64
	Exclude []int64
	Prune   bool
}

type Runner struct {
	client    API
	output    string
	manifest  *Manifest
	log       io.Writer
	seen      map[string]bool
	stats     Stats
	converter *converter.Converter
}

func New(client API, output, manifestPath string, log io.Writer) (*Runner, error) {
	abs, err := filepath.Abs(output)
	if err != nil {
		return nil, fmt.Errorf("resolve output path: %w", err)
	}
	manifest, err := LoadManifest(manifestPath)
	if err != nil {
		return nil, err
	}
	instance := strings.TrimRight(client.BaseURL(), "/")
	if manifest.InstanceURL != "" && manifest.InstanceURL != instance && len(manifest.Assets) > 0 {
		return nil, fmt.Errorf("output belongs to Canvas instance %s, not %s", manifest.InstanceURL, instance)
	}
	manifest.InstanceURL = instance
	markdown := converter.NewConverter(converter.WithPlugins(
		base.NewBasePlugin(),
		commonmark.NewCommonmarkPlugin(),
		table.NewTablePlugin(),
	))
	return &Runner{client: client, output: abs, manifest: manifest, log: log, seen: make(map[string]bool), converter: markdown}, nil
}

func (r *Runner) Run(ctx context.Context, courseIDs []int64) (Stats, error) {
	return r.RunFiltered(ctx, CourseFilter{Include: courseIDs})
}

func (r *Runner) RunFiltered(ctx context.Context, filter CourseFilter) (Stats, error) {
	courses, err := r.selectCourses(ctx, filter)
	if err != nil {
		return r.stats, err
	}
	sort.SliceStable(courses, func(i, j int) bool { return strings.ToLower(courses[i].Name) < strings.ToLower(courses[j].Name) })
	for _, course := range courses {
		fmt.Fprintf(r.log, "Syncing %s (%d)\n", course.Name, course.ID)
		if err := r.syncCourse(ctx, course); err != nil {
			_ = r.manifest.Save()
			return r.stats, fmt.Errorf("sync course %q: %w", course.Name, err)
		}
		r.stats.Courses++
		if err := r.pruneCourse(course.ID); err != nil {
			_ = r.manifest.Save()
			return r.stats, err
		}
		if err := r.manifest.Save(); err != nil {
			return r.stats, err
		}
	}
	if filter.Prune {
		if err := r.pruneFilteredCourses(filter); err != nil {
			_ = r.manifest.Save()
			return r.stats, err
		}
	}
	if err := r.manifest.Save(); err != nil {
		return r.stats, err
	}
	return r.stats, nil
}

func (r *Runner) selectCourses(ctx context.Context, filter CourseFilter) ([]canvas.Course, error) {
	if len(filter.Include) > 0 && len(filter.Exclude) > 0 {
		return nil, fmt.Errorf("course include and exclude filters are mutually exclusive")
	}
	if len(filter.Include) > 0 {
		courses := make([]canvas.Course, 0, len(filter.Include))
		for _, id := range filter.Include {
			course, err := r.client.Course(ctx, id)
			if err != nil {
				return nil, fmt.Errorf("get course %d: %w", id, err)
			}
			courses = append(courses, course)
		}
		return courses, nil
	}
	courses, err := r.client.Courses(ctx)
	if err != nil {
		return nil, err
	}
	if len(filter.Exclude) == 0 {
		return courses, nil
	}
	excluded := idSet(filter.Exclude)
	selected := make([]canvas.Course, 0, len(courses))
	for _, course := range courses {
		if excluded[course.ID] {
			fmt.Fprintf(r.log, "Skipping excluded course %s (%d)\n", course.Name, course.ID)
			continue
		}
		selected = append(selected, course)
	}
	return selected, nil
}

func (r *Runner) pruneFilteredCourses(filter CourseFilter) error {
	include := idSet(filter.Include)
	exclude := idSet(filter.Exclude)
	for key, asset := range r.manifest.Assets {
		filtered := len(include) > 0 && !include[asset.CourseID]
		filtered = filtered || exclude[asset.CourseID]
		if !filtered {
			continue
		}
		if err := r.removeRelative(asset.Path); err != nil {
			return err
		}
		delete(r.manifest.Assets, key)
		r.stats.Removed++
		fmt.Fprintf(r.log, "  Removed filtered course content %s\n", asset.Path)
	}
	return nil
}

func idSet(ids []int64) map[int64]bool {
	set := make(map[int64]bool, len(ids))
	for _, id := range ids {
		set[id] = true
	}
	return set
}

func (r *Runner) syncCourse(ctx context.Context, course canvas.Course) error {
	modules, err := r.client.Modules(ctx, course.ID)
	if err != nil {
		return err
	}
	sort.SliceStable(modules, func(i, j int) bool { return modules[i].Position < modules[j].Position })
	courseDir := coursePath(course.Name, course.ID)
	for _, module := range modules {
		items, err := r.client.ModuleItems(ctx, course.ID, module.ID)
		if err != nil {
			return fmt.Errorf("list items in module %q: %w", module.Name, err)
		}
		sort.SliceStable(items, func(i, j int) bool { return items[i].Position < items[j].Position })
		moduleDir := modulePath(courseDir, module.Position, module.Name, module.ID)
		for _, item := range items {
			if err := r.syncItem(ctx, course, moduleDir, item); err != nil {
				if canvas.IsUnavailable(err) {
					r.warn("cannot access %s / %s: %v", module.Name, item.Title, err)
					continue
				}
				return fmt.Errorf("sync module item %q: %w", item.Title, err)
			}
		}
	}

	files, err := r.client.CourseFiles(ctx, course.ID)
	if err != nil {
		if canvas.IsUnavailable(err) {
			r.warn("cannot list all files for %s; retaining previously downloaded course files: %v", course.Name, err)
			for key, asset := range r.manifest.Assets {
				if asset.CourseID == course.ID && asset.Kind == "file" {
					r.seen[key] = true
				}
			}
			return nil
		}
		return fmt.Errorf("list course files: %w", err)
	}
	for _, file := range files {
		key := fileKey(course.ID, file.ID)
		if r.seen[key] {
			continue
		}
		if err := r.syncFile(ctx, course.ID, filepath.Join(courseDir, "files"), file); err != nil {
			if canvas.IsUnavailable(err) {
				r.warn("cannot download file %s: %v", file.Name(), err)
				r.seen[key] = true
				continue
			}
			return err
		}
	}
	return nil
}

func (r *Runner) syncItem(ctx context.Context, course canvas.Course, moduleDir string, item canvas.ModuleItem) error {
	switch item.Type {
	case "File":
		if item.ContentID == nil {
			return nil
		}
		file, err := r.client.File(ctx, *item.ContentID)
		if err != nil {
			r.seen[fileKey(course.ID, *item.ContentID)] = true
			return err
		}
		return r.syncFile(ctx, course.ID, moduleDir, file)
	case "Page":
		if item.PageURL == "" {
			return nil
		}
		key := fmt.Sprintf("page:%d:%d", course.ID, item.ID)
		page, err := r.client.Page(ctx, course.ID, item.PageURL)
		if err != nil {
			r.seen[key] = true
			return err
		}
		pageID := page.PageID
		if pageID == 0 {
			pageID = item.ID
		}
		path := itemPath(moduleDir, item.Position, item.Title, "page", pageID, ".md")
		body := valueOrEmpty(page.Body)
		markdown, err := r.markdown(item.Title, body)
		if err != nil {
			return err
		}
		if err := r.syncText(key, &Asset{Kind: "page", CourseID: course.ID, RemoteID: strconv.FormatInt(pageID, 10), Fingerprint: page.UpdatedAt, Path: path}, []byte(markdown)); err != nil {
			return err
		}
		return r.syncEmbeddedFiles(ctx, course.ID, moduleDir, body)
	case "Assignment":
		if item.ContentID == nil {
			return nil
		}
		key := fmt.Sprintf("assignment:%d:%d", course.ID, *item.ContentID)
		assignment, err := r.client.Assignment(ctx, course.ID, *item.ContentID)
		if err != nil {
			r.seen[key] = true
			return err
		}
		path := itemPath(moduleDir, item.Position, item.Title, "assignment", assignment.ID, ".md")
		body := valueOrEmpty(assignment.Description)
		markdown, err := r.markdown(item.Title, body)
		if err != nil {
			return err
		}
		if err := r.syncText(key, &Asset{Kind: "assignment", CourseID: course.ID, RemoteID: strconv.FormatInt(assignment.ID, 10), Fingerprint: assignment.UpdatedAt, Path: path}, []byte(markdown)); err != nil {
			return err
		}
		return r.syncEmbeddedFiles(ctx, course.ID, moduleDir, body)
	case "ExternalUrl":
		key := fmt.Sprintf("external-url:%d:%d", course.ID, item.ID)
		path := itemPath(moduleDir, item.Position, item.Title, "url", item.ID, ".url")
		data := []byte("[InternetShortcut]\nURL=" + item.ExternalURL + "\n")
		return r.syncText(key, &Asset{Kind: "external_url", CourseID: course.ID, RemoteID: strconv.FormatInt(item.ID, 10), Fingerprint: item.ExternalURL, Path: path}, data)
	default:
		fmt.Fprintf(r.log, "  Ignoring unsupported module item type %s: %s\n", item.Type, item.Title)
		return nil
	}
}

func (r *Runner) syncEmbeddedFiles(ctx context.Context, courseID int64, dir, html string) error {
	ids := make(map[int64]bool)
	for _, match := range fileReference.FindAllStringSubmatch(html, -1) {
		id, err := strconv.ParseInt(match[1], 10, 64)
		if err == nil {
			ids[id] = true
		}
	}
	ordered := make([]int64, 0, len(ids))
	for id := range ids {
		ordered = append(ordered, id)
	}
	sort.Slice(ordered, func(i, j int) bool { return ordered[i] < ordered[j] })
	for _, id := range ordered {
		key := fileKey(courseID, id)
		if r.seen[key] {
			continue
		}
		file, err := r.client.File(ctx, id)
		if err != nil {
			r.seen[key] = true
			if canvas.IsUnavailable(err) {
				r.warn("cannot access embedded file %d: %v", id, err)
				continue
			}
			return err
		}
		if err := r.syncFile(ctx, courseID, dir, file); err != nil {
			if canvas.IsUnavailable(err) {
				r.warn("cannot download embedded file %s: %v", file.Name(), err)
				continue
			}
			return err
		}
	}
	return nil
}

func (r *Runner) syncFile(ctx context.Context, courseID int64, dir string, file canvas.File) error {
	key := fileKey(courseID, file.ID)
	if r.seen[key] {
		return nil
	}
	r.seen[key] = true
	isHTML := strings.EqualFold(file.ContentType(), "text/html") || strings.EqualFold(filepath.Ext(file.Name()), ".html") || strings.EqualFold(filepath.Ext(file.Name()), ".htm")
	desired := filePath(dir, file.Name(), file.ID, isHTML)
	fingerprint := fmt.Sprintf("%s|%d|%s", file.UpdatedAt, file.Size, file.ContentType())
	existing := r.manifest.Assets[key]
	if existing != nil && existing.Fingerprint == fingerprint {
		ok, err := r.reuseExisting(existing, desired)
		if err != nil {
			return err
		}
		if ok {
			existing.CourseID = courseID
			existing.Path = desired
			r.stats.Skipped++
			return nil
		}
	}

	body, err := r.client.Download(ctx, file.URL)
	if err != nil {
		return err
	}
	defer body.Close()
	if isHTML {
		raw, err := io.ReadAll(body)
		if err != nil {
			return fmt.Errorf("read HTML file %s: %w", file.Name(), err)
		}
		markdown, err := r.markdown(strings.TrimSuffix(file.Name(), filepath.Ext(file.Name())), string(raw))
		if err != nil {
			return err
		}
		r.stats.Downloaded++
		asset := &Asset{Kind: "file", CourseID: courseID, RemoteID: strconv.FormatInt(file.ID, 10), Fingerprint: fingerprint, Path: desired}
		return r.syncText(key, asset, []byte(markdown))
	}
	r.stats.Downloaded++
	asset := &Asset{Kind: "file", CourseID: courseID, RemoteID: strconv.FormatInt(file.ID, 10), Fingerprint: fingerprint, Path: desired}
	return r.syncStream(key, asset, body)
}

func (r *Runner) syncStream(key string, asset *Asset, reader io.Reader) error {
	abs, err := r.safePath(asset.Path)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return fmt.Errorf("create output directory: %w", err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(abs), ".canvas-scraper-*.tmp")
	if err != nil {
		return fmt.Errorf("create temporary output: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	h := sha256.New()
	size, err := io.Copy(io.MultiWriter(tmp, h), reader)
	if err != nil {
		tmp.Close()
		return fmt.Errorf("download %s: %w", asset.Path, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close downloaded file: %w", err)
	}
	asset.SHA256 = hex.EncodeToString(h.Sum(nil))
	asset.Size = size
	existing := r.manifest.Assets[key]
	if existing != nil && existing.SHA256 == asset.SHA256 {
		ok, err := r.reuseExisting(existing, asset.Path)
		if err != nil {
			return err
		}
		if ok {
			r.manifest.Assets[key] = asset
			r.stats.Skipped++
			return nil
		}
	}
	if err := os.Rename(tmpName, abs); err != nil {
		return fmt.Errorf("replace output: %w", err)
	}
	if existing != nil && existing.Path != asset.Path {
		if err := r.removeRelative(existing.Path); err != nil {
			return err
		}
	}
	r.manifest.Assets[key] = asset
	r.stats.Written++
	fmt.Fprintf(r.log, "  Updated %s\n", asset.Path)
	return nil
}

func (r *Runner) syncText(key string, asset *Asset, data []byte) error {
	r.seen[key] = true
	asset.SHA256 = hashBytes(data)
	asset.Size = int64(len(data))
	existing := r.manifest.Assets[key]
	if existing != nil && existing.SHA256 == asset.SHA256 {
		ok, err := r.reuseExisting(existing, asset.Path)
		if err != nil {
			return err
		}
		if ok {
			r.manifest.Assets[key] = asset
			r.stats.Skipped++
			return nil
		}
	}
	abs, err := r.safePath(asset.Path)
	if err != nil {
		return err
	}
	if err := atomicWrite(abs, data); err != nil {
		return err
	}
	if existing != nil && existing.Path != asset.Path {
		if err := r.removeRelative(existing.Path); err != nil {
			return err
		}
	}
	r.manifest.Assets[key] = asset
	r.stats.Written++
	fmt.Fprintf(r.log, "  Updated %s\n", asset.Path)
	return nil
}

func (r *Runner) reuseExisting(existing *Asset, desired string) (bool, error) {
	oldPath, err := r.safePath(existing.Path)
	if err != nil {
		return false, err
	}
	hash, err := hashFile(oldPath)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if hash != existing.SHA256 {
		return false, nil
	}
	if existing.Path == desired {
		return true, nil
	}
	newPath, err := r.safePath(desired)
	if err != nil {
		return false, err
	}
	if err := os.MkdirAll(filepath.Dir(newPath), 0o755); err != nil {
		return false, err
	}
	if err := os.Remove(newPath); err != nil && !os.IsNotExist(err) {
		return false, err
	}
	if err := os.Rename(oldPath, newPath); err != nil {
		return false, fmt.Errorf("move %s to %s: %w", existing.Path, desired, err)
	}
	r.stats.Moved++
	fmt.Fprintf(r.log, "  Moved %s -> %s\n", existing.Path, desired)
	return true, nil
}

func (r *Runner) pruneCourse(courseID int64) error {
	for key, asset := range r.manifest.Assets {
		if asset.CourseID != courseID || r.seen[key] {
			continue
		}
		if err := r.removeRelative(asset.Path); err != nil {
			return err
		}
		delete(r.manifest.Assets, key)
		r.stats.Removed++
		fmt.Fprintf(r.log, "  Removed %s\n", asset.Path)
	}
	return nil
}

func (r *Runner) removeRelative(path string) error {
	abs, err := r.safePath(path)
	if err != nil {
		return err
	}
	if err := os.Remove(abs); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("remove %s: %w", path, err)
	}
	return nil
}

func (r *Runner) safePath(relative string) (string, error) {
	if filepath.IsAbs(relative) {
		return "", fmt.Errorf("manifest contains absolute path %q", relative)
	}
	clean := filepath.Clean(relative)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("manifest path escapes output directory: %q", relative)
	}
	abs := filepath.Join(r.output, clean)
	return abs, nil
}

func (r *Runner) markdown(title, body string) (string, error) {
	converted, err := r.converter.ConvertString(body, converter.WithDomain(r.client.BaseURL()))
	if err != nil {
		return "", fmt.Errorf("convert HTML to Markdown: %w", err)
	}
	converted = strings.TrimSpace(converted)
	result := "# " + strings.TrimSpace(title) + "\n"
	if converted != "" {
		result += "\n" + converted + "\n"
	}
	return result, nil
}

func (r *Runner) warn(format string, args ...any) {
	r.stats.Warnings++
	fmt.Fprintf(r.log, "  Warning: "+format+"\n", args...)
}

func atomicWrite(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create output directory: %w", err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".canvas-scraper-*.tmp")
	if err != nil {
		return fmt.Errorf("create temporary output: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("write output: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close output: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("replace output: %w", err)
	}
	return nil
}

func hashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func hashBytes(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func fileKey(courseID, id int64) string { return fmt.Sprintf("file:%d:%d", courseID, id) }

func valueOrEmpty(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}
