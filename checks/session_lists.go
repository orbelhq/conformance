package checks

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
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
	}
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

// sessionsByDevice lists the sessions of the user. The key is empty for a session without a device name.
func (u user) sessionsByDevice(ctx context.Context) (map[string]sessionView, error) {
	var page struct {
		Items []sessionView `json:"items"`
	}

	err := u.send(ctx, http.MethodGet, sessions, "").Read(http.StatusOK, &page)
	found := map[string]sessionView{}

	for _, one := range page.Items {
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
		shown[""].isNewPasswordSession(),
		shown[""].saysNothingOfToken(member.token),
		shown[longestName].isNewPasswordSession(),
		shown[longestName].saysNothingOfToken(phone.token),
		member.signIn(ctx, field("deviceName", longestName+"é")).Blames("deviceName: wrong_length"),
	)
}

// isNewPasswordSession checks what the list says of a session that was just opened with a password.
func (s sessionView) isNewPasswordSession() error {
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

func endsOneSession(ctx context.Context, server accountServer, member user) error {
	phone, err := member.openSession(ctx, field("deviceName", "phone"))
	if err != nil {
		return err
	}

	other, err := server.createSignedInUser(ctx, administratorEmail, program.CreateAdministrator)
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
