package main

import (
	"context"
	"slices"
	"testing"
	"time"
)

// WFL-005, GUI-052, OQ-071: an AFK run keeps the computer awake unless its switch is off,
// with the phone or without, and a session from the phone does as its own switch says.
func TestWhatKeepsTheComputerAwake(t *testing.T) {
	for _, c := range []struct {
		name         string
		n            needs
		awake, noNap bool
	}{
		{"nothing", needs{}, false, false},
		{"a run", needs{run: true}, true, true},
		{"a run, switched off", needs{run: true, letSleep: true}, false, true},
		{"no run, switched off", needs{letSleep: true}, false, false},
		{"the phone", needs{phone: true}, false, true},
		{"the phone, with a session at work", needs{phone: true, busy: true}, false, true},
		{"the phone, to be kept awake for", needs{phone: true, keep: true}, false, true},
		{"the phone, to be kept awake for, with a session at work", needs{phone: true, keep: true, busy: true}, true, true},
		{"the phone off, with a session at work", needs{keep: true, busy: true}, false, false},
		{"a run, and the phone not to be kept awake for", needs{run: true, phone: true, busy: true}, true, true},
		{"a run switched off, and the phone to be kept awake for", needs{run: true, letSleep: true, phone: true, keep: true, busy: true}, true, true},
	} {
		if got := c.n.awake(); got != c.awake {
			t.Errorf("%s: the computer is kept awake: %v, want %v", c.name, got, c.awake)
		}
		if got := c.n.noNap(); got != c.noNap {
			t.Errorf("%s: the app is kept from napping: %v, want %v", c.name, got, c.noNap)
		}
	}
}

// One hold is taken for as long as anything needs it, and given back when nothing does or the
// app ends.
func TestTheComputerIsHeldOnce(t *testing.T) {
	var did []string
	hold := func(what string) func(string) func() {
		return func(string) func() {
			did = append(did, "take "+what)
			return func() { did = append(did, "release "+what) }
		}
	}
	steps := []needs{
		{},
		{run: true},
		{run: true, phone: true, keep: true, busy: true},
		{phone: true, keep: true, busy: true},
		{phone: true, keep: true},
		{},
		{run: true},
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	tick := make(chan time.Time)
	a := &keeper{noNap: hold("nap"), awake: hold("sleep")}
	var on []bool
	i := 0
	a.needs = func(context.Context) needs {
		if i > 0 && i <= len(steps) {
			on = append(on, a.on())
		}
		n := steps[min(i, len(steps)-1)]
		i++
		return n
	}
	done := make(chan struct{})
	go func() { a.run(ctx, tick); close(done) }()
	for range steps {
		tick <- time.Time{}
	}
	cancel()
	<-done
	want := []string{"take nap", "take sleep", "release sleep", "release nap", "take nap", "take sleep", "release nap", "release sleep"}
	if !slices.Equal(did, want) {
		t.Errorf("it did %q, want %q", did, want)
	}
	if want := []bool{false, true, true, true, false, false, true}; !slices.Equal(on, want) {
		t.Errorf("it said it keeps awake %v, want %v", on, want)
	}
	if a.on() {
		t.Error("it says it keeps awake after the app ended")
	}
}
