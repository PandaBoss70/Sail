//go:build !windows

package main

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestAuditInodeReuse(t *testing.T) {
	d := t.TempDir()
	p := filepath.Join(d, "x")
	os.WriteFile(p, []byte("12345"), 0600)
	s1, _ := os.Lstat(p)
	os.Remove(p)
	os.WriteFile(p, []byte("abcde"), 0600)
	s2, _ := os.Lstat(p)
	t.Logf("inode before=%d after=%d same=%v fs=%v", s1.Sys().(*syscall.Stat_t).Ino, s2.Sys().(*syscall.Stat_t).Ino, os.SameFile(s1, s2), d)
}
