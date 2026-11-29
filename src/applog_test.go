package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAppLogMasksSecretsAndRotates(t *testing.T) {
	dir := t.TempDir()
	token := strings.Repeat("ab12", 12)
	for _, line := range []string{
		"link http://127.0.0.1:4000/" + token + "/ ok",
		"download https://cdn.example.com/file.mp4?sig=SECRETSIG&expires=9 failed",
		"proxy http://user:hunter2@proxy.example:8080/ used",
		"password=hunter2 token: abc123",
	} {
		writeAppLog(dir, line)
	}
	b, _ := os.ReadFile(filepath.Join(dir, appLogName))
	got := string(b)
	for _, bad := range []string{token, "SECRETSIG", "hunter2", "abc123", "user:"} {
		if strings.Contains(got, bad) {
			t.Fatalf("log leaks %q:\n%s", bad, got)
		}
	}
	if !strings.Contains(got, "cdn.example.com/file.mp4") {
		t.Fatalf("log lost the host:\n%s", got)
	}
	big := strings.Repeat("x", 1400)
	for i := 0; i < 800; i++ {
		writeAppLog(dir, big)
	}
	if _, e := os.Stat(filepath.Join(dir, appLogName+".1")); e != nil {
		t.Fatalf("log did not rotate: %v", e)
	}
	if st, _ := os.Stat(filepath.Join(dir, appLogName)); st.Size() > appLogLimit+4000 {
		t.Fatalf("log too large: %d", st.Size())
	}
}
