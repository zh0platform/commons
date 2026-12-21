package withdb

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"strings"
)

// Service is where this process reaches a service of the run's Compose project at its container port, as host:port:
// by name on the run's network when its runner is in a container (Address; nothing is checked, a wrong name shows in the
// dial that follows), otherwise the address `docker compose port` answers. It serves the command of a run whose product
// gives Compose files (Product.Files): only that one is handed the project.
func Service(ctx context.Context, service, port string) (string, error) {
	if os.Getenv("COMPOSE_PROJECT_NAME") == "" {
		return "", errors.New("withdb.Service: no COMPOSE_PROJECT_NAME: not the command of a run whose product gives Compose files")
	}
	if named := Address(service, port, ""); named != "" {
		return named, nil
	}
	ctx, cancel := context.WithTimeout(ctx, callBound)
	defer cancel()
	out, err := new(stack).docker(ctx, "compose", "port", service, port) // in this process's own folder and environment
	if err != nil {
		var said []byte
		if exit, ok := errors.AsType[*exec.ExitError](err); ok {
			said = bytes.TrimSpace(exit.Stderr)
		}
		return "", fmt.Errorf("docker compose port %s %s: %w: %s", service, port, err, said)
	}
	address := strings.TrimSpace(string(out))
	if _, err := netip.ParseAddrPort(address); err != nil {
		return "", fmt.Errorf("docker compose port %s %s answered %q, not one host:port", service, port, address)
	}
	return address, nil
}
