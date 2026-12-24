package host

// setRoots replaces CurrentRoots with a fixed value and returns the function that puts
// the old one back.
func setRoots(r Roots) (restore func()) {
	old := CurrentRoots
	CurrentRoots = func() Roots { return r }
	return func() { CurrentRoots = old }
}
