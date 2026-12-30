package checks

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
)

const (
	cardWebhooks   = "/v1/webhooks/cards"
	walletWebhooks = "/v1/webhooks/wallets"
	bankWebhooks   = "/v1/webhooks/bank"
)

// webhookSender is a service that tells the project what happened, at one address, with one secret.
type webhookSender struct {
	address string
	secret  string
}

func cardService() webhookSender {
	return webhookSender{cardWebhooks, "the-secret-of-the-cards-32-bytes"}
}

func walletService() webhookSender {
	return webhookSender{walletWebhooks, "the-secret-of-the-wallets-32-byt"}
}

func bankService() webhookSender {
	return webhookSender{bankWebhooks, "the-secret-of-the-bank-32-bytes-"}
}

// standardSecret is how Standard Webhooks writes a secret.
func (s webhookSender) standardSecret() string {
	return "whsec_" + base64.StdEncoding.EncodeToString([]byte(s.secret))
}

func webhookSecrets() program.Settings {
	return program.Settings{
		"CARD_WEBHOOK_SECRET":   cardService().standardSecret(),
		"WALLET_WEBHOOK_SECRET": walletService().standardSecret(),
		"BANK_WEBHOOK_SECRET":   bankService().secret,
		"WEBHOOK_SENDING_KEY":   "the-key-of-the-webhooks-that-the-project-sends",
	}
}

// webhookMessage is what a service sends.
type webhookMessage struct {
	id   string
	sent time.Time
	body string
}

func newWebhookMessage(body string) webhookMessage {
	return webhookMessageSentAt(time.Now(), body)
}

func webhookMessageSentAt(sent time.Time, body string) webhookMessage {
	return webhookMessage{"msg_" + randomText(), sent, body}
}

func (m webhookMessage) timestamp() string {
	return strconv.FormatInt(m.sent.Unix(), 10)
}

// signedByStandard follows Standard Webhooks: https://github.com/standard-webhooks/standard-webhooks.
func (s webhookSender) signedByStandard(message webhookMessage) api.Request {
	return api.Request{Method: http.MethodPost, Path: s.address, Body: message.body, Headers: map[string]string{
		"Webhook-Id":        message.id,
		"Webhook-Timestamp": message.timestamp(),
		"Webhook-Signature": standardSignature(s.secret, message.id+"."+message.timestamp()+"."+message.body),
	}}
}

// signedLikeTheBank has its own headers, and the number of the message in its body.
func (s webhookSender) signedLikeTheBank(message webhookMessage) api.Request {
	return api.Request{Method: http.MethodPost, Path: s.address, Body: message.body, Headers: map[string]string{
		"Bank-Timestamp": message.timestamp(),
		"Bank-Signature": hex.EncodeToString(hmacSHA256(s.secret, message.timestamp()+"."+message.body)),
	}}
}

// standardSignature of a content, which is the number, the time and the body, with a dot between them.
func standardSignature(key, content string) string {
	return "v1," + base64.StdEncoding.EncodeToString(hmacSHA256(key, content))
}

func hmacSHA256(key, content string) []byte {
	code := hmac.New(sha256.New, []byte(key))
	code.Write([]byte(content))

	return code.Sum(nil)
}

// paymentOf is the body of a webhook that says that this order received a payment.
func paymentOf(order string, amount int) string {
	return fmt.Sprintf(`{"type":"payment.succeeded","data":{"orderId":%s,"amount":%d}}`, quoted(order), amount)
}

// paymentOfTheBank is the same, with the number of the message, which is not in a header.
func paymentOfTheBank(number, order string, amount int) string {
	return fmt.Sprintf(
		`{"id":%s,"type":"payment.succeeded","data":{"orderId":%s,"amount":%d}}`, quoted(number), quoted(order), amount,
	)
}

// orderServer is a server of the witness that receives webhooks.
type orderServer struct {
	client api.Client
}

type orderView struct {
	ID     string `json:"id"`
	Paid   int    `json:"paid"`
	Method string `json:"method"`
	Tip    string `json:"tip"`
}

const orders = "/v1/orders"

// placeOrder gives the identifier of a new order, which waits for its confirmation.
func (s orderServer) placeOrder(ctx context.Context) (string, error) {
	var placed orderView

	err := s.client.Post(ctx, orders, "").Read(http.StatusCreated, &placed)

	return placed.ID, err
}

func (s orderServer) confirm(ctx context.Context, order string) error {
	return s.client.Post(ctx, orders+"/"+order+"/confirm", "").Is(http.StatusNoContent)
}

// placeConfirmedOrder gives the identifier of a new order that takes payments.
func (s orderServer) placeConfirmedOrder(ctx context.Context) (string, error) {
	order, err := s.placeOrder(ctx)
	if err != nil {
		return "", err
	}

	return order, s.confirm(ctx, order)
}

func (s orderServer) accepts(ctx context.Context, request api.Request) error {
	return s.client.Send(ctx, request).Is(http.StatusNoContent)
}

func (s orderServer) hasPaid(ctx context.Context, order string, amount int) error {
	var found orderView

	answer := s.client.Get(ctx, orders+"/"+order)

	err := answer.Read(http.StatusOK, &found)
	if err == nil && found.Paid != amount {
		err = answer.Wrong("expected %d paid", amount)
	}

	return err
}
