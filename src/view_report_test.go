package main

import (
	"net/http/httptest"
	"strings"
	"testing"
)

// The status window's page confirms its own load. That confirmation was refused for the watch kind, which made
// a perfectly good page show "This window could not load" twelve seconds later.
func TestViewReportAcceptsWatchWindow(t *testing.T) {
	a := testApp(t)
	body := `{"Kind":"watch","ID":"abc","Details":"ok"}`
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/view-loaded", strings.NewReader(body))
	a.viewReport(rec, req, "view-loaded")
	if rec.Code != 200 {
		t.Fatalf("watch window load confirmation must be accepted, got %d: %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("GET", "/view-loaded?kind=watch&id=abc", nil)
	a.viewReport(rec, req, "view-loaded")
	if !strings.Contains(rec.Body.String(), `"loaded":true`) {
		t.Fatalf("the loaded flag must be set for the watch window, got %s", rec.Body.String())
	}
	// An unknown kind is still refused.
	rec = httptest.NewRecorder()
	req = httptest.NewRequest("POST", "/view-loaded", strings.NewReader(`{"Kind":"nope","ID":"x"}`))
	a.viewReport(rec, req, "view-loaded")
	if rec.Code != 400 {
		t.Fatalf("an unknown kind must be refused, got %d", rec.Code)
	}
}
