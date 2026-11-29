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

type dynamicRetainedPublication struct{ Staged, Final, Reason string }
type dynamicAssemblyIntent struct{ Staged, Final string }
type dynamicPublication struct {
	Staged, Final, SHA256 string
	Size                  int64
	Complete              bool
}

// Both publication and retry are serialized with network/recovery by control
// ownership. A durable receipt precedes the no-overwrite final link. Parts are
// retained until a separate cleanup call verifies completed final bytes.
func publishPersistentDynamic(ctx context.Context, manifestPath, final string, stageInstallers ...func(string, string, *FilePublishReceipt) error) (value dynamicWorkspaceManifest, result error) {
	release, e := ownDynamicWorkspace(filepath.Dir(manifestPath))
	if e != nil {
		return value, e
	}
	defer func() {
		if e := release(); e != nil && result == nil {
			result = e
		}
	}()
	value, e = readDynamicWorkspaceManifest(manifestPath)
	if e != nil {
		return value, e
	}
	if value.PlannedFinal != "" && filepath.Clean(value.PlannedFinal) != filepath.Clean(final) {
		return value, errors.New("Publication destination differs from the saved download plan")
	}
	if value.Recovery != nil {
		return value, errors.New("Finish recovery before publishing")
	}
	if e = validateDynamicOutputPaths(filepath.Dir(manifestPath), value.Directory, final); e != nil {
		return value, e
	}
	if e = validateDynamicPlainPath(final); e != nil {
		return value, e
	}
	releaseData, e := ownDynamicWorkspace(value.Directory)
	if e != nil {
		return value, e
	}
	defer func() {
		if e := releaseData(); e != nil && result == nil {
			result = e
		}
	}()
	if value.Publication == nil {
		if _, e = os.Lstat(final); !os.IsNotExist(e) {
			if e == nil {
				e = errors.New("Destination exists. Existing files and parts were kept")
			}
			return value, e
		}
		for i, span := range value.Checkpoint.Layout.Spans {
			if value.Checkpoint.Parts[i].Size != span.End-span.Start+1 {
				return value, errors.New("Dynamic transfer is incomplete")
			}
		}
		if e = os.MkdirAll(filepath.Dir(final), 0700); e != nil {
			return value, e
		}
		if value.Assembly == nil {
			if e = ensureDynamicSpace(filepath.Dir(final), uint64(value.Checkpoint.Layout.Total)); e != nil {
				return value, e
			}
		}

		if value.Assembly == nil {
			next := value
			next.Assembly = &dynamicAssemblyIntent{Staged: filepath.Join(filepath.Dir(final), ".sail-dynamic-publishing-"+randomID(16)), Final: final}
			if e = saveDynamicWorkspaceManifest(manifestPath, next); e != nil {
				return value, e
			}
			value = next
		}
		if filepath.Clean(value.Assembly.Final) != filepath.Clean(final) {
			return value, errors.New("A different assembly destination is pending")
		}
		staged := value.Assembly.Staged
		if e = validateDynamicPlainPath(staged); e != nil {
			return value, e
		}
		sum, n, e := assembleResumableSealedDynamic(ctx, value.Directory, staged, value.Checkpoint)
		if e != nil {
			return value, e
		}
		if n != value.Checkpoint.Layout.Total {
			return value, errors.New("Assembled dynamic size changed")
		}
		if e = syncDynamicDirectory(filepath.Dir(staged)); e != nil {
			return value, e
		}
		next := value
		next.Assembly = nil
		next.Publication = &dynamicPublication{Staged: staged, Final: final, SHA256: sum, Size: n}
		if e = saveDynamicWorkspaceManifest(manifestPath, next); e != nil {
			return value, e
		}
		value = next
	}
	p := value.Publication
	if e = validateDynamicPlainPath(p.Staged); e != nil {
		return value, e
	}
	if filepath.Clean(final) != filepath.Clean(p.Final) {
		return value, errors.New("A different dynamic publication is pending")
	}
	receipt := &FilePublishReceipt{Size: p.Size, SHA256: p.SHA256}
	if _, e = os.Lstat(p.Final); os.IsNotExist(e) {
		if p.Complete {
			return value, errors.New("Completed dynamic final file is missing; retained parts were kept")
		}
		if e = verifyPublished(ctx, p.Staged, receipt); e != nil {
			return value, e
		}
		if e = ctx.Err(); e != nil {
			return value, e
		}
		if len(stageInstallers) > 0 {
			e = stageInstallers[0](p.Staged, p.Final, receipt)
		} else {
			e = installDynamicNoReplace(p.Staged, p.Final)
		}
		if e != nil {
			return value, e
		}
	} else if e != nil {
		return value, e
	}
	if e = verifyPublished(ctx, p.Final, receipt); e != nil {
		return value, e
	}
	if e = syncDynamicDirectory(filepath.Dir(p.Final)); e != nil {
		return value, e
	}
	if !p.Complete {
		next := value
		copyReceipt := *p
		copyReceipt.Complete = true
		next.Publication = &copyReceipt
		if e = saveDynamicWorkspaceManifest(manifestPath, next); e != nil {
			return value, e
		}
		value = next
	}
	return value, nil
}

func cleanupPersistentDynamic(ctx context.Context, manifestPath string) (result error) {
	release, e := ownDynamicWorkspace(filepath.Dir(manifestPath))
	if e != nil {
		return e
	}
	defer func() {
		if e := release(); e != nil && result == nil {
			result = e
		}
	}()
	value, e := readDynamicWorkspaceManifest(manifestPath)
	if e != nil {
		return e
	}
	p := value.Publication
	if p == nil || !p.Complete || value.Recovery != nil {
		return errors.New("Durable completed publication is required before cleanup")
	}
	if e = validateDynamicOutputPaths(filepath.Dir(manifestPath), value.Directory, p.Final); e != nil {
		return e
	}
	releaseData, e := ownDynamicWorkspace(value.Directory)
	if e != nil {
		return e
	}
	defer func() {
		if e := releaseData(); e != nil && result == nil {
			result = e
		}
	}()
	if e = validateDynamicPlainPath(p.Final); e != nil {
		return e
	}
	if e = validateDynamicPlainPath(p.Staged); e != nil {
		return e
	}
	if e = verifyPublished(ctx, p.Final, &FilePublishReceipt{SHA256: p.SHA256, Size: p.Size}); e != nil {
		return e
	}
	// Verify every remaining owned file before removing any. Missing parts are
	// valid after interrupted cleanup. Unknown files and old recovery dirs stay.
	var owned []string
	for _, part := range value.Checkpoint.Parts {
		path := dynamicPartPath(value.Directory, part.ID)
		if _, e = os.Lstat(path); os.IsNotExist(e) {
			continue
		} else if e != nil {
			return e
		}
		if e = verifyPublished(ctx, path, &FilePublishReceipt{SHA256: part.SHA256, Size: part.Size}); e != nil {
			return e
		}
		owned = append(owned, path)
	}
	if _, e = os.Lstat(p.Staged); e == nil {
		if e = verifyPublished(ctx, p.Staged, &FilePublishReceipt{SHA256: p.SHA256, Size: p.Size}); e != nil {
			return e
		}
		owned = append(owned, p.Staged)
	} else if !os.IsNotExist(e) {
		return e
	}
	for _, path := range owned {
		if e = ctx.Err(); e != nil {
			return e
		}
		if e = os.Remove(path); e != nil && !os.IsNotExist(e) {
			return e
		}
	}
	if e = syncDynamicDirectory(value.Directory); e != nil {
		return e
	}
	return syncDynamicDirectory(filepath.Dir(p.Staged))
}

func assembleSealedDynamic(ctx context.Context, dir, target string, sealed DynamicSealedLayout) (result error) {
	out, e := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	ok := false
	defer func() {
		out.Close()
		if !ok {
			os.Remove(target)
		}
	}()
	for i, span := range sealed.Layout.Spans {
		path := dynamicPartPath(dir, span.ID)
		before, e := os.Lstat(path)
		if e != nil || !before.Mode().IsRegular() {
			return errors.New("Dynamic part unavailable during assembly")
		}
		in, e := os.Open(path)
		if e != nil {
			return e
		}
		stat, e := in.Stat()
		if e != nil || !os.SameFile(before, stat) || !stat.Mode().IsRegular() {
			in.Close()
			return errors.New("Dynamic part changed during assembly")
		}
		hash := sha256.New()
		n, e := io.Copy(io.MultiWriter(out, hash), &contextFileReader{ctx, in})
		in.Close()
		if e != nil {
			return e
		}
		part := sealed.Parts[i]
		if n != part.Size || n != span.End-span.Start+1 || hex.EncodeToString(hash.Sum(nil)) != part.SHA256 {
			return errors.New("Dynamic part differs from checkpoint during assembly")
		}
	}
	if e = out.Sync(); e != nil {
		return e
	}
	if e = out.Close(); e != nil {
		return e
	}
	ok = true
	return nil
}

// Resume only by comparing every existing stage byte against sealed source
// bytes. No truncation or guessing based on file length. Hash all part bytes
// during this pass, so same-size changed source cannot bless a stage.
func assembleResumableSealedDynamic(ctx context.Context, dir, target string, sealed DynamicSealedLayout) (digest string, total int64, result error) {
	before, e := os.Lstat(target)
	exists := e == nil
	if e != nil && !os.IsNotExist(e) {
		return "", 0, e
	}
	if exists && (!before.Mode().IsRegular() || before.Size() > sealed.Layout.Total) {
		return "", 0, errors.New("Assembly stage contains unconfirmed data; it was kept")
	}
	flags := os.O_RDWR
	if !exists {
		flags |= os.O_CREATE | os.O_EXCL
	}
	out, e := os.OpenFile(target, flags, 0600)
	if e != nil {
		return "", 0, e
	}
	defer out.Close()
	stat, e := out.Stat()
	if e != nil || !stat.Mode().IsRegular() || exists && !os.SameFile(before, stat) {
		return "", 0, errors.New("Assembly stage changed")
	}
	existing := stat.Size()
	offset := int64(0)
	if e = ensureDynamicSpace(filepath.Dir(target), uint64(sealed.Layout.Total-existing)); e != nil {
		return "", 0, e
	}
	whole := sha256.New()
	buffer := make([]byte, 32768)
	comparison := make([]byte, len(buffer))
	for i, span := range sealed.Layout.Spans {
		path := dynamicPartPath(dir, span.ID)
		info, e := os.Lstat(path)
		if e != nil || !info.Mode().IsRegular() {
			return "", 0, errors.New("Dynamic source unavailable")
		}
		in, e := os.Open(path)
		if e != nil {
			return "", 0, e
		}
		st, e := in.Stat()
		if e != nil || !os.SameFile(info, st) {
			in.Close()
			return "", 0, errors.New("Dynamic source changed")
		}
		hash := sha256.New()
		var n int64
		for {
			if e = ctx.Err(); e != nil {
				in.Close()
				return "", 0, e
			}
			count, re := in.Read(buffer)
			if count > 0 {
				hash.Write(buffer[:count])
				whole.Write(buffer[:count])
				n += int64(count)
				overlap := int64(count)
				if overlap > existing-offset {
					overlap = existing - offset
				}
				if overlap < 0 {
					overlap = 0
				}
				if overlap > 0 {
					if _, e = io.ReadFull(out, comparison[:overlap]); e != nil {
						in.Close()
						return "", 0, e
					}
					if !bytes.Equal(comparison[:overlap], buffer[:overlap]) {
						in.Close()
						return "", 0, errors.New("Assembly stage differs from confirmed source; it was kept")
					}
				}
				if int64(count) > overlap {
					written, e := out.Write(buffer[overlap:count])
					if e != nil {
						in.Close()
						return "", 0, e
					}
					if written != count-int(overlap) {
						in.Close()
						return "", 0, io.ErrShortWrite
					}
				}
				offset += int64(count)
			}
			if re == io.EOF {
				break
			}
			if re != nil {
				in.Close()
				return "", 0, re
			}
		}
		in.Close()
		part := sealed.Parts[i]
		if n != part.Size || n != span.End-span.Start+1 || hex.EncodeToString(hash.Sum(nil)) != part.SHA256 {
			return "", 0, errors.New("Dynamic source differs from its checkpoint")
		}
	}
	if e = out.Sync(); e != nil {
		return "", 0, e
	}
	if e = out.Close(); e != nil {
		return "", 0, e
	}
	return hex.EncodeToString(whole.Sum(nil)), offset, nil
}

// Explicitly abandon only the binding, never the files. All complete sealed
// parts must still exist, so the next publish can produce exact bytes without
// trusting a missing/modified stage or final. New destination is selected by a
// later publish call; old paths remain in durable retained evidence.
func abandonPersistentDynamicPublication(ctx context.Context, manifestPath string) (result error) {
	release, e := ownDynamicWorkspace(filepath.Dir(manifestPath))
	if e != nil {
		return e
	}
	defer func() {
		if e := release(); e != nil && result == nil {
			result = e
		}
	}()
	value, e := readDynamicWorkspaceManifest(manifestPath)
	if e != nil {
		return e
	}
	if value.Publication == nil && value.Assembly == nil {
		return errors.New("No publication binding to abandon")
	}
	if len(value.RetainedPublications) >= 64 {
		return errors.New("Review retained publications before abandoning another")
	}
	if dynamicPathsOverlap(filepath.Dir(manifestPath), value.Directory) {
		return errors.New("Keep control and data separate")
	}
	dataRelease, e := ownDynamicWorkspace(value.Directory)
	if e != nil {
		return e
	}
	defer func() {
		if e := dataRelease(); e != nil && result == nil {
			result = e
		}
	}()
	for i, span := range value.Checkpoint.Layout.Spans {
		if value.Checkpoint.Parts[i].Size != span.End-span.Start+1 {
			return errors.New("Complete sealed parts are required before abandoning publication")
		}
	}
	if e = verifyDynamicSeals(ctx, value.Directory, value.Checkpoint); e != nil {
		return e
	}
	retained := dynamicRetainedPublication{Reason: "Explicit publication binding abandonment; no files removed"}
	if p := value.Publication; p != nil {
		retained.Staged = p.Staged
		retained.Final = p.Final
	} else {
		retained.Staged = value.Assembly.Staged
		retained.Final = value.Assembly.Final
	}
	value.RetainedPublications = append(append([]dynamicRetainedPublication(nil), value.RetainedPublications...), retained)
	value.Publication = nil
	value.Assembly = nil
	value.PlannedFinal = ""
	return saveDynamicWorkspaceManifest(manifestPath, value)
}
