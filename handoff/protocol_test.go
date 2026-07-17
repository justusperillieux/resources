package handoff

import (
	"context"
	"errors"
	"testing"
	"time"

	coordination "github.com/justusschock/go-distributed-coordination"
	lifecycle "github.com/justusschock/go-lifecycle"
	lifecyclehandoff "github.com/justusschock/go-lifecycle/handoff"
	resources "github.com/justusschock/go-resources"
	"github.com/justusschock/go-resources/backend/bolt"
)

func TestEncodeRejectsTamperedDigest(t *testing.T) {
	artifact, err := Encode(testGrant(time.Now().Add(time.Minute)))
	if err != nil {
		t.Fatal(err)
	}
	artifact.Data[0] ^= 0xff

	if _, err := Decode(artifact); !errors.Is(err, lifecycle.ErrIntegrity) {
		t.Fatalf("Decode error = %v, want %v", err, lifecycle.ErrIntegrity)
	}
}

func TestExporterRejectsRightsEscalation(t *testing.T) {
	ctx := context.Background()
	store := openStore(t)
	claim := createClaim(t, store, []resources.Right{resources.RightUse}, time.Now().Add(time.Hour))
	exporter := Exporter{Claims: store, Grants: store, Clock: fixedClock{at: time.Now()}}

	_, err := exporter.Export(ctx, TransferSource{
		ClaimID: claim.ID,
		To:      "bob",
		Rights:  []resources.Right{resources.RightConfigure},
	})
	if !errors.Is(err, resources.ErrClaimConflict) {
		t.Fatalf("Export error = %v, want %v", err, resources.ErrClaimConflict)
	}
}

func TestAdoptConsumesGrantOnce(t *testing.T) {
	ctx := context.Background()
	store := openStore(t)
	expires := time.Now().Add(time.Hour)
	createClaim(t, store, []resources.Right{resources.RightUse, resources.RightTransfer}, expires)
	grant := testGrant(expires)
	if err := store.Issue(ctx, grant); err != nil {
		t.Fatal(err)
	}
	artifact, err := Encode(grant)
	if err != nil {
		t.Fatal(err)
	}
	adopter := Adopter{Grants: store, Clock: fixedClock{at: time.Now()}}

	first, err := adopter.Adopt(ctx, artifact)
	if err != nil {
		t.Fatal(err)
	}
	if first.Owner != "bob" || !sameRights(first.Rights, []resources.Right{resources.RightUse}) {
		t.Fatalf("Adopt claim = %+v, want bob with use right", first)
	}
	if _, err := adopter.Adopt(ctx, artifact); !errors.Is(err, ErrGrantConsumed) {
		t.Fatalf("second Adopt error = %v, want %v", err, ErrGrantConsumed)
	}
}

func TestAdoptRejectsWrongRecipientAndNonce(t *testing.T) {
	ctx := context.Background()
	store := openStore(t)
	expires := time.Now().Add(time.Hour)
	createClaim(t, store, []resources.Right{resources.RightUse, resources.RightTransfer}, expires)
	grant := testGrant(expires)
	if err := store.Issue(ctx, grant); err != nil {
		t.Fatal(err)
	}

	t.Run("recipient", func(t *testing.T) {
		wrong := grant
		wrong.To = "mallory"
		artifact, err := Encode(wrong)
		if err != nil {
			t.Fatal(err)
		}
		adopter := Adopter{Grants: store, Clock: fixedClock{at: time.Now()}}
		if _, err := adopter.Adopt(ctx, artifact); !errors.Is(err, resources.ErrClaimConflict) {
			t.Fatalf("Adopt error = %v, want %v", err, resources.ErrClaimConflict)
		}
	})

	t.Run("nonce", func(t *testing.T) {
		wrong := grant
		wrong.Nonce[0] ^= 0xff
		artifact, err := Encode(wrong)
		if err != nil {
			t.Fatal(err)
		}
		adopter := Adopter{Grants: store, Clock: fixedClock{at: time.Now()}}
		if _, err := adopter.Adopt(ctx, artifact); !errors.Is(err, resources.ErrClaimConflict) {
			t.Fatalf("Adopt error = %v, want %v", err, resources.ErrClaimConflict)
		}
	})
}

func TestAdoptRejectsExpiredGrant(t *testing.T) {
	ctx := context.Background()
	store := openStore(t)
	expires := time.Now().Add(time.Hour)
	createClaim(t, store, []resources.Right{resources.RightUse, resources.RightTransfer}, expires)
	grant := testGrant(expires)
	if err := store.Issue(ctx, grant); err != nil {
		t.Fatal(err)
	}
	artifact, err := Encode(grant)
	if err != nil {
		t.Fatal(err)
	}
	adopter := Adopter{Grants: store, Clock: fixedClock{at: expires}}

	if _, err := adopter.Adopt(ctx, artifact); !errors.Is(err, ErrGrantExpired) {
		t.Fatalf("Adopt error = %v, want %v", err, ErrGrantExpired)
	}
}

func TestProtocolTransfersThroughLifecycleTransport(t *testing.T) {
	ctx := context.Background()
	store := openStore(t)
	expires := time.Now().Add(time.Hour)
	createClaim(t, store, []resources.Right{resources.RightUse, resources.RightTransfer}, expires)
	clock := fixedClock{at: time.Now()}
	transport := &recordingTransport{}
	protocol, err := NewProtocol(
		Exporter{Claims: store, Grants: store, Clock: clock},
		transport,
		Adopter{Grants: store, Clock: clock},
	)
	if err != nil {
		t.Fatal(err)
	}

	claim, receipt, err := protocol.Transfer(ctx, TransferSource{
		ClaimID: "claim-1",
		To:      "bob",
		Rights:  []resources.Right{resources.RightUse},
	})
	if err != nil {
		t.Fatal(err)
	}
	if claim.Owner != "bob" || receipt.ArtifactID == "" || receipt.Location != "memory" {
		t.Fatalf("Transfer = (%+v,%+v), want bob and memory receipt", claim, receipt)
	}
	if transport.sends != 1 || transport.receives != 1 {
		t.Fatalf("transport calls = send:%d receive:%d, want 1 each", transport.sends, transport.receives)
	}
}

func openStore(t *testing.T) *bolt.ClaimStore {
	t.Helper()
	store, err := bolt.Open(t.TempDir()+"/claims.db", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Fatal(err)
		}
	})
	return store
}

func createClaim(t *testing.T, store resources.ClaimStore, rights []resources.Right, expires time.Time) resources.Claim {
	t.Helper()
	claim, err := store.Create(context.Background(), resources.Claim{
		ID:             "claim-1",
		ResourceID:     "resource-1",
		Owner:          "alice",
		Rights:         rights,
		Fence:          7,
		LeaseExpiresAt: expires,
		State:          resources.ClaimActive,
	})
	if err != nil {
		t.Fatal(err)
	}
	return claim
}

func testGrant(expires time.Time) Grant {
	return Grant{
		ID:        "grant-1",
		ClaimID:   "claim-1",
		From:      "alice",
		To:        "bob",
		Rights:    []resources.Right{resources.RightUse},
		Fence:     coordination.FencingToken(7),
		ExpiresAt: expires,
		Nonce:     [16]byte{1, 2, 3, 4},
	}
}

func sameRights(got, want []resources.Right) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

type fixedClock struct {
	at time.Time
}

func (clock fixedClock) Now() time.Time {
	return clock.at
}

type recordingTransport struct {
	artifact lifecyclehandoff.Artifact
	sends    int
	receives int
}

func (transport *recordingTransport) Send(_ context.Context, artifact lifecyclehandoff.Artifact) (lifecyclehandoff.Receipt, error) {
	transport.sends++
	transport.artifact = artifact.Clone()
	return lifecyclehandoff.Receipt{ArtifactID: artifact.ID, Location: "memory"}, nil
}

func (transport *recordingTransport) Receive(_ context.Context, receipt lifecyclehandoff.Receipt) (lifecyclehandoff.Artifact, error) {
	transport.receives++
	if receipt.ArtifactID != transport.artifact.ID {
		return lifecyclehandoff.Artifact{}, lifecycle.ErrIntegrity
	}
	return transport.artifact.Clone(), nil
}
