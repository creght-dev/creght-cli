package creght

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// Site and project administration: Func run logs, redirects, analytics, site
// login users and renames. Most of these endpoints are registered only under
// /api/p, not the /api/u group the sync commands use; a CLI bearer token is
// accepted on both, so each method uses the prefix its endpoint lives under.

func projectPath(prefix string, projectID string) string {
	return fmt.Sprintf("%s/project/%s", prefix, url.PathEscape(projectID))
}

func sitePath(prefix string, projectID string, siteID string) string {
	return fmt.Sprintf("%s/site/%s", projectPath(prefix, projectID), url.PathEscape(siteID))
}

// getRaw fetches a JSON document and keeps it verbatim, so --json can print
// exactly what the backend returned while the table view decodes it.
func (c *Client) getRaw(ctx context.Context, path string, query url.Values, out any) (json.RawMessage, error) {
	var raw json.RawMessage
	if err := c.do(ctx, http.MethodGet, path, query, nil, &raw); err != nil {
		return nil, err
	}
	if len(raw) == 0 {
		raw = json.RawMessage("null")
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			return nil, fmt.Errorf("parse response: %w", err)
		}
	}
	return raw, nil
}

// ---- Func run logs ----

type FuncRunLogEntry struct {
	Level string `json:"level"`
	Text  string `json:"text"`
}

type FuncRunLog struct {
	ID            int64             `json:"id"`
	SiteID        string            `json:"site_id"`
	FuncKey       string            `json:"func_key"`
	Method        string            `json:"method"`
	Source        string            `json:"source"`
	Path          string            `json:"path"`
	Ok            bool              `json:"ok"`
	Error         string            `json:"error"`
	DurationMs    float64           `json:"duration_ms"`
	Logs          []FuncRunLogEntry `json:"logs"`
	LogsTruncated bool              `json:"logs_truncated"`
	HappenAt      time.Time         `json:"happen_at"`
}

type FuncRunLogList struct {
	List          []FuncRunLog `json:"list"`
	RetentionDays int          `json:"retention_days"`
}

type FuncRunLogQuery struct {
	SiteID    string
	Key       string
	OnlyError bool
	Before    string
	Limit     int
}

// GetFuncRunLogs lists a site's Func runs, newest first. /api/p only.
func (c *Client) GetFuncRunLogs(ctx context.Context, projectID string, q FuncRunLogQuery) (FuncRunLogList, json.RawMessage, error) {
	query := url.Values{"site_id": {q.SiteID}}
	if q.Key != "" {
		query.Set("key", q.Key)
	}
	if q.OnlyError {
		query.Set("only_error", "true")
	}
	if q.Before != "" {
		query.Set("before", q.Before)
	}
	if q.Limit > 0 {
		query.Set("limit", strconv.Itoa(q.Limit))
	}
	var ret FuncRunLogList
	raw, err := c.getRaw(ctx, projectPath("/api/p", projectID)+"/func/run_log", query, &ret)
	return ret, raw, err
}

// ---- Redirects ----

type RedirectRecord struct {
	From string `json:"from"`
	To   string `json:"to"`
	// Type is 301 or 302; the backend treats 0 as 301.
	Type int `json:"type,omitempty"`
}

type SiteRedirects struct {
	SiteID    FlexID           `json:"site_id"`
	Redirects []RedirectRecord `json:"redirects"`
}

// GetSiteRedirects returns the site's redirect rules. /api/p only.
func (c *Client) GetSiteRedirects(ctx context.Context, projectID string, siteID string) (SiteRedirects, json.RawMessage, error) {
	var ret SiteRedirects
	raw, err := c.getRaw(ctx, sitePath("/api/p", projectID, siteID)+"/redirect", nil, &ret)
	return ret, raw, err
}

// PutSiteRedirects replaces the whole rule list; the backend has no per-rule
// endpoint. /api/p only.
func (c *Client) PutSiteRedirects(ctx context.Context, projectID string, siteID string, redirects []RedirectRecord) error {
	if redirects == nil {
		redirects = []RedirectRecord{}
	}
	return c.do(ctx, http.MethodPut, sitePath("/api/p", projectID, siteID)+"/redirect", nil, map[string]any{"redirects": redirects}, nil)
}

// DeleteSiteRedirects removes every rule of the site. /api/p only.
func (c *Client) DeleteSiteRedirects(ctx context.Context, projectID string, siteID string) error {
	return c.do(ctx, http.MethodDelete, sitePath("/api/p", projectID, siteID)+"/redirect", nil, nil, nil)
}

// ---- Analytics ----

// VisitCount is one row of visit counts: a day of the trend, a dimension value
// of a breakdown, or a total.
type VisitCount struct {
	Day     string `json:"day,omitempty"`
	Key     string `json:"key,omitempty"`
	PvCount int64  `json:"pv_count"`
	UvCount int64  `json:"uv_count"`
	IpCount int64  `json:"ip_count"`
}

type SiteVisitOverview struct {
	Summary    VisitCount              `json:"summary"`
	Trend      []VisitCount            `json:"trend"`
	Breakdowns map[string][]VisitCount `json:"breakdowns"`
}

type EventCount struct {
	Key     string `json:"key"`
	PvCount int64  `json:"pv_count"`
	UvCount int64  `json:"uv_count"`
}

type ProjectSiteVisits struct {
	SiteID FlexID       `json:"site_id"`
	Name   string       `json:"name"`
	Stat   []VisitCount `json:"stat"`
}

// StatRange is a unix-second window; a zero EndAt means "end of today" on the
// backend. Limit is the TopN for breakdowns and events.
type StatRange struct {
	StartAt int64
	EndAt   int64
	Limit   int
}

func (r StatRange) query() url.Values {
	q := url.Values{}
	if r.StartAt > 0 {
		q.Set("start_at", strconv.FormatInt(r.StartAt, 10))
	}
	if r.EndAt > 0 {
		q.Set("end_at", strconv.FormatInt(r.EndAt, 10))
	}
	if r.Limit > 0 {
		q.Set("limit", strconv.Itoa(r.Limit))
	}
	return q
}

// GetSiteVisitOverview returns totals, the daily trend and TopN breakdowns.
// Registered under both /api/u and /api/p.
func (c *Client) GetSiteVisitOverview(ctx context.Context, projectID string, siteID string, r StatRange) (SiteVisitOverview, json.RawMessage, error) {
	var ret SiteVisitOverview
	raw, err := c.getRaw(ctx, sitePath("/api/u", projectID, siteID)+"/visit_stat/overview", r.query(), &ret)
	return ret, raw, err
}

// GetSiteVisitStat returns daily visit counts. /api/p only.
func (c *Client) GetSiteVisitStat(ctx context.Context, projectID string, siteID string, r StatRange) ([]VisitCount, json.RawMessage, error) {
	r.Limit = 0
	var ret []VisitCount
	raw, err := c.getRaw(ctx, sitePath("/api/p", projectID, siteID)+"/visit_stat", r.query(), &ret)
	return ret, raw, err
}

// GetSiteEventStat returns custom event counts by name. Registered under both
// /api/u and /api/p.
func (c *Client) GetSiteEventStat(ctx context.Context, projectID string, siteID string, r StatRange) ([]EventCount, json.RawMessage, error) {
	var ret []EventCount
	raw, err := c.getRaw(ctx, sitePath("/api/u", projectID, siteID)+"/event_stat", r.query(), &ret)
	return ret, raw, err
}

// GetProjectVisitStat returns daily visit counts for every site of the project
// the caller can read. /api/p only.
func (c *Client) GetProjectVisitStat(ctx context.Context, projectID string, r StatRange) ([]ProjectSiteVisits, json.RawMessage, error) {
	r.Limit = 0
	var ret []ProjectSiteVisits
	raw, err := c.getRaw(ctx, projectPath("/api/p", projectID)+"/visit_stat", r.query(), &ret)
	return ret, raw, err
}

// ---- Site login users ----

type AuthUser struct {
	ID          FlexID          `json:"id"`
	ProjectID   FlexID          `json:"project_id"`
	Account     string          `json:"account"`
	Email       string          `json:"email"`
	Phone       string          `json:"phone"`
	Name        string          `json:"name"`
	Avatar      string          `json:"avatar"`
	Status      string          `json:"status"`
	Profile     json.RawMessage `json:"profile"`
	LastLoginAt *time.Time      `json:"last_login_at"`
	CreatedAt   time.Time       `json:"created_at"`
	UpdatedAt   time.Time       `json:"updated_at"`
}

type AuthUserList struct {
	Total int64      `json:"total"`
	List  []AuthUser `json:"list"`
}

type AuthUserQuery struct {
	Search  string
	Status  string
	OrderBy string
	Limit   int
	Offset  int
}

// ListAuthUsers lists the project's site login users. /api/p only.
func (c *Client) ListAuthUsers(ctx context.Context, projectID string, q AuthUserQuery) (AuthUserList, json.RawMessage, error) {
	query := url.Values{}
	if q.Search != "" {
		query.Set("search_key", q.Search)
	}
	if q.Status != "" {
		query.Set("status", q.Status)
	}
	if q.OrderBy != "" {
		query.Set("order_by", q.OrderBy)
	}
	if q.Limit > 0 {
		query.Set("limit", strconv.Itoa(q.Limit))
	}
	if q.Offset > 0 {
		query.Set("offset", strconv.Itoa(q.Offset))
	}
	var ret AuthUserList
	raw, err := c.getRaw(ctx, projectPath("/api/p", projectID)+"/auth/user_list", query, &ret)
	return ret, raw, err
}

func authUserPath(projectID string, userID string) string {
	return projectPath("/api/p", projectID) + "/auth/user/" + url.PathEscape(userID)
}

// GetAuthUser returns one site login user. /api/p only.
func (c *Client) GetAuthUser(ctx context.Context, projectID string, userID string) (AuthUser, json.RawMessage, error) {
	var ret AuthUser
	raw, err := c.getRaw(ctx, authUserPath(projectID, userID), nil, &ret)
	return ret, raw, err
}

// ResetAuthUserPassword sets a new password chosen by the caller; the backend
// does not generate one. /api/p only.
func (c *Client) ResetAuthUserPassword(ctx context.Context, projectID string, userID string, password string) error {
	return c.do(ctx, http.MethodPost, authUserPath(projectID, userID)+"/reset_password", nil, map[string]any{"password": password}, nil)
}

// UnlockAuthUserLogin clears the lockout after too many wrong passwords and
// returns how many locks were actually cleared. /api/p only.
func (c *Client) UnlockAuthUserLogin(ctx context.Context, projectID string, userID string) (int, error) {
	var ret struct {
		Cleared int `json:"cleared"`
	}
	if err := c.do(ctx, http.MethodPost, authUserPath(projectID, userID)+"/unlock_login", nil, map[string]any{}, &ret); err != nil {
		return 0, err
	}
	return ret.Cleared, nil
}

// ---- Renames ----

// RenameProject changes only the project name. /api/p only.
func (c *Client) RenameProject(ctx context.Context, projectID string, name string) error {
	return c.do(ctx, http.MethodPut, projectPath("/api/p", projectID), nil, map[string]any{"name": name}, nil)
}

// RenameSite changes only the site name. /api/p only.
func (c *Client) RenameSite(ctx context.Context, projectID string, siteID string, name string) error {
	return c.do(ctx, http.MethodPut, sitePath("/api/p", projectID, siteID), nil, map[string]any{"name": name}, nil)
}
