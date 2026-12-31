package checks

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/orbelhq/conformance/program"
)

const longestDeviceID = 255

func registeredDevices() []Check {
	return []Check{
		{Says: "gives a device to the last user who registered it, and sends it each push once",
			Rules: []string{"B33"}, Step: 10, Run: onPushServer(givesADeviceToItsLastUser)},
		{Says: "replaces the device of a session when it registers another one",
			Rules: []string{"B33"}, Step: 10, Run: onPushServer(replacesTheDeviceOfASession)},
		{Says: "registers a device for a signed in user only, with an identifier of 1 to 255 characters",
			Rules: []string{"B33"}, Step: 10, Run: onPushServer(refusesAWrongDevice)},
		{Says: "has no address for the devices without a line for the pushes",
			Rules: []string{"B33"}, Step: 10, Run: onAccountServer(nil, withMember(hasNoAddressForDevices))},
	}
}

func givesADeviceToItsLastUser(ctx context.Context, server pushServer, member user) error {
	teammate, err := server.createSignedInUser(ctx, teammateEmail, program.CreateTeammate)
	err = errors.Join(
		err, member.signsInOnEach(ctx, "phone", "phone", "tablet"), member.registerDevice(ctx, "phone"),
		member.registerDevice(ctx, "phone"), server.reachesOnly(ctx, member, "phone", "tablet"),
	)

	return errors.Join(
		err, member.leavesTheFirstOfTwoSessionsOn(ctx, "watch"), teammate.registerDevice(ctx, "phone"),
		server.reachesOnly(ctx, member, "tablet", "watch"), server.reachesOnly(ctx, teammate, "phone"),
	)
}

// leavesTheFirstOfTwoSessionsOn registers a device in two sessions, then ends the first one: it stays in the other.
func (u user) leavesTheFirstOfTwoSessionsOn(ctx context.Context, deviceID string) error {
	first, err := u.signInOn(ctx, deviceID)

	return errors.Join(
		err, u.signsInOnEach(ctx, deviceID),
		first.send(ctx, http.MethodDelete, currentSession, "").Is(http.StatusNoContent),
	)
}

func replacesTheDeviceOfASession(ctx context.Context, server pushServer, member user) error {
	return errors.Join(
		member.signsInOnEach(ctx, "tablet"), member.registerDevice(ctx, "phone"),
		member.registerDevice(ctx, "same-phone-with-a-new-identifier"),
		server.reachesOnly(ctx, member, "tablet", "same-phone-with-a-new-identifier"),
	)
}

func refusesAWrongDevice(ctx context.Context, server pushServer, member user) error {
	longest := strings.Repeat("d", longestDeviceID)
	nobody := user{client: server.client, token: "not-a-token"}

	return errors.Join(
		nobody.sendDevice(ctx, field("deviceId", "phone")).RefusesWith(http.StatusUnauthorized, "unauthenticated"),
		member.sendDevice(ctx, "").Blames("deviceId: required"),
		member.sendDevice(ctx, field("deviceId", "")).Blames("deviceId: wrong_length"),
		member.sendDevice(ctx, field("deviceId", longest+"d")).Blames("deviceId: wrong_length"),
		member.registerDevice(ctx, longest), server.reachesOnly(ctx, member, longest),
	)
}

func hasNoAddressForDevices(ctx context.Context, _ accountServer, member user) error {
	return member.sendDevice(ctx, field("deviceId", "phone")).RefusesWith(http.StatusNotFound, "route_not_found")
}
