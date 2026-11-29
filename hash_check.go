package main

import (
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"hash"
	"io"
	"os"
	"strings"
)

// hashAlgorithmFor picks the algorithm from the length of a pasted checksum. An empty value means "just show SHA-256".
func hashAlgorithmFor(expected string) (string, hash.Hash, error) {
	switch len(expected) {
	case 0, 64:
		return "SHA-256", sha256.New(), nil
	case 32:
		return "MD5", md5.New(), nil
	case 40:
		return "SHA-1", sha1.New(), nil
	case 128:
		return "SHA-512", sha512.New(), nil
	}
	return "", nil, errors.New("Checksum length is not recognized. Paste an MD5, SHA-1, SHA-256 or SHA-512 value.")
}

// normalizeExpectedHash accepts a bare hex digest, optionally with spaces, or a "checksum  filename" line.
func normalizeExpectedHash(raw string) (string, error) {
	f := strings.Fields(strings.TrimSpace(raw))
	if len(f) == 0 {
		return "", nil
	}
	v := strings.ToLower(strings.TrimPrefix(strings.ToLower(f[0]), "sha256:"))
	if _, e := hex.DecodeString(v); e != nil || len(v)%2 != 0 {
		return "", errors.New("Checksum must be hexadecimal")
	}
	return v, nil
}

type hashCheckResult struct {
	Algorithm string
	Actual    string
	Expected  string
	Checked   bool
	Match     bool
	Size      int64
}

// checkFileHash reads a finished file once. It never changes, moves or deletes the file.
func checkFileHash(path, rawExpected string) (*hashCheckResult, error) {
	expected, e := normalizeExpectedHash(rawExpected)
	if e != nil {
		return nil, e
	}
	name, h, e := hashAlgorithmFor(expected)
	if e != nil {
		return nil, e
	}
	f, e := os.Open(path)
	if e != nil {
		return nil, errors.New("Completed file is unavailable")
	}
	defer f.Close()
	n, e := io.Copy(h, f)
	if e != nil {
		return nil, errors.New("The file could not be read completely")
	}
	actual := hex.EncodeToString(h.Sum(nil))
	return &hashCheckResult{Algorithm: name, Actual: actual, Expected: expected, Checked: expected != "", Match: expected != "" && actual == expected, Size: n}, nil
}
