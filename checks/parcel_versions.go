package checks

import (
	"context"
	"fmt"
	"net/http"

	"github.com/orbelhq/conformance/api"
)

func parcelVersions() []Check {
	return []Check{
		{Says: "changes only the fields that a PATCH sends",
			Rules: []string{"H13", "P6"}, Step: 4, Run: changesOnlyWhatIsSent},
		{Says: "refuses a change without the version that was read",
			Rules: []string{"P6", "H25"}, Step: 4, Run: asksForTheVersion},
		{Says: "refuses a change of an old version", Rules: []string{"P6", "H25"}, Step: 4, Run: refusesAnOldVersion},
		{Says: "lets one caller win when ten change the same version",
			Rules: []string{"P6", "T10"}, Step: 4, Run: letsOneCallerWin},
		{Says: "loses none of twenty changes made together",
			Rules: []string{"P6", "T10", "T11"}, Step: 4, Run: losesNoChange},
		{Says: "removes a thing for good", Rules: []string{"H13"}, Step: 4, Run: removesAParcel},
	}
}

// versionedRequest is what a caller wants of a thing, and the version that it read.
type versionedRequest struct {
	address string
	version string
}

func (c versionedRequest) request(method string) api.Request {
	headers := map[string]string{}
	if c.version != "" {
		headers["If-Match"] = c.version
	}

	return api.Request{Method: method, Path: c.address, Headers: headers}
}

// prioritize asks for the priority 9, and says nothing of the other fields.
func (c versionedRequest) prioritize() api.Request {
	request := c.request(http.MethodPatch)
	request.Body = `{"priority":9}`

	return request
}

func (c versionedRequest) remove() api.Request {
	return c.request(http.MethodDelete)
}

func changesOnlyWhatIsSent(ctx context.Context, witness Witness) error {
	address, before, err := register(ctx, witness.API(), `"priority":4`)
	if err != nil {
		return err
	}

	version := witness.API().Get(ctx, address).Headers.Get("ETag")
	answer := witness.API().Send(ctx, versionedRequest{address, version}.prioritize())

	var after parcelView
	if err := answer.Read(http.StatusOK, &after); err != nil {
		return err
	}

	if after.Priority != 9 || after.Label != before.Label || answer.Headers.Get("ETag") == version {
		return answer.Wrong("expected the priority 9, the label %q and another ETag than %s", before.Label, version)
	}

	return witness.API().Get(ctx, address).CheckHeader("ETag", answer.Headers.Get("ETag"))
}

func asksForTheVersion(ctx context.Context, witness Witness) error {
	address, _, err := register(ctx, witness.API())
	if err != nil {
		return err
	}

	answer := witness.API().Send(ctx, versionedRequest{address, ""}.prioritize())
	if err := answer.RefusesWith(http.StatusPreconditionRequired, "version_required"); err != nil {
		return err
	}

	return witness.API().
		Send(ctx, versionedRequest{address, ""}.remove()).
		RefusesWith(http.StatusPreconditionRequired, "version_required")
}

func refusesAnOldVersion(ctx context.Context, witness Witness) error {
	address, _, err := register(ctx, witness.API())
	if err != nil {
		return err
	}

	old := witness.API().Get(ctx, address).Headers.Get("ETag")
	if err := witness.API().Post(ctx, address+"/weighings", `{"grams":5}`).Is(http.StatusOK); err != nil {
		return err
	}

	changed := witness.API().Send(ctx, versionedRequest{address, old}.prioritize())
	if err := isOldVersion(changed); err != nil {
		return err
	}

	removed := witness.API().Send(ctx, versionedRequest{address, old}.remove())
	if err := isOldVersion(removed); err != nil {
		return err
	}

	return hasGrams(ctx, witness.API(), address, 5)
}

func hasGrams(ctx context.Context, client api.Client, address string, expected int) error {
	parcel, err := readParcel(ctx, client, address)
	if err != nil {
		return err
	}

	if parcel.Grams != expected {
		return fmt.Errorf("the parcel has %d grams, expected %d", parcel.Grams, expected)
	}

	return nil
}

func letsOneCallerWin(ctx context.Context, witness Witness) error {
	address, _, err := register(ctx, witness.API())
	if err != nil {
		return err
	}

	version := witness.API().Get(ctx, address).Headers.Get("ETag")
	answers := atOnce(10, func() api.Answer {
		return witness.API().Send(ctx, versionedRequest{address, version}.prioritize())
	})

	changed, err := countOf(answers, http.StatusOK, http.StatusPreconditionFailed)
	if err != nil {
		return err
	}

	if changed != 1 {
		return fmt.Errorf("%d callers changed the same version, expected 1", changed)
	}

	return checkEachWithStatus(answers, http.StatusPreconditionFailed, isOldVersion)
}

func isOldVersion(answer api.Answer) error {
	return answer.RefusesWith(http.StatusPreconditionFailed, "conflict")
}

func losesNoChange(ctx context.Context, witness Witness) error {
	address, _, err := register(ctx, witness.API())
	if err != nil {
		return err
	}

	answers := atOnce(20, func() api.Answer { return witness.API().Post(ctx, address+"/weighings", `{"grams":1}`) })

	weighed, err := countOf(answers, http.StatusOK, http.StatusServiceUnavailable, http.StatusConflict)
	if err != nil {
		return err
	}

	if weighed == 0 {
		return answers[0].Wrong("no change passed")
	}

	return hasGrams(ctx, witness.API(), address, weighed)
}

func removesAParcel(ctx context.Context, witness Witness) error {
	address, _, err := register(ctx, witness.API(), `"lines":[{"item":"a","quantity":2}]`)
	if err != nil {
		return err
	}

	version := witness.API().Get(ctx, address).Headers.Get("ETag")
	if err := witness.API().Send(ctx, versionedRequest{address, version}.remove()).Is(http.StatusNoContent); err != nil {
		return err
	}

	return witness.API().Get(ctx, address).RefusesWith(http.StatusNotFound, "parcel_not_found")
}
