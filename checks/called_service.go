package checks

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"time"
)

// lostAnswer is not a status: the service receives the call, then closes the connection.
const lostAnswer = 0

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
	// retryAfter is in seconds.
	retryAfter string
	// location is the address of a redirection.
	location string
}

type receivedCall struct {
	at      time.Time
	method  string
	headers http.Header
	content sentContent
	body    string
	// status is what the service answered.
	status int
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

// willAskToWait gives a Retry-After with each answer.
func (s *calledService) willAskToWait(seconds string) *calledService {
	s.mutex.Lock()
	defer s.mutex.Unlock()

	s.next.retryAfter = seconds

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
	call := receivedCall{at: time.Now(), method: request.Method, headers: request.Header.Clone()}
	call.content, call.body = readContent(request)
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

	if p.retryAfter != "" {
		answer.Header().Set("Retry-After", p.retryAfter)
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

	planned := s.next
	planned.status = s.statuses[0]
	call.status = planned.status
	s.received = append(s.received, call)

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

func (s *calledService) receivedAtLeast(least int) error {
	if count := len(s.calls()); count < least {
		return fmt.Errorf("the service received %d calls, expected at least %d", count, least)
	}

	return nil
}

// startCalledServices also gives the address of each service.
func startCalledServices(count int) (services []*calledService, hosts []string) {
	for range count {
		service := startCalledService()
		services, hosts = append(services, service), append(hosts, service.Listener.Addr().String())
	}

	return services, hosts
}

func closeAll(services []*calledService) {
	for _, service := range services {
		service.Close()
	}
}
