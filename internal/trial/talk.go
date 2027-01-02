package trial

// Talk returns the greeting and the farewell for name, joined by a space.
func Talk(name string) string {
	return Hello(name) + " " + Bye(name)
}
