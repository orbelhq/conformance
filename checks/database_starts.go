package checks

import (
	"context"

	"github.com/orbelhq/conformance/databases"
	"github.com/orbelhq/conformance/program"
)

const (
	postgreSQL = "postgres:18"
	mySQL      = "mysql:8.4"
	oldMySQL   = "mysql:8.0"
	mariaDB    = "mariadb:11.8"
)

// Databases gives every database that a check starts.
func Databases() []databases.Configuration {
	return []databases.Configuration{
		databases.PostgreSQL(postgreSQL).BehindPgBouncer(), databases.MySQL(mySQL), databases.MySQL(oldMySQL),
		databases.MariaDB(mariaDB), databases.Redis(), databases.Memcached(), databases.S3(),
	}
}

func databaseStarts() []Check {
	return []Check{
		{Says: "refuses a PostgreSQL that can lose a stored write",
			Rules: []string{"D8"}, Step: 4, Run: refusesDatabase(databases.PostgreSQL(postgreSQL, "-c", "fsync=off"), "fsync")},
		{Says: "refuses a MySQL that can lose a stored write",
			Rules: []string{"D8"}, Step: 4,
			Run: refusesDatabase(
				databases.MySQL(mySQL, "--innodb-flush-log-at-trx-commit=2"),
				"innodb_flush_log_at_trx_commit",
			)},
		{Says: "refuses MariaDB, which is not MySQL",
			Rules: []string{"D11"}, Step: 4, Run: refusesDatabase(databases.MariaDB(mariaDB), "MariaDB")},
		{Says: "refuses a MySQL that is too old, and says from which version it works",
			Rules: []string{"D11"}, Step: 4, Run: refusesDatabase(databases.MySQL(oldMySQL), "8.4")},
		{Says: "refuses a PostgreSQL that does not encrypt, unless ALLOWED_PRIVATE_HOSTS names it",
			Rules: []string{"D12"}, Step: 4, Run: onDatabase(databases.PostgreSQL(postgreSQL), wantsEncryption)},
		{Says: "refuses a MySQL whose certificate nobody signed, unless ALLOWED_PRIVATE_HOSTS names it",
			Rules: []string{"D12"}, Step: 4, Run: onDatabase(databases.MySQL(mySQL), wantsEncryption)},
	}
}

// refusesDatabase checks that the refusal says this word.
func refusesDatabase(configuration databases.Configuration, says string) func(context.Context, Witness) error {
	return onDatabase(configuration, func(ctx context.Context, witness Witness, database *databases.Database) error {
		return startRefusal{program.Settings{"DATABASE_URL": database.Address()}, []string{says}}.check(ctx, witness)
	})
}

// wantsEncryption reaches the database by the address of this machine on its network, as if it was another machine.
func wantsEncryption(ctx context.Context, witness Witness, database *databases.Database) error {
	host, err := databases.NetworkAddress()
	if err != nil {
		return err
	}

	far := program.Settings{"DATABASE_URL": database.AddressOnHost(host)}
	if err := (startRefusal{far, nil}).check(ctx, witness); err != nil {
		return err
	}

	far["ALLOWED_PRIVATE_HOSTS"] = database.HostAndPort(host)

	return onServer(far, storesAParcel)(ctx, witness)
}
