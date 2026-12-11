// Package handoff transfers resource claims between owners as lifecycle
// handoff artifacts.
//
// An Exporter issues a single-use Grant for some or all of a claim's rights
// and encodes it as an artifact of MediaType; an Adopter decodes it and
// consumes it exactly once through a GrantStore, which moves the claim to
// the recipient. Protocol runs export, transport and adoption together.
// Package backend/bolt provides a GrantStore.
package handoff
