package checks

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/orbelhq/conformance/api"
)

func webhookSignatures() []Check {
	return []Check{
		{Says: "signs each webhook with the secret of its subscriber, in the common format",
			Rules: []string{"B18", "B20"}, Step: 10, Run: onPublisherWitness(nil, signsForEachSubscriber)},
		{Says: "signs with the new secret of a subscriber and with the previous one",
			Rules: []string{"B20"}, Step: 10, Run: onPublisherWitness(nil, signsWithTheNewAndThePreviousSecret)},
		{Says: "signs with both keys while the project changes WEBHOOK_SENDING_KEY",
			Rules: []string{"B20", "G8"}, Step: 10, Run: onPublisherWitness(nil, signsWithTheNewAndTheOldKey)},
		{Says: "signs with both secrets and both keys, when they change at the same time",
			Rules: []string{"B20", "G8"}, Step: 10, Run: onPublisherWitness(nil, signsWithBothSecretsAndBothKeys)},
	}
}

func (p webhookPublisher) secretOf(ctx context.Context, subscriber string) (string, error) {
	var shown struct {
		Secret string `json:"secret"`
	}

	err := p.client.Post(ctx, subscribers+"/"+subscriber+"/show-secret", "").Read(http.StatusOK, &shown)

	return shown.Secret, err
}

// renewSecretOf gives the new secret of a subscriber.
func (p webhookPublisher) renewSecretOf(ctx context.Context, subscriber string) (string, error) {
	err := p.client.Post(ctx, subscribers+"/"+subscriber+"/renew-secret", "").Is(http.StatusNoContent)
	if err != nil {
		return "", err
	}

	return p.secretOf(ctx, subscriber)
}

// subscribeAndReadSecret gives the identifier and the secret of a new subscriber.
func (p webhookPublisher) subscribeAndReadSecret(ctx context.Context, url string) (string, string, error) {
	subscriber, err := p.subscribe(ctx, url)
	if err != nil {
		return "", "", err
	}

	secret, err := p.secretOf(ctx, subscriber)

	return subscriber, secret, err
}

// hasSignatureOf says whether of its signatures is made from this secret, as Standard Webhooks says.
func (d delivery) hasSignatureOf(secret string) (bool, error) {
	encoded, hasPrefix := strings.CutPrefix(secret, "whsec_")

	key, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || !hasPrefix {
		return false, errors.New("a secret is not written whsec_, then base64")
	}

	if len(key) < 24 || len(key) > 64 {
		return false, fmt.Errorf("a secret has %d bytes, expected 24 to 64", len(key))
	}

	expected := standardSignature(string(key), d.id+"."+d.timestamp+"."+d.body)

	return slices.Contains(strings.Split(d.signature, " "), expected), nil
}

func (d delivery) isSignedWithEach(secrets ...string) error {
	for number, secret := range secrets {
		isSigned, err := d.hasSignatureOf(secret)
		if err == nil && !isSigned {
			err = fmt.Errorf("the secret %d of %d did not sign this webhook", number+1, len(secrets))
		}

		if err != nil {
			return err
		}
	}

	return nil
}

func (d delivery) isNotSignedWith(secret string) error {
	isSigned, err := d.hasSignatureOf(secret)
	if err == nil && isSigned {
		err = errors.New("a webhook is signed with a secret of another subscriber, or with one that is too old")
	}

	return err
}

func signsForEachSubscriber(ctx context.Context, publisher webhookPublisher, receiver *webhookReceiver) error {
	_, first, firstErr := publisher.subscribeAndReadSecret(ctx, receiver.server.URL+"/first")
	_, second, secondErr := publisher.subscribeAndReadSecret(ctx, receiver.server.URL+"/second")
	announced := publisher.announce(ctx, "Zoé / <café>").Is(http.StatusNoContent)

	if err := errors.Join(firstErr, secondErr, announced); err != nil {
		return err
	}

	return publisher.project.whileWorkerRuns(ctx, func() error {
		if err := receiver.receivesOneOnEach(ctx, "/first", "/second"); err != nil {
			return err
		}

		toFirst, toSecond := receiver.receivedOn("/first")[0], receiver.receivedOn("/second")[0]

		return errors.Join(
			toFirst.isSignedWithEach(first), toFirst.isNotSignedWith(second),
			toSecond.isSignedWithEach(second), toSecond.isNotSignedWith(first),
		)
	})
}

// signsWithTheNewAndThePreviousSecret renews a secret twice: the first one no longer signs.
func signsWithTheNewAndThePreviousSecret(
	ctx context.Context,
	publisher webhookPublisher,
	receiver *webhookReceiver,
) error {
	subscriber, first, err := publisher.subscribeAndReadSecret(ctx, receiver.server.URL+"/renewed")
	if err != nil {
		return err
	}

	second, secondErr := publisher.renewSecretOf(ctx, subscriber)
	third, thirdErr := publisher.renewSecretOf(ctx, subscriber)

	if err := errors.Join(secondErr, thirdErr, publisher.announce(ctx, "Hello").Is(http.StatusNoContent)); err != nil {
		return err
	}

	return publisher.project.whileWorkerRuns(ctx, func() error {
		received, err := receiver.waitFor(ctx, "/renewed", 1)
		if err != nil {
			return err
		}

		return errors.Join(received[0].isSignedWithEach(second, third), received[0].isNotSignedWith(first))
	})
}

const nextKey = "the-next-key-of-the-webhooks-of-the-project"

func signsWithTheNewAndTheOldKey(ctx context.Context, publisher webhookPublisher, receiver *webhookReceiver) error {
	subscriber, old, err := publisher.subscribeAndReadSecret(ctx, receiver.server.URL+"/subscriber")
	if err != nil {
		return err
	}

	oldKey := publisher.project.settings["WEBHOOK_SENDING_KEY"]

	var next string

	bothKeys := publisher.restart(ctx, nextKey+","+oldKey, func(ctx context.Context, changing webhookPublisher) error {
		next, err = changing.secretOf(ctx, subscriber)
		if err = errors.Join(err, changing.announce(ctx, "Hello").Is(http.StatusNoContent)); err != nil {
			return err
		}

		return changing.project.whileWorkerRuns(ctx, func() error {
			received, err := receiver.waitFor(ctx, "/subscriber", 1)
			if err != nil {
				return err
			}

			return received[0].isSignedWithEach(next, old)
		})
	})
	if bothKeys != nil {
		return bothKeys
	}

	return publisher.restart(ctx, nextKey, func(ctx context.Context, changed webhookPublisher) error {
		shown, err := changed.secretOf(ctx, subscriber)
		if err == nil && (shown != next || shown == old) {
			err = errors.New("while the key changes, the secret of a subscriber does not come from the new key alone")
		}

		return err
	})
}

// signsWithBothSecretsAndBothKeys reads the first secret of the next key on another server, before the secret changes.
func signsWithBothSecretsAndBothKeys(
	ctx context.Context,
	publisher webhookPublisher,
	receiver *webhookReceiver,
) error {
	bothKeys := nextKey + "," + publisher.project.settings["WEBHOOK_SENDING_KEY"]

	subscriber, first, err := publisher.subscribeAndReadSecret(ctx, receiver.server.URL+"/subscriber")
	if err != nil {
		return err
	}

	var firstWithNextKey string

	err = publisher.restart(ctx, nextKey, func(ctx context.Context, changed webhookPublisher) error {
		firstWithNextKey, err = changed.secretOf(ctx, subscriber)

		return err
	})

	second, secondErr := publisher.renewSecretOf(ctx, subscriber)
	if err = errors.Join(err, secondErr); err != nil {
		return err
	}

	return publisher.restart(ctx, bothKeys, func(ctx context.Context, changing webhookPublisher) error {
		secondWithNextKey, err := changing.secretOf(ctx, subscriber)
		if err = errors.Join(err, changing.announce(ctx, "Hello").Is(http.StatusNoContent)); err != nil {
			return err
		}

		return changing.project.whileWorkerRuns(ctx, func() error {
			received, err := receiver.waitFor(ctx, "/subscriber", 1)
			if err != nil {
				return err
			}

			return received[0].isSignedWithEach(first, second, firstWithNextKey, secondWithNextKey)
		})
	})
}

// restart starts another server of the same project, with these keys.
func (p webhookPublisher) restart(
	ctx context.Context,
	keys string,
	run func(context.Context, webhookPublisher) error,
) error {
	p.project.settings["WEBHOOK_SENDING_KEY"] = keys

	return onProjectServer(func(ctx context.Context, client api.Client) error {
		return run(ctx, webhookPublisher{p.project, client})
	})(ctx, p.project)
}
