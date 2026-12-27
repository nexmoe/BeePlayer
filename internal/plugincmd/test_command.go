package plugincmd

import (
	"fmt"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/plugin/testharness"
)

type testReport testharness.Report

func (r testReport) String() string {
	var b strings.Builder
	for _, tc := range r.Cases {
		state := "PASS"
		if !tc.Passed {
			state = "FAIL"
		}
		fmt.Fprintf(&b, "%s %s · %s (%d ms) %s\n", state, tc.File, tc.Name, tc.DurationMs, tc.Error)
	}
	fmt.Fprintf(&b, "%d passed, %d failed in %d ms", r.Passed, r.Failed, r.DurationMs)
	return b.String()
}

func runTests(dir string, files []string, filter string) (testReport, int, error) {
	r, err := testharness.Run(dir, testharness.Options{Files: files, Filter: filter})
	code := 0
	if r.Failed != 0 || len(r.LogErrors) > 0 {
		code = 2
	}
	return testReport(r), code, err
}
