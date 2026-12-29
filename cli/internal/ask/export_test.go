package ask

import "time"

// SetDialWait shortens how long a question retries a socket that does not answer yet (dialWait, dialPoll).
func SetDialWait(wait, poll time.Duration) func() {
	oldWait, oldPoll := dialWait, dialPoll
	dialWait, dialPoll = wait, poll
	return func() { dialWait, dialPoll = oldWait, oldPoll }
}
