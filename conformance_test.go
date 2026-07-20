package resources_test

import (
	lifecyclehandoff "github.com/justusschock/go-lifecycle/handoff"
	resources "github.com/justusschock/go-resources"
	"github.com/justusschock/go-resources/backend/memory"
	resourcehandoff "github.com/justusschock/go-resources/handoff"
)

var _ resources.Inventory = (*resources.Collector)(nil)
var _ resources.ClaimStore = (*memory.ClaimStore)(nil)
var _ lifecyclehandoff.Exporter[resourcehandoff.TransferSource] = resourcehandoff.Exporter{}
var _ lifecyclehandoff.Adopter[resources.Claim] = resourcehandoff.Adopter{}
