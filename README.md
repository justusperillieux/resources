# resources

`resources` is a Go library of neutral contracts for working with compute
resources: discovering them through drivers, selecting one by facts,
capacity and scores, claiming it with a fenced, durable claim, handing a
claim's rights to another owner, and configuring a host and bootstrapping a
guest through injected executors and systemd managers. It is for Go
developers who build schedulers, provisioners and agents and want those
steps as small, testable building blocks without a vendor, cloud or
orchestrator dependency.

## Installation

```bash
go get github.com/justusperillieux/resources@v0.1.2
```

Requires Go 1.25 or newer.

## Discovery and selection

Drivers return neutral `resources.Descriptor` values. A `resources.Collector`
queries every driver with bounded concurrency, validates the descriptors,
rejects duplicate IDs and lists them sorted by ID. Any `resources.Inventory`
can then select an available descriptor by facts, capacity and scoring
rules:

```go
inventory := exampleInventory{
	{
		ID:       "resource-a",
		Kind:     "worker",
		Provider: "lab",
		Facts: selection.Facts{
			"region": selection.String("eu"),
			"warm":   selection.Boolean(false),
		},
		Capacity: map[string]resources.Quantity{"memory_bytes": 16 << 30},
		State:    resources.StateAvailable,
	},
	{
		ID:       "resource-b",
		Kind:     "worker",
		Provider: "lab",
		Facts: selection.Facts{
			"region": selection.String("eu"),
			"warm":   selection.Boolean(true),
		},
		Capacity: map[string]resources.Quantity{"memory_bytes": 32 << 30},
		State:    resources.StateAvailable,
	},
}

selected, err := resources.Select(ctx, inventory, resources.Request{
	Requirements: []selection.Requirement{{
		Key:      "region",
		Operator: selection.Equal,
		Values:   []selection.Value{selection.String("eu")},
	}},
	Scores: []selection.ScoreRule{{
		Name: "prefer-warm",
		Requirement: selection.Requirement{
			Key:      "warm",
			Operator: selection.Equal,
			Values:   []selection.Value{selection.Boolean(true)},
		},
		Weight: 10,
	}},
	Capacity: map[string]resources.Quantity{"memory_bytes": 24 << 30},
})
```

`resources.Select` filters out unavailable and under-capacity descriptors,
delegates fact matching and scoring to
[`selection`](https://github.com/justusperillieux/selection), and returns
the highest-ranked candidate with its score and explanation codes.

## Fenced allocation

`resources.NewAllocator` composes an inventory, a claim store and a
coordination backend. `Allocate` selects a resource, acquires its
coordination lease, persists one active claim and returns the lease's
fencing token with the claim.

```go
store := memory.NewClaimStore()
backend := coordinationmemory.NewBackend(nil)
allocator, err := resources.NewAllocator(inventory, store, backend, nil)
if err != nil {
	return err
}

claim, err := allocator.Allocate(ctx, resources.AllocationRequest{
	ClaimID: "claim-a",
	Owner:   "scheduler",
	Resource: resources.Request{
		Capacity: map[string]resources.Quantity{"slots": 1},
	},
	Rights: []resources.Right{resources.RightUse, resources.RightRelease},
	TTL:    time.Minute,
})
if err != nil {
	return err
}
defer func() {
	if err := allocator.Release(context.Background(), claim.ID); err != nil {
		log.Print(err)
	}
}()

fmt.Println(claim.ResourceID, claim.Fence)
```

The claim store rejects stale fencing tokens and conflicting active claims.
The allocator releases the durable claim before releasing its coordination
lease, and releases the claim when the lease is lost. An active claim whose
lease has expired is reclaimed by the next allocation of its resource.

Two claim stores are included: `backend/memory` for tests and single
processes, and `backend/bolt`, a durable store in a bbolt file that also
stores handoff grants.

## Claim handoff

Package `handoff` transfers some or all of a claim's rights to another owner
as a `lifecycle` handoff artifact. The exporter issues a single-use grant
bound to the claim's current owner, fence and lease expiry and to a random
nonce; the adopter consumes it exactly once, before the grant expires, and
the claim store moves the claim to the recipient. Only a claim that holds
`resources.RightTransfer` can be handed off, and the recipient never gets
rights the source did not hold.

## Host configuration and bootstrap

Host configuration and bootstrap are separate boundaries. The `host` package
renders and applies a plan through supplied executor, unit manager and file
writer implementations: it renders every unit before it changes anything,
runs the preflight commands, writes the unit files atomically, reloads the
manager, enables the units that ask for it, starts every unit and waits for
its job, and finally runs the postflight commands. The `bootstrap` package
runs ordered guest-side steps through a supplied executor.

```go
configurator, err := host.NewConfigurator(commandRunner, manager, writer)
if err != nil {
	return err
}

err = configurator.Apply(ctx, host.Plan{
	Preflight: []executor.Command{{Path: "prepare-worker"}},
	Units: []host.ManagedUnit{{
		Unit: systemd.Unit{
			Name: "worker.service",
			Sections: []systemd.Section{{
				Name:       "Service",
				Directives: []systemd.Directive{{Key: "ExecStart", Value: "/usr/local/bin/worker"}},
			}},
		},
		Path: "/etc/systemd/system/worker.service",
	}},
})
if err != nil {
	return err
}

runner := bootstrap.Runner{Executor: commandRunner}
_, err = runner.Run(ctx, []bootstrap.Step{{
	Name:    "join",
	Command: executor.Command{Path: "join-worker"},
}})
```

`host.OSFileWriter` writes unit files atomically on the local file system.

## Packages

- `resources`: descriptors, drivers, the collector and inventory, selection,
  claims and rights, the `ClaimStore` contract, the allocator and the
  sentinel errors.
- `backend/memory`: an in-memory `ClaimStore`.
- `backend/bolt`: a durable `ClaimStore` and handoff `GrantStore` in a bbolt
  file.
- `handoff`: single-use claim handoff grants as `lifecycle` artifacts.
- `host`: host configuration plans with systemd units.
- `bootstrap`: ordered guest bootstrap steps.

## Dependencies

- [`github.com/justusperillieux/selection`](https://github.com/justusperillieux/selection)
  `v0.2.1` for fact matching and ranking.
- [`github.com/justusperillieux/distributed-coordination`](https://github.com/justusperillieux/distributed-coordination)
  `v0.2.1` for leases and fencing tokens.
- [`github.com/justusperillieux/concurrency`](https://github.com/justusperillieux/concurrency)
  `v0.4.0` for bounded parallel discovery.
- [`github.com/justusperillieux/lifecycle`](https://github.com/justusperillieux/lifecycle)
  `v0.2.1` for handoff artifacts and transports.
- [`github.com/justusperillieux/executor`](https://github.com/justusperillieux/executor)
  `v0.4.0` for commands.
- [`github.com/justusperillieux/systemd`](https://github.com/justusperillieux/systemd)
  `v0.1.1` for units and the unit manager contract.
- [`go.etcd.io/bbolt`](https://github.com/etcd-io/bbolt) for the durable
  claim store.

## Release boundaries

- No vendor drivers.
- No multi-resource atomic gangs.
- No quota or billing.
- No diagnostics adapters.
- No external APIs.

Concrete adapters and service-specific integrations should live outside this
module and import these neutral contracts.

## Documentation

- API reference: [pkg.go.dev/github.com/justusperillieux/resources](https://pkg.go.dev/github.com/justusperillieux/resources)
- Requirements and design decisions: [docs/README.md](docs/README.md)
  (PRD and ADRs)

## Contributing

Contributions are welcome through pull requests; nothing is pushed to `main`
directly. Read [AGENTS.md](AGENTS.md) first: it describes the docs-first
process, the public API rules and the checks to run before opening a pull
request.

## License

Licensed under the Apache License, Version 2.0. See [LICENSE](LICENSE) and
[NOTICE](NOTICE).
