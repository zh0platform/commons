package withdb

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

// owner is the start of this product's project names on this machine: the product's prefix and a tag of the host
// name and, on Linux, the process namespace, so a Docker daemon shared with another machine or container never makes
// process IDs this one cannot see look dead here.
func owner(p Product) string {
	return p.Project + ownerTag() + "-"
}

// ownerTag is the tag of this machine's runs: 8 hex digits of the host name and the process namespace.
func ownerTag() string {
	host, _ := os.Hostname()
	namespace, _ := os.Readlink("/proc/self/ns/pid") // empty where there is none, as on macOS
	tag := sha256.Sum256([]byte(host + "\x00" + namespace))
	return hex.EncodeToString(tag[:4])
}

// reportLeftovers names the projects and folders of this product's runs on this machine whose process is gone (a run
// killed before its cleanup), with the commands that remove them. It removes nothing: a name is no proof of ownership.
// A failed listing is not fatal: the run's own Compose calls meet a Docker that does not answer. It sees only the
// projects of the Docker daemon it reaches and the folders under this process's temporary folder;
// Docker objects made before a run's first container are not listed by Compose. In a container (container, its id) it
// finds the runs of the same container only, as their folders are its own.
func reportLeftovers(stop context.Context, p Product, environ []string, container string) {
	prefix := owner(p)
	projects, folders := map[string]bool{}, map[string]bool{}
	ctx, cancel := context.WithTimeout(stop, callBound)
	defer cancel()
	list := command(ctx, "docker", "compose", "ls", "--all", "--format", "json")
	list.Env = environ
	if listed, err := output(list); err == nil {
		var found []struct{ Name string }
		_ = json.Unmarshal(listed, &found)
		for _, project := range found {
			projects[project.Name] = isLeftover(prefix, project.Name)
		}
	}
	if entries, err := os.ReadDir(os.TempDir()); err == nil {
		for _, entry := range entries {
			folders[entry.Name()] = entry.IsDir() && isLeftover(prefix, entry.Name())
		}
	}
	names := map[string]bool{}
	maps.Copy(names, projects)
	maps.Copy(names, folders)
	for _, name := range slices.Sorted(maps.Keys(names)) {
		if projects[name] || folders[name] {
			_, _ = fmt.Fprintln(os.Stderr, leftover(name, filepath.Join(os.TempDir(), name), container, projects[name], folders[name]))
		}
	}
}

// leftover is the line naming one run's leftover, its project or only its folder, with every command that removes it:
// a folder's run is given its project's commands too, as a network may be all that is left of it, and they are
// harmless on a project that is gone.
func leftover(name, folder, container string, project, folderLeft bool) string {
	subject, commands := name, projectRemoval(name, container)
	if folderLeft {
		commands = removal(name, folder, container)
		if !project {
			subject = "the folder " + folder
		}
	}
	return "withdb: " + subject + " is left from a run that ended without its cleanup; remove it with: " + commands
}

// runSuffix is what follows a run's owner prefix: its process ID and 8 random characters (lowercased base32).
var runSuffix = regexp.MustCompile(`^([0-9]+)-[a-z2-7]{8}$`)

// isLeftover says whether a name is one of this machine's runs of the product whose process is gone. A name is no
// proof of who made it; the report only names what matches.
func isLeftover(prefix, name string) bool {
	rest, ours := strings.CutPrefix(name, prefix)
	found := runSuffix.FindStringSubmatch(rest)
	if !ours || found == nil {
		return false
	}
	pid, err := strconv.Atoi(found[1])
	return err == nil && !processRuns(pid)
}

// processRuns says whether a process ID is in use on this machine. A process of another user answers EPERM and runs.
func processRuns(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}
