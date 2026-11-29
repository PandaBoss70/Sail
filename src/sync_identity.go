package main

import (
	"errors"
	"strings"
)

// Isolated decision model. Not a queue, ownership grant or replacement path.
type sailSyncIdentity struct {
	ETag string
	Size int64
}

func validSyncIdentity(v sailSyncIdentity) bool {
	return v.Size >= 0 && v.Size <= 1<<50 && strongDynamicETag(v.ETag) && len(v.ETag) <= 1024 && !strings.ContainsAny(v.ETag, "\r\n")
}
func compareSyncIdentity(previous, current sailSyncIdentity) (bool, error) {
	if !validSyncIdentity(previous) || !validSyncIdentity(current) {
		return false, errors.New("Synchronization requires a bounded size and strong server validator")
	}
	if previous.ETag == current.ETag {
		if previous.Size != current.Size {
			return false, errors.New("Server size changed without a new validator; synchronization needs review")
		}
		return false, nil
	}
	return true, nil
}
