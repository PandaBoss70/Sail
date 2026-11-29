package main

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestManagedQueuesIndependentConcurrency(t *testing.T) {
	a := testApp(t)
	var active, max int32
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "HEAD" {
			w.Header().Set("Content-Length", "1")
			return
		}
		n := atomic.AddInt32(&active, 1)
		for {
			m := atomic.LoadInt32(&max)
			if n <= m || atomic.CompareAndSwapInt32(&max, m, n) {
				break
			}
		}
		<-release
		atomic.AddInt32(&active, -1)
		w.Write([]byte("x"))
	}))
	defer srv.Close()
	a.managedQueue("create", "", "Second", t.TempDir(), 2, 0)
	second := a.state.Queues[1]
	a.state.Queues[0].Running = false
	second.Running = true
	for _, id := range []string{"1", "2", "3"} {
		a.state.Jobs = append(a.state.Jobs, &Job{ID: id, QueueID: second.ID, URL: srv.URL, Name: id, Status: "queued", Folder: t.TempDir()})
	}
	a.state.Jobs = append(a.state.Jobs, &Job{ID: "held", QueueID: "main", URL: srv.URL, Name: "held", Status: "queued"})
	a.scheduleStep()
	for n := 0; n < 100 && atomic.LoadInt32(&active) < 2; n++ {
		time.Sleep(5 * time.Millisecond)
	}
	if atomic.LoadInt32(&active) != 2 {
		close(release)
		t.Fatal("queue concurrency not respected", active)
	}
	a.mu.Lock()
	if a.state.Jobs[2].Running || a.state.Jobs[3].Running {
		a.mu.Unlock()
		close(release)
		t.Fatal("held or extra job started")
	}
	a.state.Queues[0].Running = true
	a.state.QueuePaused = false
	a.mu.Unlock()
	a.scheduleStep()
	for n := 0; n < 100 && atomic.LoadInt32(&active) < 3; n++ {
		time.Sleep(5 * time.Millisecond)
	}
	if atomic.LoadInt32(&active) != 3 {
		close(release)
		t.Fatal("independent queue did not start")
	}
	close(release)
	for n := 0; n < 100; n++ {
		a.mu.Lock()
		running := false
		for _, j := range a.state.Jobs {
			running = running || j.Running
		}
		a.mu.Unlock()
		if !running {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("workers did not stop")
}
func TestQueueMoveReorderAndSchedule(t *testing.T) {
	a := testApp(t)
	a.managedQueue("create", "", "Other", t.TempDir(), 1, 0)
	q := a.state.Queues[1]
	a.state.Jobs = []*Job{{ID: "a", QueueID: q.ID, Status: "queued"}, {ID: "main", QueueID: "main", Status: "queued"}, {ID: "b", QueueID: q.ID, Status: "queued"}}
	a.queueAction("up", "b")
	if a.state.Jobs[0].ID != "b" || a.state.Jobs[1].ID != "main" {
		t.Fatal("cross queue reorder")
	}
	at := time.Now().Add(time.Hour).Unix()
	if e := a.managedQueue("schedule", q.ID, "", "", 0, at); e != nil {
		t.Fatal(e)
	}
	if q.Running || q.StartAt != at {
		t.Fatal("schedule wrong")
	}
	b, e := newApp(a.dir)
	if e != nil || b.queueByID(q.ID).StartAt != at {
		t.Fatal("queue schedule not durable", e)
	}
}
func TestQueueDecisionDoesNotStartHeldWork(t *testing.T) {
	a := testApp(t)
	j := prepareTest(t, a, "wait.zip")
	w := repairRequest(t, a, "decision", map[string]interface{}{"ID": j.ID, "Action": "queue", "Name": "wait.zip", "Folder": t.TempDir(), "QueueID": "main"})
	if w.Code != 200 || j.Status != "queued" || !a.state.QueuePaused || a.queueByID("main").Running {
		t.Fatal(w.Body.String())
	}
	a.scheduleStep()
	if j.Running {
		t.Fatal("queued choice started")
	}
}
