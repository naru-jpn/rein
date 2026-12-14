package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/naru-jpn/rein/internal/version"
)

func TestVersionCLI(t *testing.T) {
	for _, args := range [][]string{{"--version"}, {"version"}, {"version", "--verbose"}, {"version", "--json"}} {
		var out bytes.Buffer
		if err := runWithIO(args, &out, &out); err != nil {
			t.Fatal(err)
		}
		if args[len(args)-1] == "--json" {
			var v version.Info
			if json.Unmarshal(out.Bytes(), &v) != nil || v != version.Current() {
				t.Fatal(out.String())
			}
		} else if !strings.HasPrefix(out.String(), "rein ") {
			t.Fatal(out.String())
		}
	}
}
