// Package checks holds what every core must do, one function for each behavior.
package checks

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/databases"
	"github.com/orbelhq/conformance/program"
)

// Check is one behavior that the rules of Orbel 4.0 ask for.
type Check struct {
	// Says ends the sentence "The core …".
	Says string
	// Rules are the numbers of the rules that ask for it.
	Rules []string
	// Step is the step of the construction from which the core must do it.
	Step int
	// OfContainer is true when only a core with a container must do it: PHP and Kotlin.
	OfContainer bool
	// Run gives nil when the core does it.
	Run func(context.Context, Bench) error
}

// Bench is what a check works with.
type Bench struct {
	// Program starts another server, for a check that stops it or changes its settings.
	Program program.Program
	// Server already runs, and every check shares it.
	Server *program.Server
}

// API asks the shared server.
func (b Bench) API() api.Client {
	return api.Client{Address: b.Server.Address}
}

// All gives every check, in the order of the construction.
func All() []Check {
	return slices.Concat(
		logs(), logContents(), hiddenFields(), logOutputs(), tracing(),
		starts(), jsonBodies(), values(), inputs(), addresses(), answers(), limits(), times(), stops(),
		storage(), projectValues(), lists(), searches(), versions(), idempotency(), transactions(),
		databaseStarts(), accounts(), migrations(), backups(),
		isolation(), units(), connections(), pooler(), features(), slowQueries(), migrationLocks(), uniqueKeys(), assembly(),
		rateLimits(), proxies(), origins(), outgoingCalls(),
		accountStarts(), sessionTokens(), sessionsDuringPasswordChange(), sessionLists(), passwords(), signInLimits(), accountManagement(), securityEvents(),
	)
}

// onItsOwn gives a check its own server on a new SQLite file. Servers that share a database also share their limits.
func onItsOwn(settings program.Settings, run func(context.Context, *program.Server) error) func(context.Context, Bench) error {
	return func(ctx context.Context, bench Bench) error {
		return onServer(settings, run)(ctx, Bench{Program: program.Program{Directory: bench.Program.Directory}})
	}
}

// onServer gives a check its own server, then ends it.
func onServer(settings program.Settings, run func(context.Context, *program.Server) error) func(context.Context, Bench) error {
	return func(ctx context.Context, bench Bench) error {
		server, err := bench.Program.Serve(ctx, settings)
		if err != nil {
			return err
		}

		return errors.Join(run(ctx, server), server.Kill())
	}
}

// onDatabase gives a check a database of its own, then takes it away.
func onDatabase(recipe databases.Recipe, run func(context.Context, Bench, *databases.Database) error) func(context.Context, Bench) error {
	return func(ctx context.Context, bench Bench) error {
		database, err := recipe.Start(ctx)
		if err != nil {
			return err
		}

		return errors.Join(run(ctx, bench, database), database.Stop(ctx))
	}
}

// each runs a check on several cases, and names the ones that fail.
func each[T any](cases map[string]T, run func(T) error) error {
	var failures []error

	for name, one := range cases {
		if err := run(one); err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", name, err))
		}
	}

	return errors.Join(failures...)
}
