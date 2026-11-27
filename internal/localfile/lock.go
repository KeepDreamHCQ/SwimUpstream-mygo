package localfile

import "errors"

// ErrLocked reports that another process holds the lock file.
var ErrLocked = errors.New("file is locked")
