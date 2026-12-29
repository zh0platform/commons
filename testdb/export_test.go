package testdb

// RunOnServer lets the database tests, which live outside the package, run a program the way the restore does.
var RunOnServer = runOnServer

// StallHeld lets the database tests wait until a stalled relay has held back the server's whole answer.
func (f *Forwarder) StallHeld() <-chan struct{} { return f.stallHeld }

// ForgetMigratedTemplates makes this program forget the templates it made, as another test program of the run would.
func ForgetMigratedTemplates() {
	migratedTemplates.lock.Lock()
	defer migratedTemplates.lock.Unlock()
	migratedTemplates.names = nil
}
