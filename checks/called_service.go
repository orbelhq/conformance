package checks

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
)

const (
	callsAddress     = "/v1/calls"
	longCallsAddress = "/v1/long-calls"
	// lostAnswer is not a status: the service receives the call, then closes the connection.
	lostAnswer = 0
)

// calledService is a service of the suite that the witness calls. It keeps each call.
type calledService struct {
	*httptest.Server

	mutex    sync.Mutex
	received []receivedCall
	statuses []int
	next     plannedAnswer
}

// plannedAnswer is what the service answers to one call.
type plannedAnswer struct {
	status int
	body   string
	wait   time.Duration
	// location is the address of a redirection.
	location string
}

type receivedCall struct {
	method  string
	headers http.Header
	content sentContent
}

func startCalledService() *calledService {
	service := &calledService{statuses: []int{http.StatusOK}}
	service.Server = httptest.NewServer(http.HandlerFunc(service.receive))

	return service
}

// willAnswerStatuses says the statuses of the next calls, in order. The last one stays.
func (s *calledService) willAnswerStatuses(statuses ...int) *calledService {
	s.mutex.Lock()
	defer s.mutex.Unlock()

	s.statuses = statuses

	return s
}

// willAnswerBody is the body of the next answers.
func (s *calledService) willAnswerBody(body string) *calledService {
	s.mutex.Lock()
	defer s.mutex.Unlock()

	s.next.body = body

	return s
}

// willRedirect gives another address with each answer.
func (s *calledService) willRedirect(address string) *calledService {
	s.mutex.Lock()
	defer s.mutex.Unlock()

	s.next.location = address

	return s
}

// willWait makes each answer late.
func (s *calledService) willWait(wait time.Duration) *calledService {
	s.mutex.Lock()
	defer s.mutex.Unlock()

	s.next.wait = wait

	return s
}

func (s *calledService) receive(answer http.ResponseWriter, request *http.Request) {
	call := receivedCall{request.Method, request.Header.Clone(), readContent(request)}
	planned := s.keep(call)

	if sleep(request.Context(), planned.wait) != nil {
		return
	}

	if planned.status == lostAnswer {
		closeConnection(answer)

		return
	}

	planned.send(answer)
}

// closeConnection says nothing when it fails: the check then receives another answer than the one it expects.
func closeConnection(answer http.ResponseWriter) {
	connection, _, err := http.NewResponseController(answer).Hijack()
	if err == nil {
		err = connection.Close()
	}

	if err != nil {
		answer.WriteHeader(http.StatusTeapot)
	}
}

func (p plannedAnswer) send(answer http.ResponseWriter) {
	answer.Header().Set("Content-Type", "application/json")

	if p.location != "" {
		answer.Header().Set("Location", p.location)
	}

	answer.WriteHeader(p.status)

	// The caller can have left: the check sees it in what the caller answers.
	if _, err := answer.Write([]byte(p.body)); err != nil {
		return
	}
}

// keep notes a call, and gives the answer that was planned for it.
func (s *calledService) keep(call receivedCall) plannedAnswer {
	s.mutex.Lock()
	defer s.mutex.Unlock()

	s.received = append(s.received, call)

	planned := s.next
	planned.status = s.statuses[0]

	if len(s.statuses) > 1 {
		s.statuses = s.statuses[1:]
	}

	return planned
}

func (s *calledService) calls() []receivedCall {
	s.mutex.Lock()
	defer s.mutex.Unlock()

	return slices.Clone(s.received)
}

func (s *calledService) receivedExactly(expected int) error {
	if count := len(s.calls()); count != expected {
		return fmt.Errorf("the service received %d calls, expected %d", count, expected)
	}

	return nil
}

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

func privateHosts(hosts ...string) program.Settings {
	return program.Settings{"ALLOWED_PRIVATE_HOSTS": strings.Join(hosts, ",")}
}

func onCallingServerWith(
	settings func(hosts ...string) program.Settings, services int, run func(context.Context, callingServer) error,
) func(context.Context, Witness) error {
	return func(ctx context.Context, witness Witness) error {
		opened := make([]*calledService, services)
		hosts := make([]string, services)

		for number := range opened {
			opened[number] = startCalledService()
			defer opened[number].Close()

			hosts[number] = opened[number].Listener.Addr().String()
		}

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
