package webcmd

import "time"

// SetGlanceTimes: nobody asks for so long, a box is quiet for so long, a first answer waits for so long, and a box is
// left alone for so long.
func SetGlanceTimes(unasked, quiet, first, retry time.Duration) (back func()) {
	a, b, c, d := glanceUnasked, glanceQuiet, glanceFirst, glanceRetry
	glanceUnasked, glanceQuiet, glanceFirst, glanceRetry = unasked, quiet, first, retry
	return func() { glanceUnasked, glanceQuiet, glanceFirst, glanceRetry = a, b, c, d }
}
