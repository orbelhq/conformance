package checks

import (
	"fmt"
	"math"
	"slices"
	"strconv"

	"github.com/orbelhq/conformance/metrics"
)

func hasRequestBuckets(page metrics.Page, duration string, labels metrics.Labels) error {
	err := hasBuckets(
		page.All(duration+"_bucket", labels),
		[]float64{0.005, 0.01, 0.025, 0.05, 0.075, 0.1, 0.25, 0.5, 0.75, 1, 2.5, 5, 7.5, 10, math.Inf(1)},
	)
	if err != nil {
		return fmt.Errorf("%s: %w", duration, err)
	}

	return nil
}

func hasDatabaseBuckets(page metrics.Page, duration string, labels metrics.Labels) error {
	err := hasBuckets(
		page.All(duration+"_bucket", labels),
		[]float64{0.001, 0.0025, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, math.Inf(1)},
	)
	if err != nil {
		return fmt.Errorf("%s: %w", duration, err)
	}

	return nil
}

// hasBuckets wants the smallest one first: the format of Prometheus asks for it.
func hasBuckets(buckets []metrics.Series, expected []float64) error {
	found := make([]float64, 0, len(buckets))

	for _, bucket := range buckets {
		limit, err := strconv.ParseFloat(bucket.Labels["le"], 64)
		if err != nil {
			return fmt.Errorf("the bucket %v has no limit: %w", bucket, err)
		}

		found = append(found, limit)
	}

	if !slices.Equal(found, expected) {
		return fmt.Errorf("the buckets are %v, expected %v", found, expected)
	}

	return nil
}
