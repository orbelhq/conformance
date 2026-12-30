package checks

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"strings"
	"time"

	"github.com/orbelhq/conformance/databases"
	"github.com/orbelhq/conformance/program"
)

func filesOnS3() []Check {
	withServer := func(
		run func(context.Context, documentServer, documentOwner) error,
	) func(context.Context, Witness) error {
		return onS3(func(ctx context.Context, own documentProject, _ s3Bucket) error {
			return withDocumentServer(withDocumentOwner(run))(ctx, own)
		})
	}

	return []Check{
		{Says: "keeps the files in a bucket of S3 that is closed to strangers, and none on the disk",
			Rules: []string{"B47", "B9"}, Step: 10, Run: onS3(storesFilesInABucket)},
		{Says: "erases from S3 the file of an action that refuses or fails",
			Rules: []string{"B47", "B6"}, Step: 10, Run: withServer(erasesTheFileOfARefusedAction)},
		{Says: "erases from S3 a file that another one replaces",
			Rules: []string{"B47", "B6"}, Step: 10, Run: withServer(erasesAReplacedFile)},
		{Says: "erases from S3 a removed file once the action succeeds",
			Rules: []string{"B47", "B10"}, Step: 10, Run: withServer(erasesARemovedFile)},
		{Says: "stores on S3 a file that the project makes, unless the action refuses or fails",
			Rules: []string{"B47", "B41"}, Step: 10, Run: withServer(storesAReport)},
		{Says: "erases from S3 after 24 hours a file that arrived when the server was killed",
			Rules: []string{"B47", "B6"}, Step: 10,
			Run: onS3(func(ctx context.Context, own documentProject, _ s3Bucket) error {
				return erasesALostFile(newPDF(), uploadToSlowAction)(ctx, own)
			})},
		{Says: "erases from S3 a file that an action removed while S3 was cut",
			Rules: []string{"B47", "B10"}, Step: 10, Run: onS3(erasesAFileRemovedWithoutS3)},
	}
}

func fileStoreSettings() []Check {
	return []Check{
		{Says: "refuses to start with a wrong store of files, or with S3 and one of its settings missing",
			Rules: []string{"B47", "K19", "P3"}, Step: 10, Run: onFileWitness(refusesWrongStoresIn("FILE_STORE"))},
		{Says: "keeps the files on the disk when the settings of S3 are there and nothing asks for S3",
			Rules: []string{"B47", "K19"}, Step: 10, Run: onFileWitness(leavesUnusedS3Alone)},
	}
}

func storesFilesInABucket(ctx context.Context, own documentProject, bucket s3Bucket) error {
	return withDocumentServer(withDocumentOwner(
		func(ctx context.Context, server documentServer, owner documentOwner) error {
			name := randomText()
			small, large := newPDF().named(name+punctuatedName), newZip().paddedTo(defaultFileLimit)
			document, smallErr := owner.createDocument(ctx, small)
			archive, largeErr := owner.createDocumentWith(ctx, archives, large)
			disk := diskStorage(server.program.Directory)

			return errors.Join(
				smallErr,
				largeErr,
				server.stores(ctx, small),
				server.stores(ctx, large),
				bucket.hidesTheOnlyBucket(ctx, small, name),
				isDownload(owner.download(ctx, document), small),
				owner.receives(ctx, archive, large),
				disk.holdsNothingOf(ctx, small),
				disk.holdsNothingOf(ctx, large),
			)
		},
	))(ctx, own)
}

// erasesAFileRemovedWithoutS3 cuts S3 for a moment while the worker runs. The API does not need S3 to remove a file.
func erasesAFileRemovedWithoutS3(ctx context.Context, own documentProject, bucket s3Bucket) error {
	return withDocumentServer(withDocumentOwner(
		func(ctx context.Context, server documentServer, owner documentOwner) error {
			file := newPDF()

			document, err := owner.createDocument(ctx, file)
			if err != nil {
				return err
			}

			return server.whileWorkerRuns(ctx, func() error {
				bucket.proxy.Cut()

				err := owner.postOutcome(ctx, document+"/remove-file", outcomeDone).Is(http.StatusNoContent)

				time.Sleep(receptionTime)
				bucket.proxy.Restore()

				return errors.Join(err, eventually(ctx, "S3", func() error { return server.holdsNothingOf(ctx, file) }))
			})
		},
	))(ctx, own)
}

// refusesWrongStoresIn checks a setting that accepts `local` and `s3`.
func refusesWrongStoresIn(setting string) func(context.Context, Witness) error {
	return func(ctx context.Context, witness Witness) error {
		const secret = "a-secret-that-is-not-one"

		refusals := map[string]startRefusal{
			"an unknown store": {program.Settings{setting: "r2"}, []string{setting, "local", "s3"}},
		}

		for _, name := range []string{"S3_URL", "S3_REGION", "S3_BUCKET", "S3_ACCESS_KEY_ID", "S3_SECRET_ACCESS_KEY"} {
			settings := s3Settings("127.0.0.1:7070", secret)
			settings[setting] = "s3"
			delete(settings, name)

			refusals["without "+name] = startRefusal{settings, []string{name}}
		}

		return checkEach(refusals, func(wrong startRefusal) error {
			output, err := wrong.output(ctx, witness)
			if strings.Contains(output, secret) {
				err = errors.Join(err, errors.New("the refusal shows the secret part of the key"))
			}

			return err
		})
	}
}

// leavesUnusedS3Alone gives an address that counts who comes.
func leavesUnusedS3Alone(ctx context.Context, witness Witness) error {
	service, err := databases.NewConnectionCounter(ctx)
	if err != nil {
		return err
	}

	settings := s3Settings(service.HostAndPort(), "secret")

	err = onSQLiteProject(func(ctx context.Context, own project) error {
		maps.Copy(own.settings, settings)

		return onDisk(withDocumentServer(withDocumentOwner(storesOnTheDisk)))(ctx, own)
	})(ctx, witness)

	return errors.Join(err, hasNoConnection("S3", service))
}

func storesOnTheDisk(ctx context.Context, server documentServer, owner documentOwner) error {
	file := newPDF()
	_, err := owner.createDocument(ctx, file)

	return errors.Join(err, server.stores(ctx, file))
}
