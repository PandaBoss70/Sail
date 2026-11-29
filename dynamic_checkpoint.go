package main

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// Durable experimental wrapper. Existing unsealed parts are refused. The
// caller supplies an atomic durable persistence callback for the full manifest.
// Any unsynced/crash tail beyond the last seal is refused, never silently used.
func runCheckpointedDynamicTransfer(ctx context.Context, c DynamicTransfer) (DynamicSealedLayout, error) {
	if c.Checkpoint != nil && len(c.Checkpoint.RetryCounts) > 0 {
		return *c.Checkpoint, errors.New("Retry-tracked checkpoints require the confirmed scheduler")
	}
	if c.Checkpoint == nil || c.SealCommit == nil {
		return DynamicSealedLayout{}, errors.New("A synced dynamic checkpoint and durable commit are required")
	}
	if e := verifyDynamicSeals(ctx, c.Directory, *c.Checkpoint); e != nil {
		return *c.Checkpoint, e
	}
	final, e := runDynamicTransfer(ctx, c)
	// Workers have all returned and synced even when their request was canceled.
	// Use a fresh bounded context only to record exact retained local bytes.
	sealCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	sealed, se := sealDynamicParts(sealCtx, c.Directory, final)
	if se != nil {
		return DynamicSealedLayout{Layout: final}, fmt.Errorf("transfer result: %v; could not seal retained data: %w", e, se)
	}
	if se = c.SealCommit(sealed); se != nil {
		return sealed, fmt.Errorf("transfer result: %v; could not save retained checkpoint: %w", e, se)
	}
	return sealed, e
}
