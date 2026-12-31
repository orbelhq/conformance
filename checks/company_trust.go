package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/openid"
	"github.com/orbelhq/conformance/program"
)

// followsTheAlgorithmOfTheKey has a company that signs with RS512. RS256 fits the same key, and is not its algorithm.
func followsTheAlgorithmOfTheKey(ctx context.Context, server companyServer) error {
	added, err := server.company.AddKey(openid.RS512)
	if err != nil {
		return err
	}

	right := server.company.NewAccessToken("ada", depotAudience)
	wrong := server.company.NewAccessToken("ada", depotAudience)

	right.UseKey(added)
	wrong.UseKey(added)

	signed, err := right.SignWithRS512()
	refused, refusedErr := wrong.Sign()

	return errors.Join(
		err, refusedErr, isAnsweredTo("ada", server.askWith(ctx, signed)), isUnauthenticated(server.askWith(ctx, refused)),
	)
}

func takesNoSharedSecret(ctx context.Context, server companyServer) error {
	signed, err := server.company.PublishSecret(server.company.NewAccessToken("ada", depotAudience))

	return errors.Join(err, isUnauthenticated(server.askWith(ctx, signed)), server.knows(ctx, "ada"))
}

func (s companyServer) askWith(ctx context.Context, token string) api.Answer {
	return s.client.Send(ctx, requestWithToken(senderAddress, token))
}

func allowNoPrivateHost(settings program.Settings) { delete(settings, privateHostsSetting) }

func callsNoPrivateCompany(ctx context.Context, server companyServer) error {
	return errors.Join(server.knowsNobody(ctx), receivedNothing("connections", server.company.Connections()))
}

func trustNoAuthority(settings program.Settings) { delete(settings, "SSL_CERT_FILE") }

func believesNoUnknownCompany(ctx context.Context, server companyServer) error {
	return errors.Join(server.knowsNobody(ctx), receivedNothing("requests", server.company.Requests()))
}

func receivedNothing(kind string, count int64) error {
	if count > 0 {
		return fmt.Errorf("the company received %d %s", count, kind)
	}

	return nil
}

// knowsNobody expects an error of the core: the token is right, and its user did nothing wrong.
func (s companyServer) knowsNobody(ctx context.Context) error {
	answer := s.askAs(ctx, "ada")
	if answer.Failure() == nil && answer.Status < http.StatusInternalServerError {
		return answer.Wrong("the core cannot read the keys, and answers as if it did")
	}

	return errors.Join(answer.Failure(), s.client.Get(ctx, visitorAddress).Is(http.StatusOK))
}
