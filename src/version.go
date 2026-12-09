package main

import "strconv"

// Private test builds are sub-numbers of the last public GitHub release: after 0.9.0 Beta build 1 went
// public, the private builds Ziad gets on Drive are 1.1, 1.2, ... (buildSub > 0). The one that goes public
// next takes the next official build number (buildMajor 2, buildSub 0). A number is never reused. The
// version appears in the About line, the log, the folder and the ZIP name and must match everywhere.
const (
	baseVersion = "0.10.0"
	buildMajor  = 4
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
