package main

// keepStartup writes the entry again when there is one, because the program may have been moved since.
func keepStartup() {
	if on := startsWithComputer(); on != nil && *on {
		startWithComputer(true)
	}
}
