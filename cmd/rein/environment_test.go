package main

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/naru-jpn/rein/internal/doctor"
)

func TestDiagnosisExitStatus(t *testing.T) {
	for _, ready := range []bool{true, false} {
		var b bytes.Buffer
		err := writeDiagnosis(&cliEnv{out: &b}, []doctor.Platform{{Name: "Android"}, {Name: "iOS", Ready: ready}}, true)
		var r struct{ Ready bool }
		if (err == nil) != ready || json.Unmarshal(b.Bytes(), &r) != nil || r.Ready != ready {
			t.Fatal(err, b.String())
		}
	}
}
func TestInvalidEnvironmentArgs(t *testing.T) {
	for _, s := range [][]string{{"doctor", "bad"}, {"doctor", "ios", "android"}, {"version", "--json", "--verbose"}, {"setup", "android"}, {"setup", "ios", "--team", "bad"}, {"setup", "ios", "--bundle-prefix", "foo"}} {
		var b bytes.Buffer
		if runWithIO(s, &b, &b) == nil {
			t.Fatal(s)
		}
	}
}
