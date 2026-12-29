package adminfiles

// SetAfterCheck runs fn between Held's link checks and its use of the path (the swap a racing account would make).
func SetAfterCheck(fn func(path string)) func() {
	old := afterCheck
	afterCheck = fn
	return func() { afterCheck = old }
}
