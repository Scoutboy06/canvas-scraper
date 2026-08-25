# Canvas Scraper

Canvas Scraper is an incremental, local-first Canvas LMS exporter written in Go. It downloads course modules, files, pages, assignments, and external links; converts HTML content to Markdown; and records content changes in a private Git repository inside the export directory.

It is designed for repeated runs and for feeding course material to local search tools or LLMs.

## What changes between runs

The scraper does not use filenames as identity. Canvas object IDs are stable when a file or page is renamed, while names are not.

- Binary files are keyed by Canvas file ID. If Canvas's `updated_at`, size, and content type are unchanged, the network download is skipped. The local SHA-256 is still checked before trusting the cached copy.
- If remote file metadata changes, the file is downloaded to a temporary file and hashed. Identical bytes do not create a content change.
- Pages and assignments are fetched on every run because their HTML is part of the API response. The generated Markdown is only rewritten when its SHA-256 changes.
- Renamed courses, modules, items, and files are moved rather than downloaded again when their content is unchanged.
- Content removed from a successfully scanned course is removed locally and appears as a deletion in Git.
- A failed or permission-limited file listing does not erase previously downloaded files.

The operational manifest is stored at `.git/canvas-scraper/manifest.json` inside the export. It is not part of content history.

## Build

Requirements: Go 1.25 or newer and Git.

```sh
go build -o canvas-scraper ./cmd/canvas-scraper
```

The resulting executable is `./canvas-scraper`. Check that it runs with:

```sh
./canvas-scraper --help
```

All examples below work in both zsh and Bash. If you copy the executable into a directory on your `PATH`, such as `$HOME/.local/bin`, you can omit the leading `./`.

Run the tests with:

```sh
go test ./...
```

## Authentication

Create an access token in your Canvas account settings, subject to your institution's policy. Import it once using the scraper:

```sh
./canvas-scraper auth import
```

The command prompts for the token with terminal echo disabled, so the value does not appear on screen or in shell history. It works independently of whether the shell is zsh, Bash, or another shell because the scraper handles the prompt itself.

By default, the token is stored at:

```text
$XDG_CONFIG_HOME/canvas-scraper/token
```

If `XDG_CONFIG_HOME` is not set, the usual path is:

```text
$HOME/.config/canvas-scraper/token
```

The scraper creates the `canvas-scraper` directory with mode `0700` and the token file with mode `0600`. It rejects token files that are symbolic links or readable by the group or other users.

You can inspect the configuration without displaying the token:

```sh
./canvas-scraper auth status
./canvas-scraper auth path
```

After importing, `sync` discovers the token automatically; `--token-file` is optional. Authentication is resolved in this order:

1. `--token`
2. `--token-file`
3. `CANVAS_TOKEN`
4. The imported XDG token file

The `--token` flag remains available for convenience but can expose the token through shell history and process listings. Tokens are used only for Canvas requests and are never written to the export or its Git history.

### Security boundary

Importing the token prevents accidental disclosure through an LLM prompt, command arguments, shell history, logs, or Git. However, Unix file permissions separate users, not programs belonging to the same user. An LLM agent or any other process running with your full Unix user permissions could technically read the file. For a strict boundary, run the scraper under a separate Unix account or service that the agent cannot access.

## Sync

Export all courses visible to the token:

```sh
./canvas-scraper sync \
  --url https://canvas.example.edu \
  --output ./canvas-export \
  --courses all
```

Export selected courses:

```sh
./canvas-scraper sync \
  --url https://canvas.example.edu \
  --output ./canvas-export \
  --include-courses 1234,5678
```

The first run initializes `canvas-export/.git` and creates an initial commit. Later runs create a commit only when exported content changes.

## Course filtering

Course filters use the numeric Canvas course ID. For example, the course displayed as `39010 — DAT216 / DIT091 Design och konstruktion av grafiska gränssnitt` has ID `39010`.

Use a whitelist to export only specific courses:

```sh
./canvas-scraper sync \
  --url https://canvas.example.edu \
  --output ./canvas-export \
  --include-courses 39010,39011
```

Use a blacklist to export every visible course except specific courses:

```sh
./canvas-scraper sync \
  --url https://canvas.example.edu \
  --output ./canvas-export \
  --exclude-courses 39010,39011
```

`--include-courses` and `--exclude-courses` are mutually exclusive. When either filter is used, content from previously exported courses outside the filter is removed from the current export after a successful sync. Those deletions are committed to the export's internal Git repository and can be inspected or recovered from history.

The original `--courses all|ID,ID` option remains supported for compatibility. A numeric `--courses` list syncs only those courses but does not remove other previously exported courses; use `--include-courses` when you want a strict whitelist.

## Inspect changes

Show the most recent content change:

```sh
./canvas-scraper diff --output ./canvas-export
```

Compare arbitrary revisions:

```sh
./canvas-scraper diff --output ./canvas-export --from HEAD~3 --to HEAD
```

Show sync history or uncommitted state:

```sh
./canvas-scraper log --output ./canvas-export --max 20
./canvas-scraper status --output ./canvas-export
```

Every export repository must have no Git remotes. The scraper checks this on every command, refuses repositories with remotes, and never runs `git push`.

## Export layout

Names remain human-readable, with stable IDs included to prevent collisions:

```text
canvas-export/
└── courses/
    └── Algorithms [course-7]/
        ├── files/
        │   └── syllabus [file-81].pdf
        └── modules/
            └── 001 Week One [module-10]/
                ├── 001 Overview [page-20].md
                ├── 002 Exercise [assignment-21].md
                ├── 003 Reading [url-22].url
                └── slides [file-30].pdf
```

Canvas pages, assignment descriptions, and uploaded HTML files become Markdown. Relative links and images are made absolute against the Canvas instance, and HTML tables become Markdown tables. Other uploaded file types are preserved byte-for-byte.

## Docker

Build the image:

```sh
docker build -t canvas-scraper .
```

Run it with a bind-mounted export directory:

```sh
docker run --rm \
  -e CANVAS_TOKEN \
  -v "$(pwd)/canvas-export:/data" \
  canvas-scraper sync \
  --url https://canvas.example.edu \
  --output /data \
  --courses all
```

## Scope and limitations

The exporter follows the same core scope as `john-hix/scrape-canvas`: module files, pages, assignment descriptions, external URLs, embedded `/files/<id>` references, and otherwise unreferenced course files. It currently ignores unsupported Canvas module item types such as quizzes, discussions, external tools, and subheaders.

Canvas can also embed videos, LTI tools, or third-party resources that require separate authentication. Those resources cannot be made portable by an API token alone. Warnings are printed for inaccessible Canvas resources; always verify critical course exports.
