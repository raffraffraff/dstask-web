# dstask-web

This is a single-user, local-only web front end for [dstask](https://github.com/naggie/dstask). It's a single Go binary that serves one embedded HTML page. No auth, no database, no build pipeline — the dstask CLI and the web UI share the same files, so they stay in sync with each other.

* Uses dstask's `TaskSet` API (`LoadTaskSet` / `UpdateTask` / `SavePendingChanges`) so status transitions, file moves between `pending/`/`active/`/…, and ID assignment are dstask's own logic.
* No undo yet — use `dstask undo` on the CLI (it works on the same git history).
* No auth — local-only by design. The web UI is a convenience for the CLI, not a replacement.

## Run

Use the `run.sh` script (this writes PID to `bin/dstask-web.pid` and logs to `bin/dstask-web.log`):
```sh
./run.sh                # builds to bin/, stops any previous instance, restarts it
./run.sh --stop         # stop the instance started by run.sh
```

Or run directly with `go run` (requires Go 1.21+):
```sh
go run .                # http://localhost:8080, repo ~/.dstask
go run . -repo ~/tasks -host 127.0.0.1 -port 8081
DSTASK_REPO=~/tasks PORT=8081 go run .
```

Flags take precedence over env vars (`-repo`/`DSTASK_REPO`, `-host`/`HOST`,
`-port`/`PORT`).

## How sync works

Mutations are written to disk immediately (so the `dstask` CLI sees them straight away) but **not committed**. The Sync button (amber when the repo has uncommitted changes, greyed when clean) commits via `dstask.GitCommit`.

Pull/push is deliberately left to `dstask sync` — a failed push never blocks a local commit. `POST /api/sync` on a clean repo is a no-op.

## API (v1)

| Method | Path | Notes |
|---|---|---|
| GET | `/api/tasks?includeResolved=true` | JSON array of `dstask.Task` |
| POST | `/api/tasks` | `{summary, notes?, tags?, project?, priority?, due?}` |
| PATCH | `/api/tasks/{id}` | Only supplied fields change; `status` validated against dstask's allowed transitions |
| POST | `/api/tasks/{id}/done` | Marks resolved |
| GET | `/api/status` | `{dirty: bool}` |
| POST | `/api/sync` | Commit pending changes |

## Frontend

One embedded `static/index.html`: Tailwind + HTMX + Alpine.js CDNs, kanban board grouped by project, card click opens an editor with a markdown notes preview (marked.js). No build step; the HTML is embedded in the binary.

## Test

```sh
go vet ./... && go test ./...
```

Enable the versioned pre-commit hook (runs the same checks before every commit):
```sh
git config core.hooksPath .githooks
```

Tests use a throwaway git repo in a temp dir — your real `~/.dstask` is never touched.
