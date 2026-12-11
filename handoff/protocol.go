package handoff

import (
	"context"

	lifecyclehandoff "github.com/justusperillieux/lifecycle/handoff"

	resources "github.com/justusperillieux/resources"
)

type Protocol struct {
	protocol *lifecyclehandoff.Protocol[TransferSource, resources.Claim]
}

func NewProtocol(exporter lifecyclehandoff.Exporter[TransferSource], transport lifecyclehandoff.Transport, adopter lifecyclehandoff.Adopter[resources.Claim]) (*Protocol, error) {
	protocol, err := lifecyclehandoff.NewProtocol[TransferSource, resources.Claim](exporter, transport, adopter)
	if err != nil {
		return nil, err
	}
	return &Protocol{protocol: protocol}, nil
}

func (protocol *Protocol) Transfer(ctx context.Context, source TransferSource) (resources.Claim, lifecyclehandoff.Receipt, error) {
	return protocol.protocol.Transfer(ctx, source)
}
