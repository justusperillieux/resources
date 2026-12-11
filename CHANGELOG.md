# Changelog

All notable changes to this project are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).
While the major version is `0`, a minor release may break the API.

## [Unreleased]

## [0.1.2] - 2026-12-11

### Changed

- Update sibling module dependencies:
  - `concurrency` v0.4.0.
  - `distributed-coordination` v0.2.1.
  - `executor` v0.4.0.
  - `lifecycle` v0.2.1.
  - `selection` v0.2.1.
  - `systemd` v0.1.1.

## [0.1.1] - 2026-12-11

### Changed

- Update the executor dependency to v0.3.0.

## [0.1.0] - 2026-12-11

First public release.

### Added

- Neutral resource descriptors with kind, provider, `selection` facts,
  non-negative capacities, generation and state, validated by
  `Descriptor.Validate`.
- The `Driver` and `Inventory` contracts and `NewCollector`, which discovers
  from every driver with bounded concurrency, validates and deep-copies the
  descriptors, rejects duplicate IDs and lists them sorted by ID.
- `Select`, which keeps available descriptors with enough capacity, ranks
  them with `selection` requirements and score rules, and returns the best
  candidate with its score and explanation codes, or `ErrNoCandidate`.
- Claims with finite rights (`use`, `configure`, `release`, `transfer`),
  fencing tokens, lease expiry and revisions, and the `ClaimStore` contract
  for creating, reading, transferring and releasing them.
- `NewAllocator`, which selects a resource, acquires its
  `distributed-coordination` lease, persists one active claim per resource,
  reclaims claims whose lease has expired, releases the durable claim before
  the lease, and releases the claim when the lease is lost.
- Package `backend/memory`: an in-memory `ClaimStore`.
- Package `backend/bolt`: a durable `ClaimStore` and `handoff.GrantStore` in
  a bbolt file with owner-only permissions and versioned records.
- Package `handoff`: single-use grants bound to a claim's owner, fence,
  lease expiry and a random nonce, encoded as `lifecycle` handoff artifacts,
  with an exporter, an adopter and a protocol over a `lifecycle` transport,
  using media type `application/vnd.justusperillieux.resource-grant+json`
  (ADR-0003).
  Grant errors wrap both `ErrInvalidGrant` and the underlying cause, so
  `errors.Is` and `errors.As` reach either (ADR-0002).
- Package `host`: configuration plans that render every systemd unit before
  any change, then run preflight commands, write unit files atomically,
  reload, enable, start and wait for each unit, and run postflight commands;
  `OSFileWriter` writes files atomically.
- Package `bootstrap`: a `Runner` that validates ordered, uniquely named
  steps and runs them through an executor, stopping at the first failure.
- Requirements and architecture decision records under `docs/`.

Requires Go 1.25 or newer, `github.com/justusperillieux/concurrency`,
`distributed-coordination`, `executor` and `lifecycle` v0.2.0, and
`github.com/justusperillieux/selection` and `systemd` v0.1.0.

[Unreleased]: https://github.com/justusperillieux/resources/compare/v0.1.2...HEAD
[0.1.2]: https://github.com/justusperillieux/resources/compare/v0.1.1...v0.1.2
[0.1.1]: https://github.com/justusperillieux/resources/compare/v0.1.0...v0.1.1
[0.1.0]: https://github.com/justusperillieux/resources/releases/tag/v0.1.0
