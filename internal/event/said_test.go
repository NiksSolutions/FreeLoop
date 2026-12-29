package event

import "testing"

// One message after another, told apart by their IDs, has a blank line before it. What gives
// no IDs is joined as it comes, and so are the pieces of one message.
func TestSaidTellsMessagesApart(t *testing.T) {
	type piece struct{ id, text string }
	for _, c := range []struct {
		name   string
		pieces []piece
		want   string
	}{
		{"no IDs", []piece{{"", "Hello "}, {"", "world."}, {"", "Done."}}, "Hello world.Done."},
		{"one message", []piece{{"m1", "Hello "}, {"m1", "world."}}, "Hello world."},
		{"two messages", []piece{{"m1", "Still "}, {"m1", "reading."}, {"m2", "Both "}, {"m2", "are done."}}, "Still reading.\n\nBoth are done."},
		{"one with no ID", []piece{{"m1", "Hello."}, {"", "Warning: slow."}, {"m1", "Done."}}, "Hello.\n\nWarning: slow.\n\nDone."},
		{"a blank line of their own", []piece{{"", "Warning: slow.\n\n"}, {"m1", "Hello."}, {"m2", "\n\nDone."}}, "Warning: slow.\n\nHello.\n\nDone."},
		{"nothing said", []piece{{"m1", ""}, {"m2", "Hello."}, {"m3", ""}, {"m2", " Done."}}, "Hello. Done."},
	} {
		var s Said
		added := ""
		for _, p := range c.pieces {
			added += s.Add(MessageChunk{MessageID: p.id, Content: ContentBlock{Type: "text", Text: p.text}})
		}
		if s.String() != c.want || added != c.want || s.Len() != len(c.want) {
			t.Errorf("%s: %q, adding %q, want %q", c.name, s.String(), added, c.want)
		}
	}
	var s Said
	s.Add(MessageChunk{MessageID: "m1", Content: ContentBlock{Text: "Before."}})
	s.Reset()
	if got := s.Add(MessageChunk{MessageID: "m2", Content: ContentBlock{Text: "After."}}); got != "After." || s.String() != "After." {
		t.Errorf("after a reset: added %q, holds %q", got, s.String())
	}
}
