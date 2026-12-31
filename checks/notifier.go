package checks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/orbelhq/conformance/program"
)

// notifier is a server of the witness `notifications`, with the services that carry its messages.
type notifier struct {
	projectServer

	// companies carry the SMS, in the order in which the witness names them.
	companies []*calledService
	whatsapp  *calledService
	// tokenCompany carries SMS too, and gives a token before each one.
	tokenCompany *calledService
}

func onNotifier(run func(context.Context, notifier) error) func(context.Context, Witness) error {
	return onWitnessIn("notifications", onSQLiteProject(startNotifier(nil, run)))
}

// startNotifier starts the server of a project of the witness `notifications`, with these settings too.
func startNotifier(
	settings program.Settings, run func(context.Context, notifier) error,
) func(context.Context, project) error {
	return func(ctx context.Context, own project) error {
		services, hosts := startCalledServices(len(companySettingNames()))
		defer closeAll(services)

		all := companySettings(hosts)
		maps.Copy(all, settings)

		return own.withServer(ctx, all, func(ctx context.Context, server projectServer) error {
			return run(ctx, notifier{server, services[:3], services[3], services[4]})
		})
	}
}

// companySettingNames follows the order in which the witness names the companies.
func companySettingNames() []string {
	return []string{"ALPHA_SMS_URL", "BETA_SMS_URL", "GAMMA_SMS_URL", "META_WHATSAPP_URL", "DELTA_SMS_URL"}
}

// companySettings gives an address to each company, in the order of their settings.
func companySettings(hosts []string) program.Settings {
	settings := privateHosts(hosts...)
	for number, name := range companySettingNames() {
		settings[name] = "http://" + hosts[number]
	}

	return settings
}

// phoneNumber gives another number for each person of a country.
func phoneNumber(country string, person int) string { return fmt.Sprintf("%s%08d", country, person) }

func phoneBody(phone string) string {
	if phone == "" {
		return "{}"
	}

	return "{" + field("phone", phone) + "}"
}

// placeOrder takes an empty text for a person without a phone number.
func (n notifier) placeOrder(ctx context.Context, phone string) (string, error) {
	var order struct {
		ID string `json:"id"`
	}

	err := n.client.Post(ctx, "/v1/orders", phoneBody(phone)).Read(http.StatusCreated, &order)

	return order.ID, err
}

func (n notifier) changePhone(ctx context.Context, order, phone string) error {
	return n.client.Post(ctx, "/v1/orders/"+order+"/phones", phoneBody(phone)).Is(http.StatusNoContent)
}

func (n notifier) ship(ctx context.Context, order string) error {
	return n.client.Post(ctx, "/v1/orders/"+order+"/shipments", "").Is(http.StatusNoContent)
}

func (n notifier) pay(ctx context.Context, order string) error {
	return n.client.Post(ctx, "/v1/orders/"+order+"/payments", "").Is(http.StatusNoContent)
}

// shipTo places and ships an order for each of these numbers.
func (n notifier) shipTo(ctx context.Context, phones ...string) error {
	for _, phone := range phones {
		order, err := n.placeOrder(ctx, phone)
		if err = errors.Join(err, n.ship(ctx, order)); err != nil {
			return err
		}
	}

	return nil
}

func (n notifier) waitUntilCounted(ctx context.Context, order string, shipments int) error {
	return askUntilRight(ctx, func() error {
		var count struct {
			Total int `json:"total"`
		}

		answer := n.client.Get(ctx, "/v1/shipment-counts/"+order)

		err := answer.Read(http.StatusOK, &count)
		if err == nil && count.Total != shipments {
			err = answer.Wrong("expected %d shipments", shipments)
		}

		return err
	})
}

// sentMessage is an SMS, a WhatsApp message or a push, as a company received it. Only a push has a title.
type sentMessage struct {
	at time.Time
	// company is the place of the company in the list of the witness.
	company int
	key     string
	// status is what the company answered.
	status int
	To     string `json:"to"`
	Title  string `json:"title"`
	Text   string `json:"text"`
}

// messagesOf reads the calls of one company.
func messagesOf(company int, service *calledService) ([]sentMessage, error) {
	calls := service.calls()
	messages := make([]sentMessage, len(calls))

	for number, call := range calls {
		messages[number] = sentMessage{at: call.at, company: company, key: call.key(), status: call.status}
		if err := json.Unmarshal([]byte(call.body), &messages[number]); err != nil {
			return nil, fmt.Errorf("a message is not the JSON of the witness: %w", err)
		}
	}

	return messages, nil
}

// smsTo gives the SMS for these numbers in the order in which they came, whatever the company.
func (n notifier) smsTo(phones ...string) ([]sentMessage, error) {
	return messagesThat(n.companies, func(one sentMessage) bool { return slices.Contains(phones, one.To) })
}

// messagesThat gives some messages of these companies in the order in which they came.
func messagesThat(companies []*calledService, fits func(sentMessage) bool) ([]sentMessage, error) {
	var (
		found    []sentMessage
		failures []error
	)

	for number, company := range companies {
		messages, err := messagesOf(number, company)
		found, failures = append(found, messages...), append(failures, err)
	}

	found = slices.DeleteFunc(found, func(one sentMessage) bool { return !fits(one) })
	slices.SortFunc(found, func(one, other sentMessage) int { return one.at.Compare(other.at) })

	return found, errors.Join(failures...)
}

func (n notifier) waitForSMS(ctx context.Context, count int, phones ...string) ([]sentMessage, error) {
	return waitForMessages(ctx, count, func() ([]sentMessage, error) { return n.smsTo(phones...) })
}

func waitForMessages(ctx context.Context, count int, read func() ([]sentMessage, error)) ([]sentMessage, error) {
	var found []sentMessage

	err := askUntilRight(ctx, func() error {
		var err error
		if found, err = read(); err == nil && len(found) < count {
			err = fmt.Errorf("the companies received %d messages, expected %d", len(found), count)
		}

		return err
	})

	return found, err
}

// companiesOf names the companies of these messages, such as "0 1 2".
func companiesOf(messages []sentMessage) string {
	return strings.Trim(fmt.Sprint(companyNumbers(messages)), "[]")
}

func companyNumbers(messages []sentMessage) []int {
	numbers := make([]int, len(messages))
	for place, message := range messages {
		numbers[place] = message.company
	}

	return numbers
}

func (p project) showsNoJobOf(ctx context.Context, notification string) error {
	result, err := p.program.Run(ctx, p.settings, program.ShowJobs)
	if err == nil && (result.Code != 0 || strings.Contains(result.Text, notification)) {
		err = fmt.Errorf("`jobs` shows %s, code %d: %.800s", notification, result.Code, result.Text)
	}

	return err
}
