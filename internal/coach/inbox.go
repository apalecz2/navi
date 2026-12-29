package coach

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/aidenpaleczny/navi/internal/transport"
)

// Inbox answers typed messages: commands here, and the rest by Next, the chat
// model, when there is one.
type Inbox struct {
	Coach *Coach
	Out   Notifier
	Next  interface {
		Handle(ctx context.Context, msg transport.IncomingMessage) error
	}
}

// Handle answers one message.
func (b Inbox) Handle(ctx context.Context, msg transport.IncomingMessage) error {
	reply, ok := b.Coach.Text(ctx, msg.Text)
	if !ok {
		if b.Next == nil {
			return errors.New("coach: a message nothing here can answer")
		}
		return b.Next.Handle(ctx, msg)
	}
	// Off the queue before the reply, even during a shutdown: what it asked for is
	// done, and a restart must not do it again.
	marked := b.Coach.st.MarkMessageHandled(context.WithoutCancel(ctx), msg.ConversationID, time.Now())
	sendCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	reply.Body = transport.Truncate(reply.Body, b.Out.Capabilities().MaxBodyLength)
	if _, err := b.Out.Send(sendCtx, reply); err != nil {
		return errors.Join(marked, fmt.Errorf("coach: reply: %w", err))
	}
	return marked
}
