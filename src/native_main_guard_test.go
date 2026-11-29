//go:build sailnative

package main

import (
	"flag"
	"fmt"
	"os"
	"testing"
)

// Built only with -tags sailnative (the native publish test executable). It refuses to run anything except the exact
// whitelist below, and only when the wrapper's marker is set, so running the executable directly cannot start the full suite.
const nativeWhitelist = "^(TestNativeStageIsExclusive|TestNativeSameFolderPublishAndNoReplace|TestNativeSwappedStageNameDoesNotPublishForeignBytes|TestNativeCrossVolume|TestNativeLongPath|TestNativeUNC|TestNativeCancelPublishesNothingAndKeepsBody|TestNativeSaveFailureLeavesNothingPublished|TestNativeTruncateOnOwnHandleReportsResult|TestNativeOpenPartRefusesLinkAndFolder)$"

func TestMain(m *testing.M) {
	flag.Parse()
	f := flag.Lookup("test.run")
	if os.Getenv("SAIL_NATIVE_MARKER") != "sail-native-publish-v1" || f == nil || f.Value.String() != nativeWhitelist {
		fmt.Fprintln(os.Stderr, "This is the Sail native publish test. Start it only with run.cmd. Nothing was run.")
		os.Exit(2)
	}
	os.Exit(m.Run())
}
