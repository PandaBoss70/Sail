//go:build darwin

package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// fakeKeychain is an in-memory stand-in for `/usr/bin/security -i`.
type fakeKeychain struct {
	key      string // base64 key currently stored ("" = none)
	adds     int
	stdins   []string
	failWith error
}

func (f *fakeKeychain) run(_ context.Context, stdin string) (string, error) {
	f.stdins = append(f.stdins, stdin)
	if f.failWith != nil {
		return "", f.failWith
	}
	switch {
	case strings.HasPrefix(stdin, "find-generic-password"):
		if f.key == "" {
			return "", errors.New("security: SecKeychainSearchCopyNext: The specified item could not be found in the keychain.")
		}
		return f.key + "\n", nil
	case strings.HasPrefix(stdin, "add-generic-password"):
		f.adds++
		fields := strings.Fields(stdin)
		for i, fl := range fields {
			if fl == "-w" && i+1 < len(fields) {
				f.key = fields[i+1]
			}
		}
		return "", nil
	}
	return "", errors.New("unexpected command")
}

func useFakeKeychain(t *testing.T) *fakeKeychain {
	t.Helper()
	f := &fakeKeychain{}
	oldRun, oldSvc := keychainRun, macProtectService
	keychainRun = f.run
	resetMacProtectKey()
	t.Cleanup(func() {
		keychainRun, macProtectService = oldRun, oldSvc
		resetMacProtectKey()
	})
	return f
}

func TestMacProtectRoundTrip(t *testing.T) {
	useFakeKeychain(t)
	sealed, err := protectLocal([]byte("k=v"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(sealed, []byte(macProtectMagic)) {
		t.Fatalf("missing magic: %q", sealed)
	}
	if bytes.Contains(sealed, []byte("k=v")) {
		t.Fatal("plain text visible in sealed blob")
	}
	got, err := unprotectLocal(sealed)
	if err != nil || string(got) != "k=v" {
		t.Fatalf("got %q err %v", got, err)
	}
}

func TestMacProtectReadsOldPlain(t *testing.T) {
	useFakeKeychain(t)
	in := []byte(`{"a":1}`)
	got, err := unprotectLocal(in)
	if err != nil || string(got) != string(in) {
		t.Fatalf("got %q err %v", got, err)
	}
}

func TestMacProtectWrongKeyFails(t *testing.T) {
	f := useFakeKeychain(t)
	sealed, err := protectLocal([]byte("secret"))
	if err != nil {
		t.Fatal(err)
	}
	other := make([]byte, 32)
	if _, err := rand.Read(other); err != nil {
		t.Fatal(err)
	}
	f.key = base64.StdEncoding.EncodeToString(other)
	resetMacProtectKey()
	if _, err := unprotectLocal(sealed); err == nil {
		t.Fatal("expected error with wrong key")
	}
}

func TestMacProtectKeychainDeniedNoPlainFallback(t *testing.T) {
	f := useFakeKeychain(t)
	f.failWith = errors.New("User interaction is not allowed.")
	out, err := protectLocal([]byte("secret"))
	if err == nil {
		t.Fatal("expected error")
	}
	if out != nil {
		t.Fatalf("expected nil slice, got %q", out)
	}
}

func TestMacProtectKeyNotOnArgv(t *testing.T) {
	f := useFakeKeychain(t)
	if _, err := protectLocal([]byte("x")); err != nil {
		t.Fatal(err)
	}
	if len(keychainExecArgs) != 1 || keychainExecArgs[0] != "-i" {
		t.Fatalf("argv must be exactly [-i], got %v", keychainExecArgs)
	}
	if f.key == "" {
		t.Fatal("no key stored")
	}
	found := false
	for _, s := range f.stdins {
		if strings.Contains(s, f.key) {
			found = true
		}
	}
	if !found {
		t.Fatal("key should travel via stdin")
	}
}

func TestMacProtectCreatesKeyOnce(t *testing.T) {
	f := useFakeKeychain(t)
	if _, err := protectLocal([]byte("a")); err != nil {
		t.Fatal(err)
	}
	if _, err := protectLocal([]byte("b")); err != nil {
		t.Fatal(err)
	}
	if f.adds != 1 {
		t.Fatalf("expected 1 add, got %d", f.adds)
	}
}

// Real Keychain check against a throwaway service; skipped unless opted in.
func TestMacProtectRealKeychain(t *testing.T) {
	if os.Getenv("SAIL_TEST_REAL_KEYCHAIN") == "" {
		t.Skip("set SAIL_TEST_REAL_KEYCHAIN=1 to run")
	}
	svc := "io.github.pandaboss70.sail.test-" + base64.RawURLEncoding.EncodeToString(randBytes(t, 6))
	oldSvc := macProtectService
	macProtectService = svc
	resetMacProtectKey()
	t.Cleanup(func() {
		_ = exec.Command("/usr/bin/security", "delete-generic-password", "-s", svc, "-a", macProtectAccount).Run()
		macProtectService = oldSvc
		resetMacProtectKey()
	})
	sealed, err := protectLocal([]byte("real"))
	if err != nil {
		t.Fatal(err)
	}
	resetMacProtectKey() // force re-read from the real Keychain
	got, err := unprotectLocal(sealed)
	if err != nil || string(got) != "real" {
		t.Fatalf("got %q err %v", got, err)
	}
}

func randBytes(t *testing.T, n int) []byte {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return b
}

func TestMacProtectTimeoutCachesNothing(t *testing.T) {
	useFakeKeychain(t)
	oldTO := macProtectTimeout
	macProtectTimeout = 50 * time.Millisecond
	t.Cleanup(func() { macProtectTimeout = oldTO })
	keychainRun = func(ctx context.Context, _ string) (string, error) {
		<-ctx.Done()
		return "", ctx.Err()
	}
	if out, err := protectLocal([]byte("x")); err == nil || out != nil {
		t.Fatalf("expected timeout error and nil, got %q %v", out, err)
	}
	macKeyMu.Lock()
	cached := macKeyCache
	macKeyMu.Unlock()
	if cached != nil {
		t.Fatal("key cached after timeout")
	}
}

func TestMacProtectDuplicateItemUsesExistingKey(t *testing.T) {
	f := useFakeKeychain(t)
	other := make([]byte, 32)
	other[0] = 7
	winner := base64.StdEncoding.EncodeToString(other)
	finds := 0
	keychainRun = func(ctx context.Context, stdin string) (string, error) {
		switch {
		case strings.HasPrefix(stdin, "find-generic-password"):
			finds++
			if finds == 1 {
				return "", errors.New("could not be found in the keychain")
			}
			return winner + "\n", nil
		case strings.HasPrefix(stdin, "add-generic-password"):
			if strings.Contains(stdin, "-U") {
				t.Error("add must not use -U")
			}
			return "", errors.New("The specified item already exists in the keychain.")
		}
		return f.run(ctx, stdin)
	}
	k, err := macProtectKey()
	if err != nil || !bytes.Equal(k, other) {
		t.Fatalf("got %v err %v", k, err)
	}
}
