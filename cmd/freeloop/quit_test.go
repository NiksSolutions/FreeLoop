package main

import (
	"strings"
	"testing"

	"github.com/FinanceNik/Freeloop/internal/engine"
)

func TestQuitMessage(t *testing.T) {
	for _, c := range []struct {
		in   engine.QuitCheck
		want string
	}{
		{engine.QuitCheck{Working: 1}, "1 session still working."},
		{engine.QuitCheck{Working: 3}, "3 sessions still working."},
		{engine.QuitCheck{Waiting: 2}, "2 approvals unanswered."},
		{engine.QuitCheck{Working: 1, Waiting: 1}, "1 session still working and 1 approval unanswered."},
		{engine.QuitCheck{Runs: 1}, "1 AFK run is waiting to go on. It cannot while Freeloop is closed; it goes on by itself when you open the app again."},
		{engine.QuitCheck{Runs: 2}, "2 AFK runs are waiting to go on. They cannot while Freeloop is closed; they go on by themselves when you open the app again."},
		{engine.QuitCheck{Working: 1, Runs: 1}, "1 session still working. Quitting stops them; you can continue each session when you open the app again. 1 AFK run is waiting to go on. It cannot"},
	} {
		if got := quitMessage(c.in); !strings.HasPrefix(got, c.want) {
			t.Errorf("%+v: %q", c.in, got)
		}
	}
}
