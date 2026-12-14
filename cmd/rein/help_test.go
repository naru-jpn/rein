package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestHelpWithoutDevice(t *testing.T) {
	t.Setenv("REIN_DEVICE", "missing")
	seen := map[string]bool{}
	for _, h := range topics {
		name := h.name()
		if seen[name] {
			t.Fatalf("duplicate: %s", name)
		}
		seen[name] = true
		var want string
		for _, args := range [][]string{{"help", name}, {name, "--help"}, {"-d", "missing", name, "-h"}} {
			var out, errs bytes.Buffer
			if err := runWithIO(args, &out, &errs); err != nil || errs.Len() != 0 || !strings.Contains(out.String(), h.syntax) {
				t.Fatalf("%v: %v %s", args, err, errs.String())
			}
			if want != "" && want != out.String() {
				t.Fatalf("inconsistent help: %v", args)
			}
			want = out.String()
		}
	}
	for name := range commands {
		if !seen[name] {
			t.Errorf("missing help for %s", name)
		}
	}
	for _, args := range [][]string{{"--help"}, {"-h"}, {"setup", "ios", "--help"}, {"help", "agent", "stop"}, {"doctor", "android", "--help"}} {
		var out bytes.Buffer
		if err := runWithIO(args, &out, &out); err != nil || out.Len() == 0 {
			t.Fatal(args, err)
		}
	}
	if _, ok := helpRequest([]string{"launch", "com.example", "--help"}); ok {
		t.Error("captured an app argument")
	}
	if err := showHelp(&bytes.Buffer{}, []string{"unknown"}); err == nil {
		t.Error("accepted unknown topic")
	}
}
