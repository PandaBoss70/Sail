package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
)

// A sealed manifest is experimental, not yet wired into the worker scheduler.
// A caller must first stop and wait for every worker whose span it seals. Hashes
// cover only data flushed through Sync, not progress counters or raw file size.
type DynamicPartSeal struct {
	ID, SHA256 string
	Size       int64
}
type DynamicSealedLayout struct {
	Layout      DynamicLayout
	Parts       []DynamicPartSeal
	RetryCounts map[string]int
}

func sealDynamicParts(ctx context.Context, dir string, layout DynamicLayout) (DynamicSealedLayout, error) {
	result := DynamicSealedLayout{Layout: cloneDynamicLayout(layout)}
	sizes, e := dynamicPartSizes(dir, layout)
	if e != nil {
		return result, e
	}
	for i, span := range layout.Spans {
		if e := ctx.Err(); e != nil {
			return result, e
		}
		path := dynamicPartPath(dir, span.ID)
		file, e := os.OpenFile(path, os.O_RDWR, 0600)
		if os.IsNotExist(e) {
			if sizes[i] != 0 {
				return result, errors.New("Dynamic partial changed while sealing")
			}
			result.Parts = append(result.Parts, DynamicPartSeal{ID: span.ID, SHA256: emptyDynamicDigest()})
			continue
		}
		if e != nil {
			return result, e
		}
		if e = file.Sync(); e != nil {
			file.Close()
			return result, e
		}
		stat, e := file.Stat()
		if e != nil || !stat.Mode().IsRegular() || stat.Size() != sizes[i] {
			file.Close()
			return result, errors.New("Dynamic partial changed while sealing")
		}
		hash := sha256.New()
		n, e := io.Copy(hash, &contextFileReader{ctx, file})
		file.Close()
		if e != nil {
			return result, e
		}
		if n != sizes[i] {
			return result, errors.New("Dynamic partial changed while sealing")
		}
		result.Parts = append(result.Parts, DynamicPartSeal{span.ID, hex.EncodeToString(hash.Sum(nil)), n})
	}
	return result, nil
}
func emptyDynamicDigest() string { sum := sha256.Sum256(nil); return hex.EncodeToString(sum[:]) }
func verifyDynamicSeals(ctx context.Context, dir string, sealed DynamicSealedLayout) error {
	sizes, e := dynamicPartSizes(dir, sealed.Layout)
	if e != nil {
		return e
	}
	if len(sealed.Parts) != len(sealed.Layout.Spans) {
		return errors.New("Dynamic checkpoint has missing parts")
	}
	for i, span := range sealed.Layout.Spans {
		part := sealed.Parts[i]
		if part.ID != span.ID || part.Size < 0 || part.Size > span.End-span.Start+1 || sizes[i] != part.Size {
			return errors.New("Dynamic partial differs from its synced checkpoint. Existing data was kept")
		}
		if part.Size == 0 {
			if part.SHA256 != emptyDynamicDigest() {
				return errors.New("Invalid dynamic checkpoint digest")
			}
			continue
		}
		sum, n, e := fileDigest(ctx, dynamicPartPath(dir, span.ID))
		if e != nil {
			return e
		}
		if n != part.Size || sum != part.SHA256 {
			return errors.New("Dynamic partial differs from its synced checkpoint. Existing data was kept")
		}
	}
	return nil
}
