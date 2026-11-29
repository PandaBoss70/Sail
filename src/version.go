package main

import "strconv"

// Every package that leaves the build machine gets a new build number. Raise it by one before packaging.
// It appears in the About line, the log, the extension version (0.8.0.N), the folder and the ZIP name.
const (
	baseVersion = "0.8.0"
	buildNumber = 4
)

func fullVersion() string { return baseVersion + " Beta build " + strconv.Itoa(buildNumber) }
