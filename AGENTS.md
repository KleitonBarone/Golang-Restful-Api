# Repository Instructions

## Toolchain

- Use the Go version declared in `go.mod` or a compatible newer Go release.
- Keep PowerShell 7 (`pwsh`) on PATH. The Go tests execute the documented album
  walkthrough against an isolated local HTTP server.
- Do not add a dependency unless the change clearly requires it and the standard
  library is insufficient.

## Repository structure

- `main.go` starts the service, while `router.go` composes the Gin router and
  documentation endpoints.
- `handlers.go` contains HTTP handlers, `album_list_query.go` validates album
  list queries and builds next-page URLs, `json_request.go` reads and strictly
  decodes JSON request bodies without HTTP concerns, `storage.go` defines the
  `albumStore` abstraction and its synchronized in-memory implementation, and
  `album.go` defines the API model and validation.
- `main_test.go` contains route-level tests using `httptest`, while
  `http_server_test.go` covers the listen address, server limits, and
  shutdown behavior defined in `main.go`.
- `docs/` contains generated Swagger output and the embedded Scalar UI.
- Tests should construct the in-memory store explicitly when they need to inspect
  handler state, or provide a small `albumStore` test implementation when they
  need to verify behavior at the storage boundary.

## Verification

Run the same complete verification used by CI before editing and again against
the final commit before updating the default branch:

```powershell
pwsh -NoLogo -NoProfile -File ./scripts/verify.ps1
```

This checks Go module metadata and formatting without rewriting files, then runs
race tests, vet, build, and a non-mutating Swagger freshness check.
If module metadata is stale, run `go mod tidy` and commit `go.mod` and `go.sum`.
Windows needs a compatible MinGW-w64 compiler. The script uses `gcc` on PATH or
the gardener's compiler under `~/.codex/tools/mingw64`. Missing prerequisites
block implementation; do not skip race verification.
When Swagger annotations change, regenerate the checked-in documentation.
When changing dependencies or the Go toolchain, also run the pinned
`govulncheck` command from `.github/workflows/vulncheck.yml`; it runs in CI
separately from `scripts/verify.ps1`.

## Conventions

- Format Go files with `gofmt`.
- Keep Go source line endings as LF, as enforced by `.gitattributes`, so gofmt
  verification works on Windows as well as Linux.
- Keep `go.mod` and `go.sum` in LF format so `go mod tidy -diff` works consistently
  on Windows as well as Linux.
- Cover handler behavior with route-level tests.
- Keep existing response shapes and status codes compatible unless a requested
  change explicitly updates the API contract.
