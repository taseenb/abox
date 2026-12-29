//go:build aboxtesthooks

package box

// ForgetHarnessSets drops the harness sets read so far (the test build only), as a new process would have none.
func ForgetHarnessSets() {
	harnessSets.Lock()
	clear(harnessSets.m)
	harnessSets.Unlock()
}
