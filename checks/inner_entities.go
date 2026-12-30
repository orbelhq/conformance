package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"

	"github.com/orbelhq/conformance/api"
)

// innerEntities come from the part `Une entité dans une autre` of the page 03-ecrire.md, and their addresses from E2.
func innerEntities() []Check {
	payment := Check{
		Says:  "changes one entity of a list, and leaves the others, their identifiers and their order",
		Rules: []string{"D6"}, Step: 4,
	}
	reschedule := Check{
		Says:  "removes an entity from a list, adds one and moves the others",
		Rules: []string{"D6"}, Step: 4,
	}
	paymentsAtOnce := Check{
		Says:  "loses no change when several entities of a list change at once",
		Rules: []string{"D6", "T10"}, Step: 4,
	}
	values := Check{
		Says:  "replaces a whole list of values",
		Rules: []string{"D6"}, Step: 4,
	}

	twoIdentifiers := Check{
		Says:  "takes the second identifier of an address from the address, and refuses it in the body",
		Rules: []string{"E2", "E3"}, Step: 4, Run: onSQLiteProject(onProjectServer(takesTheInstallmentFromTheAddress)),
	}

	return slices.Concat(
		[]Check{twoIdentifiers},
		onEachDatabase(payment, onProjectServer(paysOneInstallment)),
		onEachDatabase(reschedule, onProjectServer(reschedulesAnInvoice)),
		onEachDatabase(paymentsAtOnce, onProjectServer(paysSeveralAtOnce)),
		onEachDatabase(values, onProjectServer(replacesTheLines)),
	)
}

// paysOneInstallment sends reminders first: a core that writes the whole list again cannot remove their installments.
func paysOneInstallment(ctx context.Context, client api.Client) error {
	issued, err := issueInvoice(ctx, client)
	other, otherErr := issueInvoice(ctx, client)

	if err = errors.Join(err, otherErr); err != nil {
		return err
	}

	if err = issued.remind(ctx, client, issued.Installments...); err != nil {
		return err
	}

	first, firstErr := issued.payAndLeaveTheOthers(ctx, client, 1)
	second, secondErr := first.payAndLeaveTheOthers(ctx, client, 0)

	return errors.Join(
		firstErr, secondErr,
		second.pay(ctx, client, 1, 0).RefusesWith(http.StatusConflict, "installment_already_paid"),
		client.Post(ctx, installmentAddress(second, other.Installments[0].ID)+"/pay", `{"seconds":0}`).
			RefusesWith(http.StatusNotFound, "installment_not_found"),
		second.isUnchanged(ctx, client),
		other.isUnchanged(ctx, client),
	)
}

func takesTheInstallmentFromTheAddress(ctx context.Context, client api.Client) error {
	issued, err := issueInvoice(ctx, client)
	if err != nil {
		return err
	}

	address := installmentAddress(issued, issued.Installments[0].ID) + "/pay"
	refused := checkEach(map[string]string{
		"the same installment": issued.Installments[0].ID,
		"another installment":  issued.Installments[1].ID,
	}, func(installment string) error {
		return client.Post(ctx, address, "{"+field("installmentId", installment)+"}").
			Blames("installmentId: unknown_field")
	})
	unchanged := issued.isUnchanged(ctx, client)
	_, paid := issued.payAndLeaveTheOthers(ctx, client, 0)

	return errors.Join(refused, unchanged, paid)
}

// payAndLeaveTheOthers pays one installment while another one stays to pay, and gives the invoice that the core stored.
func (v invoiceView) payAndLeaveTheOthers(ctx context.Context, client api.Client, place int) (invoiceView, error) {
	answered, err := readInvoice(v.pay(ctx, client, place, 0), http.StatusOK)
	if err != nil {
		return v, err
	}

	if len(answered.Installments) != len(v.Installments) || answered.Installments[place].PaidAt == "" {
		return v, fmt.Errorf("the answer is %+v, expected the installment %d paid", answered, place+1)
	}

	if answered.version == v.version || answered.IsPaid {
		return v, fmt.Errorf("the answer is %+v, expected another version than %s, not paid", answered, v.version)
	}

	expected := slices.Clone(v.Installments)
	expected[place].PaidAt = answered.Installments[place].PaidAt

	return answered, errors.Join(answered.hasInstallments(expected...), answered.isUnchanged(ctx, client))
}

func reschedulesAnInvoice(ctx context.Context, client api.Client) error {
	issued, err := issueInvoice(ctx, client)
	if err != nil {
		return err
	}

	if err = issued.remind(ctx, client, issued.Installments[1:]...); err != nil {
		return err
	}

	answer := client.Post(ctx, issued.address()+"/reschedule", `{"amount":4}`)

	changed, err := readInvoice(answer, http.StatusOK)
	if err != nil {
		return err
	}

	if len(changed.Installments) != 3 || changed.version == issued.version {
		return answer.Wrong("expected 3 installments, and another version than %s", issued.version)
	}

	added := installmentView{ID: changed.Installments[2].ID, Amount: 4}
	isAdded := func(one installmentView) bool { return one.ID == added.ID }

	if slices.ContainsFunc(issued.Installments, isAdded) {
		return answer.Wrong("the installment that was added has the identifier of another one")
	}

	return errors.Join(
		changed.hasInstallments(issued.Installments[2], issued.Installments[1], added),
		changed.isUnchanged(ctx, client),
	)
}

// paysSeveralAtOnce pays the first installment three times at once, then the two others at once.
func paysSeveralAtOnce(ctx context.Context, client api.Client) error {
	issued, err := issueInvoice(ctx, client)
	if err != nil {
		return err
	}

	var refusals []error

	for _, answer := range atOnce(3, func() api.Answer { return issued.pay(ctx, client, 0, 1) }) {
		if answer.Is(http.StatusOK) != nil {
			refusals = append(refusals, answer.RefusesWith(http.StatusConflict, "installment_already_paid"))
		}
	}

	if len(refusals) != 2 {
		return fmt.Errorf("the same installment was paid %d times, expected once", 3-len(refusals))
	}

	others := make(chan int, 2)
	others <- 1
	others <- 2

	_, othersErr := countOf(
		atOnce(cap(others), func() api.Answer { return issued.pay(ctx, client, <-others, 1) }), http.StatusOK,
	)

	stored, storedErr := issued.reload(ctx, client)
	if storedErr == nil && !stored.hasEachInstallmentPaid() {
		storedErr = fmt.Errorf("the invoice is %+v, expected each installment paid, and the invoice too", stored)
	}

	return errors.Join(append(refusals, othersErr, storedErr)...)
}

func (v invoiceView) hasEachInstallmentPaid() bool {
	isLeft := func(one installmentView) bool { return one.PaidAt == "" }

	return v.IsPaid && len(v.Installments) == 3 && !slices.ContainsFunc(v.Installments, isLeft)
}

func replacesTheLines(ctx context.Context, client api.Client) error {
	threeLines := `"lines":[{"item":"Pen","quantity":1},{"item":"Book","quantity":2},{"item":"Lamp","quantity":3}]`

	address, _, err := register(ctx, client, threeLines)
	otherAddress, other, otherErr := register(ctx, client, threeLines)

	if err = errors.Join(err, otherErr); err != nil {
		return err
	}

	repacked := client.Post(ctx, address+"/repack", `{"lines":[{"item":"Lamp","quantity":3},{"item":"Pen","quantity":4}]}`)
	if err = repacked.Is(http.StatusOK); err != nil {
		return err
	}

	return errors.Join(
		hasLines(ctx, client, address, []line{{"Lamp", 3}, {"Pen", 4}}),
		hasLines(ctx, client, otherAddress, other.Lines),
	)
}

func hasLines(ctx context.Context, client api.Client, address string, expected []line) error {
	parcel, err := readParcel(ctx, client, address)
	if err == nil && !slices.Equal(parcel.Lines, expected) {
		err = fmt.Errorf("the lines are %+v, expected %+v", parcel.Lines, expected)
	}

	return err
}
