package main

import (
	"encoding/hex"
	"errors"
)

// Pure v2 checkpoint transition. Only the stopped target's seal is replaced.
// Other workers keep their last confirmed seals, never their current raw size.
// After commit the coordinator can append stable-ID children while unrelated
// requests continue, without reindexing their worker records or rereading data.
func splitConfirmedDynamicSpan(checkpoint DynamicSealedLayout, target DynamicPartSeal, minimum int64) (DynamicSealedLayout, error) {
	if e := validateDynamicLayout(checkpoint.Layout); e != nil {
		return DynamicSealedLayout{}, e
	}
	if len(checkpoint.Parts) != len(checkpoint.Layout.Spans) {
		return DynamicSealedLayout{}, errors.New("Dynamic checkpoint has missing parts")
	}
	index := -1
	for i, span := range checkpoint.Layout.Spans {
		part := checkpoint.Parts[i]
		if part.ID != span.ID || part.Size < 0 || part.Size > span.End-span.Start+1 || !validDynamicSealDigest(part) {
			return DynamicSealedLayout{}, errors.New("Invalid dynamic checkpoint")
		}
		if span.ID == target.ID {
			index = i
		}
	}
	if index < 0 || target.Size < checkpoint.Parts[index].Size || !validDynamicSealDigest(target) {
		return DynamicSealedLayout{}, errors.New("Invalid stopped dynamic span checkpoint")
	}
	layout, e := splitDynamicSpan(checkpoint.Layout, index, target.Size, minimum)
	if e != nil {
		return DynamicSealedLayout{}, e
	}
	seals := map[string]DynamicPartSeal{}
	for _, part := range checkpoint.Parts {
		seals[part.ID] = part
	}
	seals[target.ID] = target
	result := DynamicSealedLayout{Layout: layout, RetryCounts: map[string]int{}}
	for _, span := range layout.Spans {
		if n, ok := checkpoint.RetryCounts[span.ID]; ok {
			result.RetryCounts[span.ID] = n
		} else {
			result.RetryCounts[span.ID] = checkpoint.RetryCounts[target.ID]
		}
		if part, ok := seals[span.ID]; ok {
			if part.Size > span.End-span.Start+1 {
				return DynamicSealedLayout{}, errors.New("Dynamic checkpoint exceeds split boundary")
			}
			result.Parts = append(result.Parts, part)
		} else {
			result.Parts = append(result.Parts, DynamicPartSeal{ID: span.ID, SHA256: emptyDynamicDigest()})
		}
	}
	return result, nil
}

func validDynamicSealDigest(part DynamicPartSeal) bool {
	decoded, e := hex.DecodeString(part.SHA256)
	return e == nil && len(decoded) == 32 && (part.Size != 0 || part.SHA256 == emptyDynamicDigest())
}
