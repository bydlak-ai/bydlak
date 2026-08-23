package pagination

import "testing"

func TestExactPage(t *testing.T) {
	if got := PageCount(20, 10); got != 2 {
		t.Fatalf("got %d, want 2", got)
	}
}
