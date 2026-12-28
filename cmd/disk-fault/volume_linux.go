package main

const (
	images = "/var/lib/disk-fault"
	label  = "disk-fault"
	filler = ".disk-fault-filler"
	spare  = 1 << 30
)

type place struct{ image string }

func (place) letGo() error { return nil }

func run(string, string, int64) (string, error) { return "nothing", nil }
