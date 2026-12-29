//go:build aboxtesthooks

package repoflow

// SetNotYetWords replaces the values' warning for a repository that is not one of the box's yet (a format with the
// slug twice) for a test; the returned func restores it.
func SetNotYetWords(format string) (restore func()) {
	saved := notYetWords
	notYetWords = format
	return func() { notYetWords = saved }
}
