package telegram

import (
	"context"
	"log/slog"
	"strconv"
	"time"

	"github.com/aidenpaleczny/navi/internal/supervisor"
)

// PollerName is the loop's name in /healthz.
const PollerName = "telegram"

// Poller fetches updates instead of being called with them. It needs no public
// address and no webhook secret, so buttons work on a machine nothing outside
// can reach. Telegram allows one or the other, never both.
type Poller struct {
	in     *Inbound
	kv     Offsets
	log    *slog.Logger
	ready  bool
	offset int64
}

// Offsets remembers how far polling got across restarts.
type Offsets interface {
	LoadJSON(ctx context.Context, key string, v any) error
	SaveJSON(ctx context.Context, key string, v any) error
}

const offsetKey = "telegram_offset"

const pollWait = 8 // seconds; under the loop's interval, so health stays honest

// NewPoller returns a Poller feeding in.
func NewPoller(in *Inbound, kv Offsets, log *slog.Logger) *Poller {
	return &Poller{in: in, kv: kv, log: log}
}

// Loop is the poller as a supervised loop.
func (p *Poller) Loop() supervisor.Loop {
	return supervisor.Loop{Name: PollerName, Interval: 10 * time.Second, Tick: p.Tick}
}

// Tick waits for updates once and handles what arrives.
func (p *Poller) Tick(ctx context.Context) error {
	if !p.ready {
		// A webhook left over from another setup makes getUpdates fail.
		if err := p.in.api.call(ctx, "deleteWebhook", map[string]any{}, nil); err != nil {
			return err
		}
		if err := p.kv.LoadJSON(ctx, offsetKey, &p.offset); err != nil {
			return err
		}
		p.ready = true
	}
	for {
		var ups []update
		if err := p.in.api.call(ctx, "getUpdates", map[string]any{"offset": p.offset, "timeout": pollWait, "allowed_updates": []string{"message", "callback_query"}}, &ups); err != nil {
			return err
		}
		if len(ups) == 0 {
			return nil
		}
		for _, u := range ups {
			if err := p.in.handle(ctx, u); err != nil {
				return err // fetched again next time
			}
			p.offset = u.UpdateID + 1
			if err := p.kv.SaveJSON(ctx, offsetKey, p.offset); err != nil {
				p.log.Error("telegram: save offset", "offset", strconv.FormatInt(p.offset, 10), "err", err)
			}
		}
	}
}
