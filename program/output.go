package program

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
)

// lineDelay is the time that a line may take to come out after the answer.
const lineDelay = 3 * time.Second

// Output keeps everything that a program writes.
type Output struct {
	mutex  sync.Mutex
	text   bytes.Buffer
	errors stream
}

// Line is one line of the logs, read as JSON.
type Line map[string]any

// Is tells whether this line says this event, at this level.
func (l Line) Is(event, level string) bool {
	return l["event.name"] == event && l["level"] == level
}

// Write receives the standard output of the program.
func (o *Output) Write(piece []byte) (int, error) {
	o.mutex.Lock()
	defer o.mutex.Unlock()

	return o.text.Write(piece)
}

// Logs gives the whole lines of the standard output, as they were written.
func (o *Output) Logs() []string {
	o.mutex.Lock()
	defer o.mutex.Unlock()

	lines := strings.Split(o.text.String(), "\n")

	return slices.DeleteFunc(lines[:len(lines)-1], func(line string) bool { return line == "" })
}

// Text gives the standard output, then the error output.
func (o *Output) Text() string {
	return strings.Join(o.Logs(), "\n") + "\n" + o.errors.String()
}

// Excerpt gives the start of the text, short enough for a person who reads why a check failed.
func (o *Output) Excerpt() string {
	return fmt.Sprintf("%.800s", o.Text())
}

// Errors gives the error output.
func (o *Output) Errors() string {
	return o.errors.String()
}

// Lines reads each line of the logs. A line that is not a JSON object is an error.
func (o *Output) Lines() ([]Line, error) {
	var lines []Line

	for _, text := range o.Logs() {
		var line Line
		if err := json.Unmarshal([]byte(text), &line); err != nil {
			return nil, fmt.Errorf("this line of the standard output is not a JSON object: %s", text)
		}

		lines = append(lines, line)
	}

	return lines, nil
}

// WaitForRequestLines gives the lines of one request, once the line that ends it is there.
func (o *Output) WaitForRequestLines(ctx context.Context, request string) ([]Line, error) {
	limit := time.After(lineDelay)

	for {
		lines, err := o.requestLines(request)
		if err != nil {
			return nil, err
		}

		if slices.ContainsFunc(lines, isTheEnd) {
			// A line that comes too late, or twice, must be seen too.
			time.Sleep(pause)

			return o.requestLines(request)
		}

		select {
		case <-limit:
			return nil, fmt.Errorf("no http.request line with the request_id %q after %s", request, lineDelay)
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(pause):
		}
	}
}

func (o *Output) requestLines(request string) ([]Line, error) {
	lines, err := o.Lines()

	return slices.DeleteFunc(lines, func(line Line) bool { return line["request_id"] != request }), err
}

func isTheEnd(line Line) bool {
	return line["event.name"] == "http.request"
}

type stream struct {
	mutex sync.Mutex
	text  bytes.Buffer
}

func (s *stream) Write(piece []byte) (int, error) {
	s.mutex.Lock()
	defer s.mutex.Unlock()

	return s.text.Write(piece)
}

func (s *stream) String() string {
	s.mutex.Lock()
	defer s.mutex.Unlock()

	return s.text.String()
}
