package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"canvas-scraper/internal/canvas"
	"canvas-scraper/internal/credentials"
	"canvas-scraper/internal/history"
	"canvas-scraper/internal/syncer"

	"golang.org/x/term"
)

const usage = `canvas-scraper incrementally exports Canvas courses for local and LLM use.

Usage:
  canvas-scraper auth import
  canvas-scraper auth status
  canvas-scraper auth path
  canvas-scraper sync --url URL --output DIR [--include-courses ID,ID | --exclude-courses ID,ID]
  canvas-scraper diff --output DIR [--from REV] [--to REV]
  canvas-scraper log --output DIR [--max 20]
  canvas-scraper status --output DIR

Authentication for sync (in precedence order):
  --token TOKEN          Canvas API token (visible in process listings/history)
  --token-file PATH      File containing the Canvas API token
  CANVAS_TOKEN           Environment variable
  XDG token file         Imported by canvas-scraper auth import (recommended)

Each output directory is an independent Git repository. The scraper refuses
to run if that repository has a remote configured and never invokes git push.
`

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" || args[0] == "-h" {
		fmt.Fprint(stdout, usage)
		return nil
	}
	switch args[0] {
	case "auth":
		return runAuth(args[1:], stdout, stderr)
	case "sync":
		return runSync(args[1:], stdout, stderr)
	case "diff":
		return runDiff(args[1:], stdout, stderr)
	case "log":
		return runLog(args[1:], stdout, stderr)
	case "status":
		return runStatus(args[1:], stdout, stderr)
	default:
		return fmt.Errorf("unknown command %q\n\n%s", args[0], usage)
	}
}

func runAuth(args []string, stdout, stderr io.Writer) error {
	if len(args) != 1 {
		return errors.New("usage: canvas-scraper auth import|status|path")
	}
	path, err := credentials.DefaultPath()
	if err != nil {
		return err
	}
	switch args[0] {
	case "import":
		if !term.IsTerminal(int(os.Stdin.Fd())) {
			return errors.New("auth import requires an interactive terminal so the token can be entered without echo")
		}
		fmt.Fprint(stderr, "Canvas API token (input hidden): ")
		secret, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Fprintln(stderr)
		if err != nil {
			return fmt.Errorf("read token: %w", err)
		}
		defer clear(secret)
		if err := credentials.Store(path, string(secret)); err != nil {
			return err
		}
		fmt.Fprintf(stdout, "Token stored securely at %s. Future syncs will use it automatically.\n", path)
		return nil
	case "status":
		if err := credentials.Validate(path); err != nil {
			if os.IsNotExist(err) {
				fmt.Fprintf(stdout, "No imported token found. Run `canvas-scraper auth import`.\nExpected path: %s\n", path)
				return nil
			}
			return err
		}
		fmt.Fprintf(stdout, "An imported token is configured with secure file permissions at %s.\n", path)
		return nil
	case "path":
		fmt.Fprintln(stdout, path)
		return nil
	default:
		return fmt.Errorf("unknown auth command %q; use import, status, or path", args[0])
	}
}

func runSync(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("sync", flag.ContinueOnError)
	fs.SetOutput(stderr)
	urlFlag := fs.String("url", "", "Canvas instance URL")
	output := fs.String("output", "", "export directory")
	coursesFlag := fs.String("courses", "all", "all or comma-separated course IDs")
	includeCourses := fs.String("include-courses", "", "whitelist: sync only these comma-separated course IDs")
	excludeCourses := fs.String("exclude-courses", "", "blacklist: sync all courses except these comma-separated IDs")
	tokenFlag := fs.String("token", "", "Canvas API token")
	tokenFile := fs.String("token-file", "", "path to a file containing the Canvas API token")
	timeout := fs.Duration("timeout", 5*time.Minute, "HTTP request timeout")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}
	if *urlFlag == "" || *output == "" {
		return errors.New("sync requires --url and --output")
	}
	token, err := resolveToken(*tokenFlag, *tokenFile)
	if err != nil {
		return err
	}
	legacyCoursesSet := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "courses" {
			legacyCoursesSet = true
		}
	})
	courseFilter, err := courseFilterFromFlags(*coursesFlag, *includeCourses, *excludeCourses, legacyCoursesSet)
	if err != nil {
		return err
	}
	repo, err := history.Ensure(*output)
	if err != nil {
		return err
	}
	client, err := canvas.NewClient(*urlFlag, token, *timeout)
	if err != nil {
		return err
	}
	runner, err := syncer.New(client, repo.Dir, filepath.Join(repo.StateDir(), "manifest.json"), stdout)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	stats, err := runner.RunFiltered(ctx, courseFilter)
	if err != nil {
		return err
	}
	hash, committed, err := repo.Commit(time.Now())
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "\nSynced %d course(s): %d downloaded, %d written, %d unchanged, %d moved, %d removed, %d warning(s).\n", stats.Courses, stats.Downloaded, stats.Written, stats.Skipped, stats.Moved, stats.Removed, stats.Warnings)
	if committed {
		fmt.Fprintf(stdout, "Recorded local Git commit %s. Run `canvas-scraper diff --output %s` to inspect it.\n", hash, shellQuote(repo.Dir))
	} else {
		fmt.Fprintln(stdout, "No content changes; no Git commit created.")
	}
	return nil
}

func runDiff(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("diff", flag.ContinueOnError)
	fs.SetOutput(stderr)
	output := fs.String("output", "", "export directory")
	from := fs.String("from", "", "older Git revision (default HEAD^)")
	to := fs.String("to", "", "newer Git revision (default HEAD)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	repo, err := openRepo(*output)
	if err != nil {
		return err
	}
	diff, err := repo.Diff(*from, *to)
	if err != nil {
		return err
	}
	fmt.Fprint(stdout, diff)
	return nil
}

func runLog(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("log", flag.ContinueOnError)
	fs.SetOutput(stderr)
	output := fs.String("output", "", "export directory")
	max := fs.Int("max", 20, "maximum commits to show")
	if err := fs.Parse(args); err != nil {
		return err
	}
	repo, err := openRepo(*output)
	if err != nil {
		return err
	}
	log, err := repo.Log(*max)
	if err != nil {
		return err
	}
	fmt.Fprintln(stdout, log)
	return nil
}

func runStatus(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	fs.SetOutput(stderr)
	output := fs.String("output", "", "export directory")
	if err := fs.Parse(args); err != nil {
		return err
	}
	repo, err := openRepo(*output)
	if err != nil {
		return err
	}
	status, err := repo.Status()
	if err != nil {
		return err
	}
	if strings.TrimSpace(status) == "" {
		fmt.Fprintln(stdout, "Export is clean; all content is recorded in local Git history.")
	} else {
		fmt.Fprint(stdout, status)
	}
	return nil
}

func openRepo(output string) (*history.Repo, error) {
	if output == "" {
		return nil, errors.New("--output is required")
	}
	return history.Ensure(output)
}

func resolveToken(direct, path string) (string, error) {
	if strings.TrimSpace(direct) != "" {
		return strings.TrimSpace(direct), nil
	}
	if path != "" {
		return credentials.Read(path)
	}
	if token := strings.TrimSpace(os.Getenv("CANVAS_TOKEN")); token != "" {
		return token, nil
	}
	defaultPath, err := credentials.DefaultPath()
	if err != nil {
		return "", err
	}
	token, err := credentials.Read(defaultPath)
	if err == nil {
		return token, nil
	}
	if !os.IsNotExist(err) {
		return "", err
	}
	return "", errors.New("no Canvas token found; run `canvas-scraper auth import` or use CANVAS_TOKEN, --token-file, or --token")
}

func parseCourses(value string) ([]int64, error) {
	return parseCourseIDs(value, true)
}

func parseCourseIDs(value string, allowAll bool) ([]int64, error) {
	value = strings.TrimSpace(value)
	if allowAll && (value == "" || strings.EqualFold(value, "all")) {
		return nil, nil
	}
	if value == "" || strings.EqualFold(value, "all") {
		return nil, errors.New("course filter requires one or more numeric course IDs")
	}
	parts := strings.Split(value, ",")
	ids := make([]int64, 0, len(parts))
	seen := make(map[int64]bool)
	for _, part := range parts {
		id, err := strconv.ParseInt(strings.TrimSpace(part), 10, 64)
		if err != nil || id <= 0 {
			return nil, fmt.Errorf("invalid course ID %q", part)
		}
		if !seen[id] {
			ids = append(ids, id)
			seen[id] = true
		}
	}
	return ids, nil
}

func courseFilterFromFlags(legacy, include, exclude string, legacySet bool) (syncer.CourseFilter, error) {
	include = strings.TrimSpace(include)
	exclude = strings.TrimSpace(exclude)
	selectors := 0
	if legacySet {
		selectors++
	}
	if include != "" {
		selectors++
	}
	if exclude != "" {
		selectors++
	}
	if selectors > 1 {
		return syncer.CourseFilter{}, errors.New("use only one of --courses, --include-courses, or --exclude-courses")
	}
	if include != "" {
		ids, err := parseCourseIDs(include, false)
		return syncer.CourseFilter{Include: ids, Prune: true}, err
	}
	if exclude != "" {
		ids, err := parseCourseIDs(exclude, false)
		return syncer.CourseFilter{Exclude: ids, Prune: true}, err
	}
	ids, err := parseCourses(legacy)
	return syncer.CourseFilter{Include: ids}, err
}

func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'"
}
