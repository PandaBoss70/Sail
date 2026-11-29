package main

import (
	"context"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDownloadQuotaPolicyEpochReloadDisablePreservesBudget(t *testing.T) {
	a := testApp(t)
	if e := a.configureDownloadQuota(true, 100, 60, false); e != nil {
		t.Fatal(e)
	}
	id := a.state.DownloadQuota.ID
	q := a.downloadQuota
	ticket, _, e := q.reserve(time.Now(), 70)
	if e != nil {
		t.Fatal(e)
	}
	q.finish(ticket, 70)
	if e = a.configureDownloadQuota(false, 0, 0, false); e != nil {
		t.Fatal(e)
	}
	if a.state.DownloadQuota.Enabled || a.downloadQuota.snapshot().Charged != 70 {
		t.Fatal("disable refilled budget")
	}
	if e = a.configureDownloadQuota(true, 100, 60, false); e != nil {
		t.Fatal(e)
	}
	if a.state.DownloadQuota.ID != id || a.downloadQuota.snapshot().Charged != 70 {
		t.Fatal("reenable refilled budget")
	}
	a.downloadQuotaRelease()
	b, e := newApp(a.dir)
	if e != nil {
		t.Fatal(e)
	}
	defer b.downloadQuotaRelease()
	if b.downloadQuotaError != nil || b.downloadQuota.snapshot().Charged != 70 {
		t.Fatal("restart refilled", b.downloadQuotaError)
	}
	if e = b.configureDownloadQuota(true, 200, 60, false); e == nil {
		t.Fatal("changed budget without reset")
	}
	if e = b.configureDownloadQuota(true, 200, 60, true); e != nil {
		t.Fatal(e)
	}
	if b.state.DownloadQuota.ID == id || b.downloadQuota.snapshot().Charged != 0 {
		t.Fatal("reset did not create epoch")
	}
	if _, e = os.Stat(a.quotaLedgerPath(id)); e != nil {
		t.Fatal("old ledger deleted", e)
	}
}
func TestDownloadQuotaPolicySaveFailureLatchesAndRetainsUnboundLedger(t *testing.T) {
	a := testApp(t)
	os.Mkdir(filepath.Join(a.dir, "state.tmp"), 0700)
	if e := a.configureDownloadQuota(true, 100, 60, false); e == nil {
		t.Fatal("save failure hidden")
	}
	if a.downloadQuotaCommitError == nil || a.state.DownloadQuota != nil {
		t.Fatal("ambiguous save not latched")
	}
	files, _ := filepath.Glob(filepath.Join(a.dir, "download-quota", "*.json"))
	if len(files) != 1 {
		t.Fatal("unbound evidence not retained", files)
	}
	os.Remove(filepath.Join(a.dir, "state.tmp"))
	if a.configureDownloadQuota(true, 100, 60, false) == nil {
		t.Fatal("mutation after ambiguous save")
	}
}
func TestDownloadQuotaPolicyMissingLedgerFailsClosedAndExplicitReset(t *testing.T) {
	a := testApp(t)
	if e := a.configureDownloadQuota(true, 100, 60, false); e != nil {
		t.Fatal(e)
	}
	id := a.state.DownloadQuota.ID
	a.downloadQuotaRelease()
	os.Remove(a.quotaLedgerPath(id))
	b, e := newApp(a.dir)
	if e != nil {
		t.Fatal(e)
	}
	if b.downloadQuotaError == nil || b.downloadQuota != nil {
		t.Fatal("missing ledger refilled")
	}
	client := b.downloadClientForProxy(DownloadProxy{Mode: "direct"}, &Job{})
	if _, ok := client.Transport.(proxyFailureTransport); !ok {
		t.Fatal("missing enabled ledger allowed network")
	}
	if b.configureDownloadQuota(true, 100, 60, false) == nil {
		t.Fatal("implicit recovery refilled")
	}
	if e = b.configureDownloadQuota(true, 100, 60, true); e != nil {
		t.Fatal(e)
	}
	defer b.downloadQuotaRelease()
	if b.state.DownloadQuota.ID == id {
		t.Fatal("reset reused missing ledger")
	}
}
func TestDownloadQuotaPolicyRefusesActiveAndVideo(t *testing.T) {
	a := testApp(t)
	a.state.Jobs = []*Job{{Running: true}}
	if a.configureDownloadQuota(true, 100, 60, false) == nil {
		t.Fatal("active transfers allowed config")
	}
	a.state.Jobs = nil
	if e := a.configureDownloadQuota(true, 100, 60, false); e != nil {
		t.Fatal(e)
	}
	defer a.downloadQuotaRelease()
	j := &Job{ID: "video", IsVideo: true, Status: "downloading", Running: true}
	a.download(context.Background(), j)
	if j.Status != "error" || j.Error == "" {
		t.Fatal("video not explicitly blocked", j.Status, j.Error)
	}
}

func TestDownloadQuotaCrashProcessHelper(t *testing.T) {
	dir := os.Getenv("SAIL_QUOTA_CRASH_HELPER")
	if dir == "" {
		return
	}
	a, e := newApp(dir)
	if e != nil {
		os.Exit(4)
	}
	if e = a.configureDownloadQuota(true, 100, 60, false); e != nil {
		os.Exit(5)
	}
	if _, _, e = a.downloadQuota.reserve(time.Now(), 70); e != nil {
		os.Exit(6)
	}
	if e = os.WriteFile(filepath.Join(dir, "quota-ready"), nil, 0600); e != nil {
		os.Exit(7)
	}
	select {}
}
func TestDownloadQuotaPolicyProcessCrashRetainsBudget(t *testing.T) {
	dir := t.TempDir()
	command := exec.Command(os.Args[0], "-test.run=^TestDownloadQuotaCrashProcessHelper$")
	command.Env = append(os.Environ(), "SAIL_QUOTA_CRASH_HELPER="+dir)
	if e := command.Start(); e != nil {
		t.Fatal(e)
	}
	defer command.Process.Kill()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, e := os.Stat(filepath.Join(dir, "quota-ready")); e == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("child not ready")
		}
		time.Sleep(10 * time.Millisecond)
	}
	command.Process.Kill()
	command.Wait()
	a, e := newApp(dir)
	if e != nil {
		t.Fatal(e)
	}
	if a.downloadQuotaRelease != nil {
		defer a.downloadQuotaRelease()
	}
	if a.downloadQuotaError != nil || a.downloadQuota == nil || a.downloadQuota.snapshot().Charged != 70 {
		t.Fatal("crash refilled budget", a.downloadQuotaError)
	}
	ticket, _, e := a.downloadQuota.reserve(time.Now(), 100)
	if e != nil || ticket.Bytes != 30 {
		t.Fatal(ticket, e)
	}
}

func TestDownloadQuotaPolicyVideoInspectionGuard(t *testing.T) {
	a := testApp(t)
	a.quotaExternalOperations = 1
	if a.configureDownloadQuota(true, 100, 60, false) == nil {
		t.Fatal("inspection overlapped enable")
	}
	a.quotaExternalOperations = 0
	if e := a.configureDownloadQuota(true, 100, 60, false); e != nil {
		t.Fatal(e)
	}
	defer a.downloadQuotaRelease()
	request := httptest.NewRequest("POST", "http://"+a.host+"/"+a.token+"/video", strings.NewReader(`{"URL":"https://example.test/video"}`))
	request.Header.Set("X-Sail", "1")
	response := httptest.NewRecorder()
	a.videoAPI(response, request)
	if response.Code != 400 || !strings.Contains(response.Body.String(), "cannot be bounded") {
		t.Fatal(response.Code, response.Body.String())
	}
	if a.quotaExternalOperations != 0 {
		t.Fatal("blocked call leaked operation")
	}
}

func TestDownloadQuotaPolicyCapacityRefusesAnotherEpochPreservesCurrent(t *testing.T) {
	a := testApp(t)
	if e := a.configureDownloadQuota(true, 100, 60, false); e != nil {
		t.Fatal(e)
	}
	defer a.downloadQuotaRelease()
	id := a.state.DownloadQuota.ID
	for i := 0; i < 63; i++ {
		if e := os.WriteFile(filepath.Join(a.dir, "download-quota", fmt.Sprintf("retained-%02d.json", i)), []byte("unknown retained evidence"), 0600); e != nil {
			t.Fatal(e)
		}
	}
	if a.configureDownloadQuota(true, 100, 60, true) == nil {
		t.Fatal("retention cap bypassed")
	}
	if a.state.DownloadQuota.ID != id || a.downloadQuotaCommitError != nil {
		t.Fatal("capacity refusal changed policy")
	}
	if e := a.configureDownloadQuota(false, 0, 0, false); e != nil {
		t.Fatal("capacity blocked disabling", e)
	}
}
func TestDownloadQuotaPolicyStatusTokenEpochBoundaryAndFault(t *testing.T) {
	a := testApp(t)
	before := a.downloadQuotaToken()
	if e := a.configureDownloadQuota(true, 100, 60, false); e != nil {
		t.Fatal(e)
	}
	defer a.downloadQuotaRelease()
	after := a.downloadQuotaToken()
	if after == before {
		t.Fatal("policy missing from token")
	}
	r := a.downloadQuota.snapshot()
	a.downloadQuota.reserve(time.Unix(r.WindowStart+1, 0), 20)
	if a.downloadQuotaToken() != after {
		t.Fatal("live accounting invalidates settings edit")
	}
	view := a.downloadQuotaStatus(time.Unix(r.WindowStart+60, 0))
	if view.NextWindow != r.WindowStart+60 || !view.WindowExpired || view.Record.Charged != 20 {
		t.Fatal(view)
	}
	if !a.downloadQuotaStatus(time.Unix(r.WindowStart-1, 0)).ClockAnomaly {
		t.Fatal("clock anomaly hidden")
	}
	a.downloadQuotaCommitError = errors.New("ambiguous")
	if a.downloadQuotaToken() == after || a.downloadQuotaStatus(time.Now()).Error == "" {
		t.Fatal("commit fault missing from token/status")
	}
}

func TestDownloadQuotaAPIRequiredCASAndSeparateReset(t *testing.T) {
	a := testApp(t)
	for _, bad := range []string{"", "stale"} {
		w := repairRequest(t, a, "download-quota", map[string]interface{}{"Action": "apply", "QuotaEnabled": true, "QuotaBytes": 100, "QuotaPeriodSeconds": 60, "ExpectedSettingsToken": bad})
		if w.Code != 409 || a.state.DownloadQuota != nil {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	w := repairRequest(t, a, "download-quota", map[string]interface{}{"Action": "apply", "QuotaEnabled": true, "QuotaBytes": 100, "QuotaPeriodSeconds": 60, "ExpectedSettingsToken": a.downloadQuotaToken()})
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	defer func() { a.downloadQuotaRelease() }()
	id := a.state.DownloadQuota.ID
	w = repairRequest(t, a, "download-quota", map[string]interface{}{"Action": "apply", "QuotaEnabled": true, "QuotaBytes": 200, "QuotaPeriodSeconds": 60, "ExpectedSettingsToken": a.downloadQuotaToken()})
	if w.Code != 400 || a.state.DownloadQuota.ID != id {
		t.Fatal("apply reset existing epoch", w.Body.String())
	}
	w = repairRequest(t, a, "download-quota", map[string]interface{}{"Action": "reset", "QuotaEnabled": true, "QuotaBytes": 200, "QuotaPeriodSeconds": 60, "ExpectedSettingsToken": a.downloadQuotaToken()})
	if w.Code != 200 || a.state.DownloadQuota.ID == id {
		t.Fatal(w.Body.String())
	}
	token := a.downloadQuotaToken()
	a.downloadQuota.failure = errors.New("injected ledger fault")
	if a.downloadQuotaToken() == token {
		t.Fatal("ledger error absent from CAS")
	}
}
