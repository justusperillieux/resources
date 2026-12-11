# go-resources

Neutral resource discovery, selection, fenced claims, host configuration, and bootstrap contracts for Go.

## Installation

`go-resources` targets Go 1.22+.

```bash
go get github.com/justusperillieux/resources@v0.2.0
```

## Discovery and selection

Drivers return neutral `resources.Descriptor` values. An inventory can then select an available descriptor by facts, capacity, and scoring rules.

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

`resources.Select` filters unavailable or under-capacity descriptors, delegates fact matching and scoring to `go-selection`, and returns the highest-ranked candidate.

## Fenced allocation

`resources.NewAllocator` composes an inventory, a claim store, and a coordination backend. `Allocate` persists one active claim and returns the coordination fencing token with the claim.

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
defer allocator.Release(context.Background(), claim.ID)

fmt.Println(claim.ResourceID, claim.Fence)
```

The claim store rejects stale fencing tokens and conflicting active claims. The allocator releases the durable claim before releasing its coordination lease.

## Host configuration and bootstrap

Host configuration and bootstrap are separate boundaries. The host package renders and applies a plan through supplied executor, unit manager, and file writer implementations. The bootstrap package runs ordered guest-side steps through a supplied executor.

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

## Release boundaries

- No vendor drivers.
- No multi-resource atomic gangs.
- No quota or billing.
- No diagnostics adapters.
- No external APIs.

Concrete adapters and service-specific integrations should live outside this module and import these neutral contracts.

## Development

```bash
GOWORK=off go test ./...
GOWORK=off go test -race ./...
GOWORK=off go vet ./...
```

## License

Apache License 2.0. See [LICENSE](LICENSE).
