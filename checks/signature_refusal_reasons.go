package checks

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"time"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
)

// saysTheReasonInTheLogs refuses requests for three reasons: the logs tell them apart, and the answers do not.
func saysTheReasonInTheLogs(ctx context.Context, server apiKeyServer) error {
	partner, err := server.createPartner(ctx)
	if err != nil {
		return err
	}

	old := partner.newSignature()
	old.setCreated(-time.Hour)

	bodies, logs := map[string]bool{}, map[string]bool{}
	failures := checkEach(map[string]func() api.Request{
		"an old signature": func() api.Request { return old.sign(transferOf(1)) },
		"another secret":   func() api.Request { return partner.withWrongSecret().newSignature().sign(transferOf(1)) },
		"a used nonce":     func() api.Request { return partner.alreadySent(ctx) },
	}, func(request func() api.Request) error {
		texts, err := server.logsOfRefusals(ctx, request, bodies)
		said := fmt.Sprint(texts)

		if err == nil && logs[said] {
			err = fmt.Errorf("the logs say the same for two reasons: %s", said)
		}

		logs[said] = true

		return err
	})

	return errors.Join(failures, sayTheSame(bodies))
}

// alreadySent gives a signed request that the core has already received.
func (p signingPartner) alreadySent(ctx context.Context) api.Request {
	request := p.newSignature().sign(transferOf(1))
	p.client.Send(ctx, request)

	return request
}

// logsOfRefusals refuses a request twice for the same reason, keeps the bodies of the answers, and gives the texts that
// the logs have both times.
func (s apiKeyServer) logsOfRefusals(
	ctx context.Context, request func() api.Request, bodies map[string]bool,
) (map[string]bool, error) {
	var texts [2]map[string]bool

	for number := range texts {
		answer := s.client.Send(ctx, request())
		lines, err := s.process.Output.WaitForRequestLines(ctx, answer.RequestID)

		if err = errors.Join(err, isUnauthenticated(answer)); err != nil {
			return nil, err
		}

		bodies[bodyWithoutRequestID(answer)] = true
		texts[number] = textsOf(lines)
	}

	maps.DeleteFunc(texts[0], func(text string, _ bool) bool { return !texts[1][text] })

	return texts[0], nil
}

func textsOf(lines []program.Line) map[string]bool {
	texts := map[string]bool{}
	for _, line := range lines {
		maps.Copy(texts, textsOfLine(line))
	}

	return texts
}

// textsOfLine gives each field that holds a text, and leaves out the numbers, such as a duration.
func textsOfLine(line program.Line) map[string]bool {
	texts := map[string]bool{}

	for name, value := range line {
		if text, isText := value.(string); isText {
			texts[name+": "+text] = true
		}
	}

	return texts
}
