package checks

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"

	"github.com/orbelhq/conformance/databases"
	"github.com/orbelhq/conformance/program"
)

func openFeatures() []Check {
	return []Check{
		{Says: "asks to remove a feature that has been open to everybody for 30 days, and not before",
			Rules: []string{"E19"}, Step: 4, Run: onPostgreSQLProject(asksToRemoveAnOpenFeature)},
	}
}

func asksToRemoveAnOpenFeature(ctx context.Context, own project, database *databases.Database) error {
	return errors.Join(
		own.succeeds(ctx, program.Migrate),
		own.succeeds(ctx, program.OpenPreview),
		own.ageFeatures(ctx, database, 29), own.keepsPreview(ctx),
		own.ageFeatures(ctx, database, 1), own.asksToRemovePreview(ctx),
		own.succeeds(ctx, program.OpenPreviewToTen),
		own.ageFeatures(ctx, database, 30), own.keepsPreview(ctx),
		own.succeeds(ctx, program.ClosePreview),
		own.ageFeatures(ctx, database, 30), own.keepsPreview(ctx),
		own.succeeds(ctx, program.OpenPreview), own.keepsPreview(ctx),
	)
}

// ageFeatures sends the file of the witness once, with a copy of its SQL for each day.
func (p project) ageFeatures(ctx context.Context, database *databases.Database, days int) error {
	sql, err := fs.ReadFile(os.DirFS(p.program.Directory), "ages/features.sql")
	if err != nil {
		return err
	}

	_, err = database.Run(ctx, strings.Repeat(string(sql), days))

	return err
}

func (p project) asksToRemovePreview(ctx context.Context) error {
	shown, err := p.showPreview(ctx)
	if err == nil && !strings.Contains(shown, "remove") {
		err = fmt.Errorf("the list does not ask to remove preview, open to everybody for 30 days: %.800s", shown)
	}

	return err
}

func (p project) keepsPreview(ctx context.Context) error {
	shown, err := p.showPreview(ctx)
	if err == nil && strings.Contains(shown, "remove") {
		err = fmt.Errorf("the list asks to remove preview, not open to everybody for 30 days: %.800s", shown)
	}

	return err
}

// showPreview gives the list of the features in lower case: the word `remove` can start a sentence.
func (p project) showPreview(ctx context.Context) (string, error) {
	shown, err := p.program.Run(ctx, p.settings, program.ShowFeatures)
	if err != nil {
		return "", err
	}

	if shown.Code != 0 || !strings.Contains(shown.Text, "preview") {
		return "", fmt.Errorf("the list does not show preview, exit status %d: %.800s", shown.Code, shown.Text)
	}

	return strings.ToLower(shown.Text), nil
}
