package main

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// The mature-results lock keeps its own record on this computer: a random salt made for this install,
// a slow hash of the password, and a random key that signs the on/off switch. The record is sealed with
// the Windows account, so a copy of the settings file or of the program alone holds nothing to attack.
// A build before 1.13 compared against a hash inside the program; that check is kept for one build only
// to carry the existing password over the first time it is typed, and is then never used again.

const adultLockRounds = 200000

type adultLockRecord struct {
	Salt   string `json:"s"`
	Hash   string `json:"h"`
	Rounds int    `json:"r"`
	MacKey string `json:"k"`
}

var (
	adultLockMu    sync.Mutex
	adultFails     int
	adultLockUntil time.Time
)

func adultLockFile(dir string) string { return filepath.Join(dir, "adult-lock.dat") }

func loadAdultLock(dir string) (adultLockRecord, bool) {
	var r adultLockRecord
	b, err := os.ReadFile(adultLockFile(dir))
	if err != nil {
		return r, false
	}
	p, err := unprotectLocal(b)
	if err != nil || json.Unmarshal(p, &r) != nil || r.Salt == "" || r.Hash == "" || r.MacKey == "" {
		return adultLockRecord{}, false
	}
	return r, true
}

func saveAdultLock(dir string, r adultLockRecord) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	p, err := protectLocal(b)
	if err != nil {
		return err
	}
	tmp := adultLockFile(dir) + ".tmp"
	if err := os.WriteFile(tmp, p, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, adultLockFile(dir))
}

func newAdultLock(pass string) adultLockRecord {
	salt := make([]byte, 16)
	key := make([]byte, 32)
	_, _ = rand.Read(salt)
	_, _ = rand.Read(key)
	h := pbkdf2SHA256([]byte(pass), salt, adultLockRounds, 32)
	return adultLockRecord{Salt: hex.EncodeToString(salt), Hash: hex.EncodeToString(h), Rounds: adultLockRounds, MacKey: hex.EncodeToString(key)}
}

// adultLockCheck verifies the password. Three wrong tries in a row start a growing wait.
func adultLockCheck(dir, pass string) bool {
	pass = strings.TrimSpace(pass)
	adultLockMu.Lock()
	defer adultLockMu.Unlock()
	if time.Now().Before(adultLockUntil) || pass == "" {
		return false
	}
	ok := false
	if r, have := loadAdultLock(dir); have {
		salt, e1 := hex.DecodeString(r.Salt)
		want, e2 := hex.DecodeString(r.Hash)
		if e1 == nil && e2 == nil && r.Rounds > 0 {
			ok = subtle.ConstantTimeCompare(pbkdf2SHA256([]byte(pass), salt, r.Rounds, len(want)), want) == 1
		}
	} else if legacyAdultOK(pass) {
		// First use after the upgrade: carry the existing password into the per-install record.
		if saveAdultLock(dir, newAdultLock(pass)) == nil {
			ok = true
		}
	}
	if ok {
		adultFails = 0
		return true
	}
	adultFails++
	if adultFails >= 3 {
		d := time.Duration(5<<uint(min(adultFails-3, 6))) * time.Second
		adultLockUntil = time.Now().Add(d)
	}
	return false
}

func adultSig(dir string) string {
	r, ok := loadAdultLock(dir)
	if !ok {
		return ""
	}
	k, err := hex.DecodeString(r.MacKey)
	if err != nil {
		return ""
	}
	m := hmac.New(sha256.New, k)
	m.Write([]byte("sail-meta-adult-on"))
	return hex.EncodeToString(m.Sum(nil))
}

// adultSigValid is true only when the saved "on" switch carries this install's signature.
func adultSigValid(dir, sig string) bool {
	want := adultSig(dir)
	return want != "" && subtle.ConstantTimeCompare([]byte(want), []byte(sig)) == 1
}

// legacyAdultOK is the pre-1.13 check, kept for one build to migrate the existing password.
var legacyAdultOK = adultPassOK
