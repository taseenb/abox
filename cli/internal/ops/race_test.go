//go:build race

package ops

// raceDetector: the tests' largest inputs are left to the run without the race detector (tests/go.test.sh).
const raceDetector = true
