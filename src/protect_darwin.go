//go:build darwin

package main

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// macOS local protection: AES-256-GCM with a random key kept in the login
// Keychain. Blobs are macProtectMagic | nonce(12) | ciphertext. Data without
// the magic is treated as legacy plain text and returned unchanged.
const macProtectMagic = "SAILMAC1"

const macProtectAccount = "local-protect"

// macProtectService is the Keychain service name. Tests may override it.
var macProtectService = "io.github.pandaboss70.sail"

// keychainExecArgs is the exact argv given to /usr/bin/security. Commands
// (including the key) travel on stdin so they never appear in process args.
var keychainExecArgs = []string{"-i"}

// macProtectTimeout bounds each Keychain call so an ignored prompt or a hung
// security process cannot block callers forever. Tests may shorten it.
var macProtectTimeout = 90 * time.Second

// keychainRun feeds stdin to `/usr/bin/security -i` and returns stdout.
var keychainRun = func(ctx context.Context, stdin string) (string, error) {
	cmd := exec.CommandContext(ctx, "/usr/bin/security", keychainExecArgs...)
	cmd.Stdin = strings.NewReader(stdin)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return "", fmt.Errorf("keychain timed out: %w", ctx.Err())
		}
		msg := strings.TrimSpace(errb.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", errors.New(msg)
	}
	return out.String(), nil
}

var (
	macKeyMu    sync.Mutex
	macKeyCache []byte
)

func resetMacProtectKey() {
	macKeyMu.Lock()
	macKeyCache = nil
	macKeyMu.Unlock()
}

func macProtectKey() ([]byte, error) {
	macKeyMu.Lock()
	defer macKeyMu.Unlock()
	if macKeyCache != nil {
		return macKeyCache, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), macProtectTimeout)
	defer cancel()
	find := fmt.Sprintf("find-generic-password -s %q -a %q -w\n", macProtectService, macProtectAccount)
	readKey := func() ([]byte, error) {
		out, err := keychainRun(ctx, find)
		if err != nil {
			return nil, err
		}
		key, derr := base64.StdEncoding.DecodeString(strings.TrimSpace(out))
		if derr != nil || len(key) != 32 {
			return nil, errors.New("keychain protection key is malformed")
		}
		return key, nil
	}
	key, err := readKey()
	if err == nil {
		macKeyCache = key
		return key, nil
	}
	if !strings.Contains(err.Error(), "could not be found") {
		return nil, fmt.Errorf("keychain unavailable: %w", err)
	}
	key = make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	add := fmt.Sprintf("add-generic-password -s %q -a %q -w %s\n",
		macProtectService, macProtectAccount, base64.StdEncoding.EncodeToString(key))
	if _, err := keychainRun(ctx, add); err != nil {
		if strings.Contains(err.Error(), "already exists") {
			// Another process created the key first: use theirs.
			if k, rerr := readKey(); rerr == nil {
				macKeyCache = k
				return k, nil
			}
		}
		return nil, fmt.Errorf("keychain write failed: %w", err)
	}
	macKeyCache = key
	return key, nil
}

func macGCM() (cipher.AEAD, error) {
	key, err := macProtectKey()
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func protectLocal(b []byte) ([]byte, error) {
	gcm, err := macGCM()
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	out := append([]byte(macProtectMagic), nonce...)
	return gcm.Seal(out, nonce, b, nil), nil
}

// Note: opening a sealed blob can create a fresh key if the Keychain item was
// deleted; the old data is already unrecoverable then, so it fails to decrypt.
func unprotectLocal(b []byte) ([]byte, error) {
	if !bytes.HasPrefix(b, []byte(macProtectMagic)) {
		return append([]byte(nil), b...), nil // legacy plain data
	}
	gcm, err := macGCM()
	if err != nil {
		return nil, err
	}
	rest := b[len(macProtectMagic):]
	if len(rest) < gcm.NonceSize() {
		return nil, errors.New("protected data truncated")
	}
	nonce, ct := rest[:gcm.NonceSize()], rest[gcm.NonceSize():]
	return gcm.Open(nil, nonce, ct, nil)
}
