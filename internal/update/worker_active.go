package update

// WorkerActive reports whether a detached self-update worker may still replace
// the binary and restart Jeehost. Mutations that must not race it check this.
func (s WebStatus) WorkerActive() bool {
	return s.Worker != nil && (s.Worker.Status == "starting" || s.Worker.Status == "running")
}
