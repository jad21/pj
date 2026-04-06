# AGENTS

## Fast checks
- `go test ./...` is the primary verification command in this repo (currently all packages report `[no test files]`, so this is mostly a compile check).
- Run the CLI locally with `go run ./cmd/pj --help` or `go run ./cmd/pj`.
- For focused checks, test a single package: `go test ./internal/store` (or any other `./internal/...` package).

## Runtime/data gotchas
- The app persists state in bbolt at `$XDG_DATA_HOME/pj/projects.db`; if `XDG_DATA_HOME` is unset, it falls back to `~/.local/share/pj/projects.db` (`internal/store/bolt.go`).
- Be careful when running manual/integration flows: commands can mutate the real user DB unless you override `XDG_DATA_HOME` to a temp dir.
- Running `pj` with no args launches the Bubble Tea TUI; running `pj <name>` prints only the tracked project path (`internal/cli/root.go`).
- TUI clean (`c`) deletes directories under the selected project root: `.venv`, `venv`, `node_modules`, `.cache` (`internal/disk/disk.go`). Treat this as destructive.

## Code map (actual entrypoints)
- `cmd/pj/main.go`: process entrypoint; executes Cobra root command.
- `internal/cli/root.go`: command wiring and core behavior (`add`, `del`, `rename`, `list`, default TUI flow).
- `internal/store/bolt.go`: persistence layer and uniqueness rules (name/path indexes).
- `internal/tui/tui.go`: interactive table/filter/sort/clean UX.
- `internal/gitmeta/gitmeta.go` + `internal/disk/disk.go`: metadata refresh (git branch/commit, dir size, cleanup helpers).

## Repo conventions to preserve
- User-facing command text and TUI copy are in Spanish; keep language/style consistent unless asked to change it.
- `add` normalizes to absolute paths and requires an existing directory; `del` resolves by name first, then by normalized path.
- There is no Makefile, CI workflow, or lint/typecheck config in this repo today; do not assume extra validation steps beyond Go tooling.
- If a file is created or updated and exceeds 300 lines, always trigger factoring with `kn.factorizar <path>`.
