package main

import (
	"slices"
	"testing"
)

func TestLoginItemIsTheAppForTheLoomInsideItElseTheGateway(t *testing.T) {
	for _, testCase := range []struct {
		loomPath, wantExecutable string
		wantArgs                 []string
	}{
		{"/Applications/Loom.app/Contents/Helpers/loom", "/Applications/Loom.app/Contents/MacOS/Loom", nil},
		{"/Users/me/go/bin/loom", "/Users/me/go/bin/loom", []string{"serve"}},
		{"/opt/Helpers/loom", "/opt/Helpers/loom", []string{"serve"}},
	} {
		executable, args := loginItem(testCase.loomPath)
		if executable != testCase.wantExecutable || !slices.Equal(args, testCase.wantArgs) {
			t.Errorf("loginItem(%q) = %q %q", testCase.loomPath, executable, args)
		}
	}
}
