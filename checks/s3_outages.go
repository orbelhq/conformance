package checks

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"strings"
	"time"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/databases"
	"github.com/orbelhq/conformance/program"
)

// silentS3Limit is a little more than the 3 seconds to connect and the 10 seconds without a byte.
const silentS3Limit = 16 * time.Second

func s3Outages() []Check {
	return []Check{
		{Says: "answers 503 to a request that comes while S3 is cut, and works again after",
			Rules: []string{"B47"}, Step: 10, Run: onS3Outage((*databases.TCPProxy).Cut)},
		{Says: "answers 503 to a request that comes while S3 is silent, and works again after",
			Rules: []string{"B47"}, Step: 10, Run: onS3Outage((*databases.TCPProxy).Freeze)},
		{Says: "starts while S3 is cut or silent",
			Rules: []string{"B47", "Y2"}, Step: 10, Run: onS3(startsWithoutS3)},
		{Says: "refuses to start when S3 refuses the key or the bucket, and names the setting",
			Rules: []string{"B47", "Y2"}, Step: 10, Run: onS3(refusesWhatS3Refuses)},
		{Says: "refuses to start with a private S3 that ALLOWED_PRIVATE_HOSTS does not name",
			Rules: []string{"B47", "P16"}, Step: 10, Run: onS3(refusesAPrivateS3)},
	}
}

func onS3Outage(stop func(*databases.TCPProxy)) func(context.Context, Witness) error {
	return onS3(func(ctx context.Context, own documentProject, bucket s3Bucket) error {
		return withDocumentServer(withDocumentOwner(
			func(ctx context.Context, server documentServer, owner documentOwner) error {
				kept, refused := newPDF(), newPDF()

				document, err := owner.createDocument(ctx, kept)
				if err != nil {
					return err
				}

				stop(bucket.proxy)

				err = errors.Join(
					saysS3IsDown(func() api.Answer { return owner.upload(ctx, documents, refused, outcomeDone) }),
					saysS3IsDown(func() api.Answer { return owner.download(ctx, document) }),
				)

				bucket.proxy.Restore()

				return errors.Join(err, eventually(ctx, "S3", func() error {
					return errors.Join(owner.receives(ctx, document, kept), server.receivesFromAnother(ctx))
				}))
			},
		))(ctx, own)
	})
}

func saysS3IsDown(ask func() api.Answer) error {
	opened := time.Now()
	answer := ask()

	err := errors.Join(
		answer.RefusesWith(http.StatusServiceUnavailable, "service_unavailable"),
		answer.CheckHeader("Retry-After", "30"),
	)
	if time.Since(opened) > silentS3Limit {
		err = errors.Join(err, fmt.Errorf("the answer came after %s", time.Since(opened).Round(time.Second)))
	}

	return err
}

func startsWithoutS3(ctx context.Context, own documentProject, bucket s3Bucket) error {
	return checkEach(map[string]func(*databases.TCPProxy){
		"cut": (*databases.TCPProxy).Cut, "silent": (*databases.TCPProxy).Freeze,
	}, func(stop func(*databases.TCPProxy)) error {
		stop(bucket.proxy)

		return withDocumentServer(withDocumentOwner(
			func(ctx context.Context, server documentServer, _ documentOwner) error {
				bucket.proxy.Restore()

				return eventually(ctx, "S3", func() error { return server.receivesFromAnother(ctx) })
			},
		))(ctx, own)
	})
}

func refusesWhatS3Refuses(ctx context.Context, own documentProject, bucket s3Bucket) error {
	if err := own.succeeds(ctx, program.Migrate); err != nil {
		return err
	}

	type wrongSetting struct{ name, another string }

	return checkEach(map[string]wrongSetting{
		"a wrong bucket":      {"S3_BUCKET", "S3_ACCESS_KEY_ID"},
		"a wrong key":         {"S3_ACCESS_KEY_ID", "S3_BUCKET"},
		"the secret of a key": {"S3_SECRET_ACCESS_KEY", "S3_BUCKET"},
	}, func(wrong wrongSetting) error {
		settings := maps.Clone(own.settings)
		settings[wrong.name] = "a-value-that-is-wrong"

		output, err := startRefusal{settings, []string{wrong.name}}.output(ctx, Witness{Program: own.program})
		for _, hidden := range []string{wrong.another, settings["S3_SECRET_ACCESS_KEY"]} {
			if strings.Contains(output, hidden) {
				err = errors.Join(err, fmt.Errorf("the refusal of %s must not say %q", wrong.name, hidden))
			}
		}

		return errors.Join(err, bucket.isAlone(ctx))
	})
}

func refusesAPrivateS3(ctx context.Context, own documentProject, _ s3Bucket) error {
	err := own.succeeds(ctx, program.Migrate)
	delete(own.settings, "ALLOWED_PRIVATE_HOSTS")

	return errors.Join(
		err, startRefusal{own.settings, []string{"ALLOWED_PRIVATE_HOSTS"}}.check(ctx, Witness{Program: own.program}),
	)
}
