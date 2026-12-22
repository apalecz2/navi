// Package telegram reaches Telegram through telegram-service, a separate process
// that holds the bot token and owns everything about the Bot API: keyboards,
// callback_data, toasts, message edits, the webhook secret and the sender
// allowlist (D-026).
//
// Transport is the outbound half: one POST to the service per message. Inbound
// (inbound.go) receives the chat messages the service forwards. Button taps never
// reach this package: the service resolves them through the same
// /api/occurrences routes the web app uses, with source=notification (D-014).
package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/aidenpaleczny/navi/internal/transport"
)

// Name is this adapter's identity in NOTIFY_TRANSPORT, in the log, and in
// conversations.transport, where it is half of the dedup key.
const Name = "telegram"

// maxBodyLength is Telegram's ceiling on message text. The service enforces it
// again in Telegram's own unit, UTF-16 code units.
const maxBodyLength = 4096

// maxResponse bounds how much of a service response is read.
const maxResponse = 64 << 10

// ErrReceiveNotImplemented is returned by Receive. Inbound messages arrive over
// HTTP (Inbound) and are persisted directly to conversations, not streamed.
var ErrReceiveNotImplemented = errors.New("telegram: receive is not implemented; inbound messages arrive over HTTP, not streamed")

// Transport sends through one telegram-service, which knows the one chat (S1).
type Transport struct {
	baseURL string
	token   string
	client  *http.Client
}

// New returns a Telegram transport. Neither argument is checked against the
// service here: a wrong one is discovered on the first Send, the same way a
// network failure would be.
func New(baseURL, token string) *Transport {
	return &Transport{baseURL: baseURL, token: token, client: &http.Client{}}
}

// Name identifies the adapter. Nothing branches on it (D-007); it is here for
// the interface, the log line, and the startup warning.
func (t *Transport) Name() string { return Name }

// Capabilities answers for what telegram-service does today.
func (t *Transport) Capabilities() transport.Capabilities {
	return transport.Capabilities{
		SupportsActions: true,

		// Nothing sets this true until T10. Telegram renders its buttons inside
		// the chat message, not on the lock screen (D-006).
		SupportsNativeNotificationActions: false,

		SupportsRichText:       false,
		SupportsMessageEditing: true,
		MaxBodyLength:          maxBodyLength,
	}
}

// message is the body of the service's POST /messages.
type message struct {
	Body      string   `json:"body"`
	Actions   []action `json:"actions,omitempty"`
	SubjectID string   `json:"subject_id,omitempty"`
	Priority  int      `json:"priority,omitempty"`
}

type action struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// Send makes exactly one attempt, bound entirely by ctx. There is no retry here
// or in the service: the scheduler already handles a failed send by releasing the
// claim for the next tick.
func (t *Transport) Send(ctx context.Context, msg transport.Outbound) (string, error) {
	out := message{Body: msg.Body, SubjectID: msg.SubjectID, Priority: int(msg.Priority)}
	for _, a := range msg.Actions {
		out.Actions = append(out.Actions, action{ID: a.ID, Label: a.Label})
	}
	body, err := json.Marshal(out)
	if err != nil {
		return "", fmt.Errorf("telegram: encode message: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.baseURL+"/messages", bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("telegram: build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+t.token)

	resp, err := t.client.Do(req)
	if err != nil {
		return "", fmt.Errorf("telegram: send: %w", err)
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse))
	if err != nil {
		return "", fmt.Errorf("telegram: read response: %w", err)
	}
	var result struct {
		ExternalID string `json:"external_id"`
		Message    string `json:"message"`
	}
	decodeErr := json.Unmarshal(data, &result)
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("telegram: service answered %d: %s", resp.StatusCode, result.Message)
	}
	if decodeErr != nil {
		return "", fmt.Errorf("telegram: decode response: %w", decodeErr)
	}
	// A 200 from something that is not the service must not count as delivered.
	if result.ExternalID == "" {
		return "", errors.New("telegram: response carried no external_id")
	}
	return result.ExternalID, nil
}

// Receive is not implemented. Returning an error rather than an inert channel
// means a caller finds out immediately. See ErrReceiveNotImplemented.
func (t *Transport) Receive(ctx context.Context) (<-chan transport.IncomingMessage, error) {
	return nil, ErrReceiveNotImplemented
}
