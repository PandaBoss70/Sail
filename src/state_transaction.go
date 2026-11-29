package main

// Snapshot copies slices and pointed records, not only their headers. Caller holds mu.
func (a *App) stateRollback() func() {
	old := a.state
	old.Jobs = append([]*Job(nil), a.state.Jobs...)
	old.Queues = append([]*DownloadQueue(nil), a.state.Queues...)
	jobs := map[*Job]Job{}
	queues := map[*DownloadQueue]DownloadQueue{}
	for _, j := range old.Jobs {
		jobs[j] = *j
	}
	for _, q := range old.Queues {
		queues[q] = *q
	}
	return func() {
		a.state = old
		for j, v := range jobs {
			*j = v
		}
		for q, v := range queues {
			*q = v
		}
	}
}
