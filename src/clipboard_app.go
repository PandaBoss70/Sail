package main

import (
	"context"
	"errors"
)

// A source delivers clipboard text while ctx is live and returns when it ends.
// It must not log or keep the text.
type clipSourceFactory func(ctx context.Context, onText func(string))

func (a *App) clipAvailable() bool { return a.clipFactory != nil || platformClipboardSource != nil }

func (a *App) clipSourceFn() clipSourceFactory {
	if a.clipFactory != nil {
		return a.clipFactory
	}
	return platformClipboardSource
}

// Caller holds a.mu. Reads happen only while the saved setting is on and the
// source is available: started at startup and on toggle, stopped on toggle
// off. Turning off also drops every pending candidate.
func (a *App) clipSync() {
	want := a.state.ClipboardCapture && a.clipAvailable()
	if want && a.clipStop == nil {
		ctx, cancel := context.WithCancel(context.Background())
		a.clipStop = cancel
		src := a.clipSourceFn()
		a.clipFailed = false
		go func() {
			defer func() {
				if recover() != nil {
					a.clipFail(ctx)
				}
			}()
			src(ctx, func(text string) { a.clipOffer(ctx, text) })
			a.clipFail(ctx) // returned while still wanted: it stopped working
		}()
	} else if !want && a.clipStop != nil {
		a.clipStop()
		a.clipStop = nil
		a.clipFailed = false
		a.clip.clear()
	}
}

func (a *App) clipOffer(ctx context.Context, text string) {
	links := extractClipboardLinks(text)
	if len(links) == 0 {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if ctx.Err() != nil || !a.state.ClipboardCapture {
		return
	}
	known := map[string]bool{}
	for _, j := range a.state.Jobs {
		known[j.URL] = true
	}
	a.clip.offer(links, func(u string) bool { return known[u] })
}

func (a *App) saveClipboardCapture(enabled bool) error {
	if enabled && !a.clipAvailable() {
		return errors.New("Clipboard capture is not available on this system")
	}
	old := a.state.ClipboardCapture
	a.state.ClipboardCapture = enabled
	if e := a.save(); e != nil {
		a.state.ClipboardCapture = old
		return e
	}
	a.clipSync()
	return nil
}

type clipView struct{ ID, URL string }

// The handler already holds a.mu.
func (a *App) clipboardRoute(route string, enabled bool, id, shown string) (map[string]interface{}, error) {
	switch route {
	case "clipboard-capture":
		if e := a.saveClipboardCapture(enabled); e != nil {
			return nil, e
		}
	case "clipboard-use":
		u, ok := a.clip.take(id, shown)
		if !ok {
			return nil, errors.New("That clipboard link is no longer available")
		}
		return map[string]interface{}{"URL": u}, nil
	case "clipboard-dismiss":
		a.clip.take(id, shown)
	case "clipboard-list":
		items := []clipView{}
		if a.state.ClipboardCapture && a.clipAvailable() {
			for _, c := range a.clip.list() {
				items = append(items, clipView{c.ID, c.URL})
			}
		}
		return map[string]interface{}{"Items": items}, nil
	}
	return map[string]interface{}{"ok": true}, nil
}

// A source that ends or panics while the setting is still on is dead. The state
// says so; the user turns capture off and on to start it again.
func (a *App) clipFail(ctx context.Context) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if ctx.Err() == nil && a.clipStop != nil {
		a.clipFailed = true
	}
}
