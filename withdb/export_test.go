package withdb

// The unit tests live outside the package, because the test product they build imports it.
var (
	HBA         = hba
	OpenForm    = openForm
	Command     = command
	PipeWait    = pipeWait
	Inherited   = inherited
	RunnerNames = runnerNames
	// RunnerBound is the longest a run of the runner takes besides its command: its own two bounds, the setup's and
	// the removal's.
	RunnerBound = setupBound + removeBound
	RemoveBound = removeBound
)
