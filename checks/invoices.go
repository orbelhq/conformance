package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"

	"github.com/orbelhq/conformance/api"
)

const invoices = "/v1/invoices"

type installmentView struct {
	ID     string `json:"id"`
	Amount int    `json:"amount"`
	PaidAt string `json:"paidAt"`
}

type invoiceView struct {
	ID           string            `json:"id"`
	Installments []installmentView `json:"installments"`
	IsPaid       bool              `json:"isPaid"`

	version string
}

func readInvoice(answer api.Answer, status int) (invoiceView, error) {
	var invoice invoiceView

	err := answer.Read(status, &invoice)
	invoice.version = answer.Headers.Get("ETag")

	return invoice, err
}

// issueInvoice asks for the amounts 1, 2 and 3.
func issueInvoice(ctx context.Context, client api.Client) (invoiceView, error) {
	answer := client.Post(ctx, invoices, `{"installments":[{"amount":1},{"amount":2},{"amount":3}]}`)

	invoice, err := readInvoice(answer, http.StatusCreated)
	if err != nil {
		return invoice, err
	}

	expected := slices.Clone(invoice.Installments)
	for place := range expected {
		expected[place].Amount, expected[place].PaidAt = place+1, ""
	}

	if len(expected) != 3 || !slices.Equal(expected, invoice.Installments) || invoice.IsPaid {
		return invoice, answer.Wrong("expected the amounts 1, 2 and 3, not paid")
	}

	return invoice, nil
}

func (v invoiceView) address() string {
	return invoices + "/" + v.ID
}

func (v invoiceView) reload(ctx context.Context, client api.Client) (invoiceView, error) {
	return readInvoice(client.Get(ctx, v.address()), http.StatusOK)
}

func (v invoiceView) isUnchanged(ctx context.Context, client api.Client) error {
	now, err := v.reload(ctx, client)
	if err == nil && (now.version != v.version || now.IsPaid != v.IsPaid) {
		err = fmt.Errorf("the invoice was %+v, and is now %+v", v, now)
	}

	return errors.Join(err, now.hasInstallments(v.Installments...))
}

func (v invoiceView) hasInstallments(expected ...installmentView) error {
	if !slices.Equal(v.Installments, expected) {
		return fmt.Errorf("the installments are %+v, expected %+v", v.Installments, expected)
	}

	return nil
}

func installmentAddress(invoice invoiceView, installment string) string {
	return invoice.address() + "/installments/" + installment
}

// pay asks for a payment that waits between the reading and the writing of the invoice.
func (v invoiceView) pay(ctx context.Context, client api.Client, place, seconds int) api.Answer {
	address := installmentAddress(v, v.Installments[place].ID) + "/pay"

	return client.Post(ctx, address, fmt.Sprintf(`{"seconds":%d}`, seconds))
}

// remind makes another table point to each of these installments.
func (v invoiceView) remind(ctx context.Context, client api.Client, installments ...installmentView) error {
	var failures []error

	for _, installment := range installments {
		answer := client.Post(ctx, installmentAddress(v, installment.ID)+"/reminders", "")
		failures = append(failures, answer.Is(http.StatusNoContent))
	}

	return errors.Join(failures...)
}
