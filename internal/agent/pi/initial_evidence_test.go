package pi

import "testing"

func TestWantsEvidence(t *testing.T) {
	for text, want := range map[string]bool{"Fix the parser": true, "please refactor the repository tests": true, "Fix the parser; no initial evidence": false, "Explain the function of a kidney": false, "Implement a training plan": false, "This is a test": false, "hello": false} {
		if got := wantsEvidence(text); got != want {
			t.Errorf("wantsEvidence(%q)=%t; want %t", text, got, want)
		}
	}
}
