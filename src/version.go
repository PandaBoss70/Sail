package main

import "strconv"

// A number is never reused. A package takes the next official build number with buildSub 0; a
// sub-number is only used between releases. The version appears in the About line, the log, the folder
// and the ZIP name and must match everywhere.
const (
	baseVersion = "0.10.0"
	buildMajor  = 3
	buildSub    = 0
)

// Every package is named "<version> Beta build N" for a public build and "<version> Beta build N.S" for a
// private one, for example "0.9.0 Beta build 1" and "0.9.0 Beta build 1.1".
func fullVersion() string {
	if buildSub == 0 {
		return baseVersion + " Beta build " + strconv.Itoa(buildMajor)
	}
	return baseVersion + " Beta build " + strconv.Itoa(buildMajor) + "." + strconv.Itoa(buildSub)
}
