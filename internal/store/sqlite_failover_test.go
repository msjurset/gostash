package store

import (
	"context"
	"testing"
	"time"

	"github.com/msjurset/gostash/internal/config"
)

func TestFailoverApprovals(t *testing.T) {
	s := testStore(t)
	ctx := context.Background()

	op := "test-operation"

	// 1. Initially should not be approved
	approved, err := s.IsFailoverApproved(ctx, op)
	if err != nil {
		t.Fatalf("IsFailoverApproved: %v", err)
	}
	if approved {
		t.Error("expected approved to be false")
	}

	// 2. Approve with future expiry
	expiresAt := time.Now().Add(1 * time.Hour)
	err = s.ApproveFailover(ctx, op, expiresAt)
	if err != nil {
		t.Fatalf("ApproveFailover: %v", err)
	}

	approved, err = s.IsFailoverApproved(ctx, op)
	if err != nil {
		t.Fatalf("IsFailoverApproved: %v", err)
	}
	if !approved {
		t.Error("expected approved to be true")
	}

	// 3. Approve with past expiry
	expiresAt = time.Now().Add(-1 * time.Hour)
	err = s.ApproveFailover(ctx, op, expiresAt)
	if err != nil {
		t.Fatalf("ApproveFailover: %v", err)
	}

	approved, err = s.IsFailoverApproved(ctx, op)
	if err != nil {
		t.Fatalf("IsFailoverApproved: %v", err)
	}
	if approved {
		t.Error("expected approved to be false after expiry")
	}

	// 4. Approve and revoke
	expiresAt = time.Now().Add(1 * time.Hour)
	if err := s.ApproveFailover(ctx, op, expiresAt); err != nil {
		t.Fatalf("ApproveFailover: %v", err)
	}
	if err := s.RevokeFailover(ctx, op); err != nil {
		t.Fatalf("RevokeFailover: %v", err)
	}
	approved, err = s.IsFailoverApproved(ctx, op)
	if err != nil {
		t.Fatalf("IsFailoverApproved: %v", err)
	}
	if approved {
		t.Error("expected approved to be false after revoke")
	}

	// 5. Config policy: always_allow overrides DB state
	cfg := config.Get()
	origPolicy := cfg.FailoverPolicy
	defer func() {
		cfg.FailoverPolicy = origPolicy
		_ = config.Save(cfg)
	}()

	cfg.FailoverPolicy = "always_allow"
	_ = config.Save(cfg)
	config.Reload()

	approved, err = s.IsFailoverApproved(ctx, "unapproved-op")
	if err != nil {
		t.Fatalf("IsFailoverApproved with always_allow: %v", err)
	}
	if !approved {
		t.Error("expected approved to be true when failover_policy is always_allow")
	}

	// 6. Config policy: never_allow overrides DB state
	cfg.FailoverPolicy = "never_allow"
	_ = config.Save(cfg)
	config.Reload()

	// Even if DB has active approval:
	_ = s.ApproveFailover(ctx, op, time.Now().Add(1*time.Hour))
	approved, err = s.IsFailoverApproved(ctx, op)
	if err != nil {
		t.Fatalf("IsFailoverApproved with never_allow: %v", err)
	}
	if approved {
		t.Error("expected approved to be false when failover_policy is never_allow")
	}
}
