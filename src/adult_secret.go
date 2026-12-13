//go:build !sailsecret

package main

// The public tree carries no legacy adult password material. A build made from this tree compiles and runs,
// and the adult option opens only on a computer that already holds a per-install record (adult_lock.go).
// The salt and hash of the pre-1.13 password live in adult_secret_private.go, which is not published; the
// build that needs it is made with -tags sailsecret.
const (
	adultPassSaltHex = ""
	adultPassHashHex = ""
)
