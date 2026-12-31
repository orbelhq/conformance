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

	checkTheErrorOfAWrongStatement(t, database)

	if address := database.AddressOnHost("example.test"); !strings.HasPrefix(address, "postgresql://postgres:") ||
		!strings.Contains(address, "@example.test:") {
		t.Errorf("the address is %s", address)
	}
}

func checkTheErrorOfAWrongStatement(t *testing.T, database *databases.Database) {
	t.Helper()

	_, err := database.Run(t.Context(), "SELECT nothing;")
	if err == nil {
		t.Fatal("a wrong statement gives no error")
	}

	for _, expected := range []string{"exit status 3", `column "nothing" does not exist`} {
		if !strings.Contains(err.Error(), expected) {
			t.Errorf("the error does not say %q: %v", expected, err)
		}
	}
}
