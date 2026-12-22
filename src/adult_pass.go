package main

// The password check from builds before 1.13, kept for one build so an existing password can be carried into the
// per-install record (see adult_lock.go). New passwords are only ever checked against that record.

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	"strings"
)

// adultPassSaltHex and adultPassHashHex are the salt and hash a build before 1.13 compared against. They are
// not part of this source tree: they live in adult_secret_private.go, which is kept off the public repo and
// is compiled in with -tags sailsecret (see adult_secret.go). Without them the legacy check answers "no",
// and the only way in is a per-install record this computer already holds.
const adultPassRounds = 200000

// pbkdf2SHA256 is PBKDF2 with HMAC-SHA256 (RFC 8018), the standard slow hash, written here so the program
// keeps its single dependency-free build.
func pbkdf2SHA256(password, salt []byte, iter, keyLen int) []byte {
	if iter < 1 {
		iter = 1
	}
	prf := hmac.New(sha256.New, password)
	hLen := prf.Size()
	blocks := (keyLen + hLen - 1) / hLen
	dk := make([]byte, 0, blocks*hLen)
	u := make([]byte, hLen)
	for block := 1; block <= blocks; block++ {
		prf.Reset()
		prf.Write(salt)
		binary.BigEndian.PutUint32(u, uint32(block))
		prf.Write(u[:4])
		u = prf.Sum(u[:0])
		t := make([]byte, hLen)
		copy(t, u)
		for n := 2; n <= iter; n++ {
			prf.Reset()
			prf.Write(u)
			u = prf.Sum(u[:0])
			for i := range t {
				t[i] ^= u[i]
			}
		}
		dk = append(dk, t...)
	}
	return dk[:keyLen]
}

// adultPassOK is the pre-1.13 check: the same salt, the same round count, compared in constant time.
func adultPassOK(pass string) bool {
	pass = strings.TrimSpace(pass)
	if pass == "" || adultPassSaltHex == "" || adultPassHashHex == "" {
		return false
	}
	salt, e1 := hex.DecodeString(adultPassSaltHex)
	want, e2 := hex.DecodeString(adultPassHashHex)
	if e1 != nil || e2 != nil || len(want) == 0 {
		return false
	}
	return subtle.ConstantTimeCompare(pbkdf2SHA256([]byte(pass), salt, adultPassRounds, len(want)), want) == 1
}
