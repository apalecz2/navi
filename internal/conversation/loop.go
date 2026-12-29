package conversation

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/aidenpaleczny/navi/internal/domain"
	"github.com/aidenpaleczny/navi/internal/supervisor"
	"github.com/aidenpaleczny/navi/internal/transport"
)

// Name identifies this loop in health, metrics, and log lines.
const Name = "conversation"

// tickInterval is a design fact, not a deployment knob (CLAUDE.md: "loop
// intervals are constants in the loop packages, not environment
// variables"). Finding nothing waiting is one indexed read, so 2s adds
// negligible latency to a reply while keeping the loop cheap when idle.
const tickInterval = 2 * time.Second

// maxTurn covers the longest turn the ladder can take, so /healthz does not call
// a slow model a dead loop: two attempts on each of two tiers, at the 120 and 130
// second timeouts in config/model.yaml, is 500 seconds.
const maxTurn = 10 * time.Minute

// Intake works through accepted inbound messages. The queue is the
// conversations table itself: telegram.Inbound writes the row before it
// acknowledges, so a message survives a restart, and there is no buffer to
// overflow. Running it as a supervised loop is what keeps a slow model call
// from needing its own goroutine with its own recover().
type Intake struct {
	queue   Queue
	handler Handler
}

// Queue is the waiting messages.
type Queue interface {
	NextWaitingMessage(ctx context.Context) (domain.Conversation, bool, error)
	MarkMessageHandled(ctx context.Context, id string, now time.Time) error
}

// Handler answers one message: the Ladder, or the coach's commands in front of it.
type Handler interface {
	Handle(ctx context.Context, msg transport.IncomingMessage) error
}

// NewIntake returns the loop body around a handler.
func NewIntake(queue Queue, handler Handler) *Intake {
	return &Intake{queue: queue, handler: handler}
}

// Loop returns the supervisor.Loop wrapper, which is what gives Tick panic
// recovery and a /healthz entry for free.
func (in *Intake) Loop() supervisor.Loop {
	return supervisor.Loop{Name: Name, Interval: tickInterval, Tick: in.Tick, MaxTick: maxTurn}
}

// Tick handles the oldest waiting message, if there is one. One per tick, so a
// burst reports to /healthz between turns rather than only after the last.
//
// A turn is marked handled whatever became of it, a panic included: a message
// that breaks the ladder must not come back every two seconds. The exception is
// a shutdown, which leaves the row waiting for the next start - unless a tool
// was already called, in which case Handle has marked it itself.
func (in *Intake) Tick(ctx context.Context) (err error) {
	conv, ok, err := in.queue.NextWaitingMessage(ctx)
	if err != nil || !ok {
		return err
	}

	defer func() {
		if ctx.Err() == nil {
			err = errors.Join(err, in.queue.MarkMessageHandled(ctx, conv.ID, time.Now()))
		}
	}()

	msg := transport.IncomingMessage{
		ConversationID: conv.ID,
		Text:           conv.Content,
		ReceivedAt:     conv.CreatedAt,
	}
	if conv.Transport != nil {
		msg.Transport = *conv.Transport
	}
	if conv.ExternalID != nil {
		msg.ExternalID = *conv.ExternalID
	}
	if err := in.handler.Handle(ctx, msg); err != nil {
		return fmt.Errorf("conversation: handle message %s: %w", conv.ID, err)
	}
	return nil
}
