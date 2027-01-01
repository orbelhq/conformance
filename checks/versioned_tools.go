package checks

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/orbelhq/conformance/api"
)

func versionedTools() []Check {
	return []Check{
		{Says: "asks a tool for the version that the AI read, and refuses an older one",
			Rules: []string{"U5", "P6"}, Step: 15, Run: onToolServer(nil, withToolUser(changesOnlyTheReadVersion))},
		{Says: "asks a tool that deletes for the version that the AI read",
			Rules: []string{"U5", "P6"}, Step: 15, Run: onToolServer(nil, withToolUser(deletesOnlyTheReadVersion))},
	}
}

func (o keyOwner) orderWithTag(ctx context.Context, id string) (storedOrder, string, error) {
	var order storedOrder

	answer := o.send(ctx, http.MethodGet, orders+"/"+id, "")

	return order, answer.Headers.Get("ETag"), answer.Read(http.StatusOK, &order)
}

// changesOnlyTheReadVersion sends the same old version to the address too, as its `If-Match`.
func changesOnlyTheReadVersion(ctx context.Context, owner keyOwner, seller application) error {
	placed, err := owner.placesOrder(ctx, "tea")
	_, oldTag, readErr := owner.orderWithTag(ctx, placed.ID)

	if err = errors.Join(err, readErr); err != nil {
		return err
	}

	changeTo := func(quantity int) map[string]any { return map[string]any{"orderId": placed.ID, "quantity": quantity} }
	withVersion := changeTo(3)
	withVersion["version"] = placed.Version

	unsaid, unsaidErr := seller.isRefused(ctx, changeQuantity, changeTo(2))
	_, err = seller.uses(ctx, changeQuantity, withVersion)

	withVersion["quantity"] = 4
	old, oldErr := seller.isRefused(ctx, changeQuantity, withVersion)

	return errors.Join(
		unsaidErr, saysAll(unsaid, "version"), err, oldErr,
		repeatsTheRefusal(old, owner.client.Send(ctx, owner.changeWithTag(placed.ID, oldTag))),
		owner.hasQuantity(ctx, placed.ID, 3),
	)
}

func (o keyOwner) changeWithTag(id, tag string) api.Request {
	headers := o.authorization()
	headers["If-Match"] = tag

	return api.Request{Method: http.MethodPatch, Path: orders + "/" + id, Body: `{"quantity":4}`, Headers: headers}
}

func (o keyOwner) hasQuantity(ctx context.Context, id string, expected int) error {
	order, _, err := o.orderWithTag(ctx, id)
	if err == nil && order.Quantity != expected {
		err = fmt.Errorf("the order holds %d things, expected %d", order.Quantity, expected)
	}

	return err
}

func deletesOnlyTheReadVersion(ctx context.Context, owner keyOwner, seller application) error {
	placed, err := owner.placesOrder(ctx, "tea")
	if err != nil {
		return err
	}

	order := map[string]any{"orderId": placed.ID}
	unsaid, unsaidErr := seller.isRefused(ctx, cancelOrder, order)
	kept := owner.hasQuantity(ctx, placed.ID, placed.Quantity)

	order["version"] = placed.Version
	_, err = seller.uses(ctx, cancelOrder, order)

	return errors.Join(
		unsaidErr, saysAll(unsaid, "version"), kept, err,
		owner.send(ctx, http.MethodGet, orders+"/"+placed.ID, "").RefusesWith(http.StatusNotFound, "order_not_found"),
	)
}
