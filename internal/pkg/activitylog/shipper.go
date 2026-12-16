package activitylog

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

const (
	DefaultBufferCapacity = 1024
	DefaultBatchSize      = 50
	MaxBatchSize          = 200
	DefaultFlushInterval  = 500 * time.Millisecond
	DefaultHTTPTimeout    = 2 * time.Second
	DefaultShutdownWait   = 3 * time.Second

	RedactedPlaceholder = "[REDACTED]"
	MaxErrorDetailBytes = 4 * 1024  // 4 KB
	MaxErrorStackBytes  = 16 * 1024 // 16 KB
	MaxMetadataBytes    = 16 * 1024 // 16 KB
)

// ActivityEvent mirrors service-cms-core's internalLogEventInput contract.
type ActivityEvent struct {
	ID             uuid.UUID      `json:"id,omitempty"`
	OccurredAt     time.Time      `json:"occurred_at,omitempty"`
	TraceID        string         `json:"trace_id"`
	WorkspaceID    *uuid.UUID     `json:"workspace_id,omitempty"`
	UserID         *uuid.UUID     `json:"user_id,omitempty"`
	ServiceName    string         `json:"service_name"`
	Feature        string         `json:"feature"`
	Action         string         `json:"action"`
	Stage          string         `json:"stage,omitempty"`
	ResourceType   string         `json:"resource_type,omitempty"`
	ResourceID     string         `json:"resource_id,omitempty"`
	ResourceLabel  string         `json:"resource_label,omitempty"`
	Level          string         `json:"level"`
	Status         string         `json:"status"`
	HTTPMethod     string         `json:"http_method,omitempty"`
	HTTPPath       string         `json:"http_path,omitempty"`
	HTTPStatusCode *int           `json:"http_status_code,omitempty"`
	DurationMs     *int           `json:"duration_ms,omitempty"`
	Message        string         `json:"message"`
	ErrorCode      string         `json:"error_code,omitempty"`
	ErrorDetail    string         `json:"error_detail,omitempty"`
	ErrorStack     string         `json:"error_stack,omitempty"`
	SourceLocation string         `json:"source_location,omitempty"`
	Metadata       map[string]any `json:"metadata_json,omitempty"`
}

// Options configures an asynchronous non-blocking ActivityLog Shipper.
type Options struct {
	CMSCoreURL     string
	InternalAPIKey string
	ServiceName    string
	BufferCapacity int
	BatchSize      int
	FlushInterval  time.Duration
	HTTPTimeout    time.Duration
	ShutdownWait   time.Duration
	HTTPClient     *http.Client
	StdLogger      *slog.Logger
}

// Shipper buffers, scrubs, and ships ActivityEvents asynchronously to service-cms-core
// POST /api/v1/internal/logs without ever blocking caller goroutines.
type Shipper struct {
	endpoint       string
	internalAPIKey string
	serviceName    string
	httpClient     *http.Client
	ch             chan ActivityEvent
	stopCh         chan struct{}
	doneCh         chan struct{}
	batchSize      int
	flushInterval  time.Duration
	httpTimeout    time.Duration
	shutdownWait   time.Duration
	stdLogger      *slog.Logger
	dropped        atomic.Uint64
	shipErrors     atomic.Uint64
	stopOnce       sync.Once
}

// NewShipper initializes and starts the background log shipper goroutine.
func NewShipper(opts Options) *Shipper {
	bufCap := opts.BufferCapacity
	if bufCap <= 0 {
		bufCap = DefaultBufferCapacity
	}
	batchSize := opts.BatchSize
	if batchSize <= 0 {
		batchSize = DefaultBatchSize
	}
	if batchSize > MaxBatchSize {
		batchSize = MaxBatchSize
	}
	flushInterval := opts.FlushInterval
	if flushInterval <= 0 {
		flushInterval = DefaultFlushInterval
	}
	httpTimeout := opts.HTTPTimeout
	if httpTimeout <= 0 {
		httpTimeout = DefaultHTTPTimeout
	}
	shutdownWait := opts.ShutdownWait
	if shutdownWait <= 0 {
		shutdownWait = DefaultShutdownWait
	}
	serviceName := strings.TrimSpace(opts.ServiceName)
	if serviceName == "" {
		serviceName = "service-distribution"
	}

	var endpoint string
	base := strings.TrimRight(strings.TrimSpace(opts.CMSCoreURL), "/")
	if base != "" {
		endpoint = base + "/api/v1/internal/logs"
	}

	client := opts.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: httpTimeout}
	}
	stdLogger := opts.StdLogger
	if stdLogger == nil {
		stdLogger = slog.Default()
	}

	s := &Shipper{
		endpoint:       endpoint,
		internalAPIKey: strings.TrimSpace(opts.InternalAPIKey),
		serviceName:    serviceName,
		httpClient:     client,
		ch:             make(chan ActivityEvent, bufCap),
		stopCh:         make(chan struct{}),
		doneCh:         make(chan struct{}),
		batchSize:      batchSize,
		flushInterval:  flushInterval,
		httpTimeout:    httpTimeout,
		shutdownWait:   shutdownWait,
		stdLogger:      stdLogger,
	}

	go s.run()
	return s
}

// Emit scrubs and enqueues an event without blocking. Safe on nil receiver.
func (s *Shipper) Emit(ev ActivityEvent) {
	if s == nil {
		return
	}
	if strings.TrimSpace(ev.ServiceName) == "" {
		ev.ServiceName = s.serviceName
	}
	normalizeEventDefaults(&ev)
	ScrubEvent(&ev)

	select {
	case <-s.stopCh:
		s.dropped.Add(1)
		return
	default:
	}

	select {
	case s.ch <- ev:
	case <-s.stopCh:
		s.dropped.Add(1)
	default:
		s.dropped.Add(1)
	}
}

func (s *Shipper) DroppedCount() uint64 {
	if s == nil {
		return 0
	}
	return s.dropped.Load()
}

func (s *Shipper) ShipErrorCount() uint64 {
	if s == nil {
		return 0
	}
	return s.shipErrors.Load()
}

// Shutdown flushes buffered events up to ShutdownWait (default 3s) and stops the worker.
func (s *Shipper) Shutdown(ctx context.Context) error {
	if s == nil {
		return nil
	}
	s.stopOnce.Do(func() {
		close(s.stopCh)
	})

	waitCtx := ctx
	if waitCtx == nil {
		var cancel context.CancelFunc
		waitCtx, cancel = context.WithTimeout(context.Background(), s.shutdownWait)
		defer cancel()
	}

	select {
	case <-s.doneCh:
		return nil
	case <-waitCtx.Done():
		return waitCtx.Err()
	}
}

func (s *Shipper) run() {
	defer close(s.doneCh)

	ticker := time.NewTicker(s.flushInterval)
	defer ticker.Stop()

	batch := make([]ActivityEvent, 0, s.batchSize)

	flush := func(timeout time.Duration) {
		if len(batch) == 0 {
			return
		}
		toSend := make([]ActivityEvent, len(batch))
		copy(toSend, batch)
		batch = batch[:0]

		if s.endpoint == "" {
			return
		}
		if timeout <= 0 || timeout > s.httpTimeout {
			timeout = s.httpTimeout
		}
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()

		if err := s.postBatch(ctx, toSend); err != nil {
			s.shipErrors.Add(1)
			if s.stdLogger != nil {
				s.stdLogger.Warn("activitylog shipper post failed", "count", len(toSend), "error", err.Error())
			}
		}
	}

	for {
		select {
		case ev := <-s.ch:
			batch = append(batch, ev)
			if len(batch) >= s.batchSize {
				flush(s.httpTimeout)
			}
		case <-ticker.C:
			if len(batch) > 0 {
				flush(s.httpTimeout)
			}
		case <-s.stopCh:
			deadline := time.Now().Add(s.shutdownWait)
		drainLoop:
			for {
				select {
				case ev := <-s.ch:
					batch = append(batch, ev)
					if len(batch) >= s.batchSize {
						rem := time.Until(deadline)
						if rem <= 0 {
							break drainLoop
						}
						flush(rem)
					}
				default:
					break drainLoop
				}
			}
			if len(batch) > 0 {
				rem := time.Until(deadline)
				if rem <= 50*time.Millisecond {
					rem = s.httpTimeout
				}
				flush(rem)
			}
			return
		}
	}
}

func (s *Shipper) postBatch(ctx context.Context, events []ActivityEvent) error {
	payload, err := json.Marshal(struct {
		Events []ActivityEvent `json:"events"`
	}{Events: events})
	if err != nil {
		return fmt.Errorf("marshal batch: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.endpoint, bytes.NewReader(payload))
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if s.internalAPIKey != "" {
		req.Header.Set("X-Internal-Key", s.internalAPIKey)
	}
	if len(events) > 0 && events[0].TraceID != "" {
		req.Header.Set("X-Trace-ID", events[0].TraceID)
	}

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer func() {
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("unexpected status %d", resp.StatusCode)
	}
	return nil
}

func normalizeEventDefaults(ev *ActivityEvent) {
	if ev.ID == uuid.Nil {
		ev.ID = uuid.New()
	}
	if ev.OccurredAt.IsZero() {
		ev.OccurredAt = time.Now().UTC()
	}
	if strings.TrimSpace(ev.TraceID) == "" {
		ev.TraceID = uuid.NewString()
	}
	if strings.TrimSpace(ev.ServiceName) == "" {
		ev.ServiceName = "service-distribution"
	}
	if strings.TrimSpace(ev.Feature) == "" {
		ev.Feature = "distribution"
	}
	if strings.TrimSpace(ev.Action) == "" {
		ev.Action = "unknown"
	}
	ev.Level = strings.ToUpper(strings.TrimSpace(ev.Level))
	if ev.Level == "" {
		ev.Level = "INFO"
	}
	switch ev.Level {
	case "DEBUG", "INFO", "WARN", "ERROR", "FATAL":
	default:
		ev.Level = "INFO"
	}
	ev.Status = strings.ToUpper(strings.TrimSpace(ev.Status))
	if ev.Status == "" {
		if ev.Level == "ERROR" || ev.Level == "FATAL" {
			ev.Status = "FAILED"
		} else {
			ev.Status = "SUCCESS"
		}
	}
	if strings.TrimSpace(ev.Message) == "" {
		ev.Message = ev.Action
	}
	if ev.Metadata == nil {
		ev.Metadata = map[string]any{}
	}
}

var sensitiveKeySubstrings = []string{
	"authorization",
	"cookie",
	"token",
	"api_key",
	"apikey",
	"password",
	"passwd",
	"secret",
	"private_key",
	"ytdlp_cookies",
	"client_secret",
	"access_key",
	"credential",
}

var (
	reBearer     = regexp.MustCompile(`(?i)\bBearer\s+[A-Za-z0-9\-._~+/]+=*`)
	reJWT        = regexp.MustCompile(`eyJ[A-Za-z0-9_-]{8,}\.eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{6,}`)
	reGoogleTok  = regexp.MustCompile(`ya29\.[A-Za-z0-9\-._~+/]{12,}`)
	reOpenAIKey  = regexp.MustCompile(`\bsk-[A-Za-z0-9\-_]{16,}`)
	reGeminiKey  = regexp.MustCompile(`AIza[0-9A-Za-z\-_]{20,}`)
	reGroqKey    = regexp.MustCompile(`\bgsk_[A-Za-z0-9\-_]{16,}`)
	reQueryToken = regexp.MustCompile(`(?i)((?:^|[?&\s,;])(?:token|access_token|refresh_token|api_key|apikey|client_secret|secret|key)\s*=\s*)[^&\s#"']+`)
	reHeaderKV   = regexp.MustCompile(`(?i)((?:authorization|cookie|set-cookie|x-api-key|x-internal-key)\s*[:=]\s*)[^\r\n]+`)
)

func IsSensitiveKey(key string) bool {
	lower := strings.ToLower(strings.TrimSpace(key))
	if lower == "" {
		return false
	}
	for _, sub := range sensitiveKeySubstrings {
		if strings.Contains(lower, sub) {
			return true
		}
	}
	return false
}

func ScrubString(input string) string {
	if input == "" {
		return ""
	}
	out := reBearer.ReplaceAllString(input, RedactedPlaceholder)
	out = reJWT.ReplaceAllString(out, RedactedPlaceholder)
	out = reGoogleTok.ReplaceAllString(out, RedactedPlaceholder)
	out = reOpenAIKey.ReplaceAllString(out, RedactedPlaceholder)
	out = reGeminiKey.ReplaceAllString(out, RedactedPlaceholder)
	out = reGroqKey.ReplaceAllString(out, RedactedPlaceholder)
	out = reQueryToken.ReplaceAllString(out, "${1}"+RedactedPlaceholder)
	out = reHeaderKV.ReplaceAllString(out, "${1}"+RedactedPlaceholder)
	return out
}

func ScrubMap(input map[string]any) map[string]any {
	if input == nil {
		return map[string]any{}
	}
	out := make(map[string]any, len(input))
	for k, v := range input {
		if IsSensitiveKey(k) {
			out[k] = RedactedPlaceholder
			continue
		}
		out[k] = scrubValue(v)
	}
	return out
}

func scrubValue(v any) any {
	if v == nil {
		return nil
	}
	switch val := v.(type) {
	case string:
		return ScrubString(val)
	case []byte:
		return ScrubString(string(val))
	case map[string]any:
		return ScrubMap(val)
	case []any:
		res := make([]any, len(val))
		for i, item := range val {
			res[i] = scrubValue(item)
		}
		return res
	case []string:
		res := make([]string, len(val))
		for i, item := range val {
			res[i] = ScrubString(item)
		}
		return res
	}

	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Map:
		if rv.Type().Key().Kind() == reflect.String {
			res := make(map[string]any, rv.Len())
			iter := rv.MapRange()
			for iter.Next() {
				key := iter.Key().String()
				if IsSensitiveKey(key) {
					res[key] = RedactedPlaceholder
				} else {
					res[key] = scrubValue(iter.Value().Interface())
				}
			}
			return res
		}
	case reflect.Slice, reflect.Array:
		n := rv.Len()
		res := make([]any, n)
		for i := 0; i < n; i++ {
			res[i] = scrubValue(rv.Index(i).Interface())
		}
		return res
	}
	return v
}

func TruncateStringBytes(s string, maxBytes int) string {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	const suffix = "...[TRUNCATED]"
	if maxBytes <= len(suffix) {
		b := s[:maxBytes]
		for len(b) > 0 && !utf8.ValidString(b) {
			b = b[:len(b)-1]
		}
		return b
	}
	limit := maxBytes - len(suffix)
	cut := s[:limit]
	for len(cut) > 0 && !utf8.ValidString(cut) {
		cut = cut[:len(cut)-1]
	}
	return cut + suffix
}

func MarshalScrubbedMetadata(meta map[string]any) []byte {
	scrubbed := ScrubMap(meta)
	raw, err := json.Marshal(scrubbed)
	if err != nil {
		fallback, _ := json.Marshal(map[string]any{
			"_marshal_error": err.Error(),
		})
		return fallback
	}
	if len(raw) <= MaxMetadataBytes {
		return raw
	}
	preview := TruncateStringBytes(string(raw), 1024)
	bounded := map[string]any{
		"_truncated":     true,
		"original_bytes": len(raw),
		"preview":        preview,
	}
	out, err := json.Marshal(bounded)
	if err != nil {
		return []byte(fmt.Sprintf(`{"_truncated":true,"original_bytes":%d}`, len(raw)))
	}
	return out
}

func ScrubEvent(ev *ActivityEvent) {
	if ev == nil {
		return
	}
	ev.TraceID = TruncateStringBytes(ScrubString(strings.TrimSpace(ev.TraceID)), 64)
	ev.ServiceName = TruncateStringBytes(strings.TrimSpace(ev.ServiceName), 64)
	ev.Feature = TruncateStringBytes(strings.TrimSpace(ev.Feature), 64)
	ev.Action = TruncateStringBytes(strings.TrimSpace(ev.Action), 128)
	ev.Stage = TruncateStringBytes(strings.TrimSpace(ev.Stage), 96)
	ev.ResourceType = TruncateStringBytes(strings.TrimSpace(ev.ResourceType), 64)
	ev.ResourceID = TruncateStringBytes(strings.TrimSpace(ev.ResourceID), 128)
	ev.ResourceLabel = TruncateStringBytes(ScrubString(strings.TrimSpace(ev.ResourceLabel)), 255)
	ev.HTTPMethod = TruncateStringBytes(strings.ToUpper(strings.TrimSpace(ev.HTTPMethod)), 12)
	ev.HTTPPath = TruncateStringBytes(ScrubString(strings.TrimSpace(ev.HTTPPath)), 512)
	ev.Message = TruncateStringBytes(ScrubString(strings.TrimSpace(ev.Message)), MaxErrorDetailBytes)
	ev.ErrorCode = TruncateStringBytes(strings.TrimSpace(ev.ErrorCode), 96)
	ev.ErrorDetail = TruncateStringBytes(ScrubString(strings.TrimSpace(ev.ErrorDetail)), MaxErrorDetailBytes)
	ev.ErrorStack = TruncateStringBytes(ScrubString(strings.TrimSpace(ev.ErrorStack)), MaxErrorStackBytes)
	ev.SourceLocation = TruncateStringBytes(ScrubString(strings.TrimSpace(ev.SourceLocation)), 255)

	ev.Metadata = ScrubMap(ev.Metadata)
	if len(ev.Metadata) > 0 {
		raw := MarshalScrubbedMetadata(ev.Metadata)
		var normalized map[string]any
		if err := json.Unmarshal(raw, &normalized); err == nil {
			ev.Metadata = normalized
		}
	}
}
