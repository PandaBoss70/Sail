package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReviewDescriptionAtomicAcceptanceAndLegacy(t *testing.T) {
	for _, mode := range []string{"queue", "cancel", "browser", "invalid", "savefailure", "legacy"} {
		t.Run(mode, func(t *testing.T) {
			a := testApp(t)
			j := prepareTest(t, a, mode+".bin")
			j.Description = "old"
			body := map[string]interface{}{"ID": j.ID, "Action": "queue", "Folder": t.TempDir(), "Name": j.Name, "QueueID": "main", "ReviewDescription": "new\nnotes"}
			switch mode {
			case "cancel", "browser":
				body["Action"] = mode
			case "invalid":
				body["ReviewDescription"] = string(make([]byte, 5))
			case "savefailure":
				os.Mkdir(filepath.Join(a.dir, "state.tmp"), 0700)
			case "legacy":
				delete(body, "ReviewDescription")
			}
			w := repairRequest(t, a, "decision", body)
			if mode == "invalid" || mode == "savefailure" {
				if w.Code == 200 || j.Description != "old" || j.Status != "pending" {
					t.Fatal("failedacceptance leaked", w.Code, j.Description, j.Status)
				}
				return
			}
			if w.Code != 200 {
				t.Fatal(w.Code, w.Body.String())
			}
			want := "old"
			if mode == "queue" {
				want = "new\nnotes"
			}
			if j.Description != want {
				t.Fatal(mode, j.Description)
			}
			b, e := newApp(a.dir)
			if e != nil || b.state.Jobs[0].Description != want {
				t.Fatal(e)
			}
		})
	}
}

func TestDescriptionUTF8ByteBoundaries(t *testing.T) {
	for _, text := range []string{strings.Repeat("ع", 2048), strings.Repeat("漢", 1365)} {
		if e := validateDownloadDescription(text); e != nil {
			t.Fatal(e)
		}
	}
	for _, text := range []string{strings.Repeat("ع", 2049), strings.Repeat("漢", 1366)} {
		if e := validateDownloadDescription(text); e == nil || !strings.Contains(e.Error(), "4096 UTF-8 bytes") {
			t.Fatal(e)
		}
	}
}
