package program

import (
	"context"
	"errors"
	"io"
	"os"
)

// destination is a word of the program, and where its standard output goes.
type destination struct {
	word    Word
	stdout  io.Writer
	output  *Output
	release func() error
}

func normal(word Word) destination {
	output := &Output{}

	return destination{word: word, stdout: output, output: output, release: func() error { return nil }}
}

// Broken is a standard output that takes no line.
type Broken int

const (
	// Blocked is an output that nobody reads.
	Blocked Broken = iota
	// Closed is an output whose reader left.
	Closed
	// Full is a disk without any place left.
	Full
)

// ServeInto starts the API with a standard output that is broken from the first line.
func (p Program) ServeInto(ctx context.Context, broken Broken) (*Server, error) {
	to, err := broken.open()
	if err != nil {
		return nil, err
	}

	server, err := p.launch(ctx, nil, to)
	if err != nil {
		return nil, errors.Join(err, to.release())
	}

	if err := server.waitUntilLive(ctx); err != nil {
		return nil, errors.Join(err, server.Kill())
	}

	return server, nil
}

func (b Broken) open() (destination, error) {
	if b == Full {
		file, err := os.OpenFile("/dev/full", os.O_WRONLY, 0)

		return destination{word: Serve, stdout: file, output: &Output{}, release: file.Close}, err
	}

	reader, writer, err := os.Pipe()
	if err != nil {
		return destination{}, err
	}

	if b == Closed {
		return destination{word: Serve, stdout: writer, output: &Output{}, release: writer.Close}, reader.Close()
	}

	release := func() error { return errors.Join(writer.Close(), reader.Close()) }

	return destination{word: Serve, stdout: writer, output: &Output{}, release: release}, nil
}
