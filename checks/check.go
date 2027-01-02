// Package checks holds what every core must do, one function for each behavior.
package checks

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/databases"
	"github.com/orbelhq/conformance/program"
)

// Check is one behavior that the rules of Orbel 4.0 ask for.
type Check struct {
	// Says ends the sentence "The core …".
	Says string
	// Rules are the numbers of the rules that ask for it.
	Rules []string
	// Step is the step of the construction from which the core must do it.
	Step int
	// OfContainer is true when only a core with a container must do it: PHP and Kotlin.
	OfContainer bool
	// OfAuthPackage is true when its witness needs the package `auth`, which a core alone does not have.
	OfAuthPackage bool
	// MeasuresMemory is true when it compares the memory of a server with a limit.
	MeasuresMemory bool
	// InterruptsWrite is true when only a core that can interrupt a write must do it: PHP alone cannot.
	InterruptsWrite bool
	// HasTwinOnSQLite is true when another check does the same on SQLite, with the same function.
	HasTwinOnSQLite bool
	// Limit is how long a check that waits for the clock may last. The others leave it out.
	Limit time.Duration
	// Run gives nil when the core does it.
	Run func(context.Context, Witness) error
}

// Witness is what a check works with.
type Witness struct {
	// Program starts another server, for a check that stops it or changes its settings.
	Program program.Program
	// Server already runs, and every check shares it.
	Server *program.Server
}

// API asks the shared server.
func (b Witness) API() api.Client {
	return api.Client{Address: b.Server.Address}
}

// All gives every check, in the order of the construction.
func All() []Check {
	return slices.Concat(
		logs(), logContents(), hiddenFields(), logOutputs(), tracing(),
		starts(), projectSettings(), jsonBodies(), values(), inputs(), numberChoices(), addresses(), answers(),
		limits(), timeouts(), stops(), storage(), projectValues(), decimals(), largeBodies(), jsonSizes(), largestLimits(),
		lists(), searches(), parcelVersions(), idempotency(), refusedIdempotencyKeys(), lostCommits(),
		innerEntities(), transactions(), longWrites(),
		databaseStarts(), databaseAccounts(), coreTables(), tableCleaning(), migrations(), pendingMigrations(), backups(),
		isolation(), shortTransactions(), connections(), replicas(), replicaOutages(), connectionPooler(),
		features(), openFeatures(), userFeatures(), slowQueries(), migrationLocks(), uniqueKeys(), dependencyInjection(),
		rateLimits(), proxies(), origins(), outgoingCalls(),
		accountStarts(), sessionTokens(), sessionsDuringPasswordChange(), sessionLists(),
		passwords(), signInLimits(), guards(), encryption(), terminalActions(), securityEvents(),
		requestOrder(), middlewares(), stepDurations(), busyServers(), silentDatabases(),
		storeSettings(), cacheActivation(), caches(), keptViews(), cacheOutages(), comfortLocks(), fullRedis(),
		sharedStores(), redisSessions(), sessionStoreChanges(), redisLimits(), redisIdempotency(),
		receivedWebhooks(), webhookPayments(), sentWebhooks(), webhookTries(), webhookSignatures(),
		callersWithAPIKeys(), apiKeyForms(), apiKeyEnds(), apiKeyMaximum(), apiKeysOfSuspendedUsers(), apiKeyLists(),
		signedRequests(), refusedSignatures(), signatureReplays(), signingKeys(),
		uploads(), refusedUploads(), simultaneousUploads(), downloads(), slowCallers(), publicFiles(), erasedFiles(),
		lostFiles(), filesOnS3(), s3Outages(), fileStoreSettings(), backupsOnS3(), backupAges(), dailyBackups(),
		listeners(), failedJobs(), unorderedJobs(), interruptedJobs(), sharedPlaces(), workerHealth(), listenerChanges(),
		scheduledTasks(), scheduledTimes(), scheduleLimits(), scheduleUpdates(), memoryExhaustions(), memoryUnderLoad(),
		metricPorts(), metricsAtStart(), processMetrics(), requestMetrics(), memoryLimit(),
		jobLogs(), jobMetrics(), connectionMetrics(), logMetrics(),
		failureReports(), backgroundReports(), traces(), tracedCalls(), observationServices(), steadyMemory(),
		callsToServices(), callLimits(), retryWaits(), pausedCalls(), serviceNames(), backgroundCalls(),
		jobTries(), notifications(), messageCompanies(), tokenCompanies(), messageChannels(), pushChecks(),
		openAPIChecks(), documentedFeatures(), deprecations(), projectExtensions(), recordedEvents(),
		emails(), emailPrivacy(), packages(), mailServers(), approvals(), authPackage(), jwtPackage(), mcpPackage(),
	)
}

// onNewSQLiteServer gives a check its own server on a new SQLite file. Servers that share a database also share their
// limits.
func onNewSQLiteServer(
	settings program.Settings,
	run func(context.Context, *program.Server) error,
) func(context.Context, Witness) error {
	return func(ctx context.Context, witness Witness) error {
		witness.Program.Database = ""

		return onServer(settings, run)(ctx, witness)
	}
}

// onServer gives a check its own server, on a database that has its tables, then ends it.
func onServer(
	settings program.Settings,
	run func(context.Context, *program.Server) error,
) func(context.Context, Witness) error {
	return onServerStartedWith(program.Program.Serve, settings, run)
}

// onServerWithoutMigrating is the same, and creates no table.
func onServerWithoutMigrating(
	settings program.Settings,
	run func(context.Context, *program.Server) error,
) func(context.Context, Witness) error {
	return onServerStartedWith(program.Program.ServeWithoutMigrating, settings, run)
}

func onServerStartedWith(
	start func(program.Program, context.Context, program.Settings) (*program.Server, error),
	settings program.Settings,
	run func(context.Context, *program.Server) error,
) func(context.Context, Witness) error {
	return func(ctx context.Context, witness Witness) error {
		server, err := start(witness.Program, ctx, settings)
		if err != nil {
			return err
		}

		return errors.Join(run(ctx, server), server.Kill())
	}
}

// onDatabase gives a check a database of its own, then takes it away.
func onDatabase(
	configuration databases.Configuration,
	run func(context.Context, Witness, *databases.Database) error,
) func(context.Context, Witness) error {
	return func(ctx context.Context, witness Witness) error {
		begin := time.Now()

		database, err := configuration.Start(ctx)
		if err != nil {
			return err
		}

		ready := time.Since(begin).Round(time.Second)
		if err = run(ctx, witness, database); err != nil {
			err = fmt.Errorf("%w (its database was ready after %s)", err, ready)
		}

		return errors.Join(err, database.Stop(ctx))
	}
}

// checkEach runs a check on several cases, and names the ones that fail.
func checkEach[T any](cases map[string]T, run func(T) error) error {
	var failures []error

	for name, one := range cases {
		if err := run(one); err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", name, err))
		}
	}

	return errors.Join(failures...)
}
