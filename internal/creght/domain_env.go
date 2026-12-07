package creght

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

// Domain is a custom domain bound to a site, as domain_list returns it.
//
// The backend's response also carries the certificates themselves (an uploaded
// certificate's private key included); they are deliberately not decoded here
// so no command can ever print them.
type Domain struct {
	ID               int64     `json:"id"`
	SiteID           string    `json:"site_id"`
	Domain           string    `json:"domain"`
	IsPrimary        int       `json:"is_primary"`  // 1 = primary; 0 or 2 = not
	IsEnable         int       `json:"is_enable"`   // 1 = enabled
	IsValidate       int       `json:"is_validate"` // 1 = DNS verified, 2 = verification failed, 0 = never checked
	PublishVersionID int64     `json:"publish_version_id"`
	Kind             string    `json:"kind"`
	SSLType          string    `json:"ssl_type"`
	SSLConfig        DomainSSL `json:"ssl_config"`
	CanUseAutoCert   bool      `json:"can_use_auto_cert"`
	IsExceed         bool      `json:"is_exceed"`
	CreatedAt        time.Time `json:"created_at"`
	UpdatedAt        time.Time `json:"updated_at"`
}

// DomainSSL is the certificate state of a domain without any key material.
type DomainSSL struct {
	EnableType string      `json:"enable_type"`
	AutoCert   *DomainCert `json:"auto_cert,omitempty"`
	UserCert   *DomainCert `json:"user_cert,omitempty"`
	LastError  string      `json:"last_error,omitempty"`
}

// DomainCert keeps only the expiry of a certificate.
type DomainCert struct {
	ExpiredAt time.Time `json:"expired_at"`
}

// Primary reports whether the domain is the site's primary domain.
func (d Domain) Primary() bool { return d.IsPrimary == 1 }

// ActiveCert returns the certificate the domain serves, if any.
func (d Domain) ActiveCert() (*DomainCert, string) {
	switch d.SSLConfig.EnableType {
	case "user":
		return d.SSLConfig.UserCert, "uploaded"
	case "lets_encrypt":
		return d.SSLConfig.AutoCert, "Let's Encrypt"
	}
	return nil, ""
}

// DomainValidation is the result of a live DNS check.
type DomainValidation struct {
	Status      string `json:"status"` // "ok" or "error"
	ErrorMsg    string `json:"error_msg,omitempty"`
	ErrorDetail string `json:"error_detail,omitempty"`
}

// SiteInfo is the part of a site's detail the domain commands need.
type SiteInfo struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	FreeDomain string `json:"free_domain"`
	Domain     string `json:"domain"`
}

func siteBase(projectID, siteID string) string {
	return fmt.Sprintf("/api/u/project/%s/site/%s", url.PathEscape(projectID), url.PathEscape(siteID))
}

// GetSiteInfo returns a site's detail.
func (c *Client) GetSiteInfo(ctx context.Context, projectID, siteID string) (SiteInfo, error) {
	var ret SiteInfo
	err := c.do(ctx, http.MethodGet, siteBase(projectID, siteID), nil, nil, &ret)
	return ret, err
}

// ListDomains lists the custom domains bound to a site.
func (c *Client) ListDomains(ctx context.Context, projectID, siteID string) ([]Domain, error) {
	var ret []Domain
	err := c.do(ctx, http.MethodGet, siteBase(projectID, siteID)+"/domain_list", nil, nil, &ret)
	return ret, err
}

// AddDomain binds a domain to a site. The editor binds new domains as
// non-primary (is_primary 2); primary makes it the primary one instead.
func (c *Client) AddDomain(ctx context.Context, projectID, siteID, domain string, primary bool) error {
	isPrimary := 2
	if primary {
		isPrimary = 1
	}
	body := map[string]any{"domain": domain, "is_primary": isPrimary}
	return c.do(ctx, http.MethodPost, siteBase(projectID, siteID)+"/domain", nil, body, nil)
}

// SetDomainPrimary makes a domain the site's primary domain, or stops it being one.
func (c *Client) SetDomainPrimary(ctx context.Context, projectID, siteID string, domainID int64, primary bool) error {
	isPrimary := 2
	if primary {
		isPrimary = 1
	}
	body := map[string]any{"id": domainID, "is_primary": isPrimary}
	return c.do(ctx, http.MethodPut, siteBase(projectID, siteID)+"/domain", nil, body, nil)
}

// RemoveDomain unbinds a domain from a site.
func (c *Client) RemoveDomain(ctx context.Context, projectID, siteID, domain string) error {
	body := map[string]any{"domain": domain}
	return c.do(ctx, http.MethodDelete, siteBase(projectID, siteID)+"/domain", nil, body, nil)
}

// ValidateDomain checks live whether the domain's DNS points at the site, and
// records the result on a bound domain.
func (c *Client) ValidateDomain(ctx context.Context, projectID, siteID, domain string) (DomainValidation, error) {
	var ret DomainValidation
	body := map[string]any{"domain": domain}
	err := c.do(ctx, http.MethodPost, siteBase(projectID, siteID)+"/domain_validate", nil, body, &ret)
	return ret, err
}

// RequestDomainCert obtains (or renews) a Let's Encrypt certificate for a bound domain.
func (c *Client) RequestDomainCert(ctx context.Context, projectID, siteID string, domainID int64) error {
	body := map[string]any{"id": domainID, "enable_type": "lets_encrypt"}
	return c.do(ctx, http.MethodPost, siteBase(projectID, siteID)+"/domain_ssl", nil, body, nil)
}

// ProjectEnv is a project environment variable. A secret's value never comes
// back from the API; HasValue says whether one is stored.
type ProjectEnv struct {
	ID        FlexID    `json:"id"`
	ProjectID string    `json:"project_id"`
	Key       string    `json:"key"`
	Type      string    `json:"type"` // "secret" or "variable"
	Value     string    `json:"value,omitempty"`
	Desc      string    `json:"desc"`
	HasValue  bool      `json:"has_value"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// ProjectEnvList is one page of a project's environment variables.
type ProjectEnvList struct {
	Total int64        `json:"total"`
	List  []ProjectEnv `json:"list"`
}

func envBase(projectID string) string {
	return fmt.Sprintf("/api/u/project/%s/env", url.PathEscape(projectID))
}

// ListEnv lists a project's environment variables (all of them: limit 0).
func (c *Client) ListEnv(ctx context.Context, projectID string) (ProjectEnvList, error) {
	var ret ProjectEnvList
	q := url.Values{"limit": {"0"}}
	err := c.do(ctx, http.MethodGet, envBase(projectID), q, nil, &ret)
	return ret, err
}

// CreateEnv creates a variable, or replaces one with the same key outright
// (value, type and description all).
func (c *Client) CreateEnv(ctx context.Context, projectID string, env ProjectEnv) error {
	body := map[string]any{"key": env.Key, "value": env.Value, "type": env.Type, "desc": env.Desc}
	return c.do(ctx, http.MethodPost, envBase(projectID), nil, body, nil)
}

// EnvUpdate holds the fields to change on an existing variable; nil leaves a
// field as it is.
type EnvUpdate struct {
	Value *string `json:"value,omitempty"`
	Type  *string `json:"type,omitempty"`
	Desc  *string `json:"desc,omitempty"`
}

// UpdateEnv changes some fields of an existing variable.
func (c *Client) UpdateEnv(ctx context.Context, projectID, key string, update EnvUpdate) error {
	return c.do(ctx, http.MethodPut, envBase(projectID)+"/"+url.PathEscape(key), nil, update, nil)
}

// DeleteEnv deletes a variable.
func (c *Client) DeleteEnv(ctx context.Context, projectID, key string) error {
	return c.do(ctx, http.MethodDelete, envBase(projectID)+"/"+url.PathEscape(key), nil, nil, nil)
}
