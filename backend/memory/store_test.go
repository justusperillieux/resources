package memory_test

import (
	"testing"

	resources "github.com/justusperillieux/resources"
	"github.com/justusperillieux/resources/backend/memory"
	"github.com/justusperillieux/resources/internal/storetest"
)

// FR-RES-05, FR-RES-06, FR-RES-07, FR-RES-08
func TestClaimStoreContract(t *testing.T) {
	storetest.Run(t, func(*testing.T) resources.ClaimStore {
		return memory.NewClaimStore()
	})
}
