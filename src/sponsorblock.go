package main

import "sync/atomic"

// SponsorBlock is an opt-in setting, off by default. When on, the video tool is asked to cut community-marked
// sponsor, self-promotion and interaction-reminder segments from the saved file. It needs ffmpeg and contacts the
// public SponsorBlock service with a short hash of the video ID.
var sponsorBlockEnabled atomic.Bool
