package approvalgate

import (
	"context"
	"fmt"
	"time"
)

// Ticket is an approval request that was asked and not waited for.
type Ticket struct {
	ID string
	// Status is the request's status when it was created. PocketAide applies
	// the owner's auto-response only then, so APPROVED or REJECTED here was
	// decided by no human.
	Status string
}

// Asker asks for an approval without waiting on it, and later reads its
// status. Role change proposals use it (prd-roles AC7): a human may take a
// day to decide, longer than any tool call should hold.
type Asker interface {
	Ask(ctx context.Context, call Call, timeout time.Duration) (Ticket, error)
	Check(ctx context.Context, requestID string) (string, error)
}

// Ask creates the request and returns at once.
func (c *Client) Ask(ctx context.Context, call Call, timeout time.Duration) (Ticket, error) {
	text, err := call.describe(ctx)
	if err != nil {
		return Ticket{}, err
	}
	externalID, err := c.newID()
	if err != nil {
		return Ticket{}, fmt.Errorf("refusing %s: %w", call.Tool, err)
	}
	asked := *c
	asked.cfg.Timeout = timeout
	created, err := asked.create(ctx, call, text, externalID)
	if err != nil {
		return Ticket{}, err
	}
	return Ticket{ID: created.ID, Status: created.Status}, nil
}

// Check reads the status of a request Ask created.
func (c *Client) Check(ctx context.Context, requestID string) (string, error) {
	state, err := c.get(ctx, requestID)
	if err != nil {
		return "", err
	}
	return state.Status, nil
}

// Ask refuses: there is no one to ask.
func (u *Unavailable) Ask(context.Context, Call, time.Duration) (Ticket, error) {
	return Ticket{}, u.reason
}

// Check refuses: there is no one to ask.
func (u *Unavailable) Check(context.Context, string) (string, error) {
	return "", u.reason
}
