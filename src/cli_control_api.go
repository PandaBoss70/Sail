package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
)

// Handler host/token/origin checks ran before this route. Mutations use the
// same preflight/decision/queue functions as UI. No URL fetch occurs here.
func (a *App) sailCLIAPI(w http.ResponseWriter, r *http.Request) {
	var c sailCLICommand
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 32768)).Decode(&c) != nil {
		http.Error(w, "Invalid request", 400)
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	reply := sailCLIReply{Language: a.state.Language}
	fail := func(message string, code int) {
		reply.Error = message
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		jsonOut(w, reply)
	}
	if c.QueueID == "" {
		c.QueueID = "main"
	}
	if a.queueByID(c.QueueID) == nil {
		fail("Queue not found", 400)
		return
	}
	if c.Action == "start-queue" {
		if c.URL != "" || c.Name != "" || c.Folder != "" || c.Mode != "" && c.Mode != "review" {
			fail("Invalid Sail command options", 400)
			return
		}
		if e := a.managedQueue("start", c.QueueID, "", "", 0, 0); e != nil {
			fail("Command could not be saved", 400)
			return
		}
		reply.Status = "Queue started"
		jsonOut(w, reply)
		return
	}
	if c.Mode == "" {
		c.Mode = "review"
	}
	if c.Action != "add" || c.Mode != "review" && c.Mode != "queue" && c.Mode != "start-queue" || validateURL(c.URL) != nil || len(c.URL) > 16384 || len(c.Name) > 1024 || len(c.Folder) > 4096 || c.Folder != "" && !filepath.IsAbs(c.Folder) {
		fail("Invalid Sail command options", 400)
		return
	}
	if strings.TrimSpace(c.Name) != "" && safeName(c.Name) != c.Name {
		fail("Choose a safe filename without paths", 400)
		return
	}
	prepared := httptest.NewRecorder()
	a.prepareDownloadPresentation(prepared, c.URL, c.Name, "", nil, c.Mode == "review", "Sail command line", c.Folder, c.QueueID)
	if prepared.Code != 200 {
		fail("Command could not prepare a download", 400)
		return
	}
	var created struct {
		ID string `json:"id"`
	}
	if json.Unmarshal(prepared.Body.Bytes(), &created) != nil {
		fail("Command result could not be read", 500)
		return
	}
	reply.ID = created.ID
	var job *Job
	for _, j := range a.state.Jobs {
		if j.ID == created.ID {
			job = j
			break
		}
	}
	if job == nil {
		fail("Command result could not be read", 500)
		return
	}
	if c.Mode == "review" {
		reply.Status = "Awaiting review"
		jsonOut(w, reply)
		return
	}
	folder := c.Folder
	if folder == "" {
		folder = job.Folder
	}
	decided := httptest.NewRecorder()
	action := "queue"
	if c.Mode == "start-queue" {
		action = "start"
	}
	a.decideDownloadQueueEffect(decided, job.ID, action, folder, job.Name, 0, c.QueueID, c.Mode == "queue", c.Mode == "start-queue")
	if decided.Code != 200 {
		reply.Status = "Awaiting review"
		fail("Download remains pending; review its destination and queue in Sail", 400)
		return
	}
	reply.Status = "Download accepted"
	jsonOut(w, reply)
}
