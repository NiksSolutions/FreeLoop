package backlog

import (
	"strings"
	"testing"
	"time"
)

const handWritten = `---
# written by a person
title: "Draft: sort them"
status: done   # since Monday
type: afk
blockedBy:
  - 001-store
  - 002-search
prd: drafts
owner: Kim
---

## What
Sorting.
`

// GUI-016, WFL-016: a change to an issue touches its own lines alone.
func TestSetStatusTouchesItsLineAlone(t *testing.T) {
	out, err := SetStatus([]byte(handWritten), StatusOpen)
	if err != nil {
		t.Fatal(err)
	}
	if want := strings.Replace(handWritten, "status: done   # since Monday", "status: open", 1); string(out) != want {
		t.Errorf("got\n%s", out)
	}
	// A file that names no status is open; marking it done adds the key.
	out, err = SetStatus([]byte("---\ntitle: A\n---\nText\n"), StatusDone)
	if err != nil || string(out) != "---\ntitle: A\nstatus: done\n---\nText\n" {
		t.Errorf("got %q, %v", out, err)
	}
}

func TestSendBackAddsTheNote(t *testing.T) {
	at := time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)
	out, err := SendBack([]byte(handWritten), "The list is upside down.\n\n- newest first", at)
	if err != nil {
		t.Fatal(err)
	}
	if is := ParseIssue("a.md", out); is.Status != StatusOpen || is.PRD != "drafts" || len(is.BlockedBy) != 2 {
		t.Errorf("issue = %+v", is)
	}
	if !strings.HasSuffix(string(out), "## What\nSorting.\n\n## Sent back (2026-12-23)\n\nThe list is upside down.\n\n- newest first\n") {
		t.Errorf("got\n%s", out)
	}
}

func TestEditKeepsWhatItIsNotAbout(t *testing.T) {
	out, err := Edit([]byte(handWritten), `Sort: "all", [now] #1`, TypeHuman, []string{"003-new"}, "## What\nBetter.")
	if err != nil {
		t.Fatal(err)
	}
	is := ParseIssue("a.md", out)
	if is.Title != `Sort: "all", [now] #1` || is.Type != TypeHuman || len(is.BlockedBy) != 1 || is.BlockedBy[0] != "003-new" || is.Status != StatusDone || is.PRD != "drafts" {
		t.Errorf("issue = %+v\n%s", is, out)
	}
	for _, keep := range []string{"# written by a person\n", "owner: Kim\n", "prd: drafts\n", "---\n\n## What\nBetter.\n"} {
		if !strings.Contains(string(out), keep) {
			t.Errorf("%q is gone:\n%s", keep, out)
		}
	}
	if strings.Contains(string(out), "002-search") {
		t.Errorf("an old blocker stayed:\n%s", out)
	}
	for _, title := range []string{"yes", "123", "- a", "a: b", "'", strings.Repeat("long words ", 30) + "end", "Größer & <schöner> 🙂"} {
		out, err := Edit([]byte(handWritten), title, TypeAFK, nil, "x")
		if err != nil || ParseIssue("a.md", out).Title != title {
			t.Errorf("title %q: %v\n%s", title, err, out)
		}
	}
}

func TestChangeKeepsLineEndingsAndRefusesWhatItCannotRead(t *testing.T) {
	out, err := SetStatus([]byte("\ufeff---\r\ntitle: A\r\nstatus: open\r\n---\r\nText\r\n"), StatusDone)
	if err != nil || string(out) != "\ufeff---\r\ntitle: A\r\nstatus: done\r\n---\r\nText\r\n" {
		t.Errorf("got %q, %v", out, err)
	}
	for _, b := range []string{"no frontmatter", "---\ntitle: [\n---\n", "---\n{title: A, status: open}\n---\n"} {
		if out, err := SetStatus([]byte(b), StatusDone); err == nil {
			t.Errorf("%q became %q", b, out)
		}
	}
}
