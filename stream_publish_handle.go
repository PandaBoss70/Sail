package main

import (
	"context"
	"errors"
	"io"
	"os"
	"runtime"
	"strings"
)

// stageChmod is a test seam for the mode change.
var stageChmod = func(f *os.File, m os.FileMode) error { return f.Chmod(m) }

// Test seams.
var (
	streamBeforeOpenHook    func(produced string)
	streamAfterOpenHook     func(produced string)
	streamAfterVerifyHook   func(stage *os.File)
	streamBeforePublishHook func(stage *os.File)
)

// publishProducedHandle publishes a file an external tool finished writing (stream or video output) through the
// handle-bound route.
//
//  1. The tool output is opened once without following a link and must be a regular, non-empty file.
//  2. Its bytes are hashed, then copied into a stage this call creates exclusively next to the destination. The copy is
//     a new file that no earlier handle (for example one the tool left open) has ever been able to write to. Its hash
//     must equal the source hash.
//  3. verify, when given, reads the bytes from the stage handle. The stage is hashed again afterwards.
//  4. The stage handle is published with that digest bound in, so the receipt can only name verified bytes.
//
// The produced file is never removed by name and is listed in Leftovers; the stage name stays as a second name of the
// published file and is listed as well. The cost is a full second copy of the output on the destination volume.
// Not claimed: isolation from another process of the same user that opens the stage by name before it is linked
// (the name is random, the mode is 0600, and nothing else is known to have it open), and native Windows behavior.
// Only used while ordinaryHandlePublish is on.
func (a *App) publishProducedHandle(ctx context.Context, j *Job, produced, dest string, verify func(f *os.File, seekable bool) error) error {
	if streamBeforeOpenHook != nil {
		streamBeforeOpenHook(produced)
	}
	src, e := openPartForPublish(produced, os.O_RDONLY)
	if e != nil {
		return e
	}
	defer src.Close()
	if streamAfterOpenHook != nil {
		streamAfterOpenHook(produced)
	}
	st, e := src.Stat()
	if e != nil {
		return e
	}
	if st.Size() == 0 {
		return errors.New("The tool output is empty. Nothing was saved.")
	}
	if e := os.MkdirAll(dirOf(dest), 0700); e != nil {
		return e
	}
	sum, n, e := handleDigest(ctx, src)
	if e != nil {
		return e
	}
	stage, named, e := a.copyIntoStage(ctx, src, dest, sum, n)
	if e != nil {
		return e
	}
	defer stage.Close()
	// Before the publish call the stage has never been linked: its bytes are given back through its own handle, and a
	// name, if it has one, is listed.
	discard := func() {
		stage.Truncate(0)
		if named {
			a.addLeftovers(j, stage.Name())
		}
	}
	if verify != nil {
		// Seekable access (the file reopened by the verifier through /dev/fd) is offered only when the file is read-only
		// for its owner and that is confirmed on the handle, so a verifier or a child it leaves behind cannot write it.
		// If the mode cannot be set or does not stick (some filesystems), the verifier gets the bytes on standard
		// input instead: no file, no write access, but not seekable (a trailing-index mp4 is then refused).
		// On Windows a named stage is held with DELETE access, so the tools read a separate held copy (verifyThroughHeldCopy).
		seekable := false
		if runtime.GOOS == "linux" {
			if stageChmod(stage, 0400) == nil {
				if st, e := stage.Stat(); e == nil && st.Mode().Perm()&0222 == 0 {
					seekable = true
				}
			}
			defer stageChmod(stage, 0600)
		}
		var ve error
		if verifyByCopy && named {
			ve = a.verifyThroughHeldCopy(ctx, j, stage, sum, dest, verify)
		} else {
			ve = verify(stage, seekable)
		}
		if ve != nil {
			discard()
			return ve
		}
		if streamAfterVerifyHook != nil {
			streamAfterVerifyHook(stage)
		}
		after, _, e := handleDigest(ctx, stage)
		if e != nil {
			discard()
			return e
		}
		if after != sum {
			discard()
			return errors.New(toolOutputChangedMessage)
		}
	}
	if streamBeforePublishHook != nil {
		streamBeforePublishHook(stage)
	}
	a.mu.Lock()
	j.Done, j.Total = st.Size(), st.Size()
	a.mu.Unlock()
	if e := a.publishOrdinaryHandleBound(ctx, j, stage, dest, sum); e != nil {
		// The outcome of the link is not known here, so the stage is neither emptied nor removed; a named one is listed.
		if named {
			a.addLeftovers(j, stage.Name())
		}
		// The message must point at the file the user can actually find: the tool output, which is kept.
		return errors.New(strings.ReplaceAll(e.Error(), stage.Name(), produced))
	}
	if named {
		a.addLeftovers(j, produced, stage.Name())
	} else {
		a.addLeftovers(j, produced)
	}
	return nil
}

// addLeftovers records kept files once. Entries inside a kept folder are folded into the folder's entry.
func (a *App) addLeftovers(j *Job, paths ...string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, p := range paths {
		dup := false
		for _, l := range j.Leftovers {
			dup = dup || l == p
		}
		if !dup {
			j.Leftovers = append(j.Leftovers, p)
		}
	}
	a.save()
}

func dirOf(p string) string {
	for i := len(p) - 1; i >= 0; i-- {
		if os.IsPathSeparator(p[i]) {
			return p[:i]
		}
	}
	return "."
}

// copyIntoStage copies src into a new file on the volume of dest and checks the copy by hash through its own handle.
// On Linux the file is unnamed until it is linked (no alias name, nothing to open by name, nothing to clean up); where
// that is not available it is created exclusively under a random dot name, and named is true.
func (a *App) copyIntoStage(ctx context.Context, src *os.File, dest, sum string, size int64) (stage *os.File, named bool, err error) {
	dir := dirOf(dest)
	stage, ok := (*os.File)(nil), false
	if !forceNamedStage {
		stage, ok = openUnnamedStage(dir)
	}
	if !ok {
		stage, err = openExclusiveStage(dir, ".sail-copy-"+randomHex(8)+"-"+baseOf(dest)+".part")
		if err != nil {
			return nil, false, err
		}
		named = true
	}
	fail := func(e error) (*os.File, bool, error) {
		stage.Truncate(0)
		stage.Close()
		return nil, false, e
	}
	if _, e := src.Seek(0, io.SeekStart); e != nil {
		return fail(e)
	}
	if _, e := io.Copy(stage, &contextFileReader{ctx: ctx, r: src}); e != nil {
		return fail(e)
	}
	if e := stage.Sync(); e != nil {
		return fail(e)
	}
	got, n, e := handleDigest(ctx, stage)
	if e != nil || got != sum || n != size {
		if e == nil {
			e = errors.New("copy did not match the downloaded bytes")
		}
		return fail(e)
	}
	return stage, named, nil
}

func baseOf(p string) string {
	for i := len(p) - 1; i >= 0; i-- {
		if os.IsPathSeparator(p[i]) {
			return p[i+1:]
		}
	}
	return p
}

// verifyByCopy selects the Windows route for a seekable check: the stage is held with DELETE access, which a reader that
// does not share DELETE would collide with, so the tools read a second, separate file instead. Tests turn it on elsewhere.
// forceNamedStage makes tests take the named-stage route on Linux.
var forceNamedStage = false

var verifyByCopy = runtime.GOOS == "windows"

// openVerifyCopy creates the verification copy: exclusive, read and write access for this process only, no DELETE
// access, and others may only read it, so it cannot be written, renamed or deleted by another program while held.
var openVerifyCopy = openExclusiveVerifyCopy

// verifyThroughHeldCopy gives the tools a seekable file without touching the stage. It copies the stage into a separate
// file, requires the copy to hash like the stage, lets the tools read the copy by its name while this process holds it
// open, requires the same hash afterwards, then gives the copy's bytes back through its own handle and lists the name.
// What is bound: the bytes the tools read are equal by SHA-256 to the bytes that are published, and the held handle is
// the file at that name (checked before and after). The name is never removed by path. Native Windows behavior unverified.
func (a *App) verifyThroughHeldCopy(ctx context.Context, j *Job, stage *os.File, sum, dest string, verify func(f *os.File, seekable bool) error) error {
	cp, e := openVerifyCopy(dirOf(dest), ".sail-verify-"+randomHex(8)+"-"+baseOf(dest)+".part")
	if e != nil {
		return errors.New(workingCopyFailed)
	}
	defer func() {
		// The copy's bytes are given back through its own handle. If that fails the full copy stays on disk; it is listed
		// either way and the notice says files were kept, so nothing is claimed about its size.
		cp.Truncate(0)
		cp.Close()
		a.addLeftovers(j, cp.Name())
	}()
	if _, e := stage.Seek(0, io.SeekStart); e != nil {
		return errors.New(workingCopyFailed)
	}
	if _, e := io.Copy(cp, &contextFileReader{ctx: ctx, r: stage}); e != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New(workingCopyFailed)
	}
	if e := cp.Sync(); e != nil {
		return errors.New(workingCopyFailed)
	}
	if got, _, e := handleDigest(ctx, cp); e != nil || got != sum {
		return errors.New(toolOutputChangedMessage)
	}
	if e := verify(cp, true); e != nil {
		return e
	}
	if got, _, e := handleDigest(ctx, cp); e != nil || got != sum {
		return errors.New(toolOutputChangedMessage)
	}
	return nil
}

const toolOutputChangedMessage = "The tool output changed while it was being checked. Nothing was saved."

const workingCopyFailed = "The downloaded stream could not be checked because a working copy could not be made. Nothing was saved."
