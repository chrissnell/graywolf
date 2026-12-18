package aprsota

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	nowPollFloor      = 60 * time.Second
	defaultHTTPMaxAge = 30 * time.Second
)

var maxAgeRe = regexp.MustCompile(`max-age=(\d+)`)

// ErrNoToken is returned when an HTTP API call is attempted without a configured Bearer token.
var ErrNoToken = errors.New("aprsota: HTTP API token is not configured")

// APIError represents a structured error returned by aprsota.org/api/v1.
type APIError struct {
	StatusCode int
	Code       string
	Message    string
	RetryAfter time.Duration
}

func (e *APIError) Error() string {
	if e.Message != "" {
		return fmt.Sprintf("aprsota api (%d %s): %s", e.StatusCode, e.Code, e.Message)
	}
	return fmt.Sprintf("aprsota api (%d %s)", e.StatusCode, e.Code)
}

// ClientInfo is returned by GET /api/v1/client.
type ClientInfo struct {
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
}

// NowResponse is returned by GET /api/v1/now.
type NowResponse struct {
	GeneratedAt time.Time `json:"generated_at"`
	OnAir       []Op      `json:"on_air"`
}

// PageMeta describes pagination metadata returned by list endpoints.
type PageMeta struct {
	Number  int     `json:"number"`
	Size    int     `json:"size"`
	Total   int     `json:"total"`
	NextURL *string `json:"next_url,omitempty"`
}

// OpPage is returned by GET /api/v1/ops and /operators/{call}/ops.
type OpPage struct {
	Data []Op     `json:"data"`
	Page PageMeta `json:"page"`
}

// Plan represents a scheduled future APRS OTA op.
type Plan struct {
	Callsign    string    `json:"callsign"`
	Station     string    `json:"station"`
	StartsAt    time.Time `json:"starts_at"`
	Description *string   `json:"description,omitempty"`
	URL         string    `json:"url"`
}

// PlanPage is returned by GET /api/v1/plans.
type PlanPage struct {
	Data []Plan   `json:"data"`
	Page PageMeta `json:"page"`
}

// Stamp is a scoring stamp earned on a QSO.
type Stamp struct {
	Kind   string `json:"kind"`
	Title  string `json:"title"`
	Role   string `json:"role"`
	Points int    `json:"points"`
	Label  string `json:"label"`
}

// Combo is a scoring combo earned on a QSO.
type Combo struct {
	Kind  string `json:"kind"`
	Title string `json:"title"`
	Role  string `json:"role"`
}

// APIQSO represents a QSO record returned by the HTTP API.
type APIQSO struct {
	Host          string     `json:"host"`
	HostStation   string     `json:"host_station"`
	OpNumber      int        `json:"op_number"`
	Chaser        string     `json:"chaser"`
	ChaserStation string     `json:"chaser_station"`
	Number        int        `json:"number"`
	State         string     `json:"state"`
	ChasedAt      time.Time  `json:"chased_at"`
	BeaconAt      *time.Time `json:"beacon_at,omitempty"`
	ConfirmedAt   *time.Time `json:"confirmed_at,omitempty"`
	ChaseText     *string    `json:"chase_text,omitempty"`
	QSLText       *string    `json:"qsl_text,omitempty"`
	Grid          *string    `json:"grid,omitempty"`
	Position      *Position  `json:"position,omitempty"`
	Country       *Country   `json:"country,omitempty"`
	Water         *Water     `json:"water,omitempty"`
	Points        int        `json:"points"`
	Stamps        []Stamp    `json:"stamps"`
	Combos        []Combo    `json:"combos"`
	Repeat        bool       `json:"repeat"`
	URL           string     `json:"url"`
	QSLImageURL   *string    `json:"qsl_image_url,omitempty"`
}

// OperatorSummary is embedded in OpDetail.
type OperatorSummary struct {
	Callsign     string     `json:"callsign"`
	FirstHeardAt *time.Time `json:"first_heard_at,omitempty"`
	LastHeardAt  *time.Time `json:"last_heard_at,omitempty"`
	URL          string     `json:"url"`
}

// OpDetail is returned by GET /api/v1/operators/{callsign}/ops/{number}.
type OpDetail struct {
	Op
	Host      OperatorSummary `json:"host"`
	Entries   []APIQSO        `json:"entries"`
	Countries int             `json:"countries"` // count of countries worked, not a list
}

// Totals holds lifetime operator totals.
type Totals struct {
	Points     int       `json:"points"`
	QSOs       int       `json:"qsos"`
	OpsHosted  int       `json:"ops_hosted"`
	ComputedAt time.Time `json:"computed_at"`
}

// OperatorProfile is returned by GET /api/v1/operators/{callsign}.
type OperatorProfile struct {
	Callsign     string     `json:"callsign"`
	FirstHeardAt *time.Time `json:"first_heard_at,omitempty"`
	LastHeardAt  *time.Time `json:"last_heard_at,omitempty"`
	Totals       Totals     `json:"totals"`
	OnAir        *Op        `json:"on_air,omitempty"`
	RecentOps    []Op       `json:"recent_ops"`
	RecentQSOs   []APIQSO   `json:"recent_qsos"`
	URL          string     `json:"url"`
	ImageURL     *string    `json:"image_url,omitempty"`
}

// ScoreboardWindow describes a leaderboard time window.
type ScoreboardWindow struct {
	Kind string  `json:"kind"`
	From *string `json:"from,omitempty"`
	To   *string `json:"to,omitempty"`
}

// ScoreboardBoard describes one leaderboard.
type ScoreboardBoard struct {
	Slug    string `json:"slug"`
	Name    string `json:"name"`
	Measure string `json:"measure"`
	Unit    string `json:"unit"`
	URL     string `json:"url"`
}

// ScoreboardCell holds one value/rank pair.
type ScoreboardCell struct {
	Value *int `json:"value,omitempty"`
	Rank  *int `json:"rank,omitempty"`
}

// ScoreboardRow holds one board's cells across windows.
type ScoreboardRow struct {
	Board ScoreboardBoard  `json:"board"`
	Cells []ScoreboardCell `json:"cells"`
}

// Scoreboard is returned by GET /api/v1/operators/{callsign}/scoreboard.
type Scoreboard struct {
	Callsign   string             `json:"callsign"`
	Windows    []ScoreboardWindow `json:"windows"`
	Rows       []ScoreboardRow    `json:"rows"`
	ComputedAt time.Time          `json:"computed_at"`
}

// QSOPage is returned by GET /api/v1/operators/{callsign}/qsos.
type QSOPage struct {
	Data []APIQSO `json:"data"`
	Page PageMeta `json:"page"`
}

type cachedEntry struct {
	etag      string
	body      []byte
	expiresAt time.Time
	fetchedAt time.Time
}

// HTTPClient is a polite client for https://aprsota.org/api/v1/*.
// It honors Cache-Control, ETag / If-None-Match (304), 429 Retry-After,
// and enforces a 60s poll floor on /api/v1/now.
type HTTPClient struct {
	httpClient *http.Client
	nowFn      func() time.Time

	mu          sync.Mutex
	cache       map[string]cachedEntry
	rateLimited time.Time
}

// NewHTTPClient constructs an HTTPClient with a sensible timeout.
func NewHTTPClient() *HTTPClient {
	return &HTTPClient{
		httpClient: &http.Client{Timeout: 15 * time.Second},
		nowFn:      time.Now,
		cache:      make(map[string]cachedEntry),
	}
}

// ClearCache drops cached ETags and responses (e.g. when token changes).
func (c *HTTPClient) ClearCache() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cache = make(map[string]cachedEntry)
	c.rateLimited = time.Time{}
}

// ValidateClient checks token validity via GET /api/v1/client.
func (c *HTTPClient) ValidateClient(ctx context.Context, baseURL, token, otaUserID string) (*ClientInfo, error) {
	var out ClientInfo
	if err := c.getJSON(ctx, baseURL, "/api/v1/client", token, otaUserID, true, 0, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// GetNow fetches GET /api/v1/now, honoring the 60s poll floor unless forceBypassFloor is false.
func (c *HTTPClient) GetNow(ctx context.Context, baseURL, token, otaUserID string) (*NowResponse, error) {
	var out NowResponse
	if err := c.getJSON(ctx, baseURL, "/api/v1/now", token, otaUserID, false, nowPollFloor, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ListOps fetches GET /api/v1/ops.
func (c *HTTPClient) ListOps(ctx context.Context, baseURL, token, otaUserID, state string, page, perPage int) (*OpPage, error) {
	q := url.Values{}
	if state != "" {
		q.Set("state", state)
	}
	if page > 0 {
		q.Set("page", strconv.Itoa(page))
	}
	if perPage > 0 {
		q.Set("per_page", strconv.Itoa(perPage))
	}
	path := "/api/v1/ops"
	if encoded := q.Encode(); encoded != "" {
		path += "?" + encoded
	}
	var out OpPage
	if err := c.getJSON(ctx, baseURL, path, token, otaUserID, false, 0, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ListPlans fetches GET /api/v1/plans.
func (c *HTTPClient) ListPlans(ctx context.Context, baseURL, token, otaUserID string, page, perPage int) (*PlanPage, error) {
	q := url.Values{}
	if page > 0 {
		q.Set("page", strconv.Itoa(page))
	}
	if perPage > 0 {
		q.Set("per_page", strconv.Itoa(perPage))
	}
	path := "/api/v1/plans"
	if encoded := q.Encode(); encoded != "" {
		path += "?" + encoded
	}
	var out PlanPage
	if err := c.getJSON(ctx, baseURL, path, token, otaUserID, false, 0, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// GetOperator fetches GET /api/v1/operators/{callsign}.
func (c *HTTPClient) GetOperator(ctx context.Context, baseURL, token, otaUserID, callsign string) (*OperatorProfile, error) {
	call := BaseCall(callsign)
	if call == "" {
		return nil, fmt.Errorf("aprsota: callsign is required")
	}
	var out OperatorProfile
	if err := c.getJSON(ctx, baseURL, "/api/v1/operators/"+url.PathEscape(call), token, otaUserID, false, 0, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// GetOperatorScoreboard fetches GET /api/v1/operators/{callsign}/scoreboard.
func (c *HTTPClient) GetOperatorScoreboard(ctx context.Context, baseURL, token, otaUserID, callsign string) (*Scoreboard, error) {
	call := BaseCall(callsign)
	if call == "" {
		return nil, fmt.Errorf("aprsota: callsign is required")
	}
	var out Scoreboard
	if err := c.getJSON(ctx, baseURL, "/api/v1/operators/"+url.PathEscape(call)+"/scoreboard", token, otaUserID, false, 0, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// GetOperatorOp fetches GET /api/v1/operators/{callsign}/ops/{number}.
func (c *HTTPClient) GetOperatorOp(ctx context.Context, baseURL, token, otaUserID, callsign string, number int) (*OpDetail, error) {
	call := BaseCall(callsign)
	if call == "" || number <= 0 {
		return nil, fmt.Errorf("aprsota: valid callsign and op number are required")
	}
	path := fmt.Sprintf("/api/v1/operators/%s/ops/%d", url.PathEscape(call), number)
	var out OpDetail
	if err := c.getJSON(ctx, baseURL, path, token, otaUserID, false, 0, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ListOperatorQSOs fetches GET /api/v1/operators/{callsign}/qsos.
func (c *HTTPClient) ListOperatorQSOs(ctx context.Context, baseURL, token, otaUserID, callsign, role string, page, perPage int) (*QSOPage, error) {
	call := BaseCall(callsign)
	if call == "" {
		return nil, fmt.Errorf("aprsota: callsign is required")
	}
	q := url.Values{}
	if role != "" {
		q.Set("role", role)
	}
	if page > 0 {
		q.Set("page", strconv.Itoa(page))
	}
	if perPage > 0 {
		q.Set("per_page", strconv.Itoa(perPage))
	}
	path := "/api/v1/operators/" + url.PathEscape(call) + "/qsos"
	if encoded := q.Encode(); encoded != "" {
		path += "?" + encoded
	}
	var out QSOPage
	if err := c.getJSON(ctx, baseURL, path, token, otaUserID, false, 0, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *HTTPClient) getJSON(
	ctx context.Context,
	baseURL, path, token, otaUserID string,
	skipCache bool,
	minFloor time.Duration,
	dest any,
) error {
	token = strings.TrimSpace(token)
	if token == "" {
		return ErrNoToken
	}
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" {
		base = DefaultAPIBaseURL
	}
	fullURL := base + path
	now := c.nowFn()

	c.mu.Lock()
	if !c.rateLimited.IsZero() && now.Before(c.rateLimited) {
		wait := c.rateLimited.Sub(now)
		c.mu.Unlock()
		return &APIError{
			StatusCode: http.StatusTooManyRequests,
			Code:       "rate_limited",
			Message:    fmt.Sprintf("rate limited; retry after %ds", int(wait.Seconds())+1),
			RetryAfter: wait,
		}
	}
	cached, hasCached := c.cache[fullURL]
	if !skipCache && hasCached && len(cached.body) > 0 {
		withinMaxAge := !cached.expiresAt.IsZero() && now.Before(cached.expiresAt)
		withinFloor := minFloor > 0 && now.Sub(cached.fetchedAt) < minFloor
		if withinMaxAge || withinFloor {
			bodyCopy := append([]byte(nil), cached.body...)
			c.mu.Unlock()
			return json.Unmarshal(bodyCopy, dest)
		}
	}
	c.mu.Unlock()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fullURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "graywolf-aprsota/1.0")
	if uid := strings.TrimSpace(otaUserID); uid != "" {
		if len(uid) > 64 {
			uid = uid[:64]
		}
		req.Header.Set("OTA-User", uid)
	}
	if !skipCache && hasCached && cached.etag != "" {
		req.Header.Set("If-None-Match", cached.etag)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotModified && hasCached && len(cached.body) > 0 {
		exp := parseCacheExpiry(now, resp.Header.Get("Cache-Control"))
		c.mu.Lock()
		cached.expiresAt = exp
		cached.fetchedAt = now
		if et := resp.Header.Get("ETag"); et != "" {
			cached.etag = et
		}
		c.cache[fullURL] = cached
		bodyCopy := append([]byte(nil), cached.body...)
		c.mu.Unlock()
		return json.Unmarshal(bodyCopy, dest)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return err
	}

	if resp.StatusCode == http.StatusTooManyRequests {
		retryAfter := parseRetryAfter(resp.Header.Get("Retry-After"))
		if retryAfter <= 0 {
			retryAfter = 60 * time.Second
		}
		c.mu.Lock()
		c.rateLimited = now.Add(retryAfter)
		c.mu.Unlock()
		return parseAPIError(resp.StatusCode, body, retryAfter)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return parseAPIError(resp.StatusCode, body, 0)
	}

	if !skipCache {
		c.mu.Lock()
		c.cache[fullURL] = cachedEntry{
			etag:      resp.Header.Get("ETag"),
			body:      append([]byte(nil), body...),
			expiresAt: parseCacheExpiry(now, resp.Header.Get("Cache-Control")),
			fetchedAt: now,
		}
		c.mu.Unlock()
	}

	return json.Unmarshal(body, dest)
}

func parseCacheExpiry(now time.Time, cc string) time.Time {
	if m := maxAgeRe.FindStringSubmatch(cc); len(m) == 2 {
		if sec, err := strconv.Atoi(m[1]); err == nil && sec > 0 {
			return now.Add(time.Duration(sec) * time.Second)
		}
	}
	return now.Add(defaultHTTPMaxAge)
}

func parseRetryAfter(val string) time.Duration {
	if sec, err := strconv.Atoi(strings.TrimSpace(val)); err == nil && sec > 0 {
		return time.Duration(sec) * time.Second
	}
	return 0
}

func parseAPIError(status int, body []byte, retryAfter time.Duration) error {
	var envelope struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	_ = json.Unmarshal(body, &envelope)
	return &APIError{
		StatusCode: status,
		Code:       envelope.Error.Code,
		Message:    envelope.Error.Message,
		RetryAfter: retryAfter,
	}
}
