package checks

import (
	"fmt"
	"net/http/httptest"

	"github.com/orbelhq/conformance/program"
	"github.com/orbelhq/conformance/sentry"
)

// failureService is a service of the suite that receives the failures.
type failureService struct {
	sentry.Receiver

	server *httptest.Server
}

func startFailureService() *failureService {
	var service failureService

	service.server = httptest.NewServer(&service)

	return &service
}

func (s *failureService) settings() program.Settings {
	host := s.server.Listener.Addr().String()

	return program.Settings{"SENTRY_DSN": sentry.DSN(host), "ALLOWED_PRIVATE_HOSTS": host}
}

// count those that arrived and hold this message.
func (s *failureService) count(message string) (int, error) {
	reports, err := s.Reports()
	count := 0

	for _, report := range reports {
		count += report.Count(message)
	}

	return count, err
}

func (s *failureService) receivedExactly(expected int) error {
	count, err := s.count("")
	if err == nil && count != expected {
		err = fmt.Errorf("%d failures were sent, expected %d", count, expected)
	}

	return err
}
