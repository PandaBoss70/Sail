package main

import (
	"os"
	"strings"
	"testing"
	"time"
)

func resetAdultFails() { adultLockMu.Lock(); adultFails = 0; adultLockUntil = time.Time{}; adultLockMu.Unlock() }

func TestAdultLockMigrationSaltAndSig(t *testing.T) {
	dir := t.TempDir()
	resetAdultFails()
	old := legacyAdultOK
	defer func() { legacyAdultOK = old }()
	legacyAdultOK = func(p string) bool { return p == "legacy-pass-for-test" }
	if adultLockCheck(dir, "nope") {
		t.Fatal("wrong password accepted")
	}
	if adultSig(dir) != "" || adultSigValid(dir, "") {
		t.Fatal("no lock yet, no valid signature")
	}
	if !adultLockCheck(dir, "legacy-pass-for-test") {
		t.Fatal("migration did not accept the existing password")
	}
	// After migration the legacy check is never used again.
	legacyAdultOK = func(string) bool { t.Fatal("legacy check used after migration"); return false }
	if !adultLockCheck(dir, " legacy-pass-for-test ") || adultLockCheck(dir, "nope") {
		t.Fatal("per-install record check failed")
	}
	raw, _ := os.ReadFile(adultLockFile(dir))
	if strings.Contains(string(raw), "legacy-pass-for-test") {
		t.Fatal("password stored in clear")
	}
	r, _ := loadAdultLock(dir)
	if r.Rounds != adultLockRounds || r.Salt == adultPassSaltHex {
		t.Fatal("salt or rounds wrong")
	}
	sig := adultSig(dir)
	if sig == "" || !adultSigValid(dir, sig) || adultSigValid(dir, "true") || adultSigValid(dir, "") {
		t.Fatal("signature check wrong")
	}
	// A second install gets a different salt and key.
	d2 := t.TempDir()
	legacyAdultOK = func(p string) bool { return p == "legacy-pass-for-test" }
	resetAdultFails()
	adultLockCheck(d2, "legacy-pass-for-test")
	r2, _ := loadAdultLock(d2)
	if r2.Salt == r.Salt || r2.MacKey == r.MacKey || adultSigValid(d2, sig) {
		t.Fatal("installs must not share salt, key or signature")
	}
}

func TestAdultLockLockout(t *testing.T) {
	dir := t.TempDir()
	resetAdultFails()
	old := legacyAdultOK
	defer func() { legacyAdultOK = old }()
	legacyAdultOK = func(p string) bool { return p == "good-pass-for-test" }
	for i := 0; i < 3; i++ {
		adultLockCheck(dir, "bad")
	}
	if adultLockCheck(dir, "good-pass-for-test") {
		t.Fatal("the right password must wait out the delay after three misses")
	}
	resetAdultFails()
	if !adultLockCheck(dir, "good-pass-for-test") {
		t.Fatal("right password rejected after the delay")
	}
}
