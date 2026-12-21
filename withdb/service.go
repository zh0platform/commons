package withdb

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strconv"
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
	if os.Getenv(networkVariable) != "" {
		return Address(service, port, ""), nil
	}
	ctx, cancel := context.WithTimeout(ctx, callBound)
	defer cancel()
	out, err := output(command(ctx, "docker", "compose", "port", service, port))
	if err != nil {
		if ctx.Err() != nil {
			err = fmt.Errorf("%w (%w)", err, ctx.Err())
		}
		var said []byte
		if exit, ok := errors.AsType[*exec.ExitError](err); ok {
			said = bytes.TrimSpace(exit.Stderr)
		}
		return "", fmt.Errorf("docker compose port %s %s: %w: %s", service, port, err, said)
	}
	address := strings.TrimSpace(string(out))
	host, published, err := net.SplitHostPort(address)
	if err == nil {
		_, err = strconv.ParseUint(published, 10, 16)
	}
	if err != nil || host == "" {
		return "", fmt.Errorf("docker compose port %s %s answered %q, not one host:port", service, port, address)
	}
	return address, nil
}
