package memory_test

import (
	"testing"

	resources "github.com/justusschock/go-resources"
	"github.com/justusschock/go-resources/backend/memory"
	"github.com/justusschock/go-resources/internal/storetest"
)

func TestClaimStoreContract(t *testing.T) {
	storetest.Run(t, func(*testing.T) resources.ClaimStore {
		return memory.NewClaimStore()
	})
}
