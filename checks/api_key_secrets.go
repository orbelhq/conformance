package checks

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"hash/crc32"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/orbelhq/conformance/program"
)

func apiKeyForms() []Check {
	return []Check{
		{Says: "makes an API key of the prefix, 43 characters at random, and a checksum of 6",
			Rules: []string{"J9"}, Step: 10, Run: onAPIKeyServer(nil, makesRandomKeys)},
		{Says: "shows an API key once, and stores only its SHA-256",
			Rules: []string{"J9"}, Step: 10, Run: onAPIKeyServer(nil, showsAKeyOnce)},
		{Says: "begins an API key with API_KEY_PREFIX, from 2 to 20 characters",
			Rules: []string{"J9"}, Step: 10, Run: beginsKeysWithThePrefix},
	}
}

// base62Digits are those of the checksum, in base 62.
const base62Digits = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

func beginsKeysWithThePrefix(ctx context.Context, witness Witness) error {
	return checkEach(map[string]string{
		"the shortest": "a1", "the longest": strings.Repeat("a", 20),
	}, func(prefix string) error {
		settings := program.Settings{"API_KEY_PREFIX": prefix}

		return onAPIKeyServer(settings, func(ctx context.Context, server apiKeyServer) error {
			seller, key, err := server.createSellerWithKey(ctx)
			if err == nil && (!strings.HasPrefix(key.Key, prefix+"_") || len(key.Key) != len(prefix)+50) {
				err = fmt.Errorf("the key is %q, expected %s_ and 49 characters", key.Key, prefix)
			}

			return errors.Join(err, seller.opensProfileWith(ctx, key.Key))
		})(ctx, witness)
	})
}

func makesRandomKeys(ctx context.Context, server apiKeyServer) error {
	seller, err := server.createKeyOwner(ctx, sellerRole)
	if err != nil {
		return err
	}

	return areRandomKeys(func() (string, error) {
		created, err := seller.createKey(ctx, keyName)

		return created.Key, err
	})
}

// areRandomKeys creates many keys, and checks their form: one checksum out of five begins with a zero.
func areRandomKeys(create func() (string, error)) error {
	const (
		keysToRead = 40
		few        = 8
	)

	form := regexp.MustCompile(`^acme_[0-9A-Za-z]{49}$`)
	parts := map[string]bool{}

	for range keysToRead {
		key, err := create()
		if err != nil {
			return err
		}

		if !form.MatchString(key) {
			return fmt.Errorf("the key is %q, expected acme_ and 49 letters or digits", key)
		}

		if err := hasRightChecksum(key); err != nil {
			return err
		}

		random := randomPartOf(key)
		parts["begins with "+random[:few]] = true
		parts["ends with "+random[len(random)-few:]] = true
	}

	// Two random texts never begin, nor end, with the same eight characters.
	if len(parts) != 2*keysToRead {
		return fmt.Errorf("several keys have the same characters: %v", parts)
	}

	return nil
}

// hasRightChecksum reads the last six characters of a key: the CRC-32 of its random part, in base 62.
func hasRightChecksum(key string) error {
	random := randomPartOf(key)
	written := key[len(key)-6:]
	checksum := 0

	for _, digit := range written {
		checksum = checksum*len(base62Digits) + strings.IndexRune(base62Digits, digit)
	}

	if expected := int(crc32.ChecksumIEEE([]byte(random))); checksum != expected {
		return fmt.Errorf("the key %q ends with %q, which is %d, expected %d", key, written, checksum, expected)
	}

	return nil
}

func randomPartOf(key string) string {
	return strings.TrimPrefix(key, "acme_")[:43]
}

func showsAKeyOnce(ctx context.Context, server apiKeyServer) error {
	seller, key, err := server.createSellerWithKey(ctx)
	if err != nil {
		return err
	}

	used := seller.sendWith(ctx, key.Key, http.MethodGet, profile)
	list := seller.send(ctx, http.MethodGet, keys, "")
	stored, storedErr := server.databaseContent()
	lines, linesErr := server.process.Output.WaitForRequestLines(ctx, list.RequestID)
	written, writtenErr := server.process.Output.Lines()

	if err := errors.Join(
		used.Is(http.StatusOK), list.Is(http.StatusOK), storedErr, linesErr, writtenErr,
	); err != nil {
		return err
	}

	for place, content := range map[string]string{
		"list": list.Body, "database": stored, "logs": fmt.Sprint(written, lines),
	} {
		if strings.Contains(content, randomPartOf(key.Key)) {
			return fmt.Errorf("the %s shows the key again", place)
		}
	}

	return holdsHashOf(stored, key.Key)
}

// holdsHashOf looks for the SHA-256 of a key, as bytes or as a text.
func holdsHashOf(stored, key string) error {
	hash := sha256.Sum256([]byte(key))
	hexadecimal := hex.EncodeToString(hash[:])

	forms := []string{
		string(hash[:]), hexadecimal, strings.ToUpper(hexadecimal),
		base64.RawStdEncoding.EncodeToString(hash[:]), base64.RawURLEncoding.EncodeToString(hash[:]),
	}
	if !slices.ContainsFunc(forms, func(form string) bool { return strings.Contains(stored, form) }) {
		return errors.New("the database does not hold the SHA-256 of the key")
	}

	return nil
}
