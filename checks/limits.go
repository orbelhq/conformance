package checks

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/orbelhq/conformance/api"
)

// A megabyte is 1,000,000 bytes for some, and 1,048,576 for others. Both keep these two promises.
const (
	megabyte     = 1_000_000
	overMegabyte = 1<<20 + 1
)

func limits() []Check {
	return []Check{
		{Says: "accepts a body of 1 MB and refuses a bigger one", Rules: []string{"H17", "P5", "H25"}, Step: 3, Run: limitsTheBody},
		{Says: "lets one address receive more", Rules: []string{"P22", "H17"}, Step: 3, Run: letsAnAddressReceiveMore},
		{Says: "refuses a body that is announced too big, before it comes", Rules: []string{"M2", "H17"}, Step: 3, Run: refusesBeforeReading},
		{Says: "limits a text that says nothing to 10,000 characters", Rules: []string{"H17"}, Step: 3, Run: limitsAText},
		{Says: "limits a list that says nothing to 1,000 items", Rules: []string{"H17"}, Step: 3, Run: limitsAList},
		{Says: "names 100 wrong fields at most", Rules: []string{"H17"}, Step: 3, Run: limitsTheFaults},
	}
}

// padded adds spaces: they weigh, and change nothing.
func padded(body string, size int) string {
	return body + strings.Repeat(" ", size-len(body))
}

func limitsTheBody(ctx context.Context, bench Bench) error {
	if err := bench.API().Post(ctx, visits, padded(aVisit(), megabyte)).Is(http.StatusCreated); err != nil {
		return err
	}

	return bench.API().Post(ctx, visits, padded(aVisit(), overMegabyte)).RefusesWith(http.StatusRequestEntityTooLarge, "too_large")
}

func letsAnAddressReceiveMore(ctx context.Context, bench Bench) error {
	note := `{"title":"long"}`
	if err := bench.API().Post(ctx, noteCounts, padded(note, 5*megabyte)).Is(http.StatusOK); err != nil {
		return err
	}

	return bench.API().Post(ctx, noteCounts, padded(note, 5*overMegabyte)).RefusesWith(http.StatusRequestEntityTooLarge, "too_large")
}

func refusesBeforeReading(ctx context.Context, bench Bench) error {
	return each(map[string]string{
		"413": "POST " + visits,
		"404": "POST " + unknownPlace,
	}, func(line string) error {
		status, err := bench.API().Announce(ctx, line, 50*megabyte)
		if err != nil {
			return err
		}

		expected := map[string]int{"POST " + visits: http.StatusRequestEntityTooLarge, "POST " + unknownPlace: http.StatusNotFound}[line]
		if status != expected {
			return fmt.Errorf("the status is %d, expected %d", status, expected)
		}

		return nil
	})
}

func limitsAText(ctx context.Context, bench Bench) error {
	send := func(length int) api.Answer {
		return bench.API().Post(ctx, noteCounts, "{"+field("title", strings.Repeat("é", length))+"}")
	}

	answer := send(10_000)

	var count struct {
		TitleLength int `json:"titleLength"`
	}
	if err := answer.Read(http.StatusOK, &count); err != nil {
		return err
	}

	if count.TitleLength != 10_000 {
		return answer.Wrong("titleLength is %d, expected 10000", count.TitleLength)
	}

	return send(10_001).Blames("title: wrong_length")
}

func limitsAList(ctx context.Context, bench Bench) error {
	send := func(length int) api.Answer {
		phones := strings.TrimSuffix(strings.Repeat(`"+33612345678",`, length), ",")

		return bench.API().Post(ctx, visits, `{"startsAt":"2027-01-05T10:00:00Z","phones":[`+phones+`]}`)
	}

	if err := send(1_000).Is(http.StatusCreated); err != nil {
		return err
	}

	return send(1_001).Blames("phones: wrong_length")
}

func limitsTheFaults(ctx context.Context, bench Bench) error {
	phones := strings.TrimSuffix(strings.Repeat(`"06",`, 150), ",")
	answer := bench.API().Post(ctx, visits, `{"startsAt":"2027-01-05T10:00:00Z","phones":[`+phones+`]}`)

	problem, err := answer.Problem(http.StatusUnprocessableEntity)
	if err != nil {
		return err
	}

	if len(problem.Errors) != 100 {
		return answer.Wrong("%d faults, expected 100", len(problem.Errors))
	}

	return nil
}
