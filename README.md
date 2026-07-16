# go-resources

Generic resource claims, leasing, handoff, management, host configuration, and guest bootstrap for Go.

> **Status:** Initial repository scaffold; the public API has not been implemented yet.

Module path: `github.com/justusschock/go-resources`

## Scope

Resource-independent identity, inventory, claims, finite-right transfer, leases, fencing, allocation, host configuration, guest bootstrap, and control drivers.

This library is private, Grid-independent, and intended for reuse by future Go projects.

## Target platform dependencies

Required imports:

- [`go-concurrency`](https://github.com/justusschock/go-concurrency)
- [`go-selection`](https://github.com/justusschock/go-selection)
- [`go-distributed-coordination`](https://github.com/justusschock/go-distributed-coordination)
- [`go-lifecycle`](https://github.com/justusschock/go-lifecycle)
- [`go-executor`](https://github.com/justusschock/go-executor)
- [`go-systemd`](https://github.com/justusschock/go-systemd)

Optional adapter imports:

- [`go-diagnostics`](https://github.com/justusschock/go-diagnostics)

Optional integrations must remain one-way: concrete adapters import their neutral contracts, never the reverse.

## Design constraints

- Keep public contracts independent of Grid and product-specific resource types.
- Keep the dependency graph acyclic; imports point toward lower-level mechanisms.
- Put generic lifecycle transfer in `go-lifecycle/handoff` and finite resource-right transfer in `go-resources/handoff`.
- Use `go-cache` only for reconstructible, disposable state, never correctness-critical state.

## Development

Install and run the repository hooks:

```bash
pre-commit install
pre-commit run --all-files
```

Once the module implementation exists, run its Go checks with:

```bash
go test ./...
```

Local implementation plans live under `docs/` and are intentionally excluded from Git.

## License

Apache License 2.0. See [LICENSE](LICENSE).
