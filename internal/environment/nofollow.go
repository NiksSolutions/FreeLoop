package environment

import "errors"

// afterCheck runs between a path's check and its open, for tests of that gap.
var afterCheck = func() {}

// errNotRegular is a write to something other than a regular file.
var errNotRegular = errors.New("not a regular file")

// beforeMkdir runs before each folder a write makes, for tests of that moment.
var beforeMkdir = func() {}
