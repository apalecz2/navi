// Package config loads and validates the process configuration from the
// environment. It is the only package in this repository that reads environment
// variables: everything else receives the group of settings it needs as a value,
// passed in by main.
//
// Validation is required-when-consumed. The struct carries every variable P0
// will eventually need, but Load only insists on the ones the code actually
// reads today. A later session adds its variables to the required set in the
// same commit as the component that reads them, so the process never demands a
// credential it has no use for.
//
// Nothing that signs or authorizes has a default value (D9, D10). A default
// signing key is indistinguishable from no signing key, and it is the failure
// that survives being copied to a second machine.
package config

import (
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Config is the whole of the process configuration, grouped by the component
// that consumes it. Components take their own group, never the whole struct.
type Config struct {
	HTTP      HTTP
	Log       Log
	Data      Data
	Files     Files
	Schedule  Schedule
	Transport Transport
	Telegram  Telegram
	Model     Model
	CalDAV    CalDAV

	// PublicURL is where a browser reaches this service from outside, such as
	// https://navi.example.com. Messages link to it and Claude signs in
	// through it. Empty leaves links out.
	PublicURL string

	// Companion runs the older AI loops (written check-ins, briefing, digest,
	// proposals, reworded reminders) in place of the coach's own messages. Off
	// by default: the coach asks for less and needs no model.
	Companion bool
}

// CalDAV is the calendar account to sync with. Password is borrowed: for iCloud
// it is an app-specific password, never the account's own. An empty Username
// means no sync.
type CalDAV struct {
	URL, Username, Password, Calendar string
}

// DefaultCalDAVURL is iCloud's server.
const DefaultCalDAVURL = "https://caldav.icloud.com/"

// HTTP configures the API listener.
type HTTP struct {
	// Addr is the listen address, host:port. Defaults to :8000, which is the
	// port the tunnel ingress and the Prometheus scrape config both name.
	Addr string
}

// Log configures the slog handler.
type Log struct {
	Level slog.Level
}

// Data locates the writable state directory. The SQLite file and any secret
// generated on first run (D10) live under it.
type Data struct {
	// Dir must be on local disk: SQLite locking is unreliable over NFS and SMB
	// (D3).
	Dir string

	// DatabasePath overrides where the SQLite file lives. Empty means
	// "DATABASE_PATH was not set", which is the normal case; see DBPath.
	DatabasePath string
}

// DBPath is where the SQLite file lives: DATABASE_PATH when set, otherwise
// navi.db under Dir.
//
// Defaulting rather than requiring it means the deployment names one directory
// and gets a database, a WAL, and any generated secret in the same place, which
// is the same place Litestream replicates and the volume mounts. Setting both
// variables to disagreeing directories is the failure this avoids.
func (d Data) DBPath() string {
	if d.DatabasePath != "" {
		return d.DatabasePath
	}
	return filepath.Join(d.Dir, "navi.db")
}

// Files locates the read-only configuration mounted into the container: the
// vocabulary table and, from P5, the persona.
//
// They are files rather than environment variables because both are edited
// rather than set. Retuning the vocabulary or the voice should be a text edit
// and a restart, not a rebuild (D-016, G5), and neither is a credential.
type Files struct {
	// ConfigDir defaults to /config, which is where the compose file mounts
	// them and where the image carries its own copies, so a missing mount is a
	// stale table rather than a process that will not start.
	ConfigDir string
}

// DefaultsPath is the vocabulary table (D-016).
func (f Files) DefaultsPath() string {
	return filepath.Join(f.ConfigDir, "defaults.yaml")
}

// ModelRoutingPath is the per-task tier list the model client reads (L1):
// which model answers each task, in what order, against which base_url and
// timeout. Edited without a rebuild on the same reasoning as defaults.yaml —
// retuning the ladder is a config change, not a deploy.
func (f Files) ModelRoutingPath() string {
	return filepath.Join(f.ConfigDir, "model.yaml")
}

// PersonaPath is the voice definition (G5). Nothing reads it until P5; the
// helper is here so that when something does, it does not invent a second way
// to spell the path.
func (f Files) PersonaPath() string {
	return filepath.Join(f.ConfigDir, "persona.md")
}

// Schedule holds the timezone settings the scheduling machinery resolves
// against. Per-item timezones live on the item row (C5); this is the deployment
// default used when nothing more specific applies.
type Schedule struct {
	// DefaultTZ is a validated IANA location. Loading it at startup is also the
	// check that the embedded tzdb survived the build: a scratch image has no
	// /usr/share/zoneinfo, and a missing tzdb looks like correct behaviour right
	// up until the first DST boundary.
	DefaultTZ *time.Location

	// ReconcileAt is the global daily check-in time (K3, K8) as a zero-padded
	// local HH:MM, resolved against the device timezone rather than any item's.
	// items.reconcile_at overrides it per item; NULL there means this value.
	//
	// An environment variable rather than a constant in internal/reconciler,
	// against the rule that loop intervals are constants: an interval is a
	// design fact from the loop table, but what time of day a person wants to
	// be asked is a preference, and it is the same shape 11-goals-spec gives
	// BRIEFING_AT for the identical P3.5 job.
	ReconcileAt string

	// BriefingAt is the daily morning-briefing time (O6) as a zero-padded local
	// HH:MM, resolved against the device timezone the same way ReconcileAt is.
	// There is no per-item override — the briefing is one message about the
	// whole day, not a per-item question.
	//
	// Same shape and same reasoning as ReconcileAt: an environment variable
	// rather than a constant in internal/briefing, because when a person wants
	// their day summarised is a preference and not a design fact from the loop
	// table.
	BriefingAt string

	// DigestAt is the Sunday-evening weekly digest time as a zero-padded local
	// HH:MM, resolved against the device timezone. Unlike the two above it has
	// no default and empty is a value: unset means there is no digest, and main
	// registers no loop and no series for it (Q-9 calls it the easiest piece of
	// P5 to remove, so removing it is one deleted line of .env). The weekday is
	// not configurable; it is Sunday, a design fact from the proactive table.
	DigestAt string
}

// LocalTimeLayout is how a wall-clock time of day is spelled in this
// configuration and in items.reconcile_at: zero-padded 24-hour HH:MM. Fixed
// width and zero-padded is what makes a lexicographic comparison between two
// of them the chronological one, which is the property the reconciler's gather
// query relies on — the same argument domain.TimeLayout makes for instants.
const LocalTimeLayout = "15:04"

// DefaultReconcileAt is the global check-in time when RECONCILE_AT is unset.
// 21:00 is the hour US-5.1 and Q-6 both illustrate the evening check-in with.
const DefaultReconcileAt = "21:00"

// DefaultBriefingAt is the morning-briefing time when BRIEFING_AT is unset.
// 07:00 is an ordinary "start of the day" hour; 11-goals-spec pins no specific
// value, only that it is configurable and local.
const DefaultBriefingAt = "07:00"

// Transport names the adapter filling each transport role. Both point at the
// same one to start with (D-006); they stay separate because that split is the
// seam a dedicated push channel drops into later, and it costs one environment
// variable to keep against a refactor to reintroduce.
//
// Separate from Telegram because these are role assignments and not Telegram's
// credentials — the scheduler reads Notify and must not appear to be reading a
// bot token to do it.
type Transport struct {
	// Notify is the outbound half of the firing path. Consumed by the scheduler.
	Notify string

	// Chat is the conversational transport. Nothing reads it until P1.
	Chat string
}

// LoggingTransport is the adapter that delivers to the log instead of to a
// phone. It is the default for Notify so the service runs with no credentials,
// which is right for development and wrong everywhere else — main warns loudly
// when it is in force.
const LoggingTransport = "logging"

// TelegramTransport is the adapter that delivers to a real device, since
// session 6.
const TelegramTransport = "telegram"

// Telegram holds Telegram's credentials. BotToken and WebhookSecret are
// borrowed and come from the environment with no default (D9).
//
// AllowedSenderID does double duty: since session 6 it is the outbound
// recipient for the notify role, and since session 8 (P1) it is also D8's
// inbound sender allowlist — this is a single-user system with no user table
// (S1), so the one chat id this deployment is allowed to hear from is also
// the only chat it ever needs to send to.
type Telegram struct {
	BotToken        string
	WebhookSecret   string
	AllowedSenderID string
}

// OpenRouterProvider routes every tier through OpenRouter (D-021's default
// path): one key, automatic provider failover, right for free-tier hosting.
// It is MODEL_PROVIDER's default, matching what config/model.yaml ships
// pointed at.
const OpenRouterProvider = "openrouter"

// GeminiProvider sends every tier straight to Google's own OpenAI-compatible
// endpoint with one Google API key — trading OpenRouter's cross-provider
// failover for one fewer account, right when every tier in use is already a
// Google model (Gemma, Gemini Flash) and OpenRouter's fan-out buys nothing.
const GeminiProvider = "gemini"

// Model holds which upstream the model client talks to and the one secret it
// authenticates with. Provider and APIKey are two independent places to say
// "which provider" — this one, and config/model.yaml's per-tier base_url —
// and internal/model.Routing.ValidateProvider is what keeps a flip of one
// from silently disagreeing with the other.
//
// APIKey is borrowed and comes from the environment with no default (D9),
// the same rule Telegram's BotToken follows: OPENROUTER_API_KEY when
// Provider is OpenRouterProvider, GOOGLE_API_KEY when it is GeminiProvider.
//
// Required whenever CHAT_TRANSPORT=telegram (session 11): that is the
// commit that first wires a model.Client into a running loop (the
// conversation loop), so required-when-consumed now means "consumed by
// Chat." Optional otherwise, on the same required-when-consumed reasoning
// every other borrowed credential in this struct follows.
type Model struct {
	Provider string
	APIKey   string
}

// There is deliberately no Backup group here. Litestream runs as the
// container entrypoint wrapping this binary (session 7) rather than as Go
// code in this repository, so LITESTREAM_REPLICA_URL and its companion
// endpoint/credential variables are read by the litestream process itself,
// straight from the container environment. Parsing them here would be
// plumbing that looks like validation without ever being consumed by
// anything — see ops/litestream/litestream.yml for where they're actually
// read.

// Load reads the environment and validates it. The error names the offending
// variable and why it was rejected, because that message is the only diagnostic
// a container that exits during startup leaves behind.
func Load() (Config, error) {
	var cfg Config
	var err error

	if cfg.Log.Level, err = envLogLevel("LOG_LEVEL", slog.LevelInfo); err != nil {
		return Config{}, err
	}

	if cfg.HTTP.Addr, err = envRequiredString("HTTP_ADDR", ":8000"); err != nil {
		return Config{}, err
	}

	if cfg.Data.Dir, err = envRequiredString("DATA_DIR", "/data"); err != nil {
		return Config{}, err
	}
	cfg.Data.DatabasePath = envString("DATABASE_PATH", "")

	if cfg.Files.ConfigDir, err = envRequiredString("CONFIG_DIR", "/config"); err != nil {
		return Config{}, err
	}

	if cfg.Schedule.DefaultTZ, err = envLocation("DEFAULT_TZ"); err != nil {
		return Config{}, err
	}

	// Never joins the required set: it always has a default, so
	// required-when-consumed has nothing to insist on. What it does insist on
	// is the format, because "9pm" parses as no time at all and the reconciler
	// compares it as a string against a zero-padded HH:MM.
	if cfg.Schedule.ReconcileAt, err = envLocalTime("RECONCILE_AT", DefaultReconcileAt); err != nil {
		return Config{}, err
	}

	// Same treatment as RECONCILE_AT: always defaulted, so it never joins the
	// required set, but "7am" parses as no time at all and the briefing loop
	// compares it as a zero-padded string against the local clock.
	if cfg.Schedule.BriefingAt, err = envLocalTime("BRIEFING_AT", DefaultBriefingAt); err != nil {
		return Config{}, err
	}

	// DIGEST_AT is validated like the other two but is the one with no default:
	// absent or blank disables the digest, anything else must be a real HH:MM.
	if v, ok := lookup("DIGEST_AT"); ok && v != "" {
		if cfg.Schedule.DigestAt, err = envLocalTime("DIGEST_AT", ""); err != nil {
			return Config{}, err
		}
	}

	// Required now: the scheduler resolves an adapter from this in the same
	// commit that reads it.
	if cfg.Transport.Notify, err = envRequiredString("NOTIFY_TRANSPORT", LoggingTransport); err != nil {
		return Config{}, err
	}
	cfg.Transport.Chat = envString("CHAT_TRANSPORT", "")

	// Required-when-consumed applied to a value chosen by another value, not
	// just by which session has landed: BotToken and WebhookSecret each read
	// by exactly one role, AllowedSenderID read by either.
	notifiesTelegram := cfg.Transport.Notify == TelegramTransport
	chatsTelegram := cfg.Transport.Chat == TelegramTransport

	// BotToken: the scheduler's Send, and — since session 11 — the
	// conversation loop's reply. Either role configured independently as
	// telegram requires it now that the webhook calls back out.
	if notifiesTelegram || chatsTelegram {
		if cfg.Telegram.BotToken, err = envRequiredString("TELEGRAM_BOT_TOKEN", ""); err != nil {
			return Config{}, err
		}
	} else {
		cfg.Telegram.BotToken = envString("TELEGRAM_BOT_TOKEN", "")
	}

	// AllowedSenderID: the outbound recipient for Notify, the inbound
	// allowlist (D8) for Chat. Either role configured independently as
	// telegram requires it.
	if notifiesTelegram || chatsTelegram {
		if cfg.Telegram.AllowedSenderID, err = envRequiredString("ALLOWED_SENDER_ID", ""); err != nil {
			return Config{}, err
		}
	} else {
		cfg.Telegram.AllowedSenderID = envString("ALLOWED_SENDER_ID", "")
	}

	// WebhookSecret: the webhook's whole authentication mechanism (07-api-spec),
	// so only Chat requires it.
	if chatsTelegram {
		if cfg.Telegram.WebhookSecret, err = envRequiredString("TELEGRAM_WEBHOOK_SECRET", ""); err != nil {
			return Config{}, err
		}
	} else {
		cfg.Telegram.WebhookSecret = envString("TELEGRAM_WEBHOOK_SECRET", "")
	}

	// Provider: which upstream config/model.yaml's base_urls are expected to
	// point at. Defaults to the shape this repository ships with; an
	// unrecognized value fails the boot rather than silently sending a key
	// to a provider nobody chose, same reasoning as NOTIFY_TRANSPORT.
	if cfg.Model.Provider, err = envRequiredString("MODEL_PROVIDER", OpenRouterProvider); err != nil {
		return Config{}, err
	}
	var apiKeyVar string
	switch cfg.Model.Provider {
	case OpenRouterProvider:
		apiKeyVar = "OPENROUTER_API_KEY"
	case GeminiProvider:
		apiKeyVar = "GOOGLE_API_KEY"
	default:
		return Config{}, fmt.Errorf("config: MODEL_PROVIDER %q is not a known provider (want %q or %q)",
			cfg.Model.Provider, OpenRouterProvider, GeminiProvider)
	}

	// APIKey: the conversation loop's model client, wired in session 11.
	// Required exactly when Chat is telegram, the same shape WebhookSecret
	// uses — which underlying variable is required depends on Provider above.
	if chatsTelegram {
		if cfg.Model.APIKey, err = envRequiredString(apiKeyVar, ""); err != nil {
			return Config{}, err
		}
	} else {
		cfg.Model.APIKey = envString(apiKeyVar, "")
	}

	cfg.PublicURL = strings.TrimRight(envString("PUBLIC_URL", ""), "/")
	if u, err := url.Parse(cfg.PublicURL); cfg.PublicURL != "" && (err != nil || u.Host == "" || u.Scheme != "https" && u.Scheme != "http" || u.Path != "") {
		return Config{}, fmt.Errorf("config: PUBLIC_URL %q must be an address like https://navi.example.com", cfg.PublicURL)
	}
	switch v := strings.ToLower(envString("COMPANION", "")); v {
	case "", "off", "false", "0":
	case "on", "true", "1":
		cfg.Companion = true
	default:
		return Config{}, fmt.Errorf("config: COMPANION: %q is not on or off", v)
	}

	cfg.CalDAV = CalDAV{URL: envString("CALDAV_URL", ""), Username: envString("CALDAV_USERNAME", ""), Calendar: envString("CALDAV_CALENDAR", "")}
	if cfg.CalDAV.URL == "" {
		cfg.CalDAV.URL = DefaultCalDAVURL
	}
	if cfg.CalDAV.Calendar == "" {
		cfg.CalDAV.Calendar = "Navi"
	}
	if cfg.CalDAV.Username != "" {
		if cfg.CalDAV.Password, err = envRequiredString("CALDAV_PASSWORD", ""); err != nil {
			return Config{}, err
		}
	}

	return cfg, nil
}

// LogValue renders the configuration for the startup log line. Secrets are
// omitted entirely rather than redacted: a redaction that reports a length is
// still reporting something about a credential, and no operator has ever needed
// it.
func (c Config) LogValue() slog.Value {
	return slog.GroupValue(
		slog.String("http_addr", c.HTTP.Addr),
		slog.String("log_level", c.Log.Level.String()),
		slog.String("data_dir", c.Data.Dir),
		slog.String("config_dir", c.Files.ConfigDir),
		slog.String("default_tz", c.Schedule.DefaultTZ.String()),
		slog.String("reconcile_at", c.Schedule.ReconcileAt),
		slog.String("briefing_at", c.Schedule.BriefingAt),
		slog.String("digest_at", c.Schedule.DigestAt), // "" = no digest

		// Which adapter is delivering reminders is the one setting whose wrong
		// value looks exactly like a working system, so it goes in the line that
		// gets read when someone asks why their phone is quiet.
		slog.String("notify_transport", c.Transport.Notify),

		// Same reasoning: a MODEL_PROVIDER flip that isn't paired with a
		// config/model.yaml edit fails boot (internal/model.ValidateProvider),
		// but which provider was chosen still belongs in the line an operator
		// reads first.
		slog.String("model_provider", c.Model.Provider),
		slog.String("public_url", c.PublicURL),
		slog.Bool("companion", c.Companion),
		slog.Bool("calendar_sync", c.CalDAV.Username != ""),
	)
}

func envString(key, def string) string {
	if v, ok := lookup(key); ok {
		return v
	}
	return def
}

func envRequiredString(key, def string) (string, error) {
	v, ok := lookup(key)
	if !ok {
		if def != "" {
			return def, nil
		}
		return "", missing(key)
	}
	if v == "" {
		return "", missing(key)
	}
	return v, nil
}

// envLocalTime reads a zero-padded local HH:MM. The layout is time's own, so
// "21:00" parses and "9pm", "21:0" and "25:00" do not — a rejected value is a
// failed boot rather than a check-in that never fires.
func envLocalTime(key, def string) (string, error) {
	v := envString(key, def)
	if _, err := time.Parse(LocalTimeLayout, v); err != nil {
		return "", fmt.Errorf("config: %s: %q is not a local HH:MM time", key, v)
	}
	return v, nil
}

func envLocation(key string) (*time.Location, error) {
	v, ok := lookup(key)
	if !ok || v == "" {
		return nil, missing(key)
	}
	loc, err := time.LoadLocation(v)
	if err != nil {
		return nil, fmt.Errorf("config: %s: %w", key, err)
	}
	return loc, nil
}

func envLogLevel(key string, def slog.Level) (slog.Level, error) {
	v, ok := lookup(key)
	if !ok || v == "" {
		return def, nil
	}
	switch strings.ToLower(v) {
	case "debug":
		return slog.LevelDebug, nil
	case "info":
		return slog.LevelInfo, nil
	case "warn", "warning":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	default:
		return 0, fmt.Errorf("config: %s: unknown level %q, want debug, info, warn or error", key, v)
	}
}

// lookup trims surrounding whitespace, because a value pasted into a .env file
// with a trailing space is a real failure mode and an unhelpful one to debug.
func lookup(key string) (string, bool) {
	v, ok := os.LookupEnv(key)
	if !ok {
		return "", false
	}
	return strings.TrimSpace(v), true
}

func missing(key string) error {
	return fmt.Errorf("config: %s is required", key)
}
