package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/orbelhq/conformance/program"
)

// emptyWitness has the projects of WITNESS.md that a check starts, with the files that a check reads. All of them are
// the same program, which keeps no rule.
func emptyWitness(t *testing.T) program.Program {
	t.Helper()

	directory, built := t.TempDir(), t.TempDir()

	install := exec.CommandContext(t.Context(), "go", "install", "./emptywitness")
	install.Env = append(os.Environ(), "GOBIN="+built)

	if said, err := install.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, said)
	}

	for _, folder := range slices.Concat([]string{"."}, rightProjects(), faultyProjects()) {
		project := filepath.Join(directory, folder)
		writeEmptyFiles(t, project)

		if err := os.Symlink(filepath.Join(built, "emptywitness"), filepath.Join(project, "program")); err != nil {
			t.Fatal(err)
		}
	}

	witness, err := program.New(directory, "")
	if err != nil {
		t.Fatal(err)
	}

	return witness
}

func writeEmptyFiles(t *testing.T, project string) {
	t.Helper()

	for _, name := range strings.Fields(`
		ages/codes.sql ages/enrollment-codes.sql ages/features.sql ages/first-tries.sql ages/id-token-nonces.sql
		ages/idempotency-keys.sql ages/last-uses.sql ages/next-tries.sql ages/passkey-challenges.sql
		ages/rate-limits.sql ages/received-webhooks.sql ages/session-starts.sql ages/session-store.sql
		ages/waiting-sign-ins.sql ages/sqlite/files.sql
		expiry/sessions.sql later/20990101_000000_limit_open_parcels.sql many-invoices.sql
		migrations/20260101_000000_create_api_keys.sql migrations/20260101_000000_create_background_jobs.sql
		migrations/20260101_000000_create_cache.sql migrations/20260101_000000_create_feature_flags.sql
		migrations/20260101_000000_create_idempotency_keys.sql migrations/20260101_000000_create_locks.sql
		migrations/20260101_000000_create_push_devices.sql migrations/20260101_000000_create_rate_limits.sql
		migrations/20260101_000000_create_received_webhooks.sql migrations/20260101_000000_create_scheduled_tasks.sql
		migrations/20260101_000000_create_session_revocations.sql
		migrations/20260101_000000_create_session_store.sql migrations/20260101_000000_create_signature_nonces.sql
		migrations/20260101_000000_create_stored_files.sql migrations/20260101_000000_create_transaction_locks.sql
		migrations/20260101_000000_create_user_sessions.sql
	`) {
		path := filepath.Join(project, name)
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.WriteFile(path, nil, 0o600)); err != nil {
			t.Fatal(err)
		}
	}
}

func rightProjects() []string {
	return strings.Fields(`
		accounts api-keys background-calls cache emails empty largest-limits own-phones plain-api-keys project-settings
		request-order schedules schedules/on-even-minutes services unused-package webhooks
		approvals/approved-code approvals/changed-code approvals/never-approved
		auth auth/google-and-apple auth/google-and-devices auth/google-for-known-users auth/google-with-mfa auth/mfa
		auth/new-accounts auth/passkeys auth/passkeys-as-only-line auth/passkeys-with-mfa auth/pins auth/sms
		auth/without-google-and-apple
		files files/largest-limits
		jobs jobs/delayed-printing jobs/in-any-order jobs/with-note-language jobs/without-printing
		jobs/without-statistics
		jwt jwt/own-phones
		mcp mcp/company mcp/public-tools
		notifications
		push push/own-phones push/own-phones-and-two-companies push/two-companies
	`)
}

// faultyProjects have a folder `faults` in the folder of a right one.
func faultyProjects() []string {
	var folders []string

	for project, faults := range map[string]string{
		".": `both-kinds-of-keys body-size circle closed-route double feature-answer feature-input inner-class limit-name
			limit-text missing missing-package not-a-guard page-size route-timeout scattered-middlewares
			sessions-outside-action tool-without-package unlimited-sign-in unread-file`,
		"auth": `method-written-twice mfa-exemption-for-google mfa-exemption-without-route no-user-creator no-user-provider
			passkey-alone passkey-and-pin sms-to-nowhere sms-to-unknown-country sms-without-company two-user-providers`,
		"cache": "kept-text",
		"files": "file-size guarded-public-file",
		"jwt":   "api-keys empty-audience no-audience pushes recent-login sign-in signed-requests two-companies",
		"mcp":   "empty-sentence received-file recent-login same-name sent-file sign-in version-field",
		"notifications": `failover-and-sticky failover-and-weights no-company prefix-on-last-line scheduled-notification
			sticky-and-weights too-few-weights too-many-weights two-lines wrong-company`,
		"push":      "failover for-prefix no-company sticky weights wrong-company",
		"schedules": "two-schedules",
		"webhooks":  "no-type type-written-twice value-in-address",
	} {
		for _, fault := range strings.Fields(faults) {
			folders = append(folders, filepath.Join(project, "faults", fault))
		}
	}

	return folders
}
