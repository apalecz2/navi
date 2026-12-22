package telegram

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/aidenpaleczny/navi/internal/domain"
	"github.com/aidenpaleczny/navi/internal/transport"
)

// maxMessageBytes bounds the body a forwarded message is allowed to carry.
const maxMessageBytes = 1 << 20 // 1 MiB

// ConversationStore is the one method this handler needs from the
// repository — named locally rather than taking *store.Store, on the same
// discipline internal/httpapi's own Store interface uses.
type ConversationStore interface {
	CreateConversation(ctx context.Context, n domain.NewConversation) (domain.Conversation, bool, error)
}

// Dispatcher hands an accepted inbound message to whatever processes it
// next — internal/conversation.Intake. Enqueue must not block: Telegram is
// waiting on the other side of the service, so it reports whether the message
// was accepted rather than waiting for room.
type Dispatcher interface {
	Enqueue(msg transport.IncomingMessage) bool
}

// Metrics is this handler's slice of the registry.
type Metrics interface {
	IncInboundAccepted(transport string)
	IncInboundDropped(reason string)
}

// Inbound is POST /internal/messages: a chat message forwarded by
// telegram-service, which has already checked Telegram's webhook secret and the
// sender allowlist (D8). The bearer token is what proves it came from there.
type Inbound struct {
	token      string
	store      ConversationStore
	dispatcher Dispatcher
	metrics    Metrics
	log        *slog.Logger
}

// NewInbound returns the handler for CHAT_TRANSPORT=telegram.
func NewInbound(token string, store ConversationStore, dispatcher Dispatcher, m Metrics, log *slog.Logger) *Inbound {
	return &Inbound{token: token, store: store, dispatcher: dispatcher, metrics: m, log: log}
}

// forwarded is what the service sends. ExternalID is Telegram's update id.
type forwarded struct {
	SenderID   string    `json:"sender_id"`
	Text       string    `json:"text"`
	ExternalID string    `json:"external_id"`
	ReceivedAt time.Time `json:"received_at"`
}

// ServeHTTP records the message and hands it to the agent. Any non-2xx makes the
// service fail Telegram's delivery, so Telegram sends the update again.
func (h *Inbound) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	token, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if h.token == "" || subtle.ConstantTimeCompare([]byte(token), []byte(h.token)) != 1 {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}

	var msg forwarded
	err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxMessageBytes)).Decode(&msg)
	if err != nil || msg.ExternalID == "" {
		// Without an external id a redelivery could not be told from a new message.
		h.log.Error("inbound: malformed message", "err", err)
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	transportName := Name
	_, inserted, err := h.store.CreateConversation(r.Context(), domain.NewConversation{
		Role:       domain.RoleUser,
		Content:    msg.Text,
		Transport:  &transportName,
		ExternalID: &msg.ExternalID,
	})
	if err != nil {
		h.log.Error("inbound: create conversation", "err", err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}

	// Only a genuinely new message is handed off — never a redelivery that hit
	// the dedup path, which would otherwise process the same request twice.
	if inserted {
		h.metrics.IncInboundAccepted(Name)
		if !h.dispatcher.Enqueue(transport.IncomingMessage{
			SenderID:   msg.SenderID,
			Text:       msg.Text,
			Transport:  Name,
			ExternalID: msg.ExternalID,
			ReceivedAt: msg.ReceivedAt,
		}) {
			h.metrics.IncInboundDropped("queue_full")
		}
	}
	w.WriteHeader(http.StatusOK)
}
