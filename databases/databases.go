// Package databases starts a real database for one check, with Docker, then takes it away.
package databases

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const stopLimit = 30 * time.Second

// ErrDocker is in the error of a database that did not start or did not stop: it says nothing of the core.
var ErrDocker = errors.New("docker did not start or stop a database")

// Database is a server that runs in a container.
type Database struct {
	engine   engine
	folder   string
	password string
	port     string
}

// Pull downloads the images of the database, when this machine does not have them.
func (r Configuration) Pull(ctx context.Context) error {
	file, err := json.Marshal(r.composeFile(rand.Text()))
	if err != nil {
		return err
	}

	pull := exec.CommandContext(ctx, "docker", "compose", "--file", "-", "pull", "--quiet", "--policy", "missing")
	pull.Stdin = bytes.NewReader(file)

	if said, err := pull.CombinedOutput(); err != nil {
		return fmt.Errorf("docker did not download an image: %w: %s", err, said)
	}

	return nil
}

// Start gives the database once it answers.
func (r Configuration) Start(ctx context.Context) (*Database, error) {
	folder, err := os.MkdirTemp("", "conformance-database-")
	if err != nil {
		return nil, err
	}

	database := &Database{engine: r.engine, folder: folder, password: rand.Text()}

	file, err := json.Marshal(r.composeFile(database.password))
	if err != nil {
		return nil, err
	}

	// Docker reads YAML, and JSON is YAML.
	if err := os.WriteFile(filepath.Join(folder, "compose.yaml"), file, 0o600); err != nil {
		return nil, err
	}

	if err := database.start(ctx); err != nil {
		return nil, errors.Join(ErrDocker, err, database.Stop(ctx))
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

	d.port, err = publishedPort(listed)

	return err
}

// publishedPort gives the port of PgBouncer when there is one, or that of the database. Docker writes one JSON for
// each.
func publishedPort(listed string) (string, error) {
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

// NetworkAddress is an address of this machine on its network, which is not a name for the machine itself such as
// localhost.
func NetworkAddress() (string, error) {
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

// Address is what DATABASE_URL, REDIS_URL or MEMCACHED_URL holds, for the account that can do everything.
func (d *Database) Address() string {
	if d.engine.user == "" {
		return d.engine.scheme + "://" + d.HostAndPort("127.0.0.1")
	}

	return d.AddressForUser(d.engine.user, d.password)
}

// Password is the one of the account that can do everything.
func (d *Database) Password() string {
	return d.password
}

// AddressForUser is the address for another account.
func (d *Database) AddressForUser(user, password string) string {
	return d.engine.scheme + "://" + user + ":" + password + "@" + d.HostAndPort("127.0.0.1") + "/" + Name
}

// AddressOnHost is the address by another name of this machine.
func (d *Database) AddressOnHost(host string) string {
	return strings.Replace(d.Address(), d.HostAndPort("127.0.0.1"), d.HostAndPort(host), 1)
}

// HostAndPort is where the database answers, for a program that knows this machine by the name of host.
func (d *Database) HostAndPort(host string) string {
	return net.JoinHostPort(host, d.port)
}

// Run gives the SQL, the command of Redis, or that of the shell for S3, to the tool of the database itself, as the
// account that can do everything.
func (d *Database) Run(ctx context.Context, statement string) (string, error) {
	command := exec.CommandContext(ctx, "docker", "compose", "exec", "--no-TTY", service, "sh", "-c", "$CLIENT")
	command.Stdin = strings.NewReader(statement)

	return d.output(command)
}

// Empty deletes every table of PostgreSQL or MySQL, with what they hold.
func (d *Database) Empty(ctx context.Context) error {
	_, err := d.Run(ctx, d.engine.empty)

	return err
}

// CopyBuckets gives a copy of what S3 holds now: a folder for each bucket, and a file for each object.
func (d *Database) CopyBuckets(ctx context.Context) (fs.FS, error) {
	const copied = "buckets"

	folder := filepath.Join(d.folder, copied)
	if err := os.RemoveAll(folder); err != nil {
		return nil, err
	}

	_, err := d.output(exec.CommandContext(ctx, "docker", "compose", "cp", service+":/srv", copied))

	return os.DirFS(folder), err
}

// Stop takes the database away with its data, even when the time of the check is over.
func (d *Database) Stop(ctx context.Context) error {
	limited, cancel := context.WithTimeout(context.WithoutCancel(ctx), stopLimit)
	defer cancel()

	_, err := d.output(
		exec.CommandContext(limited, "docker", "compose", "--progress", "quiet", "down", "--volumes", "--timeout", "0"),
	)

	if err != nil {
		err = errors.Join(ErrDocker, err)
	}

	return errors.Join(err, os.RemoveAll(d.folder))
}

func (d *Database) output(command *exec.Cmd) (string, error) {
	command.Dir = d.folder

	output, err := command.Output()
	if failure, isExit := errors.AsType[*exec.ExitError](err); isExit {
		return "", fmt.Errorf("docker: %w: %s", failure, strings.TrimSpace(string(failure.Stderr)))
	}

	return strings.TrimSpace(string(output)), err
}
