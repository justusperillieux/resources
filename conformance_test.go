package resources_test

import (
	lifecyclehandoff "github.com/justusperillieux/lifecycle/handoff"

	resources "github.com/justusperillieux/resources"
	"github.com/justusperillieux/resources/backend/memory"
	resourcehandoff "github.com/justusperillieux/resources/handoff"
)

var _ resources.Inventory = (*resources.Collector)(nil)
var _ resources.ClaimStore = (*memory.ClaimStore)(nil)
var _ lifecyclehandoff.Exporter[resourcehandoff.TransferSource] = resourcehandoff.Exporter{}
var _ lifecyclehandoff.Adopter[resources.Claim] = resourcehandoff.Adopter{}
