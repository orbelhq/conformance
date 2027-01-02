package checks

import (
	"context"
	"crypto/rand"
	"time"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
)

const (
	// These are the two limits of an answer that leaves: without any byte sent, and in all.
	longestSilence = 30 * time.Second
	longestSending = 5 * time.Minute

	callerLeft   = "client_disconnected"
	callerIsSlow = "send_timeout"
	serverStops  = "server_shutdown"

	largestFile = 50 * megabyte
)

// download is a file of 50 MB on its way to a caller: no system keeps all of it in the memory of a connection.
type download struct {
	*api.OpenAnswer

	file   sentFile
	server *program.Server
}

func slowCallers() []Check {
	return []Check{
		{Says: "sends a whole file to a caller that pauses, for more than 30 seconds in all",
			Rules: []string{"P5", "O3"}, Step: 10, Run: onDownload(sendsTheWholeFile)},
		{Says: "cuts a caller that reads nothing for 30 seconds, and writes that it was too slow",
			Rules: []string{"P5", "O3", "O4"}, Step: 10, Run: onDownload(cutsWhoReadsNothing)},
		{Says: "cuts a caller that reads nothing for 30 seconds, even when it sends empty lines",
			Rules: []string{"P5", "O3", "O4"}, Step: 10, Run: onDownload(cutsWhoSendsEmptyLines)},
		{Says: "cuts a caller that still reads after 5 minutes, and writes that it was too slow",
			Rules: []string{"P5", "O3", "O4"}, Step: 10, Limit: 7 * time.Minute, Run: onDownload(cutsWhoReadsTooSlowly)},
		{Says: "writes that a caller left before the end of its answer, as no failure",
			Rules: []string{"O3", "O4"}, Step: 10, Run: onDownload(writesThatTheCallerLeft)},
		{Says: "ends an answer that is on its way before it stops",
			Rules: []string{"P11", "O3"}, Step: 10, Run: onLocalDownload(endsTheAnswerBeforeItStops)},
		{Says: "cuts an answer 25 seconds after the order to stop, and writes that it was stopping",
			Rules: []string{"P11", "O3", "O4"}, Step: 10, InterruptsWrite: true,
			Run: onLocalDownload(cutsTheAnswerWhenItStops)},
		{Says: "cuts an answer at most 55 seconds after the order to stop, and writes that it was stopping",
			Rules: []string{"P11", "O3", "O4"}, Step: 10, Run: onLocalDownload(cutsTheAnswerAfterABlockedWrite)},
	}
}

// newLargestFile is random: two parts of it are never the same.
func newLargestFile() sentFile {
	start := newZip().content
	rest := make([]byte, largestFile-len(start))

	// This function never gives an error.
	rand.Read(rest)

	return sentFile{name: "archive.zip", mediaType: zipType, content: start + string(rest)}
}

func onDownload(run func(context.Context, download) error) func(context.Context, Witness) error {
	return onWitnessIn("files/largest-limits", onSQLiteProject(onDisk(withDownload(run))))
}

// onLocalDownload gives a server on the machine of a developer: it stops without the 5 seconds of notice.
func onLocalDownload(run func(context.Context, download) error) func(context.Context, Witness) error {
	return onWitnessIn("files/largest-limits", onSQLiteProject(func(ctx context.Context, own project) error {
		own.settings["ENVIRONMENT"] = "local"

		return onDisk(withDownload(run))(ctx, own)
	}))
}

func withDownload(run func(context.Context, download) error) func(context.Context, documentProject) error {
	return withDocumentServer(withDocumentOwner(
		func(ctx context.Context, server documentServer, owner documentOwner) error {
			file := newLargestFile()

			document, err := owner.createDocumentWith(ctx, archives, file)
			if err != nil {
				return err
			}

			return server.client.GetSlowly(ctx, document+"/file", owner.authorization(), func(answer *api.OpenAnswer) error {
				return run(ctx, download{answer, file, server.process})
			})
		},
	))
}
