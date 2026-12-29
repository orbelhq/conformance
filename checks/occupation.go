package checks

import (
	"context"
	"errors"
	"time"

	"github.com/orbelhq/conformance/databases"
)

// occupation is another program that keeps the parcels for some seconds.
type occupation struct {
	keeps string
	// isSeen answers 1 once the program has the parcels, and sleeps.
	isSeen string
}

const (
	postgreSQLSleeps = "SELECT count(*) FROM pg_stat_activity WHERE wait_event = 'PgSleep';"
	mySQLSleeps      = "SELECT count(*) FROM information_schema.processlist WHERE state = 'User sleep';"
)

// during runs the work once the other program has the parcels, however slow this machine is.
func (o occupation) during(ctx context.Context, database *databases.Database, work func() error) error {
	over := make(chan error, 1)

	go func() {
		_, err := database.Run(ctx, o.keeps)
		over <- err
	}()

	for {
		select {
		case err := <-over:
			return errors.Join(errors.New("the other program ended before anybody saw it"), err)
		case <-time.After(time.Second / 10):
		}

		seen, err := database.Run(ctx, o.isSeen)
		if err != nil {
			return errors.Join(err, <-over)
		}

		if seen == "1" {
			return errors.Join(work(), <-over)
		}
	}
}
