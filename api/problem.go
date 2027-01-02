package api

import (
	"encoding/json"
	"net/http"
	"regexp"
	"slices"
)

// Problem is an error in the format of RFC 9457.
type Problem struct {
	Type   string  `json:"type"`
	Title  string  `json:"title"`
	Status int     `json:"status"`
	Code   string  `json:"code"`
	Detail string  `json:"detail"`
	Errors []Fault `json:"errors"`
}

// Fault is one wrong field.
type Fault struct {
	Field   string `json:"field"`
	Code    string `json:"code"`
	Message string `json:"message"`
	Min     *int   `json:"min"`
	Max     *int   `json:"max"`

	// Choices are the values that the field accepts, when it accepts a few only.
	Choices []any `json:"choices"`
}

// Problem checks that the answer is an error with this status, and that its shape is the one of every error (H8).
func (a Answer) Problem(status int) (Problem, error) {
	var problem Problem

	if err := a.Is(status); err != nil {
		return problem, err
	}

	if err := a.hasType("application/problem+json"); err != nil {
		return problem, err
	}

	if err := json.Unmarshal([]byte(a.Body), &problem); err != nil {
		return problem, a.Wrong("the problem is not JSON: %w", err)
	}

	return problem, a.checkProblem(problem)
}

// Refuses checks that the answer is an error with this status.
func (a Answer) Refuses(status int) error {
	_, err := a.Problem(status)

	return err
}

// RefusesWith checks that the answer is an error with this status and this code.
func (a Answer) RefusesWith(status int, code string) error {
	problem, err := a.Problem(status)
	if err != nil {
		return err
	}

	if problem.Code != code {
		return a.Wrong("the code is %q, expected %q", problem.Code, code)
	}

	return nil
}

// Blames checks that the answer is a 422 that names each of these fields, as `field: code`, and no other.
func (a Answer) Blames(expected ...string) error {
	problem, err := a.Problem(http.StatusUnprocessableEntity)
	if err != nil {
		return err
	}

	if problem.Code != "invalid_input" {
		return a.Wrong("the code is %q, expected invalid_input", problem.Code)
	}

	found := make([]string, 0, len(problem.Errors))

	for _, fault := range problem.Errors {
		if fault.Message == "" {
			return a.Wrong("the fault of %s has no message", fault.Field)
		}

		found = append(found, fault.Field+": "+fault.Code)
	}

	slices.Sort(found)
	slices.Sort(expected)

	if !slices.Equal(found, expected) {
		return a.Wrong("the faults are %q, expected %q", found, expected)
	}

	return nil
}

func (a Answer) checkProblem(problem Problem) error {
	switch {
	case problem.Type != "about:blank":
		return a.Wrong("type is %q, expected about:blank", problem.Type)
	case problem.Title != title(problem.Status):
		return a.Wrong("title is %q, expected %q", problem.Title, title(problem.Status))
	case problem.Status != a.Status:
		return a.Wrong("status is %d in the body and %d in the answer", problem.Status, a.Status)
	case problem.Detail == "":
		return a.Wrong("detail is missing")
	case !regexp.MustCompile(`^[a-z][a-z0-9]*(_[a-z0-9]+)*$`).MatchString(problem.Code):
		return a.Wrong("code is %q, expected words such as order_already_shipped", problem.Code)
	}

	return nil
}

// title is the name that RFC 9110 gives to a status. Go keeps older names for two of them.
func title(status int) string {
	switch status {
	case http.StatusRequestEntityTooLarge:
		return "Content Too Large"
	case http.StatusUnprocessableEntity:
		return "Unprocessable Content"
	default:
		return http.StatusText(status)
	}
}
