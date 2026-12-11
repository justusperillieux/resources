# PRD 0001: resources

| Field | Value |
|---|---|
| Status | Accepted |
| Implementation | Complete |
| Owners | Justus Perillieux |
| Related ADRs | ADR-0001 |
| Last updated | 2026-12-11 |

Recorded retrospectively for the first public release; describes the
library as implemented.

## 1. Problem and context

Schedulers, provisioners and node agents all repeat the same steps around
compute resources: ask several providers what exists, pick a resource that
satisfies a request, make sure only one caller holds it at a time even
across restarts and lost leases, pass it to another owner, and configure
the host or guest it runs on. Each step is easy to get subtly wrong: two
schedulers claiming the same resource, a stale holder acting after its
lease expired, a handoff that can be replayed or that widens the rights it
transfers, or a host plan that writes half its units before discovering an
invalid one.

resources provides these steps as small, neutral contracts. Discovery and
selection work on vendor-neutral descriptors; claims are fenced with
`distributed-coordination` tokens and persisted by pluggable claim stores;
handoff uses `lifecycle` artifacts with single-use grants; host
configuration and bootstrap run through injected `executor` and `systemd`
implementations. Concrete drivers and integrations live in other modules.

## 2. Users and use cases

- As a **scheduler author**, I want to discover resources from several
  drivers and select the best available one by facts, capacity and
  preferences, with an explanation of the choice.
- As a **scheduler author**, I want to claim a resource so that only one
  owner holds it at a time, with a fencing token I can pass to the resource,
  and have the claim released when my lease ends.
- As a **service operator**, I want claims to survive a restart in a local
  durable store and to be reclaimed once their lease has expired.
- As an **orchestrator**, I want to hand some or all of a claim's rights to
  another owner exactly once, without the recipient gaining rights the
  source did not hold.
- As a **provisioner author**, I want to apply a host plan of commands and
  systemd units that fails before any change if any part is invalid, and to
  run ordered bootstrap steps on a guest, both through interfaces I can fake
  in tests.

## 3. Goals and non-goals

### Goals
- G1 Neutral descriptors and contracts with no vendor, cloud or
  orchestrator types.
- G2 At most one active claim per resource, enforced atomically by the
  claim store, with strictly increasing fencing tokens.
- G3 Claim handoff that is single-use, bound to its recipient and never
  escalates rights.
- G4 Host plans validated and rendered completely before the first side
  effect.
- G5 Every collaborator injectable, so that everything can be tested
  without real hosts, providers or coordination services.

### Non-goals
- NG1 Vendor drivers or adapters for specific providers; they belong in
  modules that import these contracts.
- NG2 Atomic allocation of several resources at once (gangs).
- NG3 Quotas, billing or accounting.
- NG4 Diagnostics adapters and external (network) APIs.

## 4. Functional requirements

| ID | Requirement | Priority (MUST/SHOULD/MAY) |
|---|---|---|
| FR-RES-01 | `Descriptor.Validate` requires a non-empty ID, kind and provider, valid `selection` facts (wrapping the selection error), a state that is empty, `available`, `claimed` or `unavailable`, and capacities with non-empty names and non-negative quantities. Failures match `ErrInvalidDescriptor`. | MUST |
| FR-RES-02 | `NewCollector` rejects a non-positive limit and nil or typed-nil drivers (`ErrInvalidCollector`) and copies the driver slice. | MUST |
| FR-RES-03 | `Collector.List` discovers from every driver with at most `limit` concurrent calls, wraps a driver failure with the driver's name, validates every descriptor, rejects duplicate IDs (`ErrDuplicateResource`) and returns deep copies sorted by ID. `Collector.Get` returns the descriptor with the given ID or `ErrResourceNotFound`. | MUST |
| FR-RES-04 | `Select` lists the inventory, keeps only descriptors in `StateAvailable` that offer at least every requested capacity, ranks them with `selection.Rank` by the request's requirements and score rules, and returns a deep copy of the best one with its score and the codes of its admission reasons followed by those of its score rules. Without a qualifying descriptor it returns `ErrNoCandidate`; inventory and selection errors are returned. | MUST |
| FR-RES-05 | `ClaimStore.Create` requires a claim with ID, resource ID, owner, non-zero fence, lease expiry, state `active`, revision 0 and a non-empty set of unique, known rights (`ErrInvalidClaim`). It rejects a reused claim ID (`ErrClaimConflict` and `ErrClaimIDConflict`), a resource that has an active claim (`ErrClaimConflict` and `ErrResourceOccupied`) and a fence that is not greater than every fence seen for the resource (`ErrStaleFence`). It stores the claim with revision 1. | MUST |
| FR-RES-06 | `ClaimStore.Get` and `ActiveForResource` reject an empty ID (`ErrInvalidClaim`) and return `ErrClaimNotFound` for an unknown claim or a resource without an active claim. Every store method returns copies that the caller may modify without affecting the store, and returns the context's error if it is already cancelled. | MUST |
| FR-RES-07 | `ClaimStore.Transfer` requires a claim ID, distinct non-empty owners, a non-zero fence, a time and valid rights (`ErrInvalidClaim`). It rejects an unknown claim (`ErrClaimNotFound`), a claim that is not active or whose lease has expired at the given time (`ErrClaimNotActive`), a different fence (`ErrStaleFence`), and a source that is not the owner, a claim without `RightTransfer` or rights that are not a subset of the owner's (`ErrClaimConflict`). On success it sets the new owner and rights and increments the revision. | MUST |
| FR-RES-08 | `ClaimStore.Release` requires a claim ID, non-zero fence and time (`ErrInvalidClaim`) and rejects an unknown claim (`ErrClaimNotFound`) or one that is not active (`ErrClaimNotActive`). A different fence is rejected with `ErrStaleFence` while the lease is valid and with `ErrClaimNotActive` after it expired. With the matching fence, the claim becomes `released`, its revision is incremented and its resource is freed; if the lease had expired, `ErrClaimNotActive` is returned even so. | MUST |
| FR-RES-09 | `NewAllocator` rejects a nil or typed-nil inventory, claim store or coordination backend (`ErrInvalidAllocator`) and uses the system clock for a nil or typed-nil clock. | MUST |
| FR-RES-10 | `Allocator.Allocate` returns the context's error if it is already cancelled, rejects a request without claim ID, owner, positive TTL or a non-empty set of unique, known rights (`ErrInvalidClaim`), selects a resource with `Select`, waits for the coordination lease `resources/<resource ID>` with the request's owner and TTL, and persists an active claim carrying the lease's fencing token and expiry. Concurrent allocations of one resource produce exactly one active claim. | MUST |
| FR-RES-11 | If the resource is occupied by an active claim whose lease has expired at the allocator's clock, `Allocate` releases that claim and creates the new one; a live claim or a reused claim ID is not reclaimed and the store's conflict is returned. If the claim cannot be persisted, the lease is released, ignoring `ErrLeaseLost`, with a bounded timeout independent of the caller's cancellation, and the persistence error is returned joined with any release error. | MUST |
| FR-RES-12 | `Allocator.Release` rejects an empty claim ID (`ErrInvalidClaim`), returns the store's error for an unknown claim, and releases an active claim in the store with its fence before releasing its coordination lease. The lease release ignores `ErrLeaseLost` and uses a bounded timeout independent of the caller's cancellation; if it fails, the error is returned and a later `Release` retries it. `ErrClaimNotActive` is returned for a claim whose lease had expired (after cleaning up the lease) and for an inactive claim without a lease held by this allocator. Lease publication and release are serialised. | MUST |
| FR-RES-13 | When a claim's coordination lease ends, the allocator releases the claim in the store with its fence, retrying transient store failures for a bounded time, and stops tracking it once the store releases it or reports it not active. | MUST |
| FR-RES-14 | `bolt.Open` rejects an empty path, opens or creates the database with a lock timeout, restricts the file to mode 0600 (also for an existing file) and creates its buckets. Claims, active-claim indexes, fences and grants persist across `Close` and reopen. Records carry a format version; an unknown version returns `ErrUnsupportedStoreVersion`. The bolt store implements `ClaimStore` and `handoff.GrantStore`. | MUST |
| FR-RES-15 | `handoff.Encode` validates a grant (ID equal to `NonceID` of its nonce, claim ID, distinct non-empty owners, non-zero fence, expiry, valid rights; `ErrInvalidGrant`) and encodes it as a `lifecycle` artifact with `MediaType`, version 1 and metadata `grant_id`. `Decode` rejects invalid or tampered artifacts with the lifecycle error, another media type or version with `lifecycle.ErrInvalidArtifact`, and malformed grant data, an invalid nonce, a metadata mismatch or an invalid grant with `ErrInvalidGrant`. | MUST |
| FR-RES-16 | `Exporter.Export` rejects nil or typed-nil claim and grant stores and a source without claim, recipient or valid rights (`ErrInvalidGrant`). It requires the claim to be active and unexpired (`ErrClaimNotActive`), owned by someone other than the recipient (`ErrInvalidGrant`), and to hold `RightTransfer` and every requested right (`ErrClaimConflict`). It issues a grant with a random 16-byte nonce, the claim's owner, fence and lease expiry and the requested rights, and returns it encoded. A nil or typed-nil clock means the system clock. | MUST |
| FR-RES-17 | `GrantStore.Issue` atomically requires that the grant is new and not consumed, and that its claim is active with the grant's owner, fence and lease expiry and holds `RightTransfer` and every granted right. | MUST |
| FR-RES-18 | `Adopter.Adopt` rejects a nil or typed-nil grant store (`ErrInvalidGrant`), decodes the artifact, rejects an expired grant (`ErrGrantExpired`) and consumes it. `GrantStore.Consume` atomically rejects a consumed grant (`ErrGrantConsumed`), an unknown grant (`ErrClaimNotFound`), a wrong recipient or nonce binding (`ErrClaimConflict`), a different fence (`ErrStaleFence`), an expired grant or claim, and a claim whose owner, fence or rights no longer match; it then moves the claim to the recipient with exactly the granted rights, increments its revision and marks the grant consumed. A grant is adopted at most once, and a recipient without `RightTransfer` cannot hand the claim on. | MUST |
| FR-RES-19 | `handoff.NewProtocol` composes an exporter, a `lifecycle` transport and an adopter; `Protocol.Transfer` exports, sends and adopts a grant and returns the transferred claim and the lifecycle receipt. | MUST |
| FR-RES-20 | `host.NewConfigurator` rejects a nil or typed-nil executor, systemd manager or file writer. | MUST |
| FR-RES-21 | `Configurator.Apply` validates every preflight and postflight command, requires a path for every unit and renders every unit before any side effect. It then runs the preflight commands, writes each unit atomically with mode 0644, reloads the manager once if there are units, enables only the units with `Enable` (it never disables), starts each unit with `JobModeReplace` and waits for its job, and runs the postflight commands, in that order. | MUST |
| FR-RES-22 | `Apply` stops at the first failing step and returns its error; a start job that ends with an outcome other than `done` is an error. It returns the context's error before the first side effect if the context is cancelled, and checks the context before every step. | MUST |
| FR-RES-23 | `OSFileWriter.WriteAtomic` writes to a temporary file in the target's directory, sets the mode, syncs, closes, checks the context immediately before renaming it over the target, syncs the directory, and removes the temporary file on failure. | MUST |
| FR-RES-24 | `bootstrap.Runner.Run` returns the context's error if it is already cancelled, rejects a nil or typed-nil executor, and validates every step (non-empty, unique names; valid commands) before running any. It runs the steps in order, checks the context before each, stops at the first error and returns the results of the completed steps with that error. | MUST |

## 5. Non-functional requirements

| ID | Requirement | Measure |
|---|---|---|
| NFR-RES-01 | Concurrency safety: `Allocator`, `memory.ClaimStore` and `bolt.ClaimStore` are safe for concurrent use; `Collector`, `Configurator` and `Runner` are safe if their collaborators are. | `TestAllocatorConcurrentAllocationCreatesOneActiveClaim`, `TestAllocatorSerializesLeasePublicationWithRelease`; `go test -race -count=1 ./...` in CI. |
| NFR-RES-02 | Dependencies: standard library, `github.com/justusperillieux/selection`, `distributed-coordination`, `concurrency`, `lifecycle`, `executor` and `systemd`, and `go.etcd.io/bbolt` only; no former private module paths. | `go.mod`; `TestReleaseContractPublicDependencies`. |
| NFR-RES-03 | Minimum Go version 1.25; no `toolchain` or `replace` directives; no committed `go.work`; CI tests 1.25.x, oldstable and stable with the race detector and runs golangci-lint with SHA-pinned actions and no secrets. | `TestReleaseContractGoMod`, `TestReleaseContractNoCommittedWorkspace`, `TestReleaseContractGitHubActionsCI`. |
| NFR-RES-04 | Neutrality: the public documentation states the release boundaries (no vendor drivers, gangs, quota or billing, diagnostics adapters or external APIs) and names no vendor or orchestrator. | `TestREADMEContract`. |
| NFR-RES-05 | Security: the bolt database is readable and writable only by its owner; grant nonces come from `crypto/rand`; a grant is consumed at most once and binds its recipient. | `TestOpenRestrictsExistingDatabasePermissions`, `TestAdoptConsumesGrantOnce`, `TestAdoptRejectsWrongRecipientAndNonce`. |
| NFR-RES-06 | Bounded cleanup: lease releases made on the caller's behalf finish within a fixed timeout and are not cut short by the caller's cancellation. | `TestAllocatorBoundsFailedPersistenceCleanup`, `TestAllocatorRetriesLeaseCleanupAfterDurableRelease`. |
| NFR-RES-07 | No logging: the library reports only through return values and never writes to stdout, stderr or a global logger. | Code review. |

## 6. API sketch

Illustrative; the code is authoritative.

```go
package resources

type Descriptor struct {
	ID         ResourceID
	Kind       string
	Provider   string
	Facts      selection.Facts
	Capacity   map[string]Quantity
	Generation uint64
	State      State // available, claimed, unavailable
}

type Driver interface {
	Name() string
	Discover(context.Context) ([]Descriptor, error)
}

type Inventory interface {
	List(context.Context) ([]Descriptor, error)
	Get(context.Context, ResourceID) (Descriptor, error)
}

func NewCollector(drivers []Driver, limit int) (*Collector, error)
func Select(ctx context.Context, inventory Inventory, request Request) (Ranked, error)

type Claim struct {
	ID             ClaimID
	ResourceID     ResourceID
	Owner          string
	Rights         []Right // use, configure, release, transfer
	Fence          coordination.FencingToken
	LeaseExpiresAt time.Time
	State          ClaimState // active, released
	Revision       uint64
}

type ClaimStore interface {
	Create(context.Context, Claim) (Claim, error)
	Get(context.Context, ClaimID) (Claim, error)
	ActiveForResource(context.Context, ResourceID) (Claim, error)
	Transfer(context.Context, TransferRequest) (Claim, error)
	Release(context.Context, ClaimID, coordination.FencingToken, time.Time) error
}

func NewAllocator(inventory Inventory, store ClaimStore, backend coordination.Backend, clock Clock) (*Allocator, error)
func (*Allocator) Allocate(context.Context, AllocationRequest) (Claim, error)
func (*Allocator) Release(context.Context, ClaimID) error

package handoff

type GrantStore interface {
	Issue(context.Context, Grant) error
	Consume(ctx context.Context, id, binding string, fence coordination.FencingToken, at time.Time) (resources.Claim, error)
}

func (Exporter) Export(context.Context, TransferSource) (lifecyclehandoff.Artifact, error)
func (Adopter) Adopt(context.Context, lifecyclehandoff.Artifact) (resources.Claim, error)
func NewProtocol(lifecyclehandoff.Exporter[TransferSource], lifecyclehandoff.Transport, lifecyclehandoff.Adopter[resources.Claim]) (*Protocol, error)

package host

func NewConfigurator(executor.Executor, systemd.Manager, FileWriter) (*Configurator, error)
func (*Configurator) Apply(context.Context, Plan) error

package bootstrap

func (Runner) Run(context.Context, []Step) ([]executor.Result, error)
```

## 7. Acceptance criteria

| Criterion | Requirement(s) | Test(s) |
|---|---|---|
| Descriptor validation | FR-RES-01 | `TestDescriptorValidation`, `TestDescriptorValidationRejectsInvalidFields` |
| Collector construction and listing | FR-RES-02, FR-RES-03 | `TestCollectorSortsByID`, `TestCollectorCopiesDescriptorsAndFindsByID`, `TestCollectorRejectsInvalidInputAndDuplicateResources` |
| Selection | FR-RES-04 | `TestSelectCombinesFactsAndCapacity`, `TestSelectRejectsIneligibleCapacityAndState`, `TestSelectProjectsRankingExplanation`, `ExampleSelect` |
| Claim store contract | FR-RES-05, FR-RES-06, FR-RES-07, FR-RES-08 | `storetest.Run` via `TestClaimStoreContract` in `backend/memory` and `backend/bolt` |
| Allocator construction | FR-RES-09 | `TestAllocatorValidatesDependenciesAndRequests`, `TestAllocatorRejectsTypedNilDependencies`, `TestAllocatorDefaultsTypedNilClock` |
| Allocation | FR-RES-10, NFR-RES-01 | `TestAllocatorConcurrentAllocationCreatesOneActiveClaim`, `TestAllocatorValidatesDependenciesAndRequests`, `ExampleAllocator_Allocate` |
| Reclamation and failed persistence | FR-RES-11, NFR-RES-06 | `TestAllocatorReclaimsExpiredClaimAfterRestart`, `TestAllocatorDoesNotReclaimExpiredClaimForDuplicateClaimID`, `TestAllocatorBoundsFailedPersistenceCleanup` |
| Allocator release | FR-RES-12, NFR-RES-01, NFR-RES-06 | `TestAllocatorReleasePersistsBeforeReleasingLease`, `TestAllocatorRetriesLeaseCleanupAfterDurableRelease`, `TestAllocatorReleaseCleansExpiredTrackedLease`, `TestAllocatorSerializesLeasePublicationWithRelease` |
| Lease loss | FR-RES-13 | `TestAllocatorLeaseLossReclaimsExpiredClaim`, `TestAllocatorLeaseWatcherRetriesTransientStoreFailure` |
| Durable bolt store | FR-RES-14, NFR-RES-05 | `TestClaimStorePersistsAcrossReopen`, `TestOpenRestrictsExistingDatabasePermissions`, `TestClaimStoreRejectsUnknownVersion` |
| Grant encoding | FR-RES-15 | `TestEncodeRejectsTamperedDigest` |
| Export | FR-RES-16 | `TestExporterRejectsRightsEscalation`, `TestExporterRequiresCurrentTransferRight`, `TestExporterBindsGrantToActiveClaim`, `TestExporterTreatsTypedNilOptionalClockAsDefault` |
| Grant issue | FR-RES-17 | `TestGrantStoreIssueRequiresCurrentTransferRight` |
| Adoption | FR-RES-18, NFR-RES-05 | `TestAdoptConsumesGrantOnce`, `TestAdoptedFiniteRightsCannotBeHandedOffAgain`, `TestAdoptRejectsWrongRecipientAndNonce`, `TestAdoptRejectsExpiredGrant` |
| Handoff protocol | FR-RES-19 | `TestProtocolTransfersThroughLifecycleTransport` |
| Configurator construction | FR-RES-20 | `TestConfiguratorValidatesDependenciesAndPlan` |
| Host plan order | FR-RES-21 | `TestConfiguratorRendersBeforeReloadAndStart`, `TestConfiguratorRendersAllUnitsBeforeAnyMutation`, `TestConfiguratorRunsPreflightAndPostflightAroundUnitMutation`, `TestConfiguratorEnableOnlyWhenRequestedAndNeverDisables`, `Example_hostAndBootstrapComposition` |
| Host plan failures | FR-RES-22 | `TestConfiguratorStopsAfterFailedStartJob`, `TestConfiguratorFailsBeforeMutationWhenRenderingAnyUnitFails`, `TestConfiguratorValidatesDependenciesAndPlan`, `TestConfiguratorHonorsCanceledContextBeforeMutation` |
| Atomic file writer | FR-RES-23 | `TestOSFileWriterWriteAtomicReplacesFileWithMode`, `TestOSFileWriterChecksCancellationImmediatelyBeforeRename` |
| Bootstrap runner | FR-RES-24 | `TestRunnerRunsStepsInOrder`, `TestRunnerStopsOnFirstExitErrorAndReturnsCompletedResults`, `TestRunnerReturnsCompletedResultsForFirstGenericError`, `TestRunnerValidatesStepsBeforeRunningAnyCommand`, `TestRunnerHonorsCanceledContextBeforeRunningAnyCommand`, `TestRunnerRejectsTypedNilExecutor` |
| README and release boundaries | NFR-RES-04 | `TestREADMEContract` |
| Go floor, dependencies and CI gates | NFR-RES-02, NFR-RES-03 | `TestReleaseContractGoMod`, `TestReleaseContractPublicDependencies`, `TestReleaseContractNoCommittedWorkspace`, `TestReleaseContractGitHubActionsCI` |

## 8. Source references

- [`selection`](https://github.com/justusperillieux/selection): facts,
  requirements, score rules and deterministic ranking used by `Select`.
- [`distributed-coordination`](https://github.com/justusperillieux/distributed-coordination):
  leases and fencing tokens behind every claim.
- [`lifecycle`](https://github.com/justusperillieux/lifecycle): handoff
  artifacts, transports and the export–transport–adopt protocol.
- [`executor`](https://github.com/justusperillieux/executor) and
  [`systemd`](https://github.com/justusperillieux/systemd): commands, unit
  rendering and the unit manager contract used by `host` and `bootstrap`.
- Martin Kleppmann, "How to do distributed locking" (2016): fencing tokens
  that a store checks on every write.

## 9. Open questions

- Q1 Should the `ClaimStore` contract suite in `internal/storetest` become
  public for implementers outside this module?
- Q2 `handoff.MediaType` is still
  `application/vnd.justusschock.resource-grant+json`. Should the first
  public release rename it to the `justusperillieux` namespace, as the
  systemd and terminal modules did, accepting that grants exported by
  earlier builds can no longer be adopted?
- Q3 `handoff.Encode`, `Decode` and nonce generation wrap `ErrInvalidGrant`
  but format the underlying JSON, time-parsing or random-source error with
  `%v`. Should the cause become reachable with `errors.Is` and `errors.As`?
- Q4 Only `backend/bolt` implements `handoff.GrantStore`. Should
  `backend/memory` provide one for tests and single processes?
- Q5 The library records `use`, `configure` and `release` rights but
  enforces only `transfer`; `Allocator.Release` releases a claim by ID
  without checking its owner or `RightRelease`. Should enforcement stay with
  callers?
