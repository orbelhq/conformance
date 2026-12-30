package checks

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/program"
)

const (
	slowCheckpoints = "/v1/slow-checkpoints"
	slowBody        = `{"outcome":"slow"}`
	// slowPart is a little less than the 600 ms that the action waits, and its middleware too: a timer can end early.
	slowPart = 550 * time.Millisecond
	// slowRequest is the duration from which a request writes the time of its steps.
	slowRequest = 500 * time.Millisecond
)

func stepDurations() []Check {
	return []Check{
		{Says: "writes how long each step took on the line of a request of 500 ms or more, and of no other",
			Rules: []string{"Y12", "O3"}, Step: 6, Run: onCheckpointServer(nil, writesStepDurations)},
		{Says: "measures each step of each route",
			Rules: []string{"Y12"}, Step: 9, Run: onCheckpointServer(nil, exposesStepMetrics)},
		{Says: "writes once how long each step of its start took",
			Rules: []string{"Y12"}, Step: 6,
			Run: onNewSQLiteServer(program.Settings{"ENVIRONMENT": "local"}, writesStartDurations)},
	}
}

func stepNames() []string {
	return []string{
		"route", "caller", "default_limit", "middlewares", "guards", "input", "route_limits", "transaction", "action",
		"response", "send",
	}
}

func startStepNames() []string {
	return []string{"logs", "settings", "discovery", "assembly", "checks", "listen"}
}

func writesStartDurations(ctx context.Context, server *program.Server) error {
	if err := stopsAtOnce(ctx, server); err != nil {
		return err
	}

	lines, err := server.Output.Lines()
	if err != nil {
		return err
	}

	written := 0

	for _, line := range lines {
		durations, err := stepDurationsOf(line, startStepNames())
		if err != nil {
			return err
		}

		if len(durations) > 0 && len(durations) < len(startStepNames()) {
			return fmt.Errorf("a step of the start has no duration: %v", line)
		}

		if len(durations) > 0 && slices.Max(slices.Collect(maps.Values(durations))) == 0 {
			return fmt.Errorf("the start took no time: %v", line)
		}

		written += len(durations) / len(startStepNames())
	}

	if written != 1 {
		return fmt.Errorf("%d lines say how long each step of the start took, expected 1", written)
	}

	return nil
}

func writesStepDurations(ctx context.Context, server checkpointServer) error {
	witness := Witness{Server: server.process}

	fast, fastErr := requestLine(ctx, witness, server.post(ctx, checkpoints, done))
	slow, slowErr := requestLine(ctx, witness, server.post(ctx, slowCheckpoints, slowBody))

	if err := errors.Join(fastErr, slowErr, saysNothingWhenFast(fast)); err != nil {
		return err
	}

	durations, err := stepDurationsOf(slow, stepNames())
	if err != nil {
		return err
	}

	return errors.Join(
		waitedOnlyWhereItSlept(durations),
		stepsAddUpTo(durations, slow["duration_ms"]),
	)
}

// saysNothingWhenFast accepts the durations of a request that a busy machine made slow.
func saysNothingWhenFast(line program.Line) error {
	durations, err := stepDurationsOf(line, stepNames())
	if err != nil {
		return err
	}

	duration, isNumber := line["duration_ms"].(float64)
	if len(durations) > 0 && (!isNumber || duration < float64(slowRequest.Milliseconds())) {
		return fmt.Errorf("a fast request says how long its steps took: %v", line)
	}

	return nil
}

// stepDurationsOf reads the fields such as `orbel.step.action_ms`, and refuses a step that the rules do not name.
func stepDurationsOf(line program.Line, steps []string) (map[string]float64, error) {
	durations := map[string]float64{}

	for name, value := range line {
		step, isStep := strings.CutPrefix(name, "orbel.step.")
		if !isStep {
			continue
		}

		step, isDuration := strings.CutSuffix(step, "_ms")
		duration, isNumber := value.(float64)

		if !isDuration || !isNumber || duration < 0 || !slices.Contains(steps, step) {
			return nil, fmt.Errorf("%s is %v, expected the duration of a step", name, value)
		}

		durations[step] = duration
	}

	return durations, nil
}

func waitedOnlyWhereItSlept(durations map[string]float64) error {
	slept := float64(slowPart.Milliseconds())

	for _, step := range stepNames() {
		isSlow := step == "action" || step == "middlewares"
		if isSlow != (durations[step] >= slept) {
			return fmt.Errorf("only the action and the middlewares waited, each one more than %s: %v", slowPart, durations)
		}
	}

	return nil
}

// stepsAddUpTo leaves a tenth of a millisecond for the rounding of each step.
func stepsAddUpTo(durations map[string]float64, total any) error {
	const rounding = 0.1

	sum := 0.0
	for _, duration := range durations {
		sum += duration
	}

	duration, isNumber := total.(float64)
	if !isNumber || math.Abs(sum-duration) > rounding*float64(len(durations)+1) {
		return fmt.Errorf("the steps last %.1f ms together, and the request %v", sum, total)
	}

	return nil
}

func exposesStepMetrics(ctx context.Context, server checkpointServer) error {
	const requests = 2

	for range requests {
		if err := server.post(ctx, slowCheckpoints, slowBody).Is(http.StatusNoContent); err != nil {
			return err
		}
	}

	last := server.post(ctx, checkpoints, done)
	if _, err := requestLine(ctx, Witness{Server: server.process}, last); err != nil {
		return err
	}

	answer := api.Client{Address: server.process.Metrics}.Get(ctx, "/metrics")
	if err := answer.Is(http.StatusOK); err != nil {
		return err
	}

	failures := make([]error, 0, len(stepNames()))

	for _, step := range stepNames() {
		count := stepMetric(answer.Body, "orbel_step_duration_seconds_count", step)
		seconds := stepMetric(answer.Body, "orbel_step_duration_seconds_sum", step)
		isSlow := step == "action" || step == "middlewares"

		if count != requests || isSlow != (seconds >= requests*slowPart.Seconds()) {
			failures = append(failures, fmt.Errorf("the step %s has a count of %v and a sum of %v s", step, count, seconds))
		}
	}

	return errors.Join(failures...)
}

// stepMetric gives the value of a metric for one step of the slow route, and -1 when it is absent.
func stepMetric(metrics, name, step string) float64 {
	const absent = -1

	for line := range strings.Lines(metrics) {
		found := regexp.MustCompile(`^(\w+)\{(.*)\} (\S+)`).FindStringSubmatch(line)
		if found == nil || found[1] != name || !strings.Contains(found[2], `http_route="`+slowCheckpoints+`"`) ||
			!strings.Contains(found[2], `step="`+step+`"`) {
			continue
		}

		if value, err := strconv.ParseFloat(found[3], 64); err == nil {
			return value
		}
	}

	return absent
}
