package checks

import (
	"context"
	"errors"
	"net/http"

	"github.com/orbelhq/conformance/api"
)

func largestLimits() []Check {
	refuses := func(name, address string) func(context.Context, Witness) error {
		return refusesFaultyWitness(name, startRefusal{says: []string{address}})
	}

	return []Check{
		{Says: "starts with routes of 1,000 items, 50 MB and 5 minutes, and accepts these items and these MB",
			Rules: []string{"P22"}, Step: 4,
			Run: onWitnessIn("largest-limits", onSQLiteProject(onProjectServer(acceptsLargestLimits)))},
		{Says: "refuses to start with a page of more than 1,000 items",
			Rules: []string{"P22"}, Step: 4, Run: refuses("page-size", parcels)},
		{Says: "refuses to start with a body of more than 50 MB",
			Rules: []string{"P22"}, Step: 3, Run: refuses("body-size", noteCounts)},
		{Says: "refuses to start with a route that has more than 5 minutes",
			Rules: []string{"P22"}, Step: 3, Run: refuses("route-timeout", longPauses)},
		{Says: "accepts a file of 50 MB, and refuses a bigger one, when its field says so",
			Rules: []string{"P22", "B7"}, Step: 10, Run: onWitnessIn("files/largest-limits",
				onSQLiteProject(onDisk(withDocumentServer(withDocumentOwner(limitsAFile(archives, newZip(), 50*megabyte))))))},
		{Says: "refuses to start with a file of more than 50 MB",
			Rules: []string{"P22"}, Step: 10, Run: onFileWitness(refuses("file-size", "50"))},
	}
}

func acceptsLargestLimits(ctx context.Context, client api.Client) error {
	const note = `{"title":"long"}`

	return errors.Join(
		client.Get(ctx, parcels+"?sender=ann&limit=1000").Is(http.StatusOK),
		client.Get(ctx, parcels+"?sender=ann&limit=1001").Blames("limit: out_of_range"),
		client.Post(ctx, noteCounts, padded(note, 50*megabyte)).Is(http.StatusOK),
		isTooLarge(client.Post(ctx, noteCounts, padded(note, 50*megabyte+1))),
		client.Get(ctx, longPauses+"0").Is(http.StatusOK),
	)
}
