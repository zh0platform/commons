// Package golive reads and writes the go-live record, the one file a product or a server's qualification run leaves
// (README.md has the format).
package golive

// Record is one qualification run. A part that is absent is nil; Covers names those that are there.
type Record struct {
	Version  int64      `json:"version"`
	Subject  Subject    `json:"subject"`
	Commit   string     `json:"commit"`
	Server   Server     `json:"server"`
	Level    *Level     `json:"level,omitzero"`
	Covers   []string   `json:"covers"`
	Measured *Measured  `json:"measured,omitzero"`
	Bundle   *Bundle    `json:"bundle,omitzero"`
	Load     []Load     `json:"load,omitzero"`
	Cold     []Cold     `json:"cold,omitzero"`
	Start    *Timing    `json:"start,omitzero"`
	Stop     *Timing    `json:"stop,omitzero"`
	Restore  *Restore   `json:"restore,omitzero"`
	Deploy   *Timing    `json:"deploy,omitzero"`
	Rollback *Timing    `json:"rollback,omitzero"`
	Disk     *Disk      `json:"disk,omitzero"`
	Jobs     []string   `json:"jobs,omitzero"`
	Faults   []FaultSet `json:"faults,omitzero"`
}

// Subject is what was qualified: a product or a server.
type Subject struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
}

// Server is the machine the run was on.
type Server struct {
	Name string `json:"name"`
	Size string `json:"size"`
	Type string `json:"type"`
	Plan string `json:"plan"`
}

// Level is the data a product was seeded to.
type Level struct {
	Tenants   int64  `json:"tenants"`
	Reference string `json:"reference"`
}

// Measured says for each covered one of the two parts how it was measured: rig or edge.
type Measured struct {
	Load string `json:"load,omitzero"`
	Cold string `json:"cold,omitzero"`
}

// Bundle cites the capacity bundle the rig's figures come from.
type Bundle struct {
	SHA256          string `json:"sha256"`
	ForeignCPUBasis string `json:"foreign_cpu_basis"`
}

// Load is one scenario at the rate its figures were measured at.
type Load struct {
	Scenario     string  `json:"scenario"`
	Rate         int64   `json:"rate"`
	Offered      int64   `json:"offered"`
	Seconds      int64   `json:"seconds"`
	Lost         int64   `json:"lost"`
	FailSharePPM int64   `json:"fail_share_ppm"`
	Bars         []Bar   `json:"bars"`
	Breaks       *Breaks `json:"breaks,omitzero"`
}

// Breaks is a searched scenario's lowest failing rate and what failed first.
type Breaks struct {
	Rate  int64  `json:"rate"`
	Cause string `json:"cause"`
}

// Bar is one latency bar with its p99 limit; its figures are nil together when no value was measured.
type Bar struct {
	Name    string `json:"name"`
	LimitUS int64  `json:"limit_us"`
	P50US   *int64 `json:"p50_us,omitzero"`
	P95US   *int64 `json:"p95_us,omitzero"`
	P99US   *int64 `json:"p99_us,omitzero"`
}

// Cold is the first minute of load after a restart.
type Cold struct {
	Scenario   string    `json:"scenario"`
	Rate       int64     `json:"rate"`
	Restarted  []string  `json:"restarted"`
	Offered    int64     `json:"offered"`
	Completed  int64     `json:"completed"`
	Refused    int64     `json:"refused"`
	Failed     int64     `json:"failed"`
	Unfinished int64     `json:"unfinished"`
	Bars       []ColdBar `json:"bars"`
}

// ColdBar is a latency bar without a limit: none is applied to a cold minute.
type ColdBar struct {
	Name  string `json:"name"`
	P50US *int64 `json:"p50_us,omitzero"`
	P95US *int64 `json:"p95_us,omitzero"`
	P99US *int64 `json:"p99_us,omitzero"`
}

// Timing is every run of one action and the bound a setting takes from them.
type Timing struct {
	RunsMS  []int64 `json:"runs_ms"`
	UnitMS  int64   `json:"unit_ms"`
	BoundMS int64   `json:"bound_ms"`
}

// Restore is a Timing that also says whether the restored data was complete.
type Restore struct {
	RunsMS   []int64 `json:"runs_ms"`
	UnitMS   int64   `json:"unit_ms"`
	BoundMS  int64   `json:"bound_ms"`
	Complete bool    `json:"complete"`
}

// Disk is the data volume's growth; DaysUntilFull is nil without growth.
type Disk struct {
	FreeBytes         int64     `json:"free_bytes"`
	GrowthBytesPerDay int64     `json:"growth_bytes_per_day"`
	DaysUntilFull     *int64    `json:"days_until_full,omitzero"`
	Alert             DiskAlert `json:"alert"`
}

// DiskAlert fires at FreeBytes of free space.
type DiskAlert struct {
	Name      string `json:"name"`
	FreeBytes int64  `json:"free_bytes"`
}

// FaultSet is one dependency's tests: Down, Slow and Restart, or Full and ReadOnly.
type FaultSet struct {
	Dependency string `json:"dependency"`
	Down       *Fault `json:"down,omitzero"`
	Slow       *Fault `json:"slow,omitzero"`
	Restart    *Fault `json:"restart,omitzero"`
	Full       *Fault `json:"full,omitzero"`
	ReadOnly   *Fault `json:"read-only,omitzero"`
}

// Fault is one test: the alert that should fire, whether it did, and the shorter case that should stay quiet.
type Fault struct {
	Alert        string `json:"alert"`
	Fired        bool   `json:"fired"`
	NoneExpected string `json:"none_expected,omitzero"`
}
