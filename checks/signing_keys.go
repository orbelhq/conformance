package checks

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
)

func signingKeys() []Check {
	return []Check{
		{Says: "shows the secret of a key that signs once, and stores it encrypted",
			Rules: []string{"J63", "J9"}, Step: 10, Run: onAPIKeyServer(nil, showsASigningSecretOnce)},
		{Says: "makes a signing secret as an API key: the prefix, 43 characters at random, and a checksum of 6",
			Rules: []string{"J63", "J9"}, Step: 10, Run: onAPIKeyServer(nil, makesRandomSecrets)},
		{Says: "never accepts a signing secret in Authorization, nor a signature that comes with another caller",
			Rules: []string{"J62", "J63"}, Step: 10, Run: onAPIKeyServer(nil, withPartner(refusesMixedCredentials))},
		{Says: "accepts the signatures of a key only while ENCRYPTION_KEY holds the one of its secret",
			Rules: []string{"J63", "J56"}, Step: 10, Run: onAPIKeyWitness(onSQLiteProject(signsWithTheRightEncryptionKey))},
		{Says: "refuses the signatures of a key as soon as it ends",
			Rules: []string{"J8", "J10"}, Step: 10, Run: onAPIKeyServer(nil, withPartner(refusesEndedSigningKeys))},
		{Says: "refuses to start without ENCRYPTION_KEY, or with a wrong one, when a route accepts signed requests",
			Rules: []string{"J63", "P2"}, Step: 10, Run: onAPIKeyWitness(refusesWithoutEncryptionKey)},
	}
}

func showsASigningSecretOnce(ctx context.Context, server apiKeyServer) error {
	partner, err := server.createPartner(ctx)
	if err != nil {
		return err
	}

	used := partner.sendSigned(ctx, transferOf(1))
	list := partner.send(ctx, http.MethodGet, keys, "")
	stored, storedErr := server.databaseContent()
	lines, linesErr := server.process.Output.WaitForRequestLines(ctx, list.RequestID)
	written, writtenErr := server.process.Output.Lines()

	if err := errors.Join(
		used.Is(http.StatusCreated), list.Is(http.StatusOK), storedErr, linesErr, writtenErr,
	); err != nil {
		return err
	}

	if !strings.Contains(list.Body, partner.key.ID) {
		return list.Wrong("the key that signs is not in the list")
	}

	for place, content := range map[string]string{
		"list": list.Body, "database": stored, "logs": fmt.Sprint(written, lines),
	} {
		if holdsSecret(content, partner.key.SigningSecret) {
			return fmt.Errorf("the %s shows the signing secret", place)
		}
	}

	return nil
}

// holdsSecret looks for a secret as it was shown, or in a form that anybody can read.
func holdsSecret(content, secret string) bool {
	forms := []string{
		secret, hex.EncodeToString([]byte(secret)), base64.RawStdEncoding.EncodeToString([]byte(secret)),
	}

	return slices.ContainsFunc(forms, func(form string) bool { return strings.Contains(content, form) })
}

func makesRandomSecrets(ctx context.Context, server apiKeyServer) error {
	seller, err := server.createKeyOwner(ctx, sellerRole)
	if err != nil {
		return err
	}

	return areRandomKeys(func() (string, error) {
		partner, err := seller.withSigningKey(ctx)

		return partner.key.SigningSecret, err
	})
}

func refusesMixedCredentials(ctx context.Context, partner signingPartner) error {
	plain, err := partner.createKey(ctx, keyName)
	if err != nil {
		return err
	}

	signedWith := func(name, value string) api.Request {
		request := partner.newSignature().sign(transferOf(1))
		request.Headers[name] = value

		return request
	}
	secretAsKey := transferOf(1)
	secretAsKey.Headers = map[string]string{"Authorization": "Bearer " + partner.key.SigningSecret}

	return partner.refusesEach(ctx, map[string]api.Request{
		"the signing secret as a key": secretAsKey,
		"a session":                   signedWith("Authorization", "Bearer "+partner.token),
		"a key":                       signedWith("Authorization", "Bearer "+plain.Key),
		"a cookie":                    signedWith("Cookie", "language=fr"),
	})
}

func signsWithTheRightEncryptionKey(ctx context.Context, own project) error {
	var partner signingPartner

	first, next := encryptionKey("a"), encryptionKey("b")
	create := func(ctx context.Context, server apiKeyServer) (err error) {
		partner, err = server.createPartner(ctx)

		return errors.Join(err, partner.readsTransfers(ctx))
	}
	sign := func(ctx context.Context, server apiKeyServer) error {
		partner.client = server.client

		return partner.readsTransfers(ctx)
	}

	// Nobody can read the secret any more: the core cannot know that the signature is right.
	cannotSign := func(ctx context.Context, server apiKeyServer) error {
		partner.client = server.client

		answer := partner.sendSigned(ctx, readOfTransfers())
		if answer.Status == http.StatusOK {
			return answer.Wrong("the secret is not encrypted with ENCRYPTION_KEY")
		}

		return answer.Failure()
	}

	return errors.Join(
		withAPIKeyServer(program.Settings{"ENCRYPTION_KEY": first}, create)(ctx, own),
		withAPIKeyServer(program.Settings{"ENCRYPTION_KEY": next + "," + first}, sign)(ctx, own),
		withAPIKeyServer(program.Settings{"ENCRYPTION_KEY": next}, cannotSign)(ctx, own),
	)
}

func refusesEndedSigningKeys(ctx context.Context, partner signingPartner) error {
	end := time.Now().Add(10 * time.Second).Truncate(time.Second)

	short, err := partner.withSigningKey(ctx, field("expiresAt", end.Format(time.RFC3339)))
	if err != nil {
		return err
	}

	second, err := partner.withSigningKey(ctx)
	failures := errors.Join(
		err,
		short.readsTransfers(ctx),
		partner.readsTransfers(ctx),
		partner.send(ctx, http.MethodDelete, keys+"/"+partner.key.ID, "").Is(http.StatusNoContent),
		partner.cannotSign(ctx),
		second.readsTransfers(ctx),
	)

	time.Sleep(time.Until(end.Add(time.Second)))

	return errors.Join(
		failures,
		short.cannotSign(ctx),
		second.suspend(ctx, "{}").Is(http.StatusNoContent),
		second.cannotSign(ctx),
	)
}

func refusesWithoutEncryptionKey(ctx context.Context, witness Witness) error {
	return checkEach(map[string]string{
		"no key": "", "a short key": base64.StdEncoding.EncodeToString([]byte("short")), "not base64": misplacedValue,
	}, func(key string) error {
		settings := program.Settings{"API_KEY_PREFIX": "acme"}
		if key != "" {
			settings["ENCRYPTION_KEY"] = key
		}

		return startRefusal{settings, []string{"ENCRYPTION_KEY"}}.check(ctx, witness)
	})
}
