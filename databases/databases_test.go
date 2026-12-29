package databases_test

import (
	"strings"
	"testing"

	"github.com/orbelhq/conformance/databases"
)

func TestStartsAnEmptyDatabaseThatAnswers(t *testing.T) {
	t.Parallel()

	database, err := databases.PostgreSQL("postgres:18").Start(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	defer func() {
		if err := database.Stop(t.Context()); err != nil {
			t.Error(err)
		}
	}()

	if answer, err := database.Run(t.Context(), "SELECT 40 + 2;"); err != nil || answer != "42" {
		t.Errorf("the answer is %q, with the error %v", answer, err)
	}

	if _, err := database.Run(t.Context(), "SELECT nothing;"); err == nil {
		t.Error("a wrong statement gives no error")
	}

	if address := database.AddressOnHost("example.test"); !strings.HasPrefix(address, "postgresql://postgres:") ||
		!strings.Contains(address, "@example.test:") {
		t.Errorf("the address is %s", address)
	}
}
