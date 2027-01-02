# AGENT.md — dstask-web

Context for a fresh agent picking up this project. Read this first, then
`README.md` (run instructions).

## What this is

A single-user, local-only web front end for
[dstask](https://github.com/naggie/dstask) (a CLI task manager whose
database is a git repo of YAML files, default `~/.dstask`). One Go binary
serves a single embedded HTML page. No auth, no database, no build
pipeline. The dstask CLI and the web UI share the same files, so they stay
in sync with each other.

## Why

The previous web UI (dstask-gui) was unmaintained and required a fork,
because old dstask called `os.Exit` on errors. Current dstask
(`github.com/naggie/dstask` v1.3.0) returns proper Go errors and exposes
clean primitives (`LoadTaskSet`, `UpdateTask`, `SavePendingChanges`,
`GitCommit`), so a thin wrapper suffices. Do **not** edit YAML files
directly or reimplement status handling — go through `TaskSet` so file
moves between status directories (`pending/`, `active/`, `paused/`,
`resolved/`, …) and ID assignment stay correct.

## Architecture

| File | Role |
|---|---|
| `main.go` | Flags/env, `net/http` mux, server start |
| `store.go` | Thin wrapper over dstask's `TaskSet` — all repo access goes here |
| `handlers.go` | HTTP handlers, JSON in/out, validation |
| `static/index.html` | Entire frontend, embedded via `//go:embed`. Tailwind + Alpine.js + marked.js from CDNs; no build step |
| `store_test.go` | Integration tests against a throwaway git repo in a temp dir |
| `tools/tidy-spikes/` | One-off migration tool (already applied; kept for reference) |

Key store invariants:

- **Load a fresh `TaskSet` per operation.** The files are the source of
  truth; this is what makes CLI ↔ web changes visible immediately.
- **Mutations write to disk but do not commit.** `Sync()` commits via
  `dstask.GitCommit` on explicit request. Pull/push stays with
  `dstask sync` on the CLI — a failed push must never block a local commit.
- **Task references are UUIDs, not numeric IDs.** Resolved tasks lose their
  numeric ID in dstask, so `Update`/`Done` accept either (`findTask`).
- Serialise mutations with the server mutex (`s.mu`): dstask assigns IDs
  on load, so concurrent writes can collide.

## API

| Method | Path | Notes |
|---|---|---|
| GET | `/` | Kanban/Projects board |
| GET | `/task/{id\|uuid}` | Standalone task page (same form as the edit dialog; bookmarkable, reloadable, ESC does nothing, Back returns to the board or `/`) |
| GET | `/api/tasks?includeResolved=true` | JSON array of `dstask.Task` |
| GET | `/api/tasks/{id\|uuid}` | One task (including resolved) — backs the `/task/{id}` page |
| POST | `/api/tasks` | `{summary, notes?, tags?, project?, priority?, due?}` |
| PATCH | `/api/tasks/{id\|uuid}` | Only supplied fields change; `status` validated against dstask's allowed transitions |
| POST | `/api/tasks/{id\|uuid}/done` | Marks resolved |
| GET | `/api/projects` | Project names derived from tasks (dstask has no project entity) |
| GET | `/settings` | Settings page (currently a Templates tab only) |
| GET | `/api/templates` | All template tasks (`status: template`) in the repo |
| GET | `/api/templates/{uuid}` | One template task by UUID |
| POST | `/api/templates` | Create a template: `{name, type, notes?, priority?}` — stored as a `status: template` task with a `type:<type>` tag |
| PATCH | `/api/templates/{uuid}` | Edit a template (name/type/notes/priority; type replaces any existing `type:*` tag) |
| DELETE | `/api/templates/{uuid}` | Delete a template task via dstask's `Deleted` marker |
| POST | `/api/tasks?template={uuid}` | Create a task from a template (copies its notes/tags; form's priority/project win) |
| GET | `/api/status` | `{dirty: bool}` — uncommitted changes in the repo |
| POST | `/api/sync` | Commit pending changes; no-op when clean |

Config: `-repo` / `DSTASK_REPO` (default `~/.dstask`), `-host` / `HOST`
(default `localhost`), `-port` / `PORT` (default `8080`). Flags beat env.

## Design decisions (current state)

- **Two views.** Kanban (default): columns are dstask **statuses** —
  Pending → Active → Paused → Resolved. Drag-and-drop issues a
  `PATCH {status}`. Backlog view: columns are projects, only `pending`
  tasks that are not yet on the Kanban. Kanban membership is gated by the
  **`kanban:true` tag**, not a status — dragging a Backlog card onto the
  Kanban drop target sets it (legacy `ready` is still honoured). Resolved
  tasks linger in the Resolved column while their project still has open
  work, plus a 7-day grace period after completion, then age off. Nothing
  is ever deleted from the repo.
- **System tags** (UI conventions, preserved verbatim by the tag editor):
  `type:<name>` marks a task's type/template — sticky, hidden from the
  tag editor, shown on cards as just `<name>`. `kanban:true` / legacy
  `ready` gate Kanban membership and are hidden from cards and the tag
  editor. Templates should carry `type:<name>` instead of a bare tag.
- **Status transitions are dstask's, enforced.** `pending → active`,
  `active ↔ paused`, `* → resolved`. No reopening resolved tasks, no
  `active → pending`, no `deferred`/`delegated` (dstask stubs with no
  transitions). The UI's status dropdown only offers legal transitions;
  the backend re-checks. A same-status PATCH is a no-op, not an error.
- **Projects are implicit.** There is no project entity or creation step;
  typing a new name in the Project field creates it (dstask lowercases
  names on save). The field has a `<datalist>` of existing names from
  `/api/projects`.
- **Templates are managed in Settings → Templates** (`/settings`), which
  reads/writes `status: template` tasks through the API above — dstask
  stays the source of truth, no copies. Cards show the canonical name
  (the `type:<name>` tag, capitalised, falling back to the summary) and
  the UUID; the editor sets name, type, default priority and markdown
  notes. Mutations write to disk but do not commit, like all others.
- **Templates are plain markdown tasks.** Any dstask template task
  (`status: template`) is offered in "+ New ▾" by its summary, listed via
  `GET /api/templates`. The spike template is just one such template; the
  web UI is agnostic about template shape. Prefilling uses the cached
  template list; `POST /api/tasks?template={uuid}` re-derives notes/tags
  from the template on disk. Deliberately **no** structured/field-based editor
  — spikes are edited as markdown, and dstask's own guardrail (refusing to
  resolve a task with an unchecked `- [ ]`) is what enforces the checklist.
  Notes are edited in a Tiptap v3 WYSIWYG editor (ES modules via esm.sh,
  pinned to 3.35.4) with a raw-markdown fallback; both bind to the same
  `form.notes` string. The earlier rejection (WYSIWYG reformatting risk)
  was revisited: dstask treats `Notes` as opaque except for the
  `strings.Contains(notes, "- [ ] ")` resolve guard, and Tiptap's
  TaskList/TaskItem serialise to exactly that. Untouched notes are saved
  verbatim — only an actual editor edit re-serialises via
  `editor.getMarkdown()`.
  - **The Editor instance must never live in Alpine's reactive data.**
    Alpine deeply proxies its `x-data` object, and a proxied Editor
    breaks ProseMirror's state-identity checks: every command throws
    `RangeError: Applying a mismatched transaction` while typing still
    works (it goes through ProseMirror's own handlers). The instance
    lives in a plain closure variable (`editorInstance` in `board()`);
    the toolbar reads a separate reactive `editorReady` flag, and
    toolbar commands run through `runCmd()` with `@mousedown.prevent`
    so DOM focus stays in the editor. If you see that RangeError, check
    for a proxied Editor first — focus/`.focus()` races are a red herring
    (and the same bug makes `editor.commands.*` throw from `page.evaluate`
    in Playwright, which is a handy repro).
  - **esm.sh import pinning is load-bearing.** Import `@tiptap/*@3.35.4`
    explicitly; bare `@3` resolves through `@tiptap/pm`, which re-exports
    floating `prosemirror-*@^x` ranges. The npm equivalents are what
    Playwright/jsdom verification should use (identical versions).
  - The `#249` markdown-front-matter format (`.md` tasks, opt-in
    `dstask migrate`) is not in the pinned v1.3.0. It does not change
    the guard or the `Task.Notes` contract, so a dependency bump should
    be API-compatible — but do not migrate a repo until all machines
    run a version that can read `.md` tasks.
- **Errors are dismissible** (× button, 6-second auto-dismiss, cleared on
  new actions) and save failures keep the modal open with the error inside
  it.

## Running and testing

```sh
export PATH="/opt/homebrew/Cellar/go/1.27.5/bin:$PATH"   # Go lives here on this machine
go run .                       # http://localhost:8080, repo ~/.dstask
go vet ./... && go test ./...  # tests use a temp git repo; never touch ~/.dstask
```

Pre-commit hook (`.githooks/pre-commit`, versioned — enable once per clone):
```sh
git config core.hooksPath .githooks
```
The hook is check-only: `gofmt -l` (fails on unformatted files), a
non-blocking `go fix -diff` warning, then `go vet ./... && go test ./...`. Before committing, also run the
rewriting tools by hand and review what they changed:
```sh
gofmt -w .        # formatting only
go fix ./...     # idiom modernisation (new(expr), slices.Contains, ...)
# Preview without applying: go fix -diff ./...  (exits non-zero if
# there is a diff, like gofmt -l). Note it may need two passes to
# converge — see below.
```
`go fix` is deliberately **not** in the hook: it rewrites the working
tree, but a commit contains the staged versions, so auto-fixing in a
hook leaves the index stale unless it re-stages (surprising, and it can
sweep in unrelated changes). Its suggestions are style, not
correctness — apply, eyeball the diff, re-stage, then commit.

Browser verification: `go test` cannot exercise the Alpine/Tiptap
frontend. For editor behaviour, drive the real page with Playwright
(`playwright-core` + the headless Chromium shell) against a throwaway
repo on a scratch port — select text with real keyboard events, click
toolbar buttons with real mouse events, then assert on the DOM and on
the saved notes via the API. jsdom reproductions are misleading here:
the proxy bug above reproduces only in a real browser, and jsdom lacks
`getClientRects`, which makes ProseMirror throw unrelated errors.

## Open items (see also `bugs.txt`)

- Deferred: undo endpoint, list view, sync pull/push.
