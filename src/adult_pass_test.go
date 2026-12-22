package main

import (
	"encoding/hex"
	"testing"
)

// PBKDF2-HMAC-SHA256 published test vectors (password "password", salt "salt"), so the key derivation the
// legacy check uses is pinned without any password appearing here.
func TestPBKDF2SHA256Vectors(t *testing.T) {
	cases := []struct {
		iter int
		want string
	}{
		{1, "120fb6cffcf8b32c43e7225256c4f837a86548c92ccc35480805987cb70be17b"},
		{4096, "c5e478d59288c841aa530db6845c4c8d962893a001ce4e11a4963873aa98134a"},
	}
	for _, c := range cases {
		got := hex.EncodeToString(pbkdf2SHA256([]byte("password"), []byte("salt"), c.iter, 32))
		if got != c.want {
			t.Fatalf("iter %d: got %s want %s", c.iter, got, c.want)
		}
	}
}

// The check must never accept an empty or a wrong password. Whether the legacy material is present depends on
// the build tag (adult_secret.go), so this part holds either way.
func TestAdultLegacyConstants(t *testing.T) {
	if adultPassRounds != 200000 {
		t.Fatalf("rounds %d", adultPassRounds)
	}
	if adultPassOK("") || adultPassOK("   ") {
		t.Fatal("empty password accepted")
	}
	if adultPassOK("this-is-not-the-password-9f2c") {
		t.Fatal("wrong password accepted")
	}
}
