package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
)

// Explicit recovery proposal, not automatic resume. Original data is never
// truncated or removed. A new directory contains only checkpoint-confirmed
// prefixes whose hashes still match. Added crash tails remain in the original.
func recoverDynamicConfirmedPrefixes(ctx context.Context, source, parent string, sealed DynamicSealedLayout) (string, error) {
	destination, e := os.MkdirTemp(parent, "sail-recovered-")
	if e != nil {
		return "", e
	}
	if e = copyDynamicConfirmedPrefixes(ctx, source, destination, sealed); e != nil {
		os.RemoveAll(destination)
		return "", e
	}
	return destination, nil
}

// Resumable copy into an intent-bound destination. Existing exact confirmed
// parts are reused; mismatching files are preserved and stop recovery.
func copyDynamicConfirmedPrefixes(ctx context.Context, source, destination string, sealed DynamicSealedLayout) error {
	if e := validateDynamicLayout(sealed.Layout); e != nil {
		return e
	}
	if len(sealed.Parts) != len(sealed.Layout.Spans) {
		return errors.New("Dynamic checkpoint has missing parts")
	}
	if e := os.MkdirAll(destination, 0700); e != nil {
		return e
	}
	var required uint64
	for i, span := range sealed.Layout.Spans {
		part := sealed.Parts[i]
		if part.ID != span.ID || part.Size < 0 || part.Size > span.End-span.Start+1 {
			return errors.New("Invalid dynamic checkpoint")
		}
		if part.Size > 0 {
			target := dynamicPartPath(destination, span.ID)
			if _, e := os.Lstat(target); os.IsNotExist(e) {
				needed := part.Size
				if stat, se := os.Lstat(filepath.Join(destination, ".sail-copy-"+part.ID)); se == nil {
					if !stat.Mode().IsRegular() || stat.Size() > part.Size {
						return errors.New("Invalid recovery stage; it was kept")
					}
					needed -= stat.Size()
				} else if !os.IsNotExist(se) {
					return se
				}
				required += uint64(needed)
			} else if e != nil {
				return e
			}
		}
	}
	if e := ensureDynamicSpace(destination, required); e != nil {
		return e
	}
	for i, span := range sealed.Layout.Spans {
		if e := ctx.Err(); e != nil {
			return e
		}
		part := sealed.Parts[i]
		if part.ID != span.ID || part.Size < 0 || part.Size > span.End-span.Start+1 {
			return errors.New("Invalid dynamic checkpoint")
		}
		if part.Size == 0 {
			if part.SHA256 != emptyDynamicDigest() {
				return errors.New("Invalid dynamic checkpoint digest")
			}
			continue
		}
		sourcePath := dynamicPartPath(source, span.ID)
		before, e := os.Lstat(sourcePath)
		if e != nil || !before.Mode().IsRegular() || before.Size() < part.Size {
			return errors.New("Confirmed dynamic prefix is unavailable")
		}
		input, e := os.Open(sourcePath)
		if e != nil {
			return e
		}
		stat, e := input.Stat()
		if e != nil || !stat.Mode().IsRegular() || !os.SameFile(before, stat) {
			input.Close()
			return errors.New("Dynamic partial changed during recovery")
		}
		target := filepath.Join(destination, filepath.Base(dynamicPartPath(source, span.ID)))
		if _, statError := os.Lstat(target); statError == nil {
			input.Close()
			sum, n, verifyError := fileDigest(ctx, target)
			if verifyError != nil {
				return verifyError
			}
			if n != part.Size || sum != part.SHA256 {
				return errors.New("Recovery destination contains unconfirmed data. Existing files were kept")
			}
			stage := filepath.Join(destination, ".sail-copy-"+part.ID)
			if _, se := os.Lstat(stage); se == nil {
				stageHash, stageSize, se := fileDigest(ctx, stage)
				if se != nil {
					return se
				}
				if stageSize != part.Size || stageHash != part.SHA256 {
					return errors.New("Installed recovery part has conflicting stage; all files kept")
				}
				if se = os.Remove(stage); se != nil {
					return se
				}
			} else if !os.IsNotExist(se) {
				return se
			}
			continue
		} else if !os.IsNotExist(statError) {
			input.Close()
			return statError
		}

		temporary := filepath.Join(destination, ".sail-copy-"+part.ID)
		if e = copyResumableDynamicPrefix(ctx, input, temporary, part); e != nil {
			input.Close()
			return e
		}
		input.Close()
		if e = installDynamicNoReplace(temporary, target); e != nil {
			return e
		}
		if e = os.Remove(temporary); e != nil && !os.IsNotExist(e) {
			return e
		}

	}
	if e := verifyDynamicSeals(ctx, destination, sealed); e != nil {
		return e
	}
	return syncDynamicDirectory(destination)
}

// Deterministic stage belongs to this intent's stable part ID. Compare any
// existing prefix before append, hash the exact confirmed source prefix, sync,
// then publish without replacement. Failure retains stage and source evidence.
func copyResumableDynamicPrefix(ctx context.Context, input *os.File, stage string, part DynamicPartSeal) error {
	before, e := os.Lstat(stage)
	exists := e == nil
	if e != nil && !os.IsNotExist(e) {
		return e
	}
	if exists && (!before.Mode().IsRegular() || before.Size() > part.Size) {
		return errors.New("Recovery stage contains unconfirmed data; it was kept")
	}
	flags := os.O_RDWR
	if !exists {
		flags |= os.O_CREATE | os.O_EXCL
	}
	out, e := os.OpenFile(stage, flags, 0600)
	if e != nil {
		return e
	}
	defer out.Close()
	stat, e := out.Stat()
	if e != nil || !stat.Mode().IsRegular() || exists && !os.SameFile(before, stat) {
		return errors.New("Recovery stage changed")
	}
	existing := stat.Size()
	if e = ensureDynamicSpace(filepath.Dir(stage), uint64(part.Size-existing)); e != nil {
		return e
	}
	hash := sha256.New()
	reader := io.LimitReader(input, part.Size)
	buffer := make([]byte, 32768)
	comparison := make([]byte, len(buffer))
	var offset int64
	for {
		if e = ctx.Err(); e != nil {
			return e
		}
		n, re := reader.Read(buffer)
		if n > 0 {
			hash.Write(buffer[:n])
			overlap := int64(n)
			if overlap > existing-offset {
				overlap = existing - offset
			}
			if overlap < 0 {
				overlap = 0
			}
			if overlap > 0 {
				if _, e = io.ReadFull(out, comparison[:overlap]); e != nil {
					return e
				}
				if !bytes.Equal(comparison[:overlap], buffer[:overlap]) {
					return errors.New("Recovery stage differs from confirmed prefix; it was kept")
				}
			}
			if int64(n) > overlap {
				written, e := out.Write(buffer[overlap:n])
				if e != nil {
					return e
				}
				if written != n-int(overlap) {
					return io.ErrShortWrite
				}
			}
			offset += int64(n)
		}
		if re == io.EOF {
			break
		}
		if re != nil {
			return re
		}
	}
	if offset != part.Size || hex.EncodeToString(hash.Sum(nil)) != part.SHA256 {
		return errors.New("Confirmed prefix differs from checkpoint; source and stage were kept")
	}
	return out.Sync()
}
