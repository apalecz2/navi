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
)

// maxMessageBytes bounds the body a forwarded message is allowed to carry.
const maxMessageBytes = 1 << 20 // 1 MiB

// ConversationStore is the one method this handler needs from the
// repository — named locally rather than taking *store.Store, on the same
// discipline internal/httpapi's own Store interface uses.
type ConversationStore interface {
	CreateConversation(ctx context.Context, n domain.NewConversation) (domain.Conversation, bool, error)
}

// Metrics is this handler's slice of the registry.
type Metrics interface {
	IncInboundAccepted(transport string)
}

// Inbound is POST /internal/messages: a chat message forwarded by
// telegram-service, which has already checked Telegram's webhook secret and the
// sender allowlist (D8). The bearer token is what proves it came from there.
type Inbound struct {
	token   string
	store   ConversationStore
	metrics Metrics
	log     *slog.Logger
}

// NewInbound returns the handler for CHAT_TRANSPORT=telegram.
func NewInbound(token string, store ConversationStore, m Metrics, log *slog.Logger) *Inbound {
	return &Inbound{token: token, store: store, metrics: m, log: log}
}

// forwarded is what the service sends. ExternalID is Telegram's update id.
type forwarded struct {
	SenderID   string    `json:"sender_id"`
	Text       string    `json:"text"`
	ExternalID string    `json:"external_id"`
	ReceivedAt time.Time `json:"received_at"`
}

// ServeHTTP records the message, which is also what queues it: the conversation
// loop works through recorded messages nothing has handled yet. Any non-2xx makes the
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

	// A redelivery that hit the dedup path is the same row, so it is neither
	// counted nor handled twice.
	if inserted {
		h.metrics.IncInboundAccepted(Name)
	}
	w.WriteHeader(http.StatusOK)
}
