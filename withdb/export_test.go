package withdb

// The unit tests live outside the package, because the test product they build imports it.
var (
	HBA         = hba
	Inherited   = inherited
	RunnerNames = runnerNames
)

// RunBound is the longest a run of the runner may take besides its command. derived: the sum of its bounds on its
// longest path: the leftovers listing, the start, three port reads (four read-only Compose calls), provisioning, the
// realms' forms, then the removal.
const RunBound = 4*callBound + startBound + provisionBound + formsBound + removeBound
