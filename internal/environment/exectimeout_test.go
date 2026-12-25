package environment

import (
	"testing"
	"time"
)

// HRN-024: ten minutes is the most a command gets, unless the user set a longer time for
// one of their own.
func TestHowLongACommandMayTake(t *testing.T) {
	for _, c := range []struct{ timeout, longest, want time.Duration }{
		{0, 0, DefaultTimeout},
		{time.Minute, 0, time.Minute},
		{time.Hour, 0, MaxTimeout},
		{time.Hour, time.Hour, time.Hour},
		{2 * time.Hour, time.Hour, time.Hour},
		{time.Hour, time.Minute, MaxTimeout},
	} {
		if got := (ExecSpec{Timeout: c.timeout, Longest: c.longest}).timeout(); got != c.want {
			t.Errorf("%s with the longest %s: %s, want %s", c.timeout, c.longest, got, c.want)
		}
	}
}
