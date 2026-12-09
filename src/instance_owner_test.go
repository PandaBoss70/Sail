package main

import (
	"os"
	"strconv"
	"testing"
)

func writeInstanceOwner(t *testing.T, dir, body string) {
	t.Helper()
	if e := os.WriteFile(instanceOwnerPath(dir), []byte(body), 0o600); e != nil {
		t.Fatal(e)
	}
}

// A live Sail owns the name: the next start is refused with the same message as before, and its record is untouched.
func TestInstanceOwnerOfALiveSailIsRefused(t *testing.T) {
	dir := t.TempDir()
	owner := os.Getpid()
	writeInstanceOwner(t, dir, strconv.Itoa(owner)+"\n")
	alive := func(pid int) bool { return pid == owner }
	release, e := takeInstanceOwner(dir, 4242, true, alive)
	if e != errSailRunning {
		t.Fatalf("a live Sail must keep the next start out, got err=%v", e)
	}
	if release != nil {
		t.Fatal("a refused start was given a release for the name")
	}
	if pid, ok := instanceOwnerPID(dir); !ok || pid != owner {
		t.Fatalf("the record of the live Sail was changed: %d, %v", pid, ok)
	}
}

// The name was left behind by a Sail that is gone: the start takes it over instead of refusing.
func TestInstanceOwnerLeftBehindIsTakenOver(t *testing.T) {
	dir := t.TempDir()
	writeInstanceOwner(t, dir, "999999\n")
	release, e := takeInstanceOwner(dir, 4242, true, func(int) bool { return false })
	if e != nil {
		t.Fatalf("a name left behind by a gone process must be taken over, got %v", e)
	}
	if release == nil {
		t.Fatal("the taken-over name was not given back")
	}
	if pid, ok := instanceOwnerPID(dir); !ok || pid != 4242 {
		t.Fatalf("the new owner was not recorded: %d, %v", pid, ok)
	}
	release()
	if _, ok := instanceOwnerPID(dir); ok {
		t.Fatal("the record stayed after the owner gave it up")
	}
}

// A record that cannot be read names no live Sail we can rule out, so the start is refused instead of guessing.
func TestInstanceOwnerThatCannotBeReadIsRefused(t *testing.T) {
	dir := t.TempDir()
	writeInstanceOwner(t, dir, "not a process id\n")
	if release, e := takeInstanceOwner(dir, 4242, true, func(int) bool { return false }); e != errSailRunning || release != nil {
		t.Fatalf("an unreadable record must keep the start out, got a release=%v err=%v", release != nil, e)
	}
}

// A first start finds the name free: it records itself and refuses nothing.
func TestInstanceOwnerFreeNameIsRecorded(t *testing.T) {
	dir := t.TempDir()
	release, e := takeInstanceOwner(dir, 4242, false, func(int) bool { return false })
	if e != nil || release == nil {
		t.Fatalf("a free name must be taken, got a release=%v err=%v", release != nil, e)
	}
	if pid, ok := instanceOwnerPID(dir); !ok || pid != 4242 {
		t.Fatalf("the first start was not recorded: %d, %v", pid, ok)
	}
	release()
}
