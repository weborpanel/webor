package nodebuild

import "testing"

func TestDockerMissing(t *testing.T) {
	prev := lookPath
	lookPath = func(string) (string, error) { return "", ErrNoRuntime }
	t.Cleanup(func() { lookPath = prev })
	if _, err := Docker(); err != ErrNoRuntime {
		t.Fatalf("got %v", err)
	}
}
