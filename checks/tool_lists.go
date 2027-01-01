package checks

import (
	"context"
	"errors"

	"github.com/orbelhq/conformance/api"
	"github.com/orbelhq/conformance/mcp"
)

// toolPage is a part of the list: a server chooses how many tools it gives at once.
type toolPage struct {
	Tools      []mcp.Tool `json:"tools"`
	NextCursor string     `json:"nextCursor"`
}

// tools gives what the AI can choose from, in this version of the protocol.
func (a application) tools(ctx context.Context, version string) ([]mcp.Tool, error) {
	// The witness has twelve tools: a list with more pages has no end.
	const mostPages = 12

	var all []mcp.Tool

	question := mcp.ListOf(version)

	for range mostPages {
		page, err := toolPageOf(a.send(ctx, question))
		if err != nil {
			return nil, err
		}

		all = append(all, page.Tools...)

		if page.NextCursor == "" {
			return all, nil
		}

		question.Params = map[string]any{"cursor": page.NextCursor}
	}

	return nil, errors.New("the list of the tools has no end")
}

func toolPageOf(answer api.Answer) (toolPage, error) {
	var page toolPage

	return page, readResult(answer, &page)
}

// seesOnly checks the names of all the listed tools, in any order.
func (a application) seesOnly(ctx context.Context, expected ...string) error {
	return a.seesOnlyWith(ctx, mcp.July2026, expected...)
}

func (a application) seesOnlyWith(ctx context.Context, version string, expected ...string) error {
	tools, err := a.tools(ctx, version)
	if err != nil {
		return err
	}

	names := make([]string, 0, len(tools))
	for _, tool := range tools {
		names = append(names, tool.Name)
	}

	return holdsExactly("the tools", names, expected)
}
