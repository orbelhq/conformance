package checks

import (
	"context"

	"github.com/orbelhq/conformance/databases"
	"github.com/orbelhq/conformance/program"
)

const (
	postgreSQL = "postgres:18"
	mySQL      = "mysql:8.4"
)

func databaseStarts() []Check {
	return []Check{
		{Says: "refuses a PostgreSQL that can lose a stored write", Rules: []string{"D8"}, Step: 4, Run: refusesDatabase(databases.PostgreSQL(postgreSQL, "-c", "fsync=off"), "fsync")},
		{Says: "refuses a MySQL that can lose a stored write", Rules: []string{"D8"}, Step: 4, Run: refusesDatabase(databases.MySQL(mySQL, "--innodb-flush-log-at-trx-commit=2"), "innodb_flush_log_at_trx_commit")},
		{Says: "refuses MariaDB, which is not MySQL", Rules: []string{"D11"}, Step: 4, Run: refusesDatabase(databases.MariaDB("mariadb:11.8"), "MariaDB")},
		{Says: "refuses a MySQL that is too old, and says from which version it works", Rules: []string{"D11"}, Step: 4, Run: refusesDatabase(databases.MySQL("mysql:8.0"), "8.4")},
		{Says: "refuses a PostgreSQL that does not encrypt, unless PRIVATE_SERVICES names it", Rules: []string{"D12"}, Step: 4, Run: onDatabase(databases.PostgreSQL(postgreSQL), wantsEncryption)},
		{Says: "refuses a MySQL whose certificate nobody signed, unless PRIVATE_SERVICES names it", Rules: []string{"D12"}, Step: 4, Run: onDatabase(databases.MySQL(mySQL), wantsEncryption)},
	}
}

// refusesDatabase checks that the refusal says this word.
func refusesDatabase(recipe databases.Recipe, says string) func(context.Context, Bench) error {
	return onDatabase(recipe, func(ctx context.Context, bench Bench, database *databases.Database) error {
		return refusal{program.Settings{"DATABASE_URL": database.Address()}, []string{says}}.check(ctx, bench)
	})
}

// wantsEncryption reaches the database by the address of this machine on its network, as if it was another machine.
func wantsEncryption(ctx context.Context, bench Bench, database *databases.Database) error {
	host, err := databases.Host()
	if err != nil {
		return err
	}

	far := program.Settings{"DATABASE_URL": database.AddressAt(host)}
	if err := (refusal{far, nil}).check(ctx, bench); err != nil {
		return err
	}

	far["PRIVATE_SERVICES"] = database.Place(host)

	return onServer(far, storesAParcel)(ctx, bench)
}
