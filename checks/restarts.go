package checks

import (
	"context"

	"github.com/orbelhq/conformance/databases"
)

// startOf is one start of a witness, with what a check does on its project.
type startOf struct {
	witness string
	run     func(context.Context, project) error
}

// onSameDatabase starts these witnesses one after the other, as a project that changed between two versions.
func onSameDatabase(starts ...startOf) func(context.Context, Witness) error {
	return onDatabase(
		databases.PostgreSQL(postgreSQL),
		func(ctx context.Context, witness Witness, database *databases.Database) error {
			for _, start := range starts {
				if err := start.on(database)(ctx, witness); err != nil {
					return err
				}
			}

			return nil
		})
}

func (s startOf) on(database *databases.Database) func(context.Context, Witness) error {
	return onWitnessIn(s.witness, func(ctx context.Context, witness Witness) error {
		return onProjectCopy(ctx, witness, func(ctx context.Context, own project) error {
			own.settings["DATABASE_URL"] = database.Address()

			return s.run(ctx, own)
		})
	})
}
