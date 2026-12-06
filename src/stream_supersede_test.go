package main

import (
	"context"
	"testing"
	"time"
)

func TestSupersedeClosesIdleOldStreamOnly(t *testing.T) {
	key := "t/0"
	idleW := &streamLogWriter{lastWrite: time.Now().Add(-5 * time.Second)}
	busyW := &streamLogWriter{lastWrite: time.Now()}
	ictx, icancel := context.WithCancel(context.Background())
	bctx, bcancel := context.WithCancel(context.Background())
	supersedeStaleStreams(key, idleW, icancel, 10<<20)
	supersedeStaleStreams(key, busyW, bcancel, 20<<20)
	// idle one was registered first; the second registration closes it.
	if ictx.Err() == nil {
		t.Fatal("idle old request was not closed")
	}
	nctx, ncancel := context.WithCancel(context.Background())
	supersedeStaleStreams(key, &streamLogWriter{lastWrite: time.Now()}, ncancel, 600<<20)
	if bctx.Err() != nil || nctx.Err() != nil {
		t.Fatal("a request that is still delivering must stay open")
	}
}
