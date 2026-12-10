package version

import (
	"regexp"
	"testing"
)

func TestVersionIsThreeDottedNumbers(t *testing.T) {
	if Version == "" {
		t.Fatal("Version is empty")
	}
	if !regexp.MustCompile(`^\d+\.\d+\.\d+$`).MatchString(Version) {
		t.Fatalf("Version %q is not three dot-separated numbers", Version)
	}
}
