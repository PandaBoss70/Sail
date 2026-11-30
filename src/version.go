package main

import "strconv"

// Every package that leaves the build machine gets a new build number. Raise it by one before packaging.
// It appears in the About line, the log, the extension version (0.8.1.N), the folder and the ZIP name.
const (
	baseVersion = "0.8.1"
	buildNumber = 2
)

// The first package of a version is just "0.8.1 Beta"; later ones are "0.8.1 Beta build 2" and so on.
func fullVersion() string {
	if buildNumber <= 1 {
		return baseVersion + " Beta"
	}
	return baseVersion + " Beta build " + strconv.Itoa(buildNumber)
}
