package main

import (
	"context"
	"net/http"
)

func checkSailSyncBaseline(ctx context.Context, client *http.Client, baseline sailSyncBaseline, raw, ua, referrer string) (sailSyncCheckResult, error) {
	var result sailSyncCheckResult
	if e := verifySailSyncBaseline(ctx, baseline); e != nil {
		return result, e
	}
	current, e := probeSailSyncIdentity(ctx, client, raw, ua, referrer)
	if e != nil {
		return result, e
	}
	changed, e := compareSyncIdentity(baseline.Identity, current)
	if e != nil {
		return result, e
	}
	if e = verifySailSyncBaseline(ctx, baseline); e != nil {
		return result, e
	}
	return sailSyncCheckResult{Changed: changed, Current: current}, nil
}
