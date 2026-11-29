package main

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCompletionSoundSettingDefaultsOffAndPersists(t *testing.T) {
	a := testApp(t)
	if a.state.CompletionSound {
		t.Fatal("must default off")
	}
	r := httptest.NewRequest("POST", "http://"+a.host+"/abc/completion-sound", strings.NewReader(`{"CompletionSound":true}`))
	r.Header.Set("X-Sail", "1")
	r.Header.Set("Origin", "http://"+a.host)
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	a.handler(w, r)
	if w.Code != 200 || !a.state.CompletionSound {
		t.Fatal("not saved", w.Code, w.Body.String())
	}
	b, _ := newApp(a.dir)
	if b != nil && !b.state.CompletionSound {
		t.Fatal("not persisted")
	}
	a.mu.Lock()
	a.maybePlayCompletionSound()
	a.state.CompletionSound = false
	a.maybePlayCompletionSound()
	a.mu.Unlock()
}
