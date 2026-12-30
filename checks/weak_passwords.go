package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/orbelhq/conformance/commonpasswords"
)

func refusesWrongLengths(ctx context.Context, _ accountServer, member user) error {
	const shortest, longest = 12, 128

	var failures []error

	for _, password := range []string{"", strings.Repeat("é", shortest-1), strings.Repeat("é", longest+1)} {
		failures = append(failures, member.cannotChangePasswordTo(ctx, password))
	}

	for _, length := range []int{shortest, longest} {
		changed, err := member.replacePassword(ctx, string([]rune(strings.Repeat("ab7é", length))[:length]))
		failures = append(failures, err)
		member = changed
	}

	return errors.Join(failures...)
}

func (u user) cannotChangePasswordTo(ctx context.Context, password string) error {
	return u.changePassword(ctx, password).RefusesWith(http.StatusUnprocessableEntity, "weak_password")
}

// commonPasswords cuts the list in four checks, because the core verifies the current password at each try.
func commonPasswords() []Check {
	const size = 303

	var all []Check

	for part := range slices.Chunk(commonpasswords.All(), size) {
		first := len(all)*size + 1
		all = append(all, Check{
			Says:  fmt.Sprintf("refuses the common passwords %d to %d of the list", first, first+len(part)-1),
			Rules: []string{"J4"}, Step: 6, Run: onAccountServer(nil, withMember(refusesEach(part))),
		})
	}

	return all
}

func refusesEach(passwords []string) func(context.Context, accountServer, user) error {
	return func(ctx context.Context, _ accountServer, member user) error {
		var failures []error

		for _, password := range passwords {
			if err := member.cannotChangePasswordTo(ctx, password); err != nil {
				failures = append(failures, fmt.Errorf("%q: %w", password, err))
			}
		}

		return errors.Join(failures...)
	}
}

// refusesOtherCapitalLetters adds some to the passwords of the list, and takes away the ones that it has.
func refusesOtherCapitalLetters(ctx context.Context, server accountServer, member user) error {
	tried := []string{"QWERTY123456", "Qwerty123456", "ЙЦУКЕНГШЩЗХЪ"}

	for _, password := range commonpasswords.All() {
		if lower := strings.ToLower(password); lower != password {
			tried = append(tried, lower)
		}
	}

	return refusesEach(tried)(ctx, server, member)
}
