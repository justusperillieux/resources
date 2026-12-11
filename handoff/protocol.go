package handoff

import (
	"context"

	lifecyclehandoff "github.com/justusperillieux/lifecycle/handoff"

	resources "github.com/justusperillieux/resources"
)

// Protocol runs a complete claim handoff: export, transport and adoption,
// using the lifecycle handoff protocol.
type Protocol struct {
	protocol *lifecyclehandoff.Protocol[TransferSource, resources.Claim]
}

// NewProtocol returns a Protocol over exporter, transport and adopter. It
// returns the lifecycle handoff error for an invalid collaborator.
func NewProtocol(exporter lifecyclehandoff.Exporter[TransferSource], transport lifecyclehandoff.Transport, adopter lifecyclehandoff.Adopter[resources.Claim]) (*Protocol, error) {
	protocol, err := lifecyclehandoff.NewProtocol[TransferSource, resources.Claim](exporter, transport, adopter)
	if err != nil {
		return nil, err
	}
	return &Protocol{protocol: protocol}, nil
}

// Transfer exports a grant for source, sends it through the transport and
// adopts it, returning the transferred claim and the lifecycle receipt.
func (protocol *Protocol) Transfer(ctx context.Context, source TransferSource) (resources.Claim, lifecyclehandoff.Receipt, error) {
	return protocol.protocol.Transfer(ctx, source)
}
