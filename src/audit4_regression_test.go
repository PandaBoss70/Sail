package main

import "testing"

func TestAuditBulkPauseCancelsPendingRetry(t *testing.T) {
	a := testApp(t)
	j := &Job{ID: "r", URL: "https://example.com/a", Name: "a", Status: "error", QueueID: "main", RetryAt: 4102444800, RetryCount: 1, RetryPolicy: &DownloadRetryPolicy{MaxRetries: 3, DelaySeconds: 5}}
	a.state.Jobs = []*Job{j}
	if e := a.bulkJobs([]string{"r"}, "pause"); e != nil {
		t.Fatal(e)
	}
	if j.RetryAt != 0 || j.Status != "paused" {
		t.Errorf("bulk pause left pending retry: status=%s RetryAt=%d", j.Status, j.RetryAt)
	}
}
func TestAuditCancelledRetryBlocksRemove(t *testing.T) {
	a := testApp(t)
	j := &Job{ID: "r", URL: "https://example.com/a", Name: "a", Status: "canceled", QueueID: "main", RetryAt: 4102444800}
	a.state.Jobs = []*Job{j}
	if e := a.bulkJobs([]string{"r"}, "remove"); e != nil {
		t.Errorf("canceled job with stale RetryAt cannot be removed: %v", e)
	}
}
