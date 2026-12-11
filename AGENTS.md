# AGENTS.md

Rules for anyone, human or agent, changing resources. They are binding. If a
change has to break one, say so in the pull request and, where it is a design
decision, record it in an ADR.

resources is a Go library of neutral contracts for compute resources:
driver-based discovery, selection by facts, capacity and scores, fenced and
durable claims with an allocator, single-use claim handoff, host
configuration with systemd units and ordered guest bootstrap. Its
requirements and design decisions are recorded in [docs/](docs/README.md).

## Docs first

No behaviour is added or changed before the documents that govern it say so.

- **PRDs** (`docs/prd/NNNN-title.md`, from [the template](docs/prd/TEMPLATE.md))
  state *what* the library does: problem, use cases, goals and non-goals,
  functional requirements `FR-RES-NN`, non-functional requirements
  `NFR-RES-NN`, API sketch, acceptance criteria mapped to named tests, open
  questions. This library's area code is `RES`.
- **ADRs** (`docs/adr/NNNN-title.md`, MADR style, from
  [the template](docs/adr/TEMPLATE.md)) state *how and why*: context, decision
  drivers, considered options with pros and cons, decision, consequences.
- **Lifecycle.** New PRDs and ADRs start as `Proposed` and are reviewed in a
  pull request; merged, they become `Accepted`. Implementation follows
  acceptance — for small changes in the same pull request, as separate
  commits, documents first.
- A decision made while implementing gets a new ADR **in the same pull
  request as the code**. Changing public API, adding a dependency, changing a
  wire or storage format (the handoff grant artifact, the bolt records),
  changing claim, fence or rights semantics, or changing error, ownership,
  concurrency or cancellation semantics always needs one.
- **Accepted ADRs are never edited**, except for their status line. To change
  a decision, add a new ADR with `Supersedes: ADR-NNNN` and set the old one to
  `Superseded by ADR-MMMM`.
- PRDs are kept current: a pull request that changes behaviour updates the
  requirements it touches. Requirement IDs are never reused or renumbered.
- [docs/README.md](docs/README.md) indexes every PRD and ADR with its status;
  update it whenever a document is added or changes status.
- **Traceability.** Tests cite the requirement they verify in a comment
  (`// FR-RES-03`). Every functional requirement has at least one test.

## Public API

- The public API is every exported identifier outside `internal/`. It is
  documented, covered by tests and changed only through an ADR.
- Implementation details live under `internal/` or stay unexported. Do not
  export something only to test it; test from inside the package instead.
- The `ClaimStore` contract suite in `internal/storetest` is not public yet
  (PRD-0001 Q1).
- Stored and transferred strings (`State`, `ClaimState` and `Right` values,
  the handoff media type and the bolt record versions) are persisted by
  callers; changing one is a breaking change.
- Versioning follows semver. While the major version is `0`, a minor release
  may break the API; every break is listed in `CHANGELOG.md` and backed by an
  ADR.

## Layout

- `.` (package `resources`): descriptors and their validation, the `Driver`
  and `Inventory` contracts and the `Collector`, `Select`, claims, rights
  and the `ClaimStore` contract, the `Allocator`, and the sentinel errors.
- `backend/memory/`: an in-memory `ClaimStore`.
- `backend/bolt/`: a durable `ClaimStore` and `handoff.GrantStore` in a bbolt
  file.
- `handoff/`: single-use handoff grants, their encoding as `lifecycle`
  artifacts, the exporter, adopter and protocol.
- `host/`: host configuration plans, the `Configurator` and the atomic
  `OSFileWriter`.
- `bootstrap/`: ordered guest bootstrap steps and their `Runner`.
- `internal/storetest/`: behavioural suite for `ClaimStore` implementations.
- `docs/`: PRDs, ADRs and their index.

## Engineering rules

1. **Small, explicit contracts.** Every exported type and function documents
   its behaviour, errors, ownership, concurrency safety and cancellation.
2. **Dependencies.** Standard library, `github.com/justusperillieux/selection`,
   `github.com/justusperillieux/distributed-coordination`,
   `github.com/justusperillieux/concurrency`,
   `github.com/justusperillieux/lifecycle`,
   `github.com/justusperillieux/executor`,
   `github.com/justusperillieux/systemd` and `go.etcd.io/bbolt` only. A new
   dependency needs an ADR.
3. **Neutrality.** No vendor drivers, cloud or orchestrator APIs, quota,
   billing or diagnostics adapters; those live in modules that import these
   contracts.
4. **Errors.** Sentinel errors are part of the API; wrap with `%w` and test
   with `errors.Is`/`errors.As`.
5. **Context.** Operations that block or do I/O take `ctx context.Context`
   first and honour cancellation.
6. **Fencing.** Every claim mutation is checked against fencing tokens
   inside the store, atomically with the change.
7. **No logging in the library.** Report through return values; never write
   to stdout/stderr or a global logger.
8. **Concurrency.** Every exported type states whether it is safe for
   concurrent use; tests run with the race detector.

## Testing

- Unit tests for every package, using fake drivers, executors, managers,
  file writers, clocks and the in-memory coordination backend instead of
  real hosts.
- Every `ClaimStore` implementation runs `internal/storetest`.
- Real-time waits in tests serve only as safety timeouts or bounded
  "nothing happens" checks; prefer `testing/synctest` for new tests that
  involve time or goroutine coordination.
- `readme_contract_test.go` pins the README's sections and install line;
  `release_contract_test.go` pins the repository contract (Go floor, public
  dependencies, CI gates).
- Tests are deterministic and pass with `go test -race -count=3 ./...`.

## Workflow

- Branch from `main`, open a pull request, merge only with green CI. Nothing
  is pushed to `main` directly.
- Commit subjects use conventional-commit prefixes (`feat:`, `fix:`,
  `refactor:`, `docs:`, `test:`, `ci:`, `chore:`; `!` for breaking changes)
  and say what changed; the body says why.
- Before opening a pull request:

  ```sh
  gofmt -l .                     # prints nothing
  go vet ./...
  go test -race -count=1 ./...
  golangci-lint run ./...
  go mod tidy && git diff --exit-code go.mod go.sum
  ```

  This repository is a single module. The optional `.pre-commit-config.yaml`
  runs gofmt, vet and the tests as local hooks.
- CI workflows pin every action to a full commit SHA, use only `push` and
  `pull_request` triggers (never `pull_request_target`) and read-only
  permissions. Dependabot keeps Go modules and actions current.
- Releases are tags `vX.Y.Z` on `main`, with the changelog section as
  release notes.
