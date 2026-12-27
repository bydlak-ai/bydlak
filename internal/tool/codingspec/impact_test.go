package codingspec

import "testing"

func TestChangedGoFunction(t *testing.T) {
	const prefix = "package p\nfunc Unrelated(){}\n"
	const a = prefix + "func (v Value) Work() int {return 1}"
	const b = prefix + "func (v Value) Work() int {return 2}"
	for _, tt := range []struct{ before, after, want string }{{a, b, "Work"}, {b, b, ""}, {a, prefix, "Work"}, {prefix, a, "Work"}, {prefix, "not Go", ""}, {"", a, "Unrelated"}} {
		if got := changedGoFunction("sample.go", tt.before, tt.after); got != tt.want {
			t.Errorf("got %q want %q", got, tt.want)
		}
	}
}
