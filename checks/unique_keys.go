package checks

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/databases"
	"github.com/orbelhq/conformance/program"
)

// openParcels is the file of the witness that lets a sender have one open parcel. Its key is computed, so no database
// names a column for it.
const openParcels = "20990101_000000_limit_open_parcels.sql"

func uniqueKeys() []Check {
	return []Check{
		{Says: "answers with the name of a computed unique key on SQLite", Rules: []string{"T13"}, Step: 4, Run: onFile(namesAComputedKey)},
		{Says: "answers with the name of a computed unique key on PostgreSQL", Rules: []string{"T13"}, Step: 4, Run: onAddressOf(databases.PostgreSQL(postgreSQL), namesAComputedKey)},
		{Says: "answers with the name of a computed unique key on MySQL", Rules: []string{"T13"}, Step: 4, Run: onAddressOf(databases.MySQL(mySQL), namesAComputedKey)},
	}
}

func namesAComputedKey(ctx context.Context, own project) error {
	if err := os.Rename(filepath.Join(own.program.Directory, "later", openParcels), filepath.Join(own.migrations(), openParcels)); err != nil {
		return err
	}

	return onServer(own.settings, func(ctx context.Context, server *program.Server) error {
		client := api.Client{Address: server.Address}

		address, _, err := register(ctx, client)
		if err != nil {
			return err
		}

		second := client.Post(ctx, parcels, aParcel(field("label", "Books"))).RefusesWith(http.StatusConflict, "sender_already_waits")
		closed := client.Post(ctx, address+"/closings", "").Is(http.StatusOK)
		_, _, third := register(ctx, client)

		return errors.Join(second, closed, third)
	})(ctx, Bench{Program: own.program})
}
