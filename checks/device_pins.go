package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/orbelhq/conformance/api"
)

const (
	pins        = "/v1/pins"
	pinSessions = "/v1/pin-sessions"

	memberPIN        = "48261739"
	wrongPIN         = "48261738"
	secondPIN        = "7391"
	maximumPINErrors = 5
)

func devicePINs() []Check {
	return slices.Concat(
		onEachDatabaseWithPINs(
			Check{Says: "opens the same session with the PIN of a device", Rules: []string{"J29", "J21"}, Step: 11},
			opensASessionWithAPIN,
		),
		onEachDatabaseWithPINs(
			Check{Says: "erases a PIN after 5 errors in a row", Rules: []string{"J29"}, Step: 11},
			erasesAPINAfterFiveErrors,
		),
		[]Check{
			{Says: "forgets the errors of a PIN once it is right",
				Rules: []string{"J29"}, Step: 11, Run: onPINServer(forgetsTheErrorsOfAPIN)},
			{Says: "ties a PIN to the key of its device",
				Rules: []string{"J29"}, Step: 11, Run: onPINServer(tiesAPINToItsDevice)},
			{Says: "refuses a PIN that does not have 4 to 8 digits, whose digits are all the same, or in order",
				Rules: []string{"J29"}, Step: 11, Run: onPINServer(refusesWeakPINs)},
			{Says: "stores neither the key of a device, nor a PIN, nor the SHA-256 of the PIN alone",
				Rules: []string{"J29"}, Step: 11, Run: onPINServer(storesNoPIN)},
		},
	)
}

func onPINWitness(run func(context.Context, Witness) error) func(context.Context, Witness) error {
	return onWitnessIn("auth/pins", run)
}

func onPINServer(run func(context.Context, authServer) error) func(context.Context, Witness) error {
	return onPINWitness(onSQLiteProject(withAuthServer(nil, run)))
}

func onEachDatabaseWithPINs(check Check, run func(context.Context, authServer) error) []Check {
	return eachOn(onPINWitness, onEachDatabase(check, withAuthServer(nil, run)))
}

// devicePIN is what a device keeps, and the PIN that its owner knows.
type devicePIN struct {
	ID     string `json:"id"`
	Key    string `json:"deviceKey"`
	digits string
}

func (u user) choosePIN(ctx context.Context, digits string) api.Answer {
	return u.send(ctx, http.MethodPost, pins, objectOf(field("pin", digits)))
}

// addPIN signs in with the password of the member, then adds a PIN.
func (s authServer) addPIN(ctx context.Context) (user, devicePIN, error) {
	device := devicePIN{digits: memberPIN}

	member, err := s.member().openSession(ctx)
	if err != nil {
		return member, device, err
	}

	return member, device, member.choosePIN(ctx, memberPIN).Read(http.StatusCreated, &device)
}

func (s authServer) signInWithPIN(ctx context.Context, device devicePIN) api.Answer {
	return s.client.Post(ctx, pinSessions, device.body())
}

func (d devicePIN) body() string {
	return objectOf(field("deviceKey", d.Key), field("pin", d.digits))
}

func (s authServer) sendWrongPINs(ctx context.Context, device devicePIN, times int) error {
	device.digits = wrongPIN

	var failures []error
	for range times {
		failures = append(failures, isWrongPIN(s.signInWithPIN(ctx, device)))
	}

	return errors.Join(failures...)
}

func isWrongPIN(answer api.Answer) error {
	return answer.RefusesWith(http.StatusUnauthorized, "wrong_pin")
}

func opensASessionWithAPIN(ctx context.Context, server authServer) error {
	member, device, err := server.addPIN(ctx)
	if err != nil {
		return err
	}

	again, err := member.withTokenOf(server.signInWithPIN(ctx, device))

	return errors.Join(err, again.isSignedInBy(ctx, "pin"), member.isSignedIn(ctx))
}

func erasesAPINAfterFiveErrors(ctx context.Context, server authServer) error {
	member, device, err := server.addPIN(ctx)

	return errors.Join(
		err, server.sendWrongPINs(ctx, device, maximumPINErrors), isWrongPIN(server.signInWithPIN(ctx, device)),
		// The sessions that are open stay, and the user can choose another PIN.
		member.isSignedIn(ctx), member.choosePIN(ctx, secondPIN).Is(http.StatusCreated),
	)
}

func forgetsTheErrorsOfAPIN(ctx context.Context, server authServer) error {
	_, device, err := server.addPIN(ctx)

	for range 2 {
		err = errors.Join(
			err, server.sendWrongPINs(ctx, device, maximumPINErrors-1), server.signInWithPIN(ctx, device).Is(http.StatusCreated),
		)
	}

	return err
}

func tiesAPINToItsDevice(ctx context.Context, server authServer) error {
	member, phone, err := server.addPIN(ctx)
	tablet := devicePIN{digits: secondPIN}
	err = errors.Join(err, member.choosePIN(ctx, tablet.digits).Read(http.StatusCreated, &tablet))

	if err != nil {
		return err
	}

	if !canHold256Bits(phone.Key) || phone.Key == tablet.Key {
		return fmt.Errorf("the keys of two devices are %q and %q", phone.Key, tablet.Key)
	}

	return errors.Join(
		isWrongPIN(server.signInWithPIN(ctx, devicePIN{Key: phone.Key, digits: tablet.digits})),
		isWrongPIN(server.signInWithPIN(ctx, devicePIN{Key: strings.Repeat("0", len(phone.Key)), digits: phone.digits})),
		server.signInWithPIN(ctx, phone).Is(http.StatusCreated),
		server.signInWithPIN(ctx, tablet).Is(http.StatusCreated),
	)
}

func refusesWeakPINs(ctx context.Context, server authServer) error {
	member, err := server.member().openSession(ctx)
	if err != nil {
		return err
	}

	return errors.Join(
		checkEach(map[string]string{
			"3 digits": "482", "9 digits": "482617395", "a letter": "48b1", "all the same": "7777",
			"in order": "3456", "8 in order": "12345678", "in reverse order": "9876",
		}, func(digits string) error {
			return member.choosePIN(ctx, digits).RefusesWith(http.StatusUnprocessableEntity, "weak_pin")
		}),
		member.choosePIN(ctx, "4826").Is(http.StatusCreated),
		member.choosePIN(ctx, memberPIN).Is(http.StatusCreated),
	)
}

func storesNoPIN(ctx context.Context, server authServer) error {
	_, device, err := server.addPIN(ctx)
	stored, storedErr := server.databaseContent()

	if err = errors.Join(err, storedErr); err != nil {
		return err
	}

	// There are few PINs: the hash of one, alone, gives it.
	if strings.Contains(stored, device.digits) || holdsHashOf(stored, device.digits) == nil {
		return errors.New("the database holds the PIN, or its SHA-256")
	}

	for _, form := range readableForms(device.Key) {
		if strings.Contains(stored, form) {
			return errors.New("the database holds the key of the device")
		}
	}

	return nil
}
