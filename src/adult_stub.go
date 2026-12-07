package main

// The adult feature is not part of this build. Everything the rest of the tree calls is here, and every
// hook says no: the lock never opens, the signature never validates and the extra source is never asked.
// The private build keeps the real ones behind the sailsecret tag.

import (
	"context"
	"regexp"
)

// adultLockCheck reports whether a password opens the adult lock. This build has no lock, so nothing opens.
func adultLockCheck(dir, pass string) bool { return false }

// adultSig is the signature stored beside the switch once the lock has been opened.
func adultSig(dir string) string { return "" }

// adultSigValid reports whether a stored signature is this install's own. A settings file that was edited
// by hand or copied from another computer leaves the option off.
func adultSigValid(dir, sig string) bool { return false }

// tpdbProvider is the extra source, kept as a type so the provider list builds; it never answers.
type tpdbProvider struct{ key string }

func (tpdbProvider) Name() string   { return "extra" }
func (tpdbProvider) NeedsKey() bool { return true }

func (tpdbProvider) Search(ctx context.Context, title string, year int) ([]metaCandidate, error) {
	return nil, nil
}

func (tpdbProvider) Meta(ctx context.Context, c metaCandidate, m *mediaMeta) error { return nil }
func (tpdbProvider) Enrich(ctx context.Context, m *mediaMeta) error               { return nil }

var tpdbBase = ""
var tpdbKeyPattern = regexp.MustCompile(`^$`)
