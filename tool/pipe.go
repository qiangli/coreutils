package tool

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

// IsClosedPipeError reports whether err is the normal result of a downstream
// pipeline segment exiting early. Windows can surface this as "file already
// closed" rather than a POSIX-style broken pipe.
func IsClosedPipeError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, os.ErrClosed) || errors.Is(err, io.ErrClosedPipe) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "file already closed") ||
		strings.Contains(msg, "broken pipe") ||
		// io.ErrClosedPipe's text, also after tool.SysErr reformats it
		// ("Io: read/write on closed pipe"), so a caller may pass either.
		strings.Contains(msg, "read/write on closed pipe") ||
		// Windows: ERROR_NO_DATA (232) and ERROR_BROKEN_PIPE (109) — a downstream
		// segment (e.g. `head`) closed the read end. Both are normal early-exit.
		strings.Contains(msg, "pipe is being closed") ||
		strings.Contains(msg, "pipe has been ended")
}

// WriteFailure ends an applet after a failed write to its output and returns
// the exit status. A closed reader (head exited early) is the normal end of a
// pipeline: unless the shell ignores SIGPIPE, the applet ends quietly with
// status 0, as cat, ps and ls do. Any other write error, or a closed pipe
// while SIGPIPE is ignored, is reported as "PROG: write error: ERR" with
// status 1.
func WriteFailure(rc *RunContext, prog string, err error) int {
	return WriteFailureStatus(rc, prog, err, 1)
}

// WriteFailureStatus applies WriteFailure's SIGPIPE policy with the applet's
// exit status for a reported output error.
func WriteFailureStatus(rc *RunContext, prog string, err error, status int) int {
	if IsClosedPipeError(err) && !rc.SIGPIPEIgnored {
		return 0
	}
	fmt.Fprintf(rc.Err, "%s: write error: %v\n", prog, err)
	return status
}

// ClosedPipeWriter is a writer whose reader has gone away: every write fails
// with io.ErrClosedPipe. Applet tests use it for the closed-pipe case.
type ClosedPipeWriter struct{}

// Write always fails as a closed pipe does.
func (ClosedPipeWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }
