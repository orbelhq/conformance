package program

import (
	"context"
	"errors"
	"io"
	"os"
)

// commandOutput is a command of the program, and where its standard output goes.
type commandOutput struct {
	command Command
	stdout  io.Writer
	output  *Output
	release func() error
}

func keptOutput(command Command) commandOutput {
	output := &Output{}

	return commandOutput{command: command, stdout: output, output: output, release: func() error { return nil }}
}

// BrokenOutput is a standard output that takes no line.
type BrokenOutput int

const (
	// Blocked is an output that nobody reads.
	Blocked BrokenOutput = iota
	// Closed is an output whose reader left.
	Closed
	// Full is a disk without any place left.
	Full
)

// ServeInto starts the API with a standard output that is broken from the first line.
func (p Program) ServeInto(ctx context.Context, broken BrokenOutput) (*Server, error) {
	prepared, err := p.prepareAndMigrate(ctx, nil)
	if err != nil {
		return nil, err
	}

	to, err := broken.open()
	if err != nil {
		return nil, errors.Join(err, prepared.clean())
	}

	return prepared.serve(ctx, to)
}

func (b BrokenOutput) open() (commandOutput, error) {
	if b == Full {
		file, err := os.OpenFile("/dev/full", os.O_WRONLY, 0)

		return commandOutput{command: Serve, stdout: file, output: &Output{}, release: file.Close}, err
	}

	reader, writer, err := os.Pipe()
	if err != nil {
		return commandOutput{}, err
	}

	if b == Closed {
		return commandOutput{command: Serve, stdout: writer, output: &Output{}, release: writer.Close}, reader.Close()
	}

	release := func() error { return errors.Join(writer.Close(), reader.Close()) }

	return commandOutput{command: Serve, stdout: writer, output: &Output{}, release: release}, nil
}
