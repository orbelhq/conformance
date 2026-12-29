// Package databases starts a real database for one check, with Docker, then takes it away.
package databases

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const stopLimit = 30 * time.Second

// Database is a server that runs in a container.
type Database struct {
	kind     kind
	folder   string
	password string
	port     string
}

// Start gives the database once it answers.
func (r Recipe) Start(ctx context.Context) (*Database, error) {
	folder, err := os.MkdirTemp("", "conformance-database-")
	if err != nil {
		return nil, err
	}

	database := &Database{kind: r.kind, folder: folder, password: rand.Text()}

	file, err := json.Marshal(r.composition(database.password))
	if err != nil {
		return nil, err
	}

	// Docker reads YAML, and JSON is YAML.
	if err := os.WriteFile(filepath.Join(folder, "compose.yaml"), file, 0o600); err != nil {
		return nil, err
	}

	if err := database.start(ctx); err != nil {
		return nil, errors.Join(err, database.Stop(ctx))
	}

	return database, nil
}

func (d *Database) start(ctx context.Context) error {
	up := exec.CommandContext(ctx, "docker", "compose", "--progress", "quiet", "up", "--detach", "--wait", "--quiet-pull")
	if _, err := d.output(up); err != nil {
		return err
	}

	listed, err := d.output(exec.CommandContext(ctx, "docker", "compose", "ps", "--format", "json"))
	if err != nil {
		return err
	}

	d.port, err = entrance(listed)

	return err
}

// entrance gives the port of PgBouncer when there is one, or that of the database. Docker writes one JSON for each.
func entrance(listed string) (string, error) {
	found := ""

	for line := range strings.Lines(listed) {
		var container struct {
			Service    string
			Publishers []struct{ PublishedPort int }
		}
		if err := json.Unmarshal([]byte(line), &container); err != nil {
			return "", err
		}

		if len(container.Publishers) > 0 && (found == "" || container.Service == pooler) {
			found = strconv.Itoa(container.Publishers[0].PublishedPort)
		}
	}

	if found == "" {
		return "", errors.New("docker published no port of the database")
	}

	return found, nil
}

// Host is an address of this machine on its network, which is not a name for the machine itself such as localhost.
func Host() (string, error) {
	addresses, err := net.InterfaceAddrs()
	if err != nil {
		return "", err
	}

	for _, address := range addresses {
		network, isNetwork := address.(*net.IPNet)
		if isNetwork && network.IP.IsGlobalUnicast() && network.IP.To4() != nil {
			return network.IP.String(), nil
		}
	}

	return "", errors.New("this machine has no address on a network")
}

// Address is what DATABASE_URL holds, for the account that can do everything.
func (d *Database) Address() string {
	return d.AddressOf(d.kind.user, d.password)
}

// AddressOf is the address for another account.
func (d *Database) AddressOf(user, password string) string {
	return d.kind.scheme + "://" + user + ":" + password + "@" + d.Place("127.0.0.1") + "/" + name
}

// AddressAt is the address by another name of this machine.
func (d *Database) AddressAt(host string) string {
	return strings.Replace(d.Address(), d.Place("127.0.0.1"), d.Place(host), 1)
}

// Place is a host and the port of the database.
func (d *Database) Place(host string) string {
	return net.JoinHostPort(host, d.port)
}

// Run gives the SQL to the tool of the database itself, as the account that can do everything.
func (d *Database) Run(ctx context.Context, sql string) (string, error) {
	command := exec.CommandContext(ctx, "docker", "compose", "exec", "--no-TTY", service, "sh", "-c", "$CLIENT")
	command.Stdin = strings.NewReader(sql)

	return d.output(command)
}

// Stop takes the database away with its data, even when the time of the check is over.
func (d *Database) Stop(ctx context.Context) error {
	limited, cancel := context.WithTimeout(context.WithoutCancel(ctx), stopLimit)
	defer cancel()

	_, err := d.output(exec.CommandContext(limited, "docker", "compose", "--progress", "quiet", "down", "--volumes", "--timeout", "0"))

	return errors.Join(err, os.RemoveAll(d.folder))
}

func (d *Database) output(command *exec.Cmd) (string, error) {
	command.Dir = d.folder

	output, err := command.Output()
	if failure, isExit := errors.AsType[*exec.ExitError](err); isExit {
		return "", fmt.Errorf("docker: %s", strings.TrimSpace(string(failure.Stderr)))
	}

	return strings.TrimSpace(string(output)), err
}
