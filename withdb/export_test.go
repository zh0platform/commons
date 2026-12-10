package withdb

import "context"

// The unit tests live outside the package, because the test product they build imports it.
var (
	HBA             = hba
	Inherited       = inherited
	RunnerNames     = runnerNames
	PipeWait        = pipeWait
	OpenForm        = openForm
	ContainerID     = containerID
	CheckRun        = checkRun
	ReadArming      = readArming
	Owner           = owner
	Leftover        = leftover
	OwnContainer    = ownContainer
	RemovalCommands = removalCommands
)

// Compose is a Compose call of a bare run, from root, in the test's own environment.
func Compose(ctx context.Context, root string, args ...string) ([]byte, error) {
	s := &stack{product: Product{Root: root}, name: "withdb-unit"}
	return s.compose(ctx, args...)
}
