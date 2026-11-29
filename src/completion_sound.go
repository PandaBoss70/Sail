package main

import "time"

// Caller holds a.mu. Off by default. The sound never delays or fails a download.
func (a *App) maybePlayCompletionSound() {
	if a.state.CompletionSound {
		a.playCompletion()
	}
}

func (a *App) saveCompletionSound(enabled bool) error {
	old := a.state.CompletionSound
	a.state.CompletionSound = enabled
	if e := a.save(); e != nil {
		a.state.CompletionSound = old
		return e
	}
	return nil
}

// Event sounds, all off by default and separate from the completion sound. Each uses a different standard system sound.
const (
	soundDone = iota
	soundFailed
	soundQueueStart
	soundQueueEnd
)

// Caller holds a.mu. A failed download plays only when no retry is armed.
func (a *App) maybePlayFailureSound(j *Job) {
	if a.state.SoundOnFailure && j.Status == "error" && j.RetryAt == 0 {
		a.lastFailureSound = time.Now()
		a.playEventSound("failure", soundFailed)
	}
}

// queueActive: a queue that is running and has work (an active transfer or an entry waiting to start).
func (a *App) queueActive(q *DownloadQueue) bool {
	if !q.Running {
		return false
	}
	now := time.Now().Unix()
	for _, j := range a.state.Jobs {
		if j.QueueID != q.ID && !(j.QueueID == "" && q.ID == "main") {
			continue
		}
		if j.Running && j.Status != "complete" {
			return true
		}
		if j.BatchHeld {
			continue
		}
		// waiting to start, due for a scheduled start, or an automatic retry is armed (the queue is not finished)
		if j.Status == "queued" || j.Status == "scheduled" && j.ScheduledAt <= now || j.Status == "error" && j.RetryAt > 0 {
			return true
		}
	}
	return false
}

// queueSoundStep runs under a.mu from the scheduler. It watches each queue go from idle to active (start) and from
// active to idle (stopped, held or emptied). The first pass only records the state, so opening Sail never beeps.
func (a *App) queueSoundStep() {
	if a.queueWasActive == nil {
		a.queueWasActive = map[string]bool{}
		for _, q := range a.state.Queues {
			a.queueWasActive[q.ID] = a.queueActive(q)
		}
		return
	}
	for _, q := range a.state.Queues {
		now := a.queueActive(q)
		was := a.queueWasActive[q.ID]
		a.queueWasActive[q.ID] = now
		if now && !was && a.state.SoundQueueStart {
			a.playEventSound("queuestart", soundQueueStart)
		}
		// a failure sound a moment ago already told the user; do not stack a second beep on it
		if !now && was && a.state.SoundQueueEnd && time.Since(a.lastFailureSound) > 3*time.Second {
			a.playEventSound("queueend", soundQueueEnd)
		}
	}
}

func (a *App) saveEventSounds(failure, start, end bool) error {
	of, os, oe := a.state.SoundOnFailure, a.state.SoundQueueStart, a.state.SoundQueueEnd
	a.state.SoundOnFailure, a.state.SoundQueueStart, a.state.SoundQueueEnd = failure, start, end
	if e := a.save(); e != nil {
		a.state.SoundOnFailure, a.state.SoundQueueStart, a.state.SoundQueueEnd = of, os, oe
		return e
	}
	return nil
}
