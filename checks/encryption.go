package checks

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
)

func encryption() []Check {
	return []Check{
		{Says: "encrypts a text, and decrypts it",
			Rules: []string{"J55"}, Step: 6, Run: onAccountServer(nil, decryptsWhatItEncrypts)},
		{Says: "refuses to decrypt a value that changed",
			Rules: []string{"J55"}, Step: 6, Run: onAccountServer(nil, refusesTamperedValues)},
		{Says: "encrypts with the new key, and decrypts with both",
			Rules: []string{"J56", "J55"}, Step: 6, Run: onAccountWitness(onSQLiteProject(decryptsAfterAKeyChange))},
		{Says: "decrypts on each server the values of the other one, while two servers restart with a new ENCRYPTION_KEY",
			Rules: []string{"J56"}, Step: 6, Run: onAccountWitness(onSQLiteProject(decryptsDuringRollingRestarts))},
		{Says: "refuses to start with a wrong ENCRYPTION_KEY when the project encrypts",
			Rules: []string{"J56", "P2"}, Step: 6, Run: onAccountWitness(refusesWrongKeys)},
	}
}

// encryptionKey gives the key made of 32 times this character.
func encryptionKey(character string) string {
	const keyLength = 32

	return base64.StdEncoding.EncodeToString([]byte(strings.Repeat(character, keyLength)))
}

func (s accountServer) encrypt(ctx context.Context, text string) (string, error) {
	var view struct {
		Encrypted string `json:"encrypted"`
	}

	err := s.client.Post(ctx, "/v1/encryptions", "{"+field("text", text)+"}").Read(http.StatusOK, &view)

	return view.Encrypted, err
}

func (s accountServer) decrypt(ctx context.Context, encrypted string) api.Answer {
	return s.client.Post(ctx, "/v1/decryptions", "{"+field("encrypted", encrypted)+"}")
}

func (s accountServer) decryptsTo(ctx context.Context, encrypted, text string) error {
	var view struct {
		Text string `json:"text"`
	}

	err := s.decrypt(ctx, encrypted).Read(http.StatusOK, &view)
	if err == nil && view.Text != text {
		err = fmt.Errorf("%q came back as %q", text, view.Text)
	}

	return err
}

func (s accountServer) cannotDecrypt(ctx context.Context, encrypted string) error {
	return s.decrypt(ctx, encrypted).RefusesWith(http.StatusConflict, "decryption_failed")
}

func decryptsWhatItEncrypts(ctx context.Context, server accountServer) error {
	return checkEach(map[string]string{
		"a short text":  "the key of another service",
		"an empty text": "",
		"every letter":  "é 漢字 🗝\n\"\\",
		"a long text":   strings.Repeat("0123456789", 500),
	}, func(text string) error {
		first, err := server.encrypt(ctx, text)
		if err != nil {
			return err
		}

		again, err := server.encrypt(ctx, text)
		if err != nil {
			return err
		}

		if first == again {
			return errors.New("the same text gives twice the same value")
		}

		if text != "" && (strings.Contains(first, text) || strings.Contains(strings.Join(decodedParts(first), ""), text)) {
			return errors.New("the encrypted value holds the text")
		}

		return errors.Join(server.decryptsTo(ctx, first, text), server.decryptsTo(ctx, again, text))
	})
}

func refusesTamperedValues(ctx context.Context, server accountServer) error {
	encrypted, err := server.encrypt(ctx, strings.Repeat("a secret ", 10))
	if err != nil {
		return err
	}

	const places = 8

	changed := map[string]string{
		"nothing":            "",
		"not a value":        "not-encrypted",
		"without its end":    encrypted[:len(encrypted)/2],
		"without its middle": encrypted[:len(encrypted)/3] + encrypted[2*len(encrypted)/3:],
	}

	for number := range places {
		at := len(encrypted) * number / places
		changed[fmt.Sprintf("the character %d", at)] = encrypted[:at] + otherCharacter(encrypted[at]) + encrypted[at+1:]
	}

	return errors.Join(
		server.decryptsTo(ctx, encrypted, strings.Repeat("a secret ", 10)),
		checkEach(changed, func(value string) error { return server.cannotDecrypt(ctx, value) }),
	)
}

// otherCharacter never gives the same letter in another case, which says the same byte in hexadecimal.
func otherCharacter(character byte) string {
	if character == '1' {
		return "0"
	}

	return "1"
}

func decryptsAfterAKeyChange(ctx context.Context, own project) error {
	const text = "the key of another service"

	var beforeChange, afterChange string

	withKey := func(key string, run func(context.Context, accountServer) error) error {
		return withAccountServer(program.Settings{"ENCRYPTION_KEY": key}, run)(ctx, own)
	}

	oldKey, newKey := encryptionKey("a"), encryptionKey("b")

	return errors.Join(
		withKey(oldKey, func(ctx context.Context, server accountServer) (err error) {
			beforeChange, err = server.encrypt(ctx, text)

			return err
		}),
		withKey(newKey+","+oldKey, func(ctx context.Context, server accountServer) (err error) {
			afterChange, err = server.encrypt(ctx, text)

			return errors.Join(err, server.decryptsTo(ctx, beforeChange, text), server.decryptsTo(ctx, afterChange, text))
		}),
		withKey(newKey, func(ctx context.Context, server accountServer) error {
			return errors.Join(server.cannotDecrypt(ctx, beforeChange), server.decryptsTo(ctx, afterChange, text))
		}),
	)
}

// decryptsDuringRollingRestarts first adds the new key after the old one, then writes it before.
func decryptsDuringRollingRestarts(ctx context.Context, own project) error {
	oldKey, newKey := encryptionKey("a"), encryptionKey("b")

	readEachOther := func(keysBefore, keysAfter string) error {
		return withAccountServer(program.Settings{"ENCRYPTION_KEY": keysBefore}, func(
			ctx context.Context, before accountServer,
		) error {
			return withAccountServer(program.Settings{"ENCRYPTION_KEY": keysAfter}, func(
				ctx context.Context, after accountServer,
			) error {
				return errors.Join(before.encryptsFor(ctx, after), after.encryptsFor(ctx, before))
			})(ctx, own)
		})(ctx, own)
	}

	return errors.Join(readEachOther(oldKey, oldKey+","+newKey), readEachOther(oldKey+","+newKey, newKey+","+oldKey))
}

// encryptsFor encrypts on this server, and decrypts on the other one.
func (s accountServer) encryptsFor(ctx context.Context, other accountServer) error {
	const text = "the key of another service"

	encrypted, err := s.encrypt(ctx, text)
	if err != nil {
		return err
	}

	return other.decryptsTo(ctx, encrypted, text)
}

func refusesWrongKeys(ctx context.Context, witness Witness) error {
	key := encryptionKey("a")

	return checkEach(map[string]string{
		"no key":                   "",
		"31 bytes":                 base64.StdEncoding.EncodeToString([]byte(strings.Repeat("a", 31))),
		"33 bytes":                 base64.StdEncoding.EncodeToString([]byte(strings.Repeat("a", 33))),
		"a text that is no base64": strings.Repeat("?", 44),
		"nothing after the comma":  key + ",",
		"nothing before the comma": "," + key,
		"a short old key":          key + ",YWFh",
	}, func(wrong string) error {
		output, err := startRefusal{
			settings: program.Settings{"ENCRYPTION_KEY": wrong},
			says:     []string{"ENCRYPTION_KEY"},
		}.output(ctx, witness)

		return errors.Join(err, showsNoKey(output, wrong))
	})
}

// showsNoKey looks for each key of a setting that is long enough to be one.
func showsNoKey(output, setting string) error {
	const shortest = 20

	for key := range strings.SplitSeq(setting, ",") {
		if len(key) >= shortest && strings.Contains(output, key) {
			return errors.New("the refusal shows a key")
		}
	}

	return nil
}
