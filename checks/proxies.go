package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
)

func proxies() []Check {
	return []Check{
		{Says: "does not believe the address that a caller gives itself, and says it once in the logs",
			Rules: []string{"O13", "H23"}, Step: 6, Run: onNewSQLiteServer(program.Settings{}, believesNobody)},
		{Says: "reads the address of the caller from a declared proxy only",
			Rules: []string{"O13", "H23"}, Step: 6,
			Run: onNewSQLiteServer(program.Settings{"TRUSTED_PROXIES": "10.0.0.0/8,127.0.0.1"}, believesItsProxies)},
	}
}

func believesNobody(ctx context.Context, server *program.Server) error {
	client := api.Client{Address: server.Address}
	number := 0

	var last api.Answer

	err := refusesAfterHourlyLimit(func() api.Answer {
		number++
		caller := addressedCaller{client, fmt.Sprintf("203.0.113.%d", number)}
		last = caller.send(ctx, api.Request{Method: http.MethodPost, Path: exports})

		return last
	})

	if _, failure := server.Output.WaitForRequestLines(ctx, last.RequestID); failure != nil {
		return errors.Join(err, failure)
	}

	lines, failure := server.Output.Lines()
	if failure != nil {
		return errors.Join(err, failure)
	}

	said := slices.DeleteFunc(lines, func(line program.Line) bool { return line["event.name"] != "proxy.not_declared" })
	if len(said) != 1 {
		err = errors.Join(err, fmt.Errorf("%d lines say proxy.not_declared, expected 1", len(said)))
	}

	return err
}

// believesItsProxies sends what a caller wrote, then what the proxies added at the end.
func believesItsProxies(ctx context.Context, server *program.Server) error {
	return limitsAddressesTogether(ctx, server, "198.51.100.%d, 203.0.113.7, 10.1.2.3", "203.0.113.8, 10.1.2.3")
}
