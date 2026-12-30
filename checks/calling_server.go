package checks

import (
	"context"
	"maps"
	"net/http"
	"strconv"
	"strings"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
)

const (
	callsAddress     = "/v1/calls"
	longCallsAddress = "/v1/long-calls"
)

// callingServer is a running server of the witness `services`, with services that it can call.
type callingServer struct {
	process  *program.Server
	client   api.Client
	services []*calledService
}

// onCallingServer gives each case of a check its own service: the core counts the failures of each one.
func onCallingServer(
	services int, run func(context.Context, callingServer) error,
) func(context.Context, Witness) error {
	return onCallingServerWith(privateHosts, services, run)
}

const privateHostsSetting = "ALLOWED_PRIVATE_HOSTS"

func privateHosts(hosts ...string) program.Settings {
	return program.Settings{privateHostsSetting: strings.Join(hosts, ",")}
}

// withPrivateHost adds a host to those that these settings already allow.
func withPrivateHost(settings program.Settings, host string) program.Settings {
	added := program.Settings{privateHostsSetting: host}
	maps.Copy(added, settings)

	if settings[privateHostsSetting] != "" {
		added[privateHostsSetting] = settings[privateHostsSetting] + "," + host
	}

	return added
}

func onCallingServerWith(
	settings func(hosts ...string) program.Settings, services int, run func(context.Context, callingServer) error,
) func(context.Context, Witness) error {
	return func(ctx context.Context, witness Witness) error {
		opened, _ := startCalledServices(services)
		defer closeAll(opened)

		return callingServices(opened, settings, run)(ctx, witness)
	}
}

// callingServices starts the witness `services` with the addresses of these services.
func callingServices(
	opened []*calledService, settings func(hosts ...string) program.Settings,
	run func(context.Context, callingServer) error,
) func(context.Context, Witness) error {
	hosts := make([]string, 0, len(opened))
	for _, service := range opened {
		hosts = append(hosts, service.Listener.Addr().String())
	}

	return func(ctx context.Context, witness Witness) error {
		return onWitnessIn("services", onNewSQLiteServer(
			settings(hosts...), func(ctx context.Context, process *program.Server) error {
				return run(ctx, callingServer{process, api.Client{Address: process.Address}, opened})
			},
		))(ctx, witness)
	}
}

// serviceCall is what the witness is asked to send, as `WITNESS.md` says it.
type serviceCall struct {
	method  string
	headers map[string]string
	body    string
	// hasFallback makes the witness answer by itself when the service is unavailable.
	hasFallback bool
}

func (c serviceCall) to(url string) string {
	headers := make([]string, 0, len(c.headers))
	for name, value := range c.headers {
		headers = append(headers, "{"+field("name", name)+","+field("value", value)+"}")
	}

	body := c.body
	if body == "" {
		body = "none"
	}

	return "{" + strings.Join([]string{
		field("method", c.method), field("url", url), field("body", body),
		quoted("headers") + ":[" + strings.Join(headers, ",") + "]",
		quoted("hasFallback") + ":" + strconv.FormatBool(c.hasFallback),
	}, ",") + "}"
}

// callView is what the witness received from a service.
type callView struct {
	Status int    `json:"status"`
	Body   string `json:"body"`
}

func (v callView) isIn(answer api.Answer) error {
	var found callView

	err := answer.Read(http.StatusOK, &found)
	if err == nil && found != v {
		err = answer.Wrong(
			"the witness received %d and %d bytes, expected %d and %d bytes",
			found.Status, len(found.Body), v.Status, len(v.Body),
		)
	}

	return err
}

// ask makes the witness call a service.
func (s callingServer) ask(ctx context.Context, service *calledService, call serviceCall) api.Answer {
	return s.client.Post(ctx, callsAddress, call.to(service.URL+"/items"))
}
