package checks

import (
	"context"
	"crypto/rand"
	"errors"
	"net/http"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/metrics"
	"github.com/orbelhq/conformance/program"
)

// labelsOfMetrics gives the names of the labels of each metric that a request can change.
func labelsOfMetrics() map[string][]string {
	ofRequest := []string{"http_request_method", "http_route", "http_response_status_code"}

	return map[string][]string{
		requestDuration + "_count":                     ofRequest,
		requestDuration + "_sum":                       ofRequest,
		requestDuration + "_bucket":                    append(ofRequest, "le"),
		"http_server_step_duration_seconds_count":      {"http_route", "step"},
		"http_server_step_duration_seconds_sum":        {"http_route", "step"},
		"db_client_operation_duration_seconds_count":   {"db_system_name", "db_operation_name"},
		"db_client_connection_count":                   {"db_client_connection_state"},
		"db_client_connection_wait_time_seconds_count": {},
		"log_lines_total":                              {"level"},
		"log_dropped_total":                            {"level"},
		"process_resident_memory_bytes":                {},
		"process_cpu_seconds_total":                    {},
	}
}

func hasLabelsOfTheRules(ctx context.Context, server *program.Server) error {
	client := api.Client{Address: server.Address}

	if _, _, err := register(ctx, client); err != nil {
		return err
	}

	return askUntilRight(ctx, func() error {
		page, err := metrics.Read(ctx, server.Metrics)
		if err != nil {
			return err
		}

		var failures []error

		for metric, labels := range labelsOfMetrics() {
			if len(page.All(metric, nil)) == 0 {
				failures = append(failures, errors.New("no series has the name "+metric))
			}

			failures = append(failures, page.HasOnlyLabels(metric, labels...))
		}

		return errors.Join(failures...)
	})
}

// askWithNewTexts puts a new text wherever a caller can, and gives what no label may hold.
func askWithNewTexts(ctx context.Context, client api.Client) ([]string, error) {
	text := rand.Text()

	var parcel parcelView

	err := client.Post(ctx, parcels, parcelBody(field("label", text))).Read(http.StatusCreated, &parcel)
	known := client.Get(ctx, parcels+"/"+parcel.ID)

	return []string{text, parcel.ID, known.RequestID}, errors.Join(
		err,
		known.Is(http.StatusOK),
		client.Get(ctx, "/v1/"+text).Refuses(http.StatusNotFound),
		client.Get(ctx, countries+text).Refuses(http.StatusUnprocessableEntity),
	)
}

// hidesCallersFromLabels sends verbs that each language can read, but that no route of a project can have.
func hidesCallersFromLabels(ctx context.Context, server *program.Server) error {
	const unknownAddresses = 3

	client := api.Client{Address: server.Address}
	verbs := []string{"PROPFIND", "MKCOL"}

	var (
		sent     []string
		failures []error
	)

	for range unknownAddresses {
		texts, err := askWithNewTexts(ctx, client)

		sent, failures = append(sent, texts...), append(failures, err)
	}

	for _, verb := range verbs {
		failures = append(failures, client.Send(ctx, api.Request{Method: verb, Path: countries + "FR"}).Failure())
	}

	return errors.Join(append(failures, askUntilRight(ctx, func() error {
		page, err := metrics.Read(ctx, server.Metrics)

		return errors.Join(
			err,
			page.HidesFromLabels(append(sent, verbs...)...),
			page.Is(unknownAddresses, requestDuration+"_count", metrics.Labels{"http_response_status_code": "404"}),
			page.Is(float64(len(verbs)), requestDuration+"_count", metrics.Labels{"http_request_method": "_OTHER"}),
		)
	}))...)
}
