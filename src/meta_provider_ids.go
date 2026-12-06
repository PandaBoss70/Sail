package main

import "context"

// Provider identity methods recovered from the shipped build 2 record.
func (anilistProvider) Name() string   { return "anilist" }
func (anilistProvider) NeedsKey() bool { return false }
func (fanartProvider) Name() string    { return "fanart" }
func (fanartProvider) NeedsKey() bool  { return true }
func (jikanProvider) Name() string     { return "myanimelist" }
func (jikanProvider) NeedsKey() bool   { return false }
func (mdblistProvider) Name() string   { return "mdblist" }
func (mdblistProvider) NeedsKey() bool { return true }
func (omdbProvider) Name() string      { return "omdb" }
func (omdbProvider) NeedsKey() bool    { return true }
func (tvmazeProvider) Name() string    { return "tvmaze" }
func (tvmazeProvider) NeedsKey() bool  { return false }

func (jikanProvider) Enrich(ctx context.Context, m *mediaMeta) error   { return nil }
func (anilistProvider) Enrich(ctx context.Context, m *mediaMeta) error { return nil }
func (omdbProvider) Enrich(ctx context.Context, m *mediaMeta) error    { return nil }
