package lib_test

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// An entry no cold minute can be measured by is refused before the runner touches a stack or writes a record.
func TestRunRefusesAColdEntry(t *testing.T) {
	for _, c := range []struct{ name, scenarios, want string }{
		{"two rates", "a.js:50:100:cold", "a.js:50:100:cold: a cold entry has one rate"},
		{"a judged entry of the same name", "a.js:50:50:cold b/a.js:800:800", "a.js:50:50:cold: another entry has this cold scenario's name"},
	} {
		t.Run(c.name, func(t *testing.T) {
			cmd := exec.CommandContext(t.Context(), "sh", "run.sh")
			cmd.Env = append(os.Environ(), "CAPACITY_SCENARIOS="+c.scenarios, "CAPACITY_OUT="+t.TempDir(), "CAPACITY_FAIL_SHARE=0.001")
			for _, name := range strings.Fields("MACHINE TARGET SERVICES P99_MS FOREIGN_CPU_MAX FOREIGN_CPU_BASIS CODES SETTINGS") {
				cmd.Env = append(cmd.Env, "CAPACITY_"+name+"=1")
			}
			out, _ := cmd.CombinedOutput()
			if cmd.ProcessState.ExitCode() != 2 || strings.TrimSpace(string(out)) != "capacity: "+c.want {
				t.Errorf("exit %d: %s\nwant 2: capacity: %s", cmd.ProcessState.ExitCode(), out, c.want)
			}
		})
	}
}
