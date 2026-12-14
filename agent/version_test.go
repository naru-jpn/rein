package agent

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

// Check the Android version and both generated and source Xcode settings.
// Keep the generator and its output in sync with agent.Version.
func TestVersionMatchesAgents(t *testing.T) {
	const root = ".."
	checks := []struct {
		path string
		re   *regexp.Regexp
	}{
		{
			filepath.Join(root, "agents", "android", "app", "build.gradle.kts"),
			regexp.MustCompile(`versionName\s*=\s*"([^"]+)"`),
		},
		{
			filepath.Join(root, "agents", "ios", "tools", "generate-project.py"),
			regexp.MustCompile(`MARKETING_VERSION\s*=\s*([^;\s]+);`),
		},
		{
			filepath.Join(root, "agents", "ios", "ReinAgent.xcodeproj", "project.pbxproj"),
			regexp.MustCompile(`MARKETING_VERSION\s*=\s*([^;\s]+);`),
		},
	}
	for _, c := range checks {
		data, err := os.ReadFile(c.path)
		if err != nil {
			t.Fatalf("reading %s: %v", c.path, err)
		}
		matches := c.re.FindAllSubmatch(data, -1)
		if len(matches) == 0 {
			t.Fatalf("%s: version pattern %s not found", c.path, c.re)
		}
		for _, m := range matches {
			if got := string(m[1]); got != Version {
				t.Errorf("%s has version %q, want agent.Version %q (run `make ios-project` if generate-project.py changed)",
					c.path, got, Version)
			}
		}
	}
}
