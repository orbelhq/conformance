package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
)

func units() []Check {
	return []Check{
		{Says: "stores with a short transaction in an action that has none", Rules: []string{"T15"}, Step: 4, Run: storesInAUnit},
		{Says: "refuses a short transaction in another one, and stores nothing", Rules: []string{"T15"}, Step: 4, Run: refusesToStore("/units", `{"units":"nested"}`)},
		{Says: "refuses a short transaction in an action that already has one", Rules: []string{"T15"}, Step: 4, Run: refusesToStore("/units-inside", "")},
		{Says: "refuses to save outside a transaction", Rules: []string{"T15"}, Step: 4, Run: refusesToStore("/units", `{"units":"none"}`)},
		{Says: "lets no call leave during a transaction", Rules: []string{"T8", "T15"}, Step: 4, Run: keepsCallsOutside},
	}
}

func storesInAUnit(ctx context.Context, bench Bench) error {
	address, _, err := register(ctx, bench.API())
	if err != nil {
		return err
	}

	if err := bench.API().Post(ctx, address+"/units", `{"units":"one"}`).Is(http.StatusNoContent); err != nil {
		return err
	}

	return hasStatus(ctx, bench, address, "closed")
}

func refusesToStore(action, body string) func(context.Context, Bench) error {
	return func(ctx context.Context, bench Bench) error {
		address, _, err := register(ctx, bench.API())
		if err != nil {
			return err
		}

		if err := bench.API().Post(ctx, address+action, body).RefusesWith(http.StatusInternalServerError, "internal"); err != nil {
			return err
		}

		return hasStatus(ctx, bench, address, "open")
	}
}

func hasStatus(ctx context.Context, bench Bench, address, status string) error {
	parcel, err := readParcel(ctx, bench.API(), address)
	if err == nil && parcel.Status != status {
		err = fmt.Errorf("the parcel is %s, expected %s", parcel.Status, status)
	}

	return err
}

// keepsCallsOutside gives the action a service to call, and counts what reaches it.
func keepsCallsOutside(ctx context.Context, bench Bench) error {
	var received atomic.Int32

	service := httptest.NewServer(http.HandlerFunc(func(answer http.ResponseWriter, _ *http.Request) {
		received.Add(1)
		answer.WriteHeader(http.StatusNoContent)
	}))
	defer service.Close()

	settings := program.Settings{"PRIVATE_SERVICES": service.Listener.Addr().String()}

	return onServer(settings, func(ctx context.Context, server *program.Server) error {
		client := api.Client{Address: server.Address}

		address, _, err := register(ctx, client)
		if err != nil {
			return err
		}

		url := field("url", service.URL)

		err = errors.Join(
			client.Post(ctx, address+"/calls", "{"+url+"}").Is(http.StatusNoContent),
			client.Post(ctx, address+"/calls", "{"+url+`,"inUnit":true}`).RefusesWith(http.StatusInternalServerError, "internal"),
			client.Post(ctx, address+"/calls-inside", "{"+url+"}").RefusesWith(http.StatusInternalServerError, "internal"),
		)
		if err == nil && received.Load() != 1 {
			err = fmt.Errorf("the service received %d calls, expected the one that has no transaction", received.Load())
		}

		return err
	})(ctx, bench)
}
