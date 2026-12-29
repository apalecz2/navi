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

// Metrics is this handler's slice of the registry.
type Metrics interface {
	IncInboundAccepted(transport string)
}

// Console answers taps on buttons that carry their own Data.
type Console interface {
	Button(ctx context.Context, data string) transport.Reply
}

// Inbound is what telegram-service calls: POST /internal/messages with a chat
// message, and POST /internal/buttons with a tap. The service has already checked
// Telegram's webhook secret and the sender allowlist (D8). The bearer token is
// what proves the request came from there.
type Inbound struct {
	token   string
	console Console
	store   ConversationStore
	metrics Metrics
	log     *slog.Logger
}

// NewInbound returns the inbound half. A nil console leaves out the button route.
func NewInbound(token string, store ConversationStore, console Console, m Metrics, log *slog.Logger) *Inbound {
	return &Inbound{token: token, console: console, store: store, metrics: m, log: log}
}

// Mount registers the routes.
func (h *Inbound) Mount(mux *http.ServeMux) {
	mux.HandleFunc("POST /internal/messages", h.message)
	if h.console != nil {
		mux.HandleFunc("POST /internal/buttons", h.button)
	}
}

func (h *Inbound) authorized(r *http.Request) bool {
	token, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	return h.token != "" && subtle.ConstantTimeCompare([]byte(token), []byte(h.token)) == 1
}

// reply is a transport.Reply on the wire. An empty body leaves the message the
// button was on as it is.
type reply struct {
	Toast   string     `json:"toast"`
	Body    string     `json:"body,omitempty"`
	Buttons [][]button `json:"buttons,omitempty"`
}

// button answers a tap with what to show for it.
func (h *Inbound) button(w http.ResponseWriter, r *http.Request) {
	if !h.authorized(r) {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	var tap struct {
		Data string `json:"data"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxMessageBytes)).Decode(&tap); err != nil || tap.Data == "" {
		h.log.Error("inbound: malformed tap", "err", err)
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	// Detached: a service that stops waiting must not leave a list half ticked.
	out := h.console.Button(context.WithoutCancel(r.Context()), tap.Data)
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(reply{Toast: out.Toast, Body: out.Body, Buttons: wireButtons(out.Buttons)}); err != nil {
		h.log.Error("inbound: answer tap", "err", err)
	}
}

// forwarded is what the service sends. ExternalID is Telegram's update id.
type forwarded struct {
	SenderID   string    `json:"sender_id"`
	Text       string    `json:"text"`
	ExternalID string    `json:"external_id"`
	ReceivedAt time.Time `json:"received_at"`
}

// message records the message, which is also what queues it: the conversation
// loop works through recorded messages nothing has handled yet. Any non-2xx makes the
// service fail Telegram's delivery, so Telegram sends the update again.
func (h *Inbound) message(w http.ResponseWriter, r *http.Request) {
	if !h.authorized(r) {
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
