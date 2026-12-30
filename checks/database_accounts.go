package checks

import (
	"context"
	"errors"
	"net/http"
	"slices"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/databases"
	"github.com/orbelhq/conformance/program"
)

// The account of the API reads and writes rows. It creates and changes no table.
const (
	accountName     = "api"
	accountPassword = "of-the-account"

	postgreSQLAccount = `CREATE ROLE api LOGIN PASSWORD 'of-the-account';
ALTER DEFAULT PRIVILEGES GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO api;
ALTER DEFAULT PRIVILEGES GRANT USAGE ON SEQUENCES TO api;`

	mySQLAccount = `CREATE USER 'api'@'%' IDENTIFIED BY 'of-the-account';
GRANT SELECT, INSERT, UPDATE, DELETE ON ` + databases.Name + `.* TO 'api'@'%';`
)

func databaseAccounts() []Check {
	return []Check{
		{Says: "works on PostgreSQL with an account that cannot change a table",
			Rules: []string{"D16", "D7"}, Step: 4,
			Run: onDatabase(databases.PostgreSQL(postgreSQL), worksWithFewRights(postgreSQLAccount))},
		{Says: "works on MySQL with an account that cannot change a table",
			Rules: []string{"D16", "D7"}, Step: 4, Run: onDatabase(databases.MySQL(mySQL), worksWithFewRights(mySQLAccount))},
	}
}

func worksWithFewRights(account string) func(context.Context, Witness, *databases.Database) error {
	return func(ctx context.Context, witness Witness, database *databases.Database) error {
		if _, err := database.Run(ctx, account); err != nil {
			return err
		}

		// The owner of the tables migrates, then the API starts with its own account.
		owner := program.Settings{"DATABASE_URL": database.Address()}
		if err := onServer(owner, warnsOfTooManyRights)(ctx, witness); err != nil {
			return err
		}

		few := program.Settings{"DATABASE_URL": database.AddressForUser(accountName, accountPassword)}

		return onServerWithoutMigrating(few, startsWithoutAWarning)(ctx, witness)
	}
}

func startsWithoutAWarning(ctx context.Context, server *program.Server) error {
	if err := storesAParcel(ctx, server); err != nil {
		return err
	}

	warned, err := hasRightsWarning(server)
	if err == nil && warned {
		err = errors.New("database.too_many_rights is in the logs of an account that cannot delete a table")
	}

	return err
}

func warnsOfTooManyRights(ctx context.Context, server *program.Server) error {
	if err := storesAParcel(ctx, server); err != nil {
		return err
	}

	warned, err := hasRightsWarning(server)
	if err == nil && !warned {
		err = errors.New("no database.too_many_rights in the logs of an account that can delete a table")
	}

	return err
}

func hasRightsWarning(server *program.Server) (bool, error) {
	lines, err := server.Output.Lines()

	return slices.ContainsFunc(
		lines,
		func(line program.Line) bool { return line["event.name"] == "database.too_many_rights" },
	), err
}

// storesAParcel registers a parcel, and reads it again.
func storesAParcel(ctx context.Context, server *program.Server) error {
	client := api.Client{Address: server.Address}

	address, _, err := register(ctx, client)
	if err != nil {
		return err
	}

	return client.Get(ctx, address).Is(http.StatusOK)
}
