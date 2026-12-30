package checks

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/http"
	"strings"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/databases"
	"github.com/orbelhq/conformance/program"
)

const bucketName = "shop-files"

// s3Bucket is an empty bucket, behind a proxy that can cut its service or freeze it.
type s3Bucket struct {
	service *databases.Database
	proxy   *databases.TCPProxy
}

// onS3 gives a check its own project, which keeps its files in a bucket.
func onS3(run func(context.Context, documentProject, s3Bucket) error) func(context.Context, Witness) error {
	return onFileWitness(onDatabase(
		databases.S3(),
		func(ctx context.Context, witness Witness, service *databases.Database) error {
			if _, err := service.Run(ctx, "mkdir /srv/"+bucketName); err != nil {
				return err
			}

			proxy, err := databases.NewTCPProxy(ctx, service.HostAndPort("127.0.0.1"))
			if err != nil {
				return err
			}

			bucket := s3Bucket{service, proxy}
			err = onSQLiteProject(func(ctx context.Context, own project) error {
				maps.Copy(own.settings, bucket.settings())

				return run(ctx, documentProject{own, bucket.storage()}, bucket)
			})(ctx, witness)

			return errors.Join(err, proxy.Close())
		},
	))
}

func (b s3Bucket) settings() program.Settings {
	return s3Settings(b.proxy.HostAndPort(), b.service.Password())
}

// s3Settings choose S3 for the files, and give the five settings that it needs.
func s3Settings(hostAndPort, secret string) program.Settings {
	return program.Settings{
		"FILE_STORE":           "s3",
		"S3_URL":               "http://" + hostAndPort,
		"S3_REGION":            "auto",
		"S3_BUCKET":            bucketName,
		"S3_ACCESS_KEY_ID":     databases.S3AccessKeyID,
		"S3_SECRET_ACCESS_KEY": secret,
		// The service is on this machine, and the core calls no private address without this setting.
		"ALLOWED_PRIVATE_HOSTS": hostAndPort,
	}
}

// storage reads the bucket without the core.
func (b s3Bucket) storage() fileStorage {
	return fileStorage{"bucket", func(ctx context.Context, text string) ([]string, error) {
		buckets, err := b.service.CopyBuckets(ctx)
		if err != nil {
			return nil, err
		}

		bucket, err := fs.Sub(buckets, bucketName)
		if err != nil {
			return nil, err
		}

		return filesWith(bucket, text)
	}}
}

// hidesTheOnlyBucket checks that the core made no other bucket, that the path of a file does not hold the name that
// its caller gave, and that S3 refuses this file to whoever has no key.
func (b s3Bucket) hidesTheOnlyBucket(ctx context.Context, file sentFile, name string) error {
	paths, err := b.storage().pathsWith(ctx, file.mark)
	service := api.Client{Address: b.service.HostAndPort("127.0.0.1")}

	for _, path := range paths {
		if strings.Contains(path, name) {
			err = errors.Join(err, fmt.Errorf("the path of a file holds the name that its caller gave: %s", path))
		}

		err = errors.Join(err, service.Get(ctx, "/"+bucketName+"/"+path).Is(http.StatusForbidden))
	}

	return errors.Join(err, b.isAlone(ctx))
}

func (b s3Bucket) isAlone(ctx context.Context) error {
	buckets, err := b.service.Run(ctx, "ls /srv")
	if err == nil && buckets != bucketName {
		err = fmt.Errorf("the buckets are %q, expected only %q", buckets, bucketName)
	}

	return err
}
