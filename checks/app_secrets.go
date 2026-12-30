package checks

import (
	"context"
	"encoding/base32"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/orbelhq/conformance/program"
)

func appSecrets() []Check {
	return []Check{
		{Says: "stores the secret of an app and its recovery codes in no form that anybody can read",
			Rules: []string{"J42"}, Step: 11, Run: onMFAServer(storesNoSecretOfAnApp)},
		{Says: "writes no secret of the MFA in its logs",
			Rules: []string{"J31", "J42"}, Step: 11, Run: onMFAWitness(onSQLiteProject(
				withAuthServer(program.Settings{"LOG_LEVEL": "debug"}, writesNoSecretOfTheMFA),
			))},
	}
}

// secrets gives what only the user may read: the secret as text and as bytes, and the recovery codes as they are shown,
// then without what separates their parts.
func (a authenticatorApp) secrets() ([]string, error) {
	decoded, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(strings.TrimRight(a.Secret, "="))
	found := append([]string{a.Secret, string(decoded)}, a.RecoveryCodes...)

	for _, code := range a.RecoveryCodes {
		found = append(found, strings.NewReplacer("-", "", " ", "").Replace(code))
	}

	return found, err
}

func hidesSecrets(content string, secrets []string) error {
	shown := slices.IndexFunc(secrets, func(secret string) bool { return holdsSecret(content, secret) })
	if shown >= 0 {
		return fmt.Errorf("the secret %q can be read", secrets[shown])
	}

	return nil
}

func storesNoSecretOfAnApp(ctx context.Context, server authServer) error {
	member, err := server.addAppOfMember(ctx)
	stored, storedErr := server.databaseContent()

	if err = errors.Join(err, storedErr); err != nil {
		return err
	}

	secrets, err := member.app.secrets()

	return errors.Join(err, hidesSecrets(stored, secrets))
}

func writesNoSecretOfTheMFA(ctx context.Context, server authServer) error {
	member, err := server.addAppOfMember(ctx)
	if err != nil {
		return err
	}

	waiting, err := member.giveFirstProof(ctx)
	if err != nil {
		return err
	}

	code, err := member.app.waitForCode(ctx, codeNow)
	refused, accepted := server.giveSecondProof(ctx, waiting, wrongAppCode), server.giveSecondProof(ctx, waiting, code)
	recovered := member.signInWithCode(ctx, member.app.RecoveryCodes[0])
	err = errors.Join(
		err, isWrongCode(refused), accepted.Is(http.StatusCreated), recovered.Is(http.StatusCreated), sleep(ctx, quietTime),
	)
	_, linesErr := server.process.Output.WaitForRequestLines(ctx, recovered.RequestID)
	secrets, secretsErr := member.app.secrets()

	return errors.Join(
		err, linesErr, secretsErr,
		hidesSecrets(server.process.Output.Text(), append(secrets, waiting.Token, code)),
	)
}
