package main

import "strconv"

// Every package that leaves the build machine gets a new build number. Raise it by one before packaging.
// It appears in the About line, the log, the extension version (0.8.2.N), the folder and the ZIP name.
const (
	baseVersion = "0.8.2"
	buildNumber = 1
)

// Every package is named "<version> Beta build N", for example "0.8.2 Beta build 1".
func fullVersion() string {
	return baseVersion + " Beta build " + strconv.Itoa(buildNumber)
}
