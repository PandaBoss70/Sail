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

func TestAppLogMaskingHardening(t *testing.T) {
	cases := []struct {
		in   string
		bad  []string
		keep []string
	}{
		{`header Authorization: Bearer eyJhbGciOiJIUzI1NiJ9.payload.sig`, []string{"eyJhbGci", "payload"}, []string{"Authorization"}},
		{`auth=Basic dXNlcjpwYXNz`, []string{"dXNlcjpwYXNz"}, nil},
		{`sent Bearer abcdefghijklmnop1234 to server`, []string{"abcdefghijklmnop1234"}, []string{"to server"}},
		{`json {"token":"abc123def","password":"p@ss word"}`, []string{"abc123def", "p@ss word"}, []string{`"token"`}},
		{`json {'secret': 'quiet value'}`, []string{"quiet value"}, nil},
		{`Cookie: sid=abc123; other=zzz; third=qqq`, []string{"abc123", "zzz", "qqq"}, []string{"Cookie"}},
		{`Set-Cookie: session=topsecret; Path=/`, []string{"topsecret"}, nil},
		{`password: my secret phrase`, []string{"my secret phrase", "secret phrase"}, []string{"password"}},
		{`password=a b c`, []string{"a b c"}, nil},
		{`saved to C:\Users\Jane Doe\Downloads\Sail\file.pdf`, []string{"Jane Doe", "Jane"}, []string{`C:\Users\<user>\Downloads\Sail\file.pdf`}},
		{`saved C:\\Users\\jdoe\\Downloads`, []string{"jdoe"}, []string{"<user>"}},
		{`data /home/alex/.config/Sail and /Users/maria/Library`, []string{"alex", "maria"}, []string{"/home/<user>/.config/Sail", "/Users/<user>/Library"}},
		{`download https://cdn.example.com/private/file.pdf?sig=SECRETSIG failed`, []string{"SECRETSIG"}, []string{"cdn.example.com/private/file.pdf", "(query hidden)"}},
		{`proxy http://user:hunter2@proxy.example:8080/ used`, []string{"hunter2"}, nil},
	}
	for _, c := range cases {
		got := maskSecrets(c.in)
		for _, b := range c.bad {
			if strings.Contains(got, b) {
				t.Errorf("still leaks %q: %q -> %q", b, c.in, got)
			}
		}
		for _, k := range c.keep {
			if !strings.Contains(got, k) {
				t.Errorf("lost %q: %q -> %q", k, c.in, got)
			}
		}
		if again := maskSecrets(got); again != got && !strings.Contains(got, "(query hidden)") {
			t.Errorf("not stable: %q -> %q", got, again)
		}
	}
	if got := maskSecrets("normal line: queue started, 3 files, folder /tmp/Sail/Downloads"); got != "normal line: queue started, 3 files, folder /tmp/Sail/Downloads" {
		t.Errorf("ordinary line changed: %q", got)
	}
}
