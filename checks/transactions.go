package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
)

func transactions() []Check {
	return []Check{
		{Says: "stores nothing of an action that fails after it saved",
			Rules: []string{"T1", "T12"}, Step: 4, Run: storesNothingOfAFailure},
		{Says: "refuses an action that changes two things, and stores none",
			Rules: []string{"C5"}, Step: 4, Run: refusesTwoThings},
		{Says: "refuses to write during a read", Rules: []string{"D2", "T1"}, Step: 4, Run: refusesToWriteInARead},
		{Says: "ends the action of a caller that left",
			Rules: []string{"T6"}, Step: 4, Run: onServer(nil, finishesWithoutItsCaller)},
		{Says: "keeps a unique thing unique when ten callers create it together",
			Rules: []string{"T13"}, Step: 4, Run: keepsATrackingNumberUnique},
		{Says: "answers 503 after 5 seconds behind a lock, and still reads",
			Rules: []string{"T12", "T10", "H25"}, Step: 4, Run: onServer(nil, stopsWaitingForALock)},
	}
}

func isParcelOpen(ctx context.Context, client api.Client, address string) error {
	parcel, err := readParcel(ctx, client, address)
	if err != nil {
		return err
	}

	if parcel.Status != "open" {
		return fmt.Errorf("the parcel is %s: the action failed, and its change is stored", parcel.Status)
	}

	return nil
}

func storesNothingOfAFailure(ctx context.Context, witness Witness) error {
	address, _, err := register(ctx, witness.API())
	if err != nil {
		return err
	}

	answer := witness.API().Post(ctx, address+"/breakages", "")
	if err := answer.RefusesWith(http.StatusInternalServerError, "internal"); err != nil {
		return err
	}

	return isParcelOpen(ctx, witness.API(), address)
}

func refusesTwoThings(ctx context.Context, witness Witness) error {
	first, _, err := register(ctx, witness.API())
	if err != nil {
		return err
	}

	second, other, err := register(ctx, witness.API())
	if err != nil {
		return err
	}

	answer := witness.API().Post(ctx, first+"/pairs", "{"+field("otherParcelId", other.ID)+"}")
	if err := answer.RefusesWith(http.StatusInternalServerError, "internal"); err != nil {
		return err
	}

	return errors.Join(hasGrams(ctx, witness.API(), first, 0), hasGrams(ctx, witness.API(), second, 0))
}

func refusesToWriteInARead(ctx context.Context, witness Witness) error {
	address, _, err := register(ctx, witness.API())
	if err != nil {
		return err
	}

	answer := witness.API().Get(ctx, address+"/changing-reads")
	if err := answer.RefusesWith(http.StatusInternalServerError, "internal"); err != nil {
		return err
	}

	return hasGrams(ctx, witness.API(), address, 0)
}

func finishesWithoutItsCaller(ctx context.Context, server *program.Server) error {
	client := api.Client{Address: server.Address}

	address, _, err := register(ctx, client)
	if err != nil {
		return err
	}

	impatient, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()

	if answer := client.Post(impatient, address+"/weighings", `{"grams":5,"seconds":3}`); answer.Failure() == nil {
		return answer.Wrong("the answer came before the end of the action")
	}

	time.Sleep(4 * time.Second)

	return hasGrams(ctx, client, address, 5)
}

func keepsATrackingNumberUnique(ctx context.Context, witness Witness) error {
	body := parcelBody(field("label", "Books"))
	answers := atOnce(10, func() api.Answer { return witness.API().Post(ctx, parcels, body) })

	created, err := countOf(answers, http.StatusCreated, http.StatusConflict)
	if err != nil {
		return err
	}

	if created != 1 {
		return fmt.Errorf("%d parcels have the same number, expected 1", created)
	}

	return errors.Join(
		checkEachWithStatus(answers, http.StatusConflict, isAlreadyRegistered),
		isAlreadyRegistered(witness.API().Post(ctx, parcels, body)),
	)
}

func isAlreadyRegistered(answer api.Answer) error {
	return answer.RefusesWith(http.StatusConflict, "parcel_already_registered")
}

func stopsWaitingForALock(ctx context.Context, server *program.Server) error {
	client := api.Client{Address: server.Address}

	address, _, err := register(ctx, client)
	if err != nil {
		return err
	}

	holder := make(chan error, 1)

	go func() {
		holder <- client.Post(ctx, address+"/weighings", `{"grams":5,"seconds":12}`).Is(http.StatusOK)
	}()

	time.Sleep(time.Second)

	started := time.Now()
	read := hasGrams(ctx, client, address, 0)

	if waited := time.Since(started); waited > 2*time.Second {
		read = errors.Join(read, fmt.Errorf("a read waited %s behind the lock", waited))
	}

	return errors.Join(
		read,
		refusesAsBusyAfterFiveSeconds(func() api.Answer { return client.Post(ctx, address+"/weighings", `{"grams":1}`) }),
		<-holder,
		hasGrams(ctx, client, address, 5),
	)
}

// refusesAsBusyAfterFiveSeconds expects a refusal after the 5 seconds that a request can wait.
func refusesAsBusyAfterFiveSeconds(ask func() api.Answer) error {
	started := time.Now()

	answer := ask()
	if err := errors.Join(
		answer.RefusesWith(http.StatusServiceUnavailable, "busy"),
		headerContains(answer, "X-Request-Id", answer.RequestID),
	); err != nil {
		return err
	}

	if answer.Headers.Get("Retry-After") == "" {
		return answer.Wrong("Retry-After is missing")
	}

	if waited := time.Since(started); waited < 4*time.Second || waited > 5*time.Second+toleratedDelay {
		return fmt.Errorf("the wait lasted %s, expected 5s", waited)
	}

	return nil
}
