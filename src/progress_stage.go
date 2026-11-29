package main

import "context"

// Announce disk validation/assembly separately from network completion.
func (a *App) beginFinalizing(ctx context.Context, j *Job) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if e := ctx.Err(); e != nil {
		return e
	}
	if j.Status == "paused" || j.Status == "canceled" {
		return context.Canceled
	}
	j.Status = "finalizing"
	j.Speed = 0
	if j.Dynamic != nil {
		j.SpeedKnown = false
		j.DynamicNetwork = nil
		j.ETA = -1
	}
	for i := range j.Segments {
		j.Segments[i].Speed = 0
	}
	return nil
}
