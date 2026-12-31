package checks

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
)

const (
	phoneChange       = "/v1/phone/change"
	phoneConfirmation = "/v1/phone/confirm"

	ivorianPhone  = "+2250123456789"
	canadianPhone = "+14165550123"
	// The witnesses send no SMS to this country.
	ghanaianPhone = "+233231234567"
)

// smsServer is a running server of the witness `auth/sms`. Its only company carries every SMS.
type smsServer struct {
	authServer

	company *calledService
}

func onSMSWitness(run func(context.Context, Witness) error) func(context.Context, Witness) error {
	return onWitnessIn("auth/sms", run)
}

// onSMSServer gives a check its own server with codes by SMS, on a new SQLite file. Its worker runs.
func onSMSServer(run func(context.Context, smsServer) error) func(context.Context, Witness) error {
	return onSMSWitness(onSQLiteProject(withSMSServer(nil, whileCodesLeave(run))))
}

func withSMSServer(
	settings program.Settings, run func(context.Context, smsServer) error,
) func(context.Context, project) error {
	return func(ctx context.Context, own project) error {
		company := startCalledService()
		defer company.Close()

		all := smsSettings(company)
		maps.Copy(all, settings)

		return withAuthServer(all, func(ctx context.Context, server authServer) error {
			return run(ctx, smsServer{server, company})
		})(ctx, own)
	}
}

func smsSettings(company *calledService) program.Settings {
	settings := privateHosts(company.Listener.Addr().String())
	settings["ALPHA_SMS_URL"] = company.URL

	return settings
}

func (s smsServer) askForSMS(ctx context.Context, phone string) api.Answer {
	return s.client.Post(ctx, otps, phoneBody(phone))
}

func (s smsServer) smsTo(phone string) ([]sentMessage, error) {
	return notifier{companies: []*calledService{s.company}}.smsTo(phone)
}

func (s smsServer) waitForSMS(ctx context.Context, count int, phone string) ([]sentMessage, error) {
	return notifier{companies: []*calledService{s.company}}.waitForSMS(ctx, count, phone)
}

// receiveSMS reads the code in the SMS that arrives next on this phone.
func (s smsServer) receiveSMS(ctx context.Context, phone string, ask func() api.Answer) (receivedCode, error) {
	before, err := s.smsTo(phone)
	if err != nil {
		return receivedCode{}, err
	}

	var request codeRequest
	if err = ask().Read(http.StatusAccepted, &request); err != nil {
		return receivedCode{}, err
	}

	messages, err := s.waitForSMS(ctx, len(before)+1, phone)
	if err != nil {
		return receivedCode{}, err
	}

	digits, err := onlyCodeIn(messages[len(before)].Text)

	return receivedCode{request.ID, digits}, err
}

func (s smsServer) receiveSignInSMS(ctx context.Context, phone string) (receivedCode, error) {
	return s.receiveSMS(ctx, phone, func() api.Answer { return s.askForSMS(ctx, phone) })
}

func (u user) askForNewPhone(ctx context.Context, phone string) api.Answer {
	return u.send(ctx, http.MethodPost, phoneChange, phoneBody(phone))
}

func (u user) confirmPhone(ctx context.Context, code receivedCode) api.Answer {
	return u.send(ctx, http.MethodPost, phoneConfirmation, code.body())
}

// receiveNewPhoneCode gives a user in a session, and the code that its new phone received.
func (s smsServer) receiveNewPhoneCode(ctx context.Context, owner user, phone string) (user, receivedCode, error) {
	owner, err := owner.openSession(ctx)
	if err != nil {
		return owner, receivedCode{}, err
	}

	code, err := s.receiveSMS(ctx, phone, func() api.Answer { return owner.askForNewPhone(ctx, phone) })

	return owner, code, err
}

// givePhone replaces the phone of this user, if there is one.
func (s smsServer) givePhone(ctx context.Context, owner user, phone string) error {
	owner, code, err := s.receiveNewPhoneCode(ctx, owner, phone)
	if err != nil {
		return err
	}

	return owner.confirmPhone(ctx, code).Is(http.StatusNoContent)
}

// sentExactly waits a moment more: one SMS too many can still arrive.
func (s smsServer) sentExactly(ctx context.Context, count int, phone string) error {
	_, err := s.waitForSMS(ctx, count, phone)
	err = errors.Join(err, sleep(ctx, quietTime))
	messages, readErr := s.smsTo(phone)

	if len(messages) != count {
		readErr = errors.Join(readErr, fmt.Errorf("%d SMS left for %s, expected %d", len(messages), phone, count))
	}

	return errors.Join(err, readErr)
}
