package checks

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/orbelhq/conformance/program"
)

func sessionLists() []Check {
	return []Check{
		{Says: "shows the sessions of a user, with their device, their method and their dates",
			Rules: []string{"J15", "J21", "H6"}, Step: 6, Run: onAccountServer(nil, withMember(showsSessions))},
		{Says: "ends one session of the user, and never the one of somebody else",
			Rules: []string{"J15"}, Step: 6, Run: onAccountServer(nil, withMember(endsOneSession))},
		{Says: "names the method of a session after the action that opened it",
			Rules: []string{"J15"}, Step: 6, Run: onCheckpointServer(nil, namesTheMethod)},
		{Says: "opens no session in an action whose name is not the one of a sign in, and answers 500",
			Rules: []string{"J15"}, Step: 6, Run: onCheckpointServer(nil, opensNoSessionUnderAnotherName)},
	}
}

func opensNoSessionUnderAnotherName(ctx context.Context, server checkpointServer) error {
	before, err := server.user.listSessions(ctx)
	refusal := isInternalError(server.post(ctx, "/v1/entries", objectOf(field("userId", checkpointUser))))
	after, afterErr := server.user.listSessions(ctx)

	if err = errors.Join(err, refusal, afterErr); err == nil && len(after) != len(before) {
		err = fmt.Errorf("the user has %d sessions after the failure, and %d before", len(after), len(before))
	}

	return err
}

// sessionView is one session, as its user sees it.
type sessionView struct {
	ID         string    `json:"id"`
	DeviceName *string   `json:"deviceName"`
	Method     string    `json:"method"`
	CreatedAt  time.Time `json:"createdAt"`
	ExpiresAt  time.Time `json:"expiresAt"`
	IsCurrent  bool      `json:"isCurrent"`
}

func (u user) listSessions(ctx context.Context) ([]sessionView, error) {
	var page struct {
		Items []sessionView `json:"items"`
	}

	err := u.send(ctx, http.MethodGet, sessions, "").Read(http.StatusOK, &page)

	return page.Items, err
}

// sessionsByDevice lists the sessions of the user. The key is empty for a session without a device name.
func (u user) sessionsByDevice(ctx context.Context) (map[string]sessionView, error) {
	listed, err := u.listSessions(ctx)
	found := map[string]sessionView{}

	for _, one := range listed {
		name := ""
		if one.DeviceName != nil {
			name = *one.DeviceName
		}

		found[name] = one
	}

	return found, err
}

func showsSessions(ctx context.Context, _ accountServer, member user) error {
	longestName := strings.Repeat("é", 100)

	phone, err := member.openSession(ctx, field("deviceName", longestName))
	if err != nil {
		return err
	}

	shown, err := member.sessionsByDevice(ctx)
	if err != nil {
		return err
	}

	if len(shown) != 2 {
		return fmt.Errorf("the list has %d sessions, expected 2: %v", len(shown), shown)
	}

	if !shown[""].IsCurrent || shown[longestName].IsCurrent {
		return fmt.Errorf("isCurrent must be true for the session that asks, and only for it: %+v", shown)
	}

	return errors.Join(
		shown[""].isNewSession(),
		shown[""].saysNothingOfToken(member.token),
		shown[longestName].isNewSession(),
		shown[longestName].saysNothingOfToken(phone.token),
		member.signIn(ctx, field("deviceName", longestName+"é")).Blames("deviceName: wrong_length"),
	)
}

// isNewSession checks what the list says of a session that was just opened by the action `SignIn`.
func (s sessionView) isNewSession() error {
	if err := isUUIDVersion7(s.ID); err != nil {
		return err
	}

	isNew := time.Since(s.CreatedAt).Abs() < time.Minute && time.Until(s.ExpiresAt).Round(time.Hour) == 24*time.Hour
	if s.Method != "password" || !isNew {
		return fmt.Errorf("the session is %+v, expected the method password, and a day from now", s)
	}

	return nil
}

// saysNothingOfToken looks for the last digits of the identifier, which a core draws, in the token and in its hash.
func (s sessionView) saysNothingOfToken(token string) error {
	hash := sha256.Sum256([]byte(token))
	texts := []string{strings.ToLower(token), hex.EncodeToString([]byte(token)), hex.EncodeToString(hash[:])}

	for _, part := range decodedParts(token) {
		texts = append(texts, hex.EncodeToString([]byte(part)))
	}

	const drawnDigits = 12
	if strings.Contains(strings.Join(texts, "\n"), s.ID[max(0, len(s.ID)-drawnDigits):]) {
		return fmt.Errorf("the identifier %q comes from the token", s.ID)
	}

	return nil
}

func namesTheMethod(ctx context.Context, server checkpointServer) error {
	return checkEach(map[string]openedSession{
		"SignIn": {sessions, "password"}, "SignInWithBadge": {badgeSessions, "badge"},
		"SignInWithStaffBadge": {doorOpenings, "staff_badge"},
	}, func(expected openedSession) error {
		signedIn, err := server.user.withTokenOf(server.signIn(ctx, expected.address))
		if err != nil {
			return err
		}

		return signedIn.isSignedInBy(ctx, expected.method)
	})
}

// openedSession is where an action opens a session, and the method that the list then says.
type openedSession struct {
	address string
	method  string
}

func (u user) isSignedInBy(ctx context.Context, method string) error {
	listed, err := u.listSessions(ctx)
	if err != nil {
		return err
	}

	isExpected := func(one sessionView) bool { return one.IsCurrent && one.Method == method }
	if !slices.ContainsFunc(listed, isExpected) {
		return fmt.Errorf("the current session does not have the method %q: %+v", method, listed)
	}

	return nil
}

func endsOneSession(ctx context.Context, server accountServer, member user) error {
	phone, err := member.openSession(ctx, field("deviceName", "phone"))
	if err != nil {
		return err
	}

	other, err := server.createSignedInUser(ctx, teammateEmail, program.CreateTeammate)
	if err != nil {
		return err
	}

	shown, err := member.sessionsByDevice(ctx)
	if err != nil {
		return err
	}

	address := sessions + "/" + shown["phone"].ID

	return errors.Join(
		other.send(ctx, http.MethodDelete, address, "").RefusesWith(http.StatusNotFound, "session_not_found"),
		phone.isSignedIn(ctx),
		member.send(ctx, http.MethodDelete, address, "").Is(http.StatusNoContent),
		phone.isSignedOut(ctx),
		member.isSignedIn(ctx),
	)
}
