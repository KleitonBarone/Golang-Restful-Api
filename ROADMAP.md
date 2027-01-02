# Roadmap

## Next

No capabilities are scheduled.

## Completed

- An on-demand PowerShell check compares the pinned Scalar script's SHA-384
  digest with the integrity value in `docs/scalar.html`. Normal verification
  tests the comparison offline.

- Shared router middleware suppresses HEAD response bodies, including 416
  errors for unsatisfiable ranges on `/docs` and `/swagger/doc.json`.
  GET requests retain their error bodies.

- Unmatched HEAD requests return 404 with the JSON error content type and
  no response body at the router boundary.

- The HTTP decoder requires a validation method on each mutation request
  type. POST and PUT select `album`, and PATCH selects `albumPatch`.
  Validation messages and their order are unchanged.

- The standalone JSON reader returns the zero value alongside decoding errors,
  even when an unknown or mistyped field follows a valid field. HTTP responses
  are unchanged.

- Album list query validation and next-page URL construction share
  `album_list_query.go`. GET and HEAD still return the same errors, totals,
  and links, including when the next offset approaches the integer limit.

- Developers and CI share one pinned Swagger generation script. Local runs
  update the checked-in JSON and YAML, and verification generates temporary
  copies for comparison.

- Unfiltered album counts use the collection length, and unfiltered pages
  copy only the requested range under the same read lock as the total.
  Neither operation scans skipped albums. Artist filters still match exactly.

- The service defaults to Gin release mode at startup, suppressing debug
  route dumps and the debug-mode warning. Set `GIN_MODE=debug` to opt into
  debug output.

- CI runs a pinned `govulncheck` on pushes, pull requests, and a weekly
  schedule in a workflow separate from canonical verification. Newly
  published advisories for Go or module dependencies then fail visibly
  instead of waiting for a manual scan, and local verification stays
  independent of the vulnerability database.

- Builds use `github.com/quic-go/quic-go` 0.59.1, which Gin pulls in for
  HTTP/3 support, so `govulncheck` no longer reports GO-2026-5676 (QPACK
  trailer expansion memory exhaustion) as reachable from the server.

- Builds use Go 1.26.12 through the `go.mod` toolchain directive, which CI's
  `setup-go` also reads, and `golang.org/x/net` 0.64.0. `govulncheck` no
  longer reports reachable Go or `x/net` vulnerabilities, including
  GO-2026-6859 (`MaxBytesReader` race), GO-2026-6617, and GO-2026-7052
  (HTTP/2 trailer CPU use). The module now requires Go 1.26.

- The Scalar script tag carries a Subresource Integrity hash for the exact
  pinned file, so browsers refuse a CDN response that differs from the
  reviewed release. The README explains how to update the version and hash.

- The checked-in OpenAPI output contains only the JSON and YAML documents.
  Removing the unused generated Go package `docs/docs.go` drops `swag` and the
  `go-openapi` modules from `go.mod`, including a `yamlutils` release affected
  by GO-2026-7138. Regeneration still uses the same pinned `swag` command, and
  served documents are unchanged.

- The test suite drops the check that router construction leaves Gin's
  process-wide `EnableDecoderDisallowUnknownFields` unchanged. Request bodies
  are decoded by `readJSONRequest` without Gin binding, so nothing in the
  service reads or writes that setting. Route behavior is unchanged.

- Route-level tests in `main_test.go` send bodyless requests through one
  shared `serve` helper beside `serveJSON`, replacing the repeated
  `httptest.NewRequest`, `httptest.NewRecorder`, and `ServeHTTP` steps.
  Requests that set headers or inspect the request keep building it directly.
  Coverage and assertions are unchanged.

- HTTP server lifecycle tests (`listenAddress`, `newHTTPServer` limits,
  bound-address logging, graceful drain, and forced close) live in
  `http_server_test.go` beside `main.go`, so `main_test.go` holds the
  route-level tests the repository instructions describe. Coverage and
  assertions are unchanged.

- Route-level tests send JSON request bodies and read error messages through
  shared test helpers, replacing the repeated request, `Content-Type`,
  recorder, and `errorResponse` decoding steps in `main_test.go` and
  `path_params_test.go`. Coverage and assertions are unchanged.

- Router fallbacks and path-parameter errors write the shared error shape
  through `respondError`, instead of three direct `errorResponse`
  constructions in `router.go` that bypass the helper the album handlers
  use. Statuses and messages are unchanged.

- Album handlers write client errors through one helper that takes the status
  and message, replacing nine repeated `IndentedJSON(..., errorResponse{...})`
  constructions in `handlers.go`, including the shared not-found response.
  Statuses and bodies are unchanged.

- Next-page `Link` headers are built from the validated artist, limit, and
  offset instead of a retained copy of the raw parsed query, so the list query
  no longer carries `url.Values` beside its typed page and links contain only
  parameters the API understands. Links for supported parameters are
  unchanged.

- JSON request decoding (`readJSONRequest`, `validJSONText`,
  `scanTopLevelFields`, `foldJSONFieldName`, and the null-rejection marker)
  lives in `json_request.go` beside its existing `json_request_test.go`, so
  `handlers.go` holds only HTTP handlers and their response helpers, as the
  repository instructions describe. Behavior is unchanged.

- Album-list query parsing reads each parameter's value and presence through
  `singleQueryValue`, so `queryArtist` and `queryIntAtLeast` no longer each
  repeat a combined `err != nil || !values.Has(name)` check after the helper
  already inspected the parameter. Messages and their order are unchanged.

- Next-page `Link` construction builds its query from a copy instead of
  setting `offset` on the parsed query values held by the list query, so
  writing pagination headers cannot change the validated request it
  describes. Links and totals are unchanged.

- `HEAD /health` reuses the GET handler through the shared bodyless HEAD
  writer, like album lookup and collection HEAD, so `getHealth` no longer
  branches on the request method. Status, content type, and the empty body
  are unchanged.

- Partial album updates reject an explicit null for any top-level field
  through a marker on the patch type, instead of a hard-coded list of folded
  names that duplicates the patch type's JSON tags and must be kept in sync
  with them. Unknown fields still fail decoding. Statuses and messages are
  unchanged.

- Album-list query parsing validates `artist` through one helper, like
  `limit` and `offset`, instead of reading it with `singleQueryValue` and
  checking blankness and UTF-8 in a separate presence-dependent step.
  Messages and their order are unchanged.

- Storage test doubles embed the synchronized in-memory store and override
  only the method a test observes, replacing the parallel `stubAlbumStore`
  implementation whose `count` ignores the artist filter. Route behavior and
  coverage of the storage boundary are unchanged.

- Partial album updates detect explicit null fields during the existing
  top-level field scan instead of unmarshalling the body into a separate map
  first, so each mutation body is walked once before typed decoding. The
  patch type no longer needs a custom JSON unmarshaler. Statuses and messages
  are unchanged.

- Album list storage takes the artist filter, limit, and offset as one typed
  page value, which the parsed list query embeds, instead of two adjacent
  integers and a string, so call sites cannot silently transpose limit and
  offset. Results and totals are unchanged.

- JSON request decoding returns the zero value on every failure path, so a
  partially decoded or invalid body can never escape alongside `false`.
  Statuses and messages are unchanged.

- Album replacement passes only the validated album to storage, which reports
  whether it existed, instead of a redundant path ID and an echoed album.
  Statuses and bodies are unchanged.

- Album lookup, replacement, partial update, and deletion return their 404
  through one shared response instead of four repeated `album not found`
  literals. Statuses and bodies are unchanged.

- The in-memory store's `count` and `listPage` share one artist-matching rule,
  so HEAD totals and GET pages cannot disagree about which albums match a
  filter. Results and the page-only copy are unchanged.

- POST, PUT, and PATCH decode and validate request bodies in one step, so the
  three handlers no longer repeat the validation-to-400 mapping after
  decoding. Statuses, messages, and their order are unchanged.

- Full and partial album validation return `error` instead of an
  empty-string sentinel, so the compiler distinguishes valid results from
  messages at every handler call site. Messages and their order are
  unchanged.

- JSON mutation bodies are read and decoded by one pure function that returns
  an error, so the HTTP layer maps size and decode failures to responses in
  one place instead of four repeated `invalid request body` branches.
  Statuses and messages are unchanged.

- Bodyless HEAD responses for health, album lookup, and collection metadata
  set status and JSON content type through one helper instead of three
  repeated header literals. Statuses, headers, and empty bodies are unchanged.

- Full and partial album validation share the title, artist, and price rules,
  so the two validators cannot drift apart. Messages and their order are
  unchanged.

- Album-list requests parse `artist`, `limit`, and `offset` into one typed
  query value with a pure function, so GET and HEAD no longer thread
  `(value, exists, ok)` results and repeated presence checks through the
  handler. Error messages, their order, status codes, and next-page links are
  unchanged.

- Album mutation validation checks the entire body for one JSON value before
  decoding the album fields. It rejects malformed trailing data and extra JSON
  values without a second end-of-body decode.

- Album limit and offset share one integer validator with their existing bounds
  and error messages. An explicit zero offset still returns totals on GET and
  HEAD.

- Reads, duplicate checks, updates, and deletion in the in-memory album store
  share one exact ID lookup under the caller's existing lock.

- The Scalar page and the OpenAPI document share route registration for GET,
  HEAD, content-derived ETags, and trailing-slash redirects.

- The PowerShell album walkthrough generates a fresh demo ID on each run.
  Canonical verification reruns it with an album left by an interrupted run
  and checks that existing albums are preserved.

- All album collection GET requests use the same storage method for payloads.
  Unfiltered full lists still omit pagination headers, and HEAD uses a separate
  count when filtering or pagination requires collection metadata.

- The served OpenAPI document describes album and readiness HEAD responses as
  bodyless, including album lookup and query errors. Collection HEAD operations
  still document their pagination headers.

- The embedded `/docs` HTML includes a content-derived ETag and supports
  conditional GET and HEAD requests through the standard-library content
  server. Matching tags return 304 without a body, while stale tags retain
  the normal response.

- The runnable PowerShell album walkthrough follows next-page links to the
  final page. Canonical verification checks that traversal returns every album
  once in collection order, terminates without a next link, and leaves sample
  albums unchanged.

- A runnable PowerShell OpenAPI walkthrough captures an ETag, revalidates with
  GET and HEAD, and demonstrates a stale-tag response. Canonical verification
  executes the published commands and checks statuses, tags, and body lengths.

- Limited album GET and HEAD responses include a relative next-page `Link`
  when more matching albums remain in the request's storage snapshot. Links
  preserve the artist filter and page size, and stop at the final page without
  overflowing large offsets or limits.

- OpenAPI document GET and HEAD responses include a content-derived ETag.
  Matching conditional requests return 304 without a body, including weak tags,
  tag lists, and wildcards, while stale tags retain the normal response.

- OpenAPI document trailing-slash redirects preserve query strings and ignore
  untrusted forwarding prefixes, matching the other documentation routes.
  GET retains a 301 redirect and HEAD retains a 307 redirect without a body.

- Canonical Go race tests have a five-minute timeout, shorter than CI's
  ten-minute job limit, so stalled tests report Go's goroutine diagnostics
  before the runner terminates verification.

- The runnable PowerShell walkthrough finds the updated demo album with an
  encoded artist filter and checks its matching total with GET and HEAD.
  Canonical verification executes these commands against a local server and
  checks the filtered album, totals, HEAD status, and empty response body.

- Clients can filter albums by an exact, case-sensitive artist name before
  pagination. GET pages and filtered totals share a locked storage snapshot;
  HEAD returns matching totals without copying album payloads. README and
  OpenAPI document matching and validation.

- Generated OpenAPI schemas provide valid album and partial-update examples,
  including positive prices and a separate demo ID. A route-level check submits
  the served examples to POST, PUT, and PATCH so documentation clients have
  examples that satisfy the API's request contract.

- The startup log reports the actual bound listening address, including the
  assigned port when `LISTEN_ADDRESS` requests port zero, so local clients can
  find the server.

- Canonical verification runs the documented PowerShell album walkthrough against
  an isolated local HTTP server on both CI platforms. It checks each workflow
  result and confirms that sample albums remain unchanged after deletion.

- Scalar loads the generated OpenAPI JSON embedded directly in the binary.
  GET and HEAD document checks retain serving-origin behavior without bundling
  the unused Swagger UI handler, assets, or their two direct dependencies.

- CI runs canonical verification on Ubuntu and Windows Server 2022, including
  module metadata, LF formatting, race tests, vet, build, and Swagger freshness.
  A failure on either platform leaves the other job running for useful feedback.

- A runnable PowerShell walkthrough covers creation, lookup, replacement,
  partial updates, pagination totals, and deletion without changing sample
  albums. The README explains that albums live in memory and reset on restart.

- `HEAD /swagger/doc.json` supports link and uptime checks for the OpenAPI
  document loaded by Scalar, matching GET metadata without a response body.

- Canonical verification rejects stale Go module metadata without rewriting
  `go.mod` or `go.sum`, before running tests. Module files use LF line endings
  so the check works consistently on Windows and Linux.

- CI verification has a ten-minute job timeout so stalled setup, Go, or Swagger
  commands cannot consume the default six-hour runner window.

- `HEAD /docs` returns GET's status and content type without a response body for
  link and uptime checks. Its trailing-slash redirect uses 307, preserves query
  strings, and ignores untrusted forwarding headers.

- Single-album HEAD requests check existence and return GET status and content
  type without JSON-encoding the album payload. Missing albums retain the shared
  error response metadata and an empty body.

- CI cancels superseded runs of the same workflow for a branch or pull request,
  keeping race, vet, build, and Swagger checks focused on the latest revision
  while separate refs retain independent runs.

- Collection HEAD requests preserve GET validation, content type, and pagination
  totals without copying or JSON-encoding album payloads. Paginated requests
  obtain only the synchronized collection count; unpaginated requests do not
  read storage.

- README and OpenAPI descriptions document the enforced POST, PUT, and PATCH
  JSON request contract, including the 64 KiB complete-body limit, required
  media type, rejected fields and JSON values, and unchanged state on rejection.

- `HEAD /albums` and `HEAD /albums/{id}` reuse GET validation, lookup status,
  content type, and pagination totals without response bodies. Trailing-slash
  HEAD redirects preserve escaped IDs and query strings without trusting
  forwarding headers.

- The interactive documentation pins Scalar to version 1.76.0 so CDN package
  updates cannot change the UI independently of repository changes.

- Album creation and replacement reject IDs `.` and `..` so canonical album
  URLs cannot resolve to the collection or its parent. Other IDs containing
  dots remain accepted.

- Canonical verification rejects unformatted Go source without rewriting files,
  so local checks and CI enforce the repository's existing gofmt convention
  alongside race tests, vet, build, and Swagger freshness.

- Health and documentation trailing-slash redirects ignore untrusted
  `X-Forwarded-Prefix` headers while preserving query strings, GET's 301
  responses, and HEAD health checks' 307 responses.

- `HEAD /health` returns the existing readiness status and content type without
  a response body for clients that only need status and headers.

- Collection trailing-slash redirects ignore untrusted `X-Forwarded-Prefix`
  headers while preserving query strings, GET's 301 response, and POST's
  method-preserving 307 response.

- Trailing-slash redirects preserve escaped album IDs and query strings across
  lookup, replacement, partial updates, and deletion, retaining GET's 301 and
  mutations' method-preserving 307 responses.

- Request logs use the connection peer's client IP instead of trusting spoofed
  forwarding headers from direct connections.

- Interactive OpenAPI requests use the serving host and scheme, so documentation
  works with `LISTEN_ADDRESS` overrides.

- Canonical album URLs preserve literal plus signs alongside escaped path
  separators, so lookup and mutations cannot target another ID with a space.

- Deleted albums are cleared from the in-memory slice's unused backing storage
  so removed strings are not retained until later writes replace them.

- Album mutations reject unpaired Unicode surrogate escapes without changing
  stored albums, while preserving valid pairs and literal replacement characters.

- Paginated album requests copy only the requested page and obtain the total
  count from the same locked storage snapshot, without copying the full collection.

- Partial album updates reject explicit null values for Unicode aliases of
  mutable fields, including `artiſt`, without applying other supplied changes.

- Album mutations reject duplicate JSON fields under the same Unicode case
  folding used by the decoder, including `artist` and `artiſt`, without changing
  stored albums.

- Generated OpenAPI schemas document required album fields, non-blank text,
  and strictly positive prices. Partial updates keep fields optional while
  documenting the constraints on supplied values.

- Album-list requests reject malformed query strings, including invalid percent
  escapes and unescaped semicolon separators, so parsing errors cannot silently
  drop pagination limits.

- Empty album collections return a JSON array for both full and paginated lists,
  including after deleting the last album and when an alternate store returns a
  nil slice. Paginated empty collections retain a total count of zero.

- Album lookup not-found responses use the shared error schema in both the
  handler and generated OpenAPI specification.

- Local verification and CI use one command for race tests, vet, build, and
  non-mutating Swagger freshness checks.

- Album request decoding no longer changes Gin's process-wide JSON decoder
  setting when a router is constructed.
- Album mutations reject invalid UTF-8 bytes instead of silently storing
  replacement characters in text fields.
- Album mutation requests reject duplicate JSON field names so a single
  payload cannot assign conflicting values to the same field.
- Empty partial album updates return a client error instead of reporting a
  successful update with no changes.
- Paginated album requests reject repeated `limit` or `offset` parameters
  instead of silently using the first value.
- Partial album updates reject explicit `null` values instead of silently
  treating them as omitted fields.
- Partial album updates let clients change selected mutable fields without
  resending the complete album.
- Paginated `GET /albums` responses include the collection's total count so
  clients can determine whether another page exists.
- Album IDs containing escaped path separators round-trip through the
  canonical URLs returned by mutation endpoints.
- Successful album creation includes the canonical album URL in the `Location`
  response header.
- Unmatched routes and unsupported HTTP methods return the API's JSON error
  shape instead of Gin's plain-text fallback responses.
- The server force-closes remaining HTTP connections when graceful shutdown
  reaches its deadline, then waits for the serving goroutine to stop before
  returning the shutdown error.
- `GET /health` appears in the generated OpenAPI specification so the
  interactive documentation matches the public routes and README.
- CI runs the test suite with the race detector so synchronized storage and
  concurrent route behavior stay checked on every change.
- Album mutations return the documented 413 response whenever the complete
  request exceeds the 64 KiB body limit, including excess trailing data after a
  valid JSON value.
- Request headers are capped at a documented 16 KiB service limit instead of
  relying on the larger `net/http` default.
- HTTP response writes have a ten-second deadline so slow readers cannot hold
  server resources after handlers finish their bounded work.
- Complete HTTP request reads have a ten-second deadline so clients cannot
  trickle album mutation bodies indefinitely.
- Album mutation routes reject non-JSON media types with a documented 415
  response.
- `GET /albums` accepts validated `limit` and `offset` pagination while requests
  without pagination parameters retain the full-list response.
- HTTP request-header reads and idle connections have explicit timeouts so slow
  clients cannot hold server resources indefinitely.
- Album mutation routes reject request bodies containing more than one JSON
  value instead of accepting the first value and ignoring the rest.
- A lightweight `GET /health` endpoint returns a stable response for local and automated readiness checks.
- The HTTP server handles interrupt and termination signals by allowing in-flight requests up to five seconds to finish before shutdown.
- JSON mutation request bodies are capped at 64 KiB and oversized payloads receive a 413 response without changing stored albums.
- Create and update requests reject unknown JSON fields instead of silently accepting misspelled input.
- CI regenerates Swagger files from handler annotations and rejects documentation drift.
- Route-level test coverage for the existing list, lookup, and create behavior.
- Create requests reject malformed or incomplete albums with documented client-error responses.
- Shared in-memory album access is synchronized for concurrent requests.
- Routing, HTTP handlers, and synchronized in-memory storage are separated for independent testing and composition.
- Compatible update and delete operations include route-level tests and API documentation.
- Continuous integration runs tests, static analysis, and builds for pushes and pull requests.
- HTTP handlers depend on a storage abstraction with a synchronized in-memory implementation, allowing persistence to be added without changing route behavior.
- Album creation rejects duplicate IDs atomically, including concurrent requests, so lookup and mutation routes retain one record per ID.
- The server listen address is configurable through `LISTEN_ADDRESS`, and startup failures terminate the process with an error.
