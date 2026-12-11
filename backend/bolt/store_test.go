package bolt_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	bbolt "go.etcd.io/bbolt"

	resources "github.com/justusperillieux/resources"
	resourcebolt "github.com/justusperillieux/resources/backend/bolt"
	"github.com/justusperillieux/resources/internal/storetest"
)

// FR-RES-05, FR-RES-06, FR-RES-07, FR-RES-08
func TestClaimStoreContract(t *testing.T) {
	storetest.Run(t, func(t *testing.T) resources.ClaimStore {
		store, err := resourcebolt.Open(filepath.Join(t.TempDir(), "claims.db"), time.Second)
		if err != nil {
			t.Fatalf("Open() error = %v", err)
		}
		t.Cleanup(func() {
			if err := store.Close(); err != nil {
				t.Errorf("Close() error = %v", err)
			}
		})
		return store
	})
}

// FR-RES-14
func TestClaimStorePersistsAcrossReopen(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "claims.db")
	store, err := resourcebolt.Open(path, time.Second)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	claim := resources.Claim{
		ID:             "claim-one",
		ResourceID:     "resource-one",
		Owner:          "owner-one",
		Rights:         []resources.Right{resources.RightUse},
		Fence:          9,
		LeaseExpiresAt: time.Unix(100, 0),
		State:          resources.ClaimActive,
	}
	created, err := store.Create(ctx, claim)
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat() error = %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("database mode = %o, want 600", info.Mode().Perm())
	}

	store, err = resourcebolt.Open(path, time.Second)
	if err != nil {
		t.Fatalf("reopen error = %v", err)
	}
	got, err := store.Get(ctx, claim.ID)
	if err != nil {
		t.Fatalf("Get() after reopen error = %v", err)
	}
	if got.ID != created.ID || got.Fence != created.Fence || got.Revision != 1 {
		t.Fatalf("Get() after reopen = %+v, want %+v", got, created)
	}
	active, err := store.ActiveForResource(ctx, claim.ResourceID)
	if err != nil {
		t.Fatalf("ActiveForResource() after reopen error = %v", err)
	}
	if active.ID != claim.ID {
		t.Fatalf("active claim after reopen = %q, want %q", active.ID, claim.ID)
	}
	if err := store.Release(ctx, claim.ID, claim.Fence, time.Unix(20, 0)); err != nil {
		t.Fatalf("Release() error = %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("second Close() error = %v", err)
	}

	store, err = resourcebolt.Open(path, time.Second)
	if err != nil {
		t.Fatalf("second reopen error = %v", err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Errorf("final Close() error = %v", err)
		}
	})
	got, err = store.Get(ctx, claim.ID)
	if err != nil {
		t.Fatalf("Get() released claim after reopen error = %v", err)
	}
	if got.State != resources.ClaimReleased || got.Revision != 2 {
		t.Fatalf("released claim after reopen = %+v, want released revision 2", got)
	}
	if _, err := store.ActiveForResource(ctx, claim.ResourceID); !errors.Is(err, resources.ErrClaimNotFound) {
		t.Fatalf("ActiveForResource() released claim error = %v, want ErrClaimNotFound", err)
	}
	if _, err := store.Create(ctx, resources.Claim{
		ID:             "claim-two",
		ResourceID:     claim.ResourceID,
		Owner:          "owner-two",
		Rights:         []resources.Right{resources.RightUse},
		Fence:          claim.Fence,
		LeaseExpiresAt: time.Unix(200, 0),
		State:          resources.ClaimActive,
	}); !errors.Is(err, resources.ErrStaleFence) {
		t.Fatalf("Create() with persisted fence error = %v, want ErrStaleFence", err)
	}
}

// FR-RES-14, NFR-RES-05
func TestOpenRestrictsExistingDatabasePermissions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "claims.db")
	db, err := bbolt.Open(path, 0o644, &bbolt.Options{Timeout: time.Second})
	if err != nil {
		t.Fatalf("raw bbolt Open() error = %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("raw bbolt Close() error = %v", err)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatalf("Chmod() error = %v", err)
	}

	store, err := resourcebolt.Open(path, time.Second)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat() error = %v", err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("database mode = %04o, want 0600", got)
	}
}

// FR-RES-14
func TestClaimStoreRejectsUnknownVersion(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "claims.db")
	store, err := resourcebolt.Open(path, time.Second)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	claim := resources.Claim{
		ID:             "claim",
		ResourceID:     "resource",
		Owner:          "owner",
		Rights:         []resources.Right{resources.RightUse},
		Fence:          1,
		LeaseExpiresAt: time.Unix(100, 0),
		State:          resources.ClaimActive,
	}
	if _, err := store.Create(ctx, claim); err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}

	db, err := bbolt.Open(path, 0o600, &bbolt.Options{Timeout: time.Second})
	if err != nil {
		t.Fatalf("raw bbolt Open() error = %v", err)
	}
	if err := db.Update(func(tx *bbolt.Tx) error {
		bucket := tx.Bucket([]byte("claims"))
		var stored map[string]any
		if err := json.Unmarshal(bucket.Get([]byte(claim.ID)), &stored); err != nil {
			return err
		}
		stored["version"] = float64(2)
		encoded, err := json.Marshal(stored)
		if err != nil {
			return err
		}
		return bucket.Put([]byte(claim.ID), encoded)
	}); err != nil {
		t.Fatalf("corrupt version error = %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("raw bbolt Close() error = %v", err)
	}

	store, err = resourcebolt.Open(path, time.Second)
	if err != nil {
		t.Fatalf("reopen error = %v", err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Errorf("Close() error = %v", err)
		}
	})
	if _, err := store.Get(ctx, claim.ID); !errors.Is(err, resources.ErrUnsupportedStoreVersion) {
		t.Fatalf("Get() error = %v, want ErrUnsupportedStoreVersion", err)
	}
}
