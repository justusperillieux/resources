# ADR 0002: Wrap grant causes with %w

| Field | Value |
|---|---|
| Status | Accepted |
| Date | 2026-12-11 |
| Deciders | Justus Perillieux |
| Supersedes | — |
| Related | PRD-0001 |

## Context

`handoff.Encode`, `handoff.Decode` and grant nonce generation returned
errors such as `fmt.Errorf("%w: decode: %v", ErrInvalidGrant, err)`: the
package sentinel was wrapped, the underlying JSON, time-parsing or
random-source error was only formatted. `errors.Is` matched
`ErrInvalidGrant`, but `errors.As` could not reach, for example, a
`*json.SyntaxError` or `*time.ParseError`. The rest of the module already
wraps causes with `%w` (for example descriptor facts and the bolt store's
encoding errors), and the `errorlint` linter flags the non-wrapping verb.

## Decision drivers

- D1 Callers can inspect the specific cause, not only the category.
- D2 One error convention across the module and its siblings (the systemd
  module made the same change in its ADR-0002).
- D3 The public CI lint gate passes without exclusions.

## Considered options

1. **Wrap both with `%w`**
   - Pro: D1, D2, D3; Go supports several `%w` verbs since 1.20.
   - Con: `errors.Is` and `errors.As` now also match the causes; code that
     relied on them *not* matching would change behaviour.
2. **Keep `%v` and exclude the lint rule**
   - Pro: no behaviour change.
   - Con: two conventions in one module; the cause stays unreachable.

## Decision

We will wrap both `ErrInvalidGrant` and the underlying cause with `%w` in
every handoff grant error.

## Consequences

### Positive
- `errors.As(err, &syntaxErr)` and similar checks work through
  `ErrInvalidGrant`, as elsewhere in the module.

### Negative
- A behaviour change for callers that compared causes; none existed before
  the first public release, and no test depended on it.

### Follow-ups
- `TestDecodeWrapsGrantCause` covers the wrapped causes.
