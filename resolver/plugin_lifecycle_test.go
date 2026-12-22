package resolver

import "testing"

func TestPausePluginNotRunning(t *testing.T) {
	s := &GraphQLServer{}
	resume, err := s.PausePlugin("hc-not-loaded")
	if err != nil || resume == nil {
		t.Fatalf("a plugin that is not running needs no pause: %v", err)
	}
	if err := resume(); err != nil {
		t.Fatalf("resume of a plugin that was not running does nothing: %v", err)
	}
}
