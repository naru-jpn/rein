package main

import (
	"bytes"
	"strings"
	"sync"
	"testing"
)

func TestCLIValidationAndIsolatedRuns(t *testing.T) {
	var out, errOut bytes.Buffer
	if err := runWithIO([]string{"help"}, &out, &errOut); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "wait-stable") {
		t.Fatalf("unexpected help output: %q", out.String())
	}

	// Reject invalid commands before discovery.
	for _, args := range [][]string{
		{"no-such-command"},
		{"-after", "invalid", "tap", "text=OK"},
		{"-ignore", "badKey=1", "wait-stable"},
		{"agent", "restart"},
		{"install"},
	} {
		out.Reset()
		errOut.Reset()
		if err := runWithIO(args, &out, &errOut); err == nil {
			t.Errorf("args %v: expected error", args)
		}
	}

	// Each invocation owns its stability settings.
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			var o, e bytes.Buffer
			args := []string{"-quiet", "250ms", "-ignore", "text=timer", "help"}
			if i%2 == 1 {
				args = []string{"-quiet", "800ms", "-ignore", `id~=^ad_\d+$`, "help"}
			}
			if err := runWithIO(args, &o, &e); err != nil {
				t.Errorf("parallel run: %v", err)
			}
		}(i)
	}
	wg.Wait()
}
